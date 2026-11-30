// Command mad is the MAD (My Apex Destination) core binary.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	madwebfs "github.com/allengaller/mad-for-web"
	"github.com/allengaller/mad-for-web/internal/config"
	"github.com/allengaller/mad-for-web/internal/fixture"
	"github.com/allengaller/mad-for-web/internal/indexer"
	"github.com/allengaller/mad-for-web/internal/server"
)

const planHint = "该子命令在后续阶段落地（docs/PLAN.md）"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "mad:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `mad — My Apex Destination core（我最终的目的地 / 我的巅峰归宿）

用法: mad <command> [flags]

  config       解析并打印生效配置（查找顺序见 DESIGN §2.4）
  build        扫描源根 → mad-data/（P2 落地）
  serve        内嵌 reader 零构建直读（P6 落地）
  open         build + serve + 开浏览器（P6 落地）
  bench        构建/检索延迟基准（P4 落地）
  source add   注册源到生效配置（P7 落地）
  watch        增量重建（M3 落地）
  genfixture   生成确定性测试语料（测试/CI 冒烟用）
`)
}

func run(cmd string, args []string) error {
	switch cmd {
	case "config":
		return runConfig()
	case "build":
		return runBuild(args)
	case "bench":
		return runBench(args)
	case "serve":
		return runServe(args, false)
	case "open":
		return runServe(args, true)
	case "watch":
		return runWatch(args)
	case "source":
		return runSource(args)
	case "genfixture":
		return runGenFixture(args)
	default:
		usage()
		return fmt.Errorf("未知命令 %q", cmd)
	}
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	strict := fs.Bool("strict", false, "有隔离文件时以失败退出")
	noAsOf := fs.Bool("no-asOf", false, "产物不带 asOf（可 diff 入 git）")
	report := fs.String("report", "", "统计 JSON 输出路径")
	source := fs.String("source", "", "仅构建指定源 key（默认全部）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	opt := indexer.Options{
		Strict:        *strict,
		NoAsOf:        *noAsOf,
		HTML:          cfg.Content.HTML != "off",
		Exclude:       cfg.Build.ExcludeDirs,
		ShardMaxBytes: cfg.Build.ShardMaxBytes,
	}
	start := time.Now()
	var stats []indexer.Stats
	if *source != "" {
		var src *config.Source
		for i := range cfg.Sources {
			if cfg.Sources[i].Key == *source {
				src = &cfg.Sources[i]
				break
			}
		}
		if src == nil {
			return fmt.Errorf("未注册源：%s", *source)
		}
		st, err := indexer.BuildSource(*src, filepath.Join(cfg.Build.OutDir, src.Key), cfg.Build.ExcludeDirs, opt)
		if err != nil {
			return err
		}
		stats = []indexer.Stats{st}
	} else {
		if stats, err = indexer.BuildAll(cfg, opt); err != nil {
			return err
		}
	}
	if err := copyReader(filepath.Join(cfg.Build.OutDir, "app")); err != nil {
		return fmt.Errorf("reader 资产拷贝: %w", err)
	}
	// 根入口重定向 → app/（Pages 等静态托管的双击等价物）
	redirect := "<!doctype html><html lang=\"zh\"><head><meta charset=\"utf-8\">" +
		"<meta http-equiv=\"refresh\" content=\"0;url=app/\"><title>mad</title></head>" +
		"<body>入口在 <a href=\"app/\">app/</a></body></html>\n"
	if err := os.WriteFile(filepath.Join(cfg.Build.OutDir, "index.html"), []byte(redirect), 0o644); err != nil {
		return err
	}
	total := time.Since(start)
	var files, records, pages, shards, skipped int
	for _, st := range stats {
		files += st.Files
		records += st.Records
		pages += st.Pages
		shards += st.Shards
		skipped += st.ShardsSkipped
		fmt.Printf("  [%s] 文件 %d · 记录 %d（html %d）· 分片 %d（跳写 %d）· %dms\n",
			st.Source, st.Files, st.Records, st.Pages, st.Shards, st.ShardsSkipped, st.ElapsedMs)
		if len(st.Quarantined) > 0 {
			fmt.Printf("    隔离 %d：%s\n", len(st.Quarantined), strings.Join(st.Quarantined, ", "))
		}
		if len(st.Oversized) > 0 {
			fmt.Printf("    超限分片：%s\n", strings.Join(st.Oversized, ", "))
		}
		if st.ShardsRemoved > 0 {
			fmt.Printf("    清理孤儿分片 %d\n", st.ShardsRemoved)
		}
	}
	fmt.Printf("✓ %d 源 / %d 文件 / %d 记录 / %d 分片（净 %d）· 总耗时 %dms\n",
		len(stats), files, records, shards, skipped, total.Milliseconds())
	if *report != "" {
		out, err := json.MarshalIndent(map[string]any{
			"totalMs": total.Milliseconds(), "sources": stats,
		}, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(*report, out, 0o644)
	}
	return nil
}

func loadConfig() (config.Config, error) {
	path, err := config.Resolve()
	if err != nil {
		return config.Config{}, err
	}
	cfg, err := config.Load(path)
	if err != nil {
		return cfg, err
	}
	if len(cfg.Sources) == 0 {
		return cfg, errors.New("未注册任何源：创建 mad.json 或执行 mad source add <标签> <目录>")
	}
	return cfg, nil
}

func runBench(args []string) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	files := fs.Int("files", 3500, "确定性语料 md 文件数")
	iters := fs.Int("iters", 30, "每查询迭代次数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "mad-bench-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	fmt.Printf("语料生成中（%d 文件，确定性）…\n", *files)
	if _, err := fixture.Generate(filepath.Join(tmp, "src"),
		fixture.Options{Files: *files, HTML: 12, Dirty: true}); err != nil {
		return err
	}
	t0 := time.Now()
	st, err := indexer.BuildSource(config.Source{Key: "bench", Name: "基准", Root: filepath.Join(tmp, "src")},
		filepath.Join(tmp, "out"), nil,
		indexer.Options{HTML: true, NoAsOf: true, ShardMaxBytes: 4 << 20})
	if err != nil {
		return err
	}
	buildMs := time.Since(t0).Milliseconds()
	fmt.Printf("构建: %d 文件 / %d 记录 / %d 分片 · %dms（预算 <300ms）\n",
		st.Files, st.Records, st.Shards, buildMs)

	recs, inv, err := indexer.LoadForSearch(filepath.Join(tmp, "out"))
	if err != nil {
		return err
	}
	queries := indexer.GoldenQueries()
	var samples []float64
	for i := 0; i < *iters; i++ {
		for _, q := range queries {
			t1 := time.Now()
			indexer.SearchRecords(recs, inv, q, 20)
			samples = append(samples, float64(time.Since(t1).Microseconds())/1000)
		}
	}
	sort.Float64s(samples)
	pct := func(p float64) float64 {
		i := int(p / 100 * float64(len(samples)-1))
		return samples[i]
	}
	fmt.Printf("检索（%d 查询 × %d 迭代）: p50=%.2fms · p95=%.2fms · p99=%.2fms（预算 p95 <10ms）\n",
		len(queries), *iters, pct(50), pct(95), pct(99))
	budgetOK := pct(95) < 10 && buildMs < 300
	if !budgetOK {
		return errors.New("预算未达标")
	}
	fmt.Println("✓ 预算达标（构建 <300ms · 检索 p95 <10ms）")
	return nil
}

// copyReader writes the embedded reader assets into dst (mad-data/app/).
// 从 embed FS 拷贝：与二进制内 reader 恒一致，且 build 的 cwd 无关。
func copyReader(dst string) error {
	return fs.WalkDir(madwebfs.FS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("web", p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := madwebfs.FS.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func runConfig() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}

func runServe(args []string, autoOpen bool) error {
	cmdName := "serve"
	if autoOpen {
		cmdName = "open"
	}
	fs := flag.NewFlagSet(cmdName, flag.ExitOnError)
	port := fs.Int("port", 8765, "监听端口（仅绑定 127.0.0.1）")
	source := fs.String("source", "", "仅服务指定源 key（默认全部注册源）")
	noOpen := fs.Bool("no-open", false, "不自动开浏览器")
	noWatch := fs.Bool("no-watch", false, "关闭内容变更自动刷新（M3 watch）")
	strict := fs.Bool("strict", false, "任一源不可用时失败退出（默认警告跳过）")
	// 位置参数（可选 root）允许出现在任意位置：按带值表分离 flag 与位置参数
	takesValue := map[string]bool{"port": true, "source": true}
	var positional []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		flagArgs = append(flagArgs, a)
		name := strings.TrimLeft(a, "-")
		if !strings.Contains(name, "=") && takesValue[name] && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	opt := server.Options{
		Addr:   fmt.Sprintf("127.0.0.1:%d", *port),
		Open:   autoOpen && !*noOpen,
		Watch:  !*noWatch,
		Source: *source,
		Strict: *strict,
	}
	if len(positional) > 0 {
		opt.TempRoot = config.ExpandTilde(positional[0]) // 零构建直读任意目录
	}
	return server.Serve(cfg, opt)
}

func runSource(args []string) error {
	if len(args) == 0 || args[0] != "add" {
		return fmt.Errorf("用法: mad source add <标签> <目录> [--name 显示名] [--active]")
	}
	fs := flag.NewFlagSet("source add", flag.ExitOnError)
	name := fs.String("name", "", "显示名（默认=标签）")
	active := fs.Bool("active", false, "注册后切换为当前源")
	// 位置参数任意位置：同 serve 的手工分离（flag 包遇位置参数即停）
	argList := args[1:] // 跳过 "add"
	takesValue := map[string]bool{"name": true}
	var positional, flagArgs []string
	for i := 0; i < len(argList); i++ {
		a := argList[i]
		if !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		flagArgs = append(flagArgs, argList[i])
		nm := strings.TrimLeft(argList[i], "-")
		if !strings.Contains(nm, "=") && takesValue[nm] && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, argList[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	rest := positional
	if len(rest) < 2 {
		return errors.New("需要 <标签> <目录>")
	}
	src := config.Source{
		Key:  rest[0],
		Name: *name,
		Root: config.ExpandTilde(rest[1]),
	}
	if src.Name == "" {
		src.Name = src.Key
	}
	if info, err := os.Stat(src.Root); err != nil || !info.IsDir() {
		return fmt.Errorf("源目录不存在或不是目录：%s", src.Root)
	}
	path, _ := config.Resolve()
	cfg, err := config.UpsertSource(path, src, *active)
	if err != nil {
		return err
	}
	target := path
	if target == "" {
		target = "(内置默认已存在，写至生效文件)"
	}
	fmt.Printf("✓ 已注册源 [%s] %s → %s（%d 个源 · active=%s）\n  下一步: mad build\n",
		src.Key, src.Root, target, len(cfg.Sources), cfg.Active)
	return nil
}

func runWatch(args []string) error {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	interval := fs.Int("interval", 2, "轮询间隔（秒）")
	noAsOf := fs.Bool("no-asOf", false, "产物不带 asOf（可 diff 入 git）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	opt := indexer.Options{
		NoAsOf: *noAsOf, HTML: cfg.Content.HTML != "off",
		Exclude: cfg.Build.ExcludeDirs, ShardMaxBytes: cfg.Build.ShardMaxBytes,
	}
	fmt.Printf("watch：每 %ds 增量巡检 %d 个源（Ctrl-C 退出）\n", *interval, len(cfg.Sources))
	last := map[string]string{}
	for {
		for _, src := range cfg.Sources {
			t0 := time.Now()
			st, err := indexer.BuildSource(src, filepath.Join(cfg.Build.OutDir, src.Key), cfg.Build.ExcludeDirs, opt)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  [%s] %v\n", src.Key, err)
				continue
			}
			if last[src.Key] != "" && last[src.Key] != st.ContentHash {
				fmt.Printf("%s ⟳ [%s] 内容已变更，索引已更新（%dms）\n",
					time.Now().Format("15:04:05"), src.Key, st.ElapsedMs)
			}
			last[src.Key] = st.ContentHash
			_ = t0
		}
		time.Sleep(time.Duration(*interval) * time.Second)
	}
}

func runGenFixture(args []string) error {
	fs := flag.NewFlagSet("genfixture", flag.ExitOnError)
	out := fs.String("out", "", "输出目录（必填）")
	files := fs.Int("files", 3500, "md 文件数")
	html := fs.Int("html", 12, "原生 html 页数")
	dirty := fs.Bool("dirty", true, "包含脏样本（NUL/畸形FM/BOM）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("需要 -out 目录")
	}
	res, err := fixture.Generate(*out, fixture.Options{Files: *files, HTML: *html, Dirty: *dirty})
	if err != nil {
		return err
	}
	fmt.Printf("✓ %d 文件 / %.1f MB → %s\n", res.Files, float64(res.Bytes)/1e6, *out)
	return nil
}
