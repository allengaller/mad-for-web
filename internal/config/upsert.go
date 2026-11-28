package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// UpsertSource registers or updates a source in the effective config file
// and persists it. Empty path (bundled default in effect) writes
// ~/.pvc/config.json; otherwise the resolved file is rewritten.
// 注意：写回为规范 JSON（手写 // 注释会被规范化掉，DESIGN §2.4）。
func UpsertSource(path string, src Source, setActive bool) (Config, error) {
	if path == "" {
		var rErr error
		path, rErr = Resolve()
		if rErr != nil {
			return Config{}, rErr
		}
		if path == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return Config{}, err
			}
			path = filepath.Join(home, ".pvc", "config.json")
		}
	}
	cfg := defaults
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal([]byte(stripComments(string(raw))), &cfg); err != nil {
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return cfg, err
	}
	replaced := false
	for i := range cfg.Sources {
		if cfg.Sources[i].Key == src.Key {
			cfg.Sources[i] = src
			replaced = true
			break
		}
	}
	if !replaced {
		cfg.Sources = append(cfg.Sources, src)
	}
	if setActive || cfg.Active == "" {
		cfg.Active = src.Key
	}
	cfg, err := finalize(cfg)
	if err != nil {
		return cfg, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return cfg, err
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return cfg, err
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return cfg, err
	}
	return cfg, nil
}
