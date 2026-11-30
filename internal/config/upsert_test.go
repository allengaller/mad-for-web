package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpsertSourceCreatesAndUpdates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	local := filepath.Join(t.TempDir(), "mad.json")
	if err := os.WriteFile(local, []byte("{\"active\":\"学\",\"sources\":[{\"key\":\"学\",\"name\":\"学习\",\"root\":\"/tmp/w\"}]}"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(local))

	// 新增（不切 active）
	cfg, err := UpsertSource("", Source{Key: "研", Name: "研究", Root: "~/paper"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 2 || cfg.Active != "学" {
		t.Errorf("after add: %+v", cfg)
	}
	// ~ 展开已落盘
	if cfg.Sources[1].Root == "~/paper" {
		t.Error("tilde not expanded on persist")
	}
	// 更新同 key + setActive
	cfg, err = UpsertSource("", Source{Key: "研", Name: "研究", Root: "/tmp/paper2"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sources) != 2 || cfg.Active != "研" || cfg.Sources[1].Root != "/tmp/paper2" {
		t.Errorf("after update: %+v", cfg)
	}
	// 写回的文件可被 Load 再读（round-trip）
	cfg2, err := Load(local)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.Active != "研" || len(cfg2.Sources) != 2 {
		t.Errorf("round-trip: %+v", cfg2)
	}
	// 无任何配置文件时写到 ~/.mad/config.json
	home2 := t.TempDir()
	t.Setenv("HOME", home2)
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	cfg, err = UpsertSource("", Source{Key: "产", Name: "产业", Root: "/tmp/i"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home2, ".mad", "config.json")); err != nil {
		t.Error("expected ~/.mad/config.json created")
	}
	if len(cfg.Sources) != 1 {
		t.Errorf("fresh upsert: %+v", cfg)
	}
}
