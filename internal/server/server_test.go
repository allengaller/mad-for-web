package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/allengaller/pvc-core/internal/config"
	"github.com/allengaller/pvc-core/internal/fixture"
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
	if code != 200 || !strings.Contains(body, "Personal Vibe Cognition") {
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
	if code != 200 || !strings.Contains(body, "window.__PVC_INDEX__") {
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
