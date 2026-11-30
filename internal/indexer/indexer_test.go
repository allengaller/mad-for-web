package indexer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/allengaller/mad-for-web/internal/config"
	"github.com/allengaller/mad-for-web/internal/fixture"
	"github.com/allengaller/mad-for-web/internal/protocol"
)

func buildFixture(t *testing.T, opt Options) (string, Stats) {
	t.Helper()
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 300, HTML: 5, Dirty: true, Seed: 9}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "mad-data", "test")
	st, err := BuildSource(config.Source{Key: "test", Name: "测试", Root: root}, out, nil, opt)
	if err != nil {
		t.Fatal(err)
	}
	return out, st
}

func TestBuildFixture(t *testing.T) {
	out, st := buildFixture(t, Options{HTML: true})
	// 脏样本：nul_code.md 隔离；broken_fm / bom 正常解析
	if len(st.Quarantined) != 1 || !strings.HasSuffix(st.Quarantined[0], "nul_code.md") {
		t.Errorf("quarantine = %v", st.Quarantined)
	}
	// 300 md + 2 脏 md（可解析）+ 5 html = 307 记录
	if st.Records != 307 {
		t.Errorf("records = %d", st.Records)
	}
	if st.Pages != 5 {
		t.Errorf("pages = %d", st.Pages)
	}
	if st.Shards == 0 || st.ShardsSkipped != 0 {
		t.Errorf("shards = %d skipped = %d", st.Shards, st.ShardsSkipped)
	}
	// index.js 可解析且协议头正确
	raw, err := os.ReadFile(filepath.Join(out, "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.HasPrefix(s, "window.__MAD_INDEX__=") || !strings.HasSuffix(s, ";") {
		t.Fatal("index.js wrapper shape wrong")
	}
	payload := strings.TrimSuffix(strings.TrimPrefix(s, "window.__MAD_INDEX__="), ";")
	var idx struct {
		Protocol int `json:"protocol"`
		Count    int `json:"count"`
	}
	if err := json.Unmarshal([]byte(payload), &idx); err != nil {
		t.Fatal(err)
	}
	if idx.Protocol != protocol.Version || idx.Count != 307 {
		t.Errorf("index header = %+v", idx)
	}
	// inverted.js / tree.js / sources-less cache 存在
	for _, f := range []string{"inverted.js", "tree.js", "cache.json"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "pages")); err != nil {
		t.Error("pages dir missing")
	}
}

func TestStrictQuarantineFails(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 50, Dirty: true, Seed: 3}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	_, err := BuildSource(config.Source{Key: "t", Root: root}, out, nil, Options{Strict: true})
	if err == nil || !strings.Contains(err.Error(), "隔离") {
		t.Errorf("strict should fail on quarantine, got %v", err)
	}
}

func TestShardSplit(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "big")
	if err := os.MkdirAll(big, 0o755); err != nil {
		t.Fatal(err)
	}
	// 单文件 ~4.6MB，强制触发二级再分
	var b strings.Builder
	for i := 0; i < 40000; i++ {
		b.WriteString("| 指标 | 数值 |\n|---|---|\n")
		for j := 0; j < 20; j++ {
			b.WriteString("| cache_l1 | 96 |\n")
		}
		b.WriteString("\n")
	}
	if err := os.WriteFile(filepath.Join(big, "huge.md"), []byte("---\ntitle: 超大页\n---\n\n"+b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	small := filepath.Join(root, "small")
	if err := os.MkdirAll(small, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(small, "a.md"), []byte("---\ntitle: 小页\n---\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	st, err := BuildSource(config.Source{Key: "t", Root: root}, out, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.ShardSplit) == 0 {
		t.Fatalf("shardSplit empty: %+v", st)
	}
	// 分片文件里应存在 big 前缀的二级分片
	entries, _ := os.ReadDir(filepath.Join(out, "pages"))
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "big__") {
			found = true
		}
	}
	if !found {
		t.Error("no big__* shard written")
	}
	if _, err := os.Stat(filepath.Join(out, "pages", "small.js")); err != nil {
		t.Error("small shard missing")
	}
}

func TestIncrementalSkip(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 200, Seed: 5}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	st1, err := BuildSource(config.Source{Key: "t", Root: root}, out, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if st1.ShardsSkipped != 0 {
		t.Errorf("first build should write all shards, skipped=%d", st1.ShardsSkipped)
	}
	// 记录分片文件 mtime
	type mt struct {
		path string
		t    int64
	}
	var before []mt
	pages := filepath.Join(out, "pages")
	entries, _ := os.ReadDir(pages)
	for _, e := range entries {
		info, _ := e.Info()
		before = append(before, mt{filepath.Join(pages, e.Name()), info.ModTime().UnixNano()})
	}
	st2, err := BuildSource(config.Source{Key: "t", Root: root}, out, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if st2.ShardsSkipped != st2.Shards {
		t.Errorf("clean rebuild should skip all shards, skipped=%d/%d", st2.ShardsSkipped, st2.Shards)
	}
	for _, m := range before {
		info, err := os.Stat(m.path)
		if err != nil {
			t.Fatal(err)
		}
		if info.ModTime().UnixNano() != m.t {
			t.Errorf("shard %s was rewritten on clean rebuild", m.path)
		}
	}
	// 修改一个文件 → 只重写其所在分片
	time.Sleep(5 * time.Millisecond) // 保证 mtime 变化
	target := filepath.Join(root, "01_transformer")
	// 找该目录下任一 md
	ents, _ := os.ReadDir(target)
	var touched string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".md") {
			touched = filepath.Join(target, e.Name())
			break
		}
	}
	if touched == "" {
		t.Fatal("no md to touch")
	}
	if err := os.WriteFile(touched, []byte("---\ntitle: 变更页\n---\n\n新内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	st3, err := BuildSource(config.Source{Key: "t", Root: root}, out, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if st3.ShardsSkipped == st3.Shards {
		t.Error("dirty shard was skipped")
	}
	if st3.ShardsSkipped == 0 {
		t.Error("clean shards were rewritten")
	}
	if st3.ShardsSkipped != st3.Shards-1 {
		t.Errorf("want exactly 1 dirty shard, skipped=%d/%d", st3.ShardsSkipped, st3.Shards)
	}
}

func TestCacheVersionInvalidationRewritesShards(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 60, HTML: 2, Seed: 23}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	src := config.Source{Key: "t", Root: root}
	if _, err := BuildSource(src, out, nil, Options{HTML: true}); err != nil {
		t.Fatal(err)
	}
	// 伪造旧版本缓存（模拟协议/产物格式升级前留下的磁盘状态）
	for _, name := range []string{"cache.json", "cache-docs.json"} {
		p := filepath.Join(out, name)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		m["v"] = 1
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := BuildSource(src, out, nil, Options{HTML: true, NoAsOf: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.ShardsSkipped != 0 || st.FastPath {
		t.Errorf("旧版缓存未强制全量重写：skipped=%d fast=%v", st.ShardsSkipped, st.FastPath)
	}
	entries, err := os.ReadDir(filepath.Join(out, "pages"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("shards missing: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "pages", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "window.__MAD_SHARDS__") {
		t.Error("分片未按当前协议全局量重写")
	}
}

func TestOrphanShardCleanup(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 40, Seed: 17}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	src := config.Source{Key: "t", Root: root}
	if _, err := BuildSource(src, out, nil, Options{}); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(out, "pages", "stray__ghost.js")
	if err := os.WriteFile(stray, []byte("window.__PVC_SHARDS__={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 新增文件触发慢路径（快路径零变更不清理，也不会有新孤儿）
	if err := os.WriteFile(filepath.Join(root, "新页.md"), []byte("# 新页\n\n触发重建\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := BuildSource(src, out, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Errorf("孤儿分片未清理: %v", err)
	}
	if st.ShardsRemoved < 1 {
		t.Errorf("ShardsRemoved = %d", st.ShardsRemoved)
	}
	entries, err := os.ReadDir(filepath.Join(out, "pages"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("残留临时文件: %s", e.Name())
		}
	}
}
