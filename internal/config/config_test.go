package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripCommentsKeepsStrings(t *testing.T) {
	in := "{\n  \"a\": \"http://x/y\", // trailing comment\n  // full line\n  \"b\": 1\n}\n"
	got := stripComments(in)
	if strings.Contains(got, "trailing comment") || strings.Contains(got, "full line") {
		t.Errorf("comment survived: %s", got)
	}
	if !strings.Contains(got, "http://x/y") {
		t.Errorf("string content damaged: %s", got)
	}
	var v struct {
		A string `json:"a"`
		B int    `json:"b"`
	}
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("not valid json after strip: %v", err)
	}
	if v.A != "http://x/y" || v.B != 1 {
		t.Errorf("wrong values: %+v", v)
	}
}

func TestExpandTilde(t *testing.T) {
	t.Setenv("HOME", "/tmp/fakehome")
	if got := ExpandTilde("~/a/b"); got != filepath.Join("/tmp/fakehome", "a", "b") {
		t.Errorf("got %s", got)
	}
	if got := ExpandTilde("/abs/path"); got != "/abs/path" {
		t.Errorf("got %s", got)
	}
}

// The bundled default must never drift from the repo pvc.json.
func TestBundledDefaultMatchesRepo(t *testing.T) {
	repo, err := os.ReadFile(filepath.Join("..", "..", "pvc.json"))
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := os.ReadFile("default_pvc.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(bundled) != string(repo) {
		t.Error("default_pvc.json 与仓库 pvc.json 不同步——重新 cp")
	}
}

func TestLoadRepoConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "pvc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 3 {
		t.Fatalf("want 3 sources, got %d", len(cfg.Sources))
	}
	if cfg.Active != "学" {
		t.Errorf("active = %s", cfg.Active)
	}
	if cfg.Search.TopK != 20 || cfg.Content.HTML != "iframe" || !cfg.Content.AllowScripts {
		t.Errorf("defaults lost: %+v %+v", cfg.Search, cfg.Content)
	}
	for _, s := range cfg.Sources {
		if strings.Contains(s.Root, "~") {
			t.Errorf("tilde not expanded: %s", s.Root)
		}
	}
	// 研 is a subdirectory of 学 — root may point anywhere.
	if cfg.Sources[2].Key != "研" {
		t.Errorf("third source = %+v", cfg.Sources[2])
	}
}

func TestLookupOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".pvc"), 0o755); err != nil {
		t.Fatal(err)
	}
	homeCfg := filepath.Join(home, ".pvc", "config.json")
	if err := os.WriteFile(homeCfg, []byte("{\"active\":\"B\",\"sources\":[{\"key\":\"B\",\"name\":\"b\",\"root\":\"/tmp/b\"}]}"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	t.Chdir(local)
	localCfg := filepath.Join(local, "pvc.json")
	if err := os.WriteFile(localCfg, []byte("{\"active\":\"A\",\"sources\":[{\"key\":\"A\",\"name\":\"a\",\"root\":\"/tmp/a\"}]}"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, _ := Resolve()
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Active != "A" {
		t.Errorf("local pvc.json should win, got active=%s", cfg.Active)
	}
	if err := os.Remove(localCfg); err != nil {
		t.Fatal(err)
	}
	p, _ = Resolve()
	cfg, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Active != "B" {
		t.Errorf("~/.pvc should win next, got active=%s", cfg.Active)
	}
	if err := os.Remove(homeCfg); err != nil {
		t.Fatal(err)
	}
	if p, _ = Resolve(); p != "" {
		t.Errorf("expected bundled default, got %q", p)
	}
	cfg, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 3 || cfg.Active != "学" {
		t.Errorf("bundled default broken: active=%s sources=%d", cfg.Active, len(cfg.Sources))
	}
}
