package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/allengaller/mad-for-web/internal/config"
	"github.com/allengaller/mad-for-web/internal/fixture"
)

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 30, HTML: 3, Dirty: true, Seed: 11}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Protocol: 1,
		Active:   "临时",
		Sources:  []config.Source{{Key: "临时", Name: "测试", Root: root}},
		Build:    config.BuildOpts{OutDir: t.TempDir(), ShardMaxBytes: 4 << 20, ExcludeDirs: []string{".git", "node_modules"}},
		Content:  config.ContentOpts{HTML: "iframe", AllowScripts: true},
		Search:   config.SearchOpts{TopK: 20},
	}
	h, _, _, err := Handler(cfg, Options{TempRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestServeRoutes(t *testing.T) {
	h := testHandler(t)
	// 内嵌 reader
	code, body := get(t, h, "/")
	if code != 200 || !strings.Contains(body, "My Apex Destination") {
		t.Errorf("/ = %d", code)
	}
	code, _ = get(t, h, "/app.js")
	if code != 200 {
		t.Errorf("/app.js = %d", code)
	}
	code, _ = get(t, h, "/vendor/markdown-it.min.js")
	if code != 200 {
		t.Errorf("vendor = %d", code)
	}
	// 数据路由
	code, body = get(t, h, "/data/sources.js")
	if code != 200 || !strings.Contains(body, "临时") {
		t.Errorf("/data/sources.js = %d", code)
	}
	code, body = get(t, h, "/data/临时/index.js")
	if code != 200 || !strings.Contains(body, "window.__MAD_INDEX__") {
		t.Errorf("/data/index.js = %d", code)
	}
	// src 路由：索引过的 md/html 可直展
	code, body = get(t, h, "/src/临时/pages_html/viz-01.html")
	if code != 200 || !strings.Contains(body, "<title>") {
		t.Errorf("/src html = %d", code)
	}
	// 未索引路径拒绝（cache.json 不在 md/html 白名单）
	if code, _ := get(t, h, "/src/临时/cache.json"); code != 404 {
		t.Errorf("non-indexed should 404, got %d", code)
	}
	if code, _ := get(t, h, "/src/临时/../../etc/passwd"); code == 200 {
		t.Error("traversal should not pass")
	}
}

func TestServeConfiguredSources(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 20, Dirty: true, Seed: 13}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Protocol: 1, Active: "学",
		Sources: []config.Source{{Key: "学", Name: "学习", Root: root}},
		Build:   config.BuildOpts{OutDir: t.TempDir(), ShardMaxBytes: 4 << 20, ExcludeDirs: []string{"node_modules"}},
		Content: config.ContentOpts{HTML: "iframe", AllowScripts: true},
		Search:  config.SearchOpts{TopK: 20},
	}
	// TempRoot 为空 = 服务配置源（走真实 BuildAll 到 OutDir）
	h, _, _, err := Handler(cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	code, body := get(t, h, "/data/sources.js")
	if code != 200 || !strings.Contains(body, `"key":"学"`) {
		t.Errorf("configured manifest = %d", code)
	}
	// _dirty/bom.md 是索引过的 md → 可 src 直展
	code, _ = get(t, h, "/src/学/_dirty/bom.md")
	if code != 200 {
		t.Errorf("src md = %d", code)
	}
	if _, err := os.Stat(filepath.Join(cfg.Build.OutDir, "学", "cache.json")); err != nil {
		t.Error("configured build did not write cache")
	}
}

func TestServeMissingSourceDegraded(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 20, Dirty: true, Seed: 19}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Protocol: 1, Active: "缺",
		Sources: []config.Source{
			{Key: "缺", Name: "缺失", Root: filepath.Join(t.TempDir(), "gone")},
			{Key: "学", Name: "学习", Root: root},
		},
		Build:   config.BuildOpts{OutDir: t.TempDir(), ShardMaxBytes: 4 << 20, ExcludeDirs: []string{"node_modules"}},
		Content: config.ContentOpts{HTML: "iframe", AllowScripts: true},
		Search:  config.SearchOpts{TopK: 20},
	}
	h, sources, _, err := Handler(cfg, Options{})
	if err != nil {
		t.Fatalf("默认应降级而不是失败: %v", err)
	}
	if len(sources) != 1 || sources[0].Key != "学" {
		t.Fatalf("sources = %+v", sources)
	}
	code, body := get(t, h, "/data/sources.js")
	if code != 200 || strings.Contains(body, `"key":"缺"`) {
		t.Errorf("manifest 应只含存活源（%d）：%s", code, body)
	}
	if !strings.Contains(body, `"active":"学"`) {
		t.Errorf("active 应回退到存活源：%s", body)
	}
	if code, _ := get(t, h, "/src/缺/x.md"); code != 404 {
		t.Errorf("缺失源 src 应 404, got %d", code)
	}
}

func TestServeAllSourcesMissing(t *testing.T) {
	cfg := config.Config{
		Protocol: 1, Active: "a",
		Sources: []config.Source{
			{Key: "a", Root: filepath.Join(t.TempDir(), "gone-a")},
			{Key: "b", Root: filepath.Join(t.TempDir(), "gone-b")},
		},
		Build: config.BuildOpts{OutDir: t.TempDir(), ShardMaxBytes: 4 << 20},
	}
	if _, _, _, err := Handler(cfg, Options{}); err == nil {
		t.Fatal("全部源缺失应报错")
	}
}

func TestServeStrictMissingSource(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 10, Seed: 29}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Protocol: 1, Active: "学",
		Sources: []config.Source{
			{Key: "学", Name: "学习", Root: root},
			{Key: "缺", Name: "缺失", Root: filepath.Join(t.TempDir(), "gone")},
		},
		Build: config.BuildOpts{OutDir: t.TempDir(), ShardMaxBytes: 4 << 20},
	}
	if _, _, _, err := Handler(cfg, Options{Strict: true}); err == nil {
		t.Fatal("--strict 下缺失源应失败")
	}
}

func TestPollOnceWarnsAndContinues(t *testing.T) {
	root := t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 10, Seed: 31}); err != nil {
		t.Fatal(err)
	}
	sources := []config.Source{
		{Key: "缺", Root: filepath.Join(t.TempDir(), "gone")},
		{Key: "学", Root: root},
	}
	last := map[string]string{}
	warns := map[string]string{}
	var buf bytes.Buffer
	if changed := pollOnce(sources, t.TempDir(), nil, 4<<20, true, last, warns, &buf); changed {
		t.Error("首轮只播种基线，不应报告变更")
	}
	if !strings.Contains(buf.String(), "缺") || !strings.Contains(buf.String(), "重建失败") {
		t.Errorf("缺失源未告警: %q", buf.String())
	}
	buf.Reset()
	pollOnce(sources, t.TempDir(), nil, 4<<20, true, last, warns, &buf)
	if buf.Len() != 0 {
		t.Errorf("同一错误重复告警: %q", buf.String())
	}
}
