// Package server serves the embedded reader over localhost: in-memory/temp
// built data under /data/ and raw source files under /src/<key>/<rel>
// (DESIGN §2.3 模式③ 零构建直读；B 轨直展依赖 /src/ 路由).
// M3：watch 轮询增量重建 + SSE 自动刷新（零依赖，不用 fsnotify）。
package server

import (
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	madwebfs "github.com/allengaller/mad-for-web"
	"github.com/allengaller/mad-for-web/internal/config"
	"github.com/allengaller/mad-for-web/internal/indexer"
)

// Options control one serve session.
type Options struct {
	Addr     string // 默认 127.0.0.1:8765
	Open     bool   // 启动后打开浏览器
	Watch    bool   // 轮询增量重建 + SSE 自动刷新浏览器（默认开）
	TempRoot string // 非空 = 零构建直读该目录（临时 key「临时」）；空 = 服务配置源
	Source   string // 仅服务/构建指定源 key（TempRoot 为空时生效）
	Strict   bool   // 任一源不可用即失败（默认警告跳过）
}

// Serve builds (temp or configured) and blocks serving until interrupted.
func Serve(cfg config.Config, opt Options) error {
	if opt.Addr == "" {
		opt.Addr = "127.0.0.1:8765"
	}
	handler, sources, dataRoot, err := Handler(cfg, opt)
	if err != nil {
		return err
	}
	// /events 恒注册：reader 在线模式无条件连 EventSource，-no-watch 下不注册会 404 刷 console；
	// 关 watch 只是不跑 watchLoop（通道在线、永不推送），语义即「无变更通知」。
	br := newBroker()
	if opt.Watch {
		go watchLoop(sources, dataRoot, cfg.Build.ExcludeDirs,
			cfg.Build.ShardMaxBytes, cfg.Content.HTML != "off", br)
	}
	mux := handler.(*http.ServeMux)
	mux.HandleFunc("/events", sseHandler(br))
	ln, err := net.Listen("tcp", opt.Addr)
	if err != nil {
		return err
	}
	url := "http://" + opt.Addr + "/"
	watchNote := ""
	if opt.Watch {
		watchNote = " · watch 开"
	}
	fmt.Printf("✓ mad serve → %s（%d 个源%s · Ctrl-C 退出）\n", url, len(sources), watchNote)
	if opt.Open {
		openBrowser(url)
	}
	return http.Serve(ln, mux)
}

// Handler builds (temp or configured) and returns the full http handler.
// Exported-for-test; Serve wraps it with listener + browser + watch.
func Handler(cfg config.Config, opt Options) (http.Handler, []config.Source, string, error) {
	var dataRoot string
	sources := cfg.Sources
	if opt.TempRoot != "" {
		tmp, err := os.MkdirTemp("", "mad-serve-*")
		if err != nil {
			return nil, nil, "", err
		}
		single := config.Config{
			Protocol: cfg.Protocol,
			Active:   "临时",
			Sources:  []config.Source{{Key: "临时", Name: filepath.Base(opt.TempRoot), Root: opt.TempRoot}},
			Build:    cfg.Build,
		}
		single.Build.OutDir = tmp
		if _, err := indexer.BuildAll(single, indexer.Options{
			HTML: true, NoAsOf: true, Exclude: cfg.Build.ExcludeDirs, ShardMaxBytes: cfg.Build.ShardMaxBytes,
		}); err != nil {
			return nil, nil, "", fmt.Errorf("临时构建: %w", err)
		}
		dataRoot = tmp
		sources = single.Sources
	} else {
		buildOpt := indexer.Options{
			HTML: cfg.Content.HTML != "off", NoAsOf: false,
			Exclude: cfg.Build.ExcludeDirs, ShardMaxBytes: cfg.Build.ShardMaxBytes,
		}
		kept := cfg.Sources
		if opt.Source != "" {
			var one []config.Source
			for _, s := range cfg.Sources {
				if s.Key == opt.Source {
					one = append(one, s)
				}
			}
			if len(one) == 0 {
				return nil, nil, "", fmt.Errorf("未注册源：%s", opt.Source)
			}
			kept = one
		}
		// 默认降级：单源不可用只告警跳过，--strict 恢复 fail-fast。
		// 过滤后的 kept 同时驱动构建、manifest、/src 白名单与 watch。
		if opt.Strict {
			for _, s := range kept {
				if fi, err := os.Stat(config.ExpandTilde(s.Root)); err != nil || !fi.IsDir() {
					return nil, nil, "", fmt.Errorf("源 %s 不可用（%s）", s.Key, s.Root)
				}
			}
		} else {
			avail := make([]config.Source, 0, len(kept))
			for _, s := range kept {
				if fi, err := os.Stat(config.ExpandTilde(s.Root)); err != nil || !fi.IsDir() {
					if opt.Source != "" {
						return nil, nil, "", fmt.Errorf("源 %s 不可用（%s）", s.Key, s.Root)
					}
					fmt.Fprintf(os.Stderr, "⚠ 源 %s 不可用（%s），已跳过\n", s.Key, s.Root)
					continue
				}
				avail = append(avail, s)
			}
			if len(avail) == 0 {
				return nil, nil, "", fmt.Errorf("所有源均不可用，请检查 mad.json 路径")
			}
			kept = avail
		}
		sub := cfg
		sub.Sources = kept
		activeOK := false
		for _, s := range kept {
			if s.Key == sub.Active {
				activeOK = true
				break
			}
		}
		if !activeOK {
			sub.Active = kept[0].Key
		}
		if _, err := indexer.BuildAll(sub, buildOpt); err != nil {
			return nil, nil, "", err
		}
		sources = kept
		dataRoot = cfg.Build.OutDir
	}

	// /src/<key>/<rel> 允许清单，两阶段（防任意文件读取，同时满足 B 轨「原样服务」）：
	//  1) md/html 全放行；html 所在目录登记为「应用目录」
	//  2) 应用目录及其子目录里的静态资源（css/js/图片/字体）放行——SPA 壳要带样式脚本才能跑；
	//     无 html 的目录仍只放行 md/html（.env/.py/.sh 等一律 404）。
	allow := map[string]string{}
	htmlDirs := map[string]bool{}
	type assetCand struct{ src, key, abs, dir string }
	var assets []assetCand
	assetExt := map[string]bool{
		".css": true, ".js": true, ".mjs": true, ".json": true, ".map": true,
		".svg": true, ".png": true, ".jpg": true, ".jpeg": true, ".webp": true,
		".gif": true, ".ico": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true,
	}
	for _, s := range sources {
		filepath.WalkDir(s.Root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if err != nil {
					return err
				}
				if p != s.Root && (strings.HasPrefix(d.Name(), ".") || containsAny(d.Name(), cfg.Build.ExcludeDirs)) {
					return filepath.SkipDir
				}
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			rel, err := filepath.Rel(s.Root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			key := s.Key + "/" + rel
			switch {
			case ext == ".md" || ext == ".html":
				allow[key] = p
				if ext == ".html" {
					htmlDirs[s.Key+"/"+path.Dir(rel)] = true
				}
			case assetExt[ext]:
				assets = append(assets, assetCand{src: s.Key, key: key, abs: p, dir: path.Dir(rel)})
			}
			return nil
		})
	}
	for _, a := range assets {
		for dir := a.dir; ; {
			if htmlDirs[a.src+"/"+dir] {
				allow[a.key] = a.abs
				break
			}
			if dir == "." || dir == "" {
				break
			}
			next := path.Dir(dir)
			if next == dir {
				break
			}
			dir = next
		}
	}

	sub, err := fs.Sub(madwebfs.FS, "web")
	if err != nil {
		return nil, nil, "", err
	}
	mux := http.NewServeMux()
	mux.Handle("/", noStore(http.FileServer(http.FS(sub))))
	mux.Handle("/data/", noStore(http.StripPrefix("/data/", http.FileServer(http.Dir(dataRoot)))))
	mux.Handle("/src/", noStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/src/")
		abs, ok := allow[rel]
		if !ok {
			http.Error(w, "not indexed", http.StatusNotFound)
			return
		}
		// ServeContent 而非 ServeFile：后者对以 /index.html 结尾的路径做 301 → 目录，
		// 目录不在白名单 → B 轨 index.html 记录全部 "not indexed" 白屏（R-07）
		f, err := os.Open(abs)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.ServeContent(w, r, filepath.Base(abs), st.ModTime(), f)
	})))
	return mux, sources, dataRoot, nil
}

// noStore keeps the embedded reader and watch-rebuilt data from being served stale.
func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// ---- M3 watch：轮询增量重建 + SSE 广播（零依赖，不用 fsnotify） ----

// pollOnce runs one incremental pass over every source; reports whether any
// source's contentHash changed (first pass only seeds the baseline).
func pollOnce(sources []config.Source, dataRoot string, exclude []string,
	shardMax int64, html bool, last map[string]string, warns map[string]string, warn io.Writer) bool {
	changed := false
	for _, s := range sources {
		st, err := indexer.BuildSource(s, filepath.Join(dataRoot, s.Key), exclude,
			indexer.Options{HTML: html, NoAsOf: true, Exclude: exclude, ShardMaxBytes: shardMax})
		if err != nil {
			if warns[s.Key] != err.Error() {
				fmt.Fprintf(warn, "⚠ watch: 源 %s 重建失败，继续重试: %v\n", s.Key, err)
				warns[s.Key] = err.Error()
			}
			continue
		}
		if warns[s.Key] != "" {
			fmt.Fprintf(warn, "✓ watch: 源 %s 已恢复\n", s.Key)
			delete(warns, s.Key)
		}
		if last[s.Key] != "" && st.ContentHash != last[s.Key] {
			changed = true
		}
		last[s.Key] = st.ContentHash
	}
	return changed
}

func watchLoop(sources []config.Source, dataRoot string, exclude []string,
	shardMax int64, html bool, br *broker) {
	last := map[string]string{}
	warns := map[string]string{}
	pollOnce(sources, dataRoot, exclude, shardMax, html, last, warns, os.Stderr) // 播种基线
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if pollOnce(sources, dataRoot, exclude, shardMax, html, last, warns, os.Stderr) {
			br.pub("reload")
		}
	}
}

type broker struct {
	mu   sync.Mutex
	subs map[chan string]struct{}
}

func newBroker() *broker {
	return &broker{subs: make(map[chan string]struct{})}
}

func (b *broker) sub() chan string {
	ch := make(chan string, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *broker) unsub(ch chan string) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

func (b *broker) pub(msg string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- msg:
		default: // 慢消费者丢帧即可
		}
	}
}

func sseHandler(br *broker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch := br.sub()
		defer b_unsub(br, ch)
		fmt.Fprint(w, ": ping\n\n")
		fl.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", msg)
				fl.Flush()
			}
		}
	}
}

// b_unsub 间接包装便于 defer 使用（避免与 unsub 重名混淆）。
func b_unsub(b *broker, ch chan string) { b.unsub(ch) }

func containsAny(name string, list []string) bool {
	for _, v := range list {
		if name == v {
			return true
		}
	}
	return false
}

func openBrowser(url string) {
	if os.Getenv("MAD_NO_OPEN") == "1" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
