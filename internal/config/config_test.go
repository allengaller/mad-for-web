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

// The bundled default must never drift from the repo mad.json.
func TestBundledDefaultMatchesRepo(t *testing.T) {
	repo, err := os.ReadFile(filepath.Join("..", "..", "mad.json"))
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := os.ReadFile("default_mad.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(bundled) != string(repo) {
		t.Error("default_mad.json 与仓库 mad.json 不同步——运行 scripts/sync-default.sh（或 cp mad.json internal/config/default_mad.json）")
	}
}

func TestLoadRepoConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "mad.json"))
	if err != nil {
		t.Fatal(err)
	}
	// 源数量随用户注册变化，只要求代表源在场（industry/wiki/research/zen）
	keys := map[string]bool{}
	for _, s := range cfg.Sources {
		keys[s.Key] = true
	}
	for _, want := range []string{"industry", "wiki", "research", "zen"} {
		if !keys[want] {
			t.Fatalf("missing source %q, got %v", want, keys)
		}
	}
	if cfg.Active != "wiki" {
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
	// 第三个源是 research（顺序以仓库 mad.json 为准）
	if cfg.Sources[2].Key != "research" {
		t.Errorf("third source = %+v", cfg.Sources[2])
	}
	// v0.7 entry 仍可解析：仓库配置未声明 entry 时应为空
	for _, s := range cfg.Sources {
		if s.Entry != "" {
			t.Errorf("%s entry = %q，仓库配置未声明 entry", s.Key, s.Entry)
		}
	}
}

func TestLookupOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".mad"), 0o755); err != nil {
		t.Fatal(err)
	}
	homeCfg := filepath.Join(home, ".mad", "config.json")
	if err := os.WriteFile(homeCfg, []byte("{\"active\":\"B\",\"sources\":[{\"key\":\"B\",\"name\":\"b\",\"root\":\"/tmp/b\"}]}"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	t.Chdir(local)
	localCfg := filepath.Join(local, "mad.json")
	if err := os.WriteFile(localCfg, []byte("{\"active\":\"A\",\"sources\":[{\"key\":\"A\",\"name\":\"a\",\"root\":\"/tmp/a\"}]}"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, _ := Resolve()
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Active != "A" {
		t.Errorf("local mad.json should win, got active=%s", cfg.Active)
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
		t.Errorf("~/.mad should win next, got active=%s", cfg.Active)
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
	if len(cfg.Sources) < 3 || cfg.Active != "wiki" {
		t.Errorf("bundled default broken: active=%s sources=%d", cfg.Active, len(cfg.Sources))
	}
}
