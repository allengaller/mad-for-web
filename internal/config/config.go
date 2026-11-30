// Package config loads the mad source registry (mad.json).
// Lookup order and schema are frozen in DESIGN §2.4.
package config

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Source is one reader tab (产/学/研 by default; semantics are user-defined).
type Source struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Root  string `json:"root"`
	Entry string `json:"entry,omitempty"` // 默认打开页（源内相对路径，须在索引内；切到该源时自动打开）
}

// BuildOpts controls indexer output.
type BuildOpts struct {
	OutDir        string   `json:"outDir"`
	ShardMaxBytes int64    `json:"shardMaxBytes"`
	ExcludeDirs   []string `json:"excludeDirs"`
}

// SearchOpts mirrors client-side search behavior (app.js parity).
type SearchOpts struct {
	TopK int `json:"topK"`
}

// ContentOpts controls the dual-track model (DESIGN §2.6).
type ContentOpts struct {
	HTML         string `json:"html"`         // iframe | page | off
	AllowScripts bool   `json:"allowScripts"` // A-track raw HTML <script> passthrough
}

// Config is the resolved source registry.
type Config struct {
	Protocol int         `json:"protocol"`
	Active   string      `json:"active"`
	Sources  []Source    `json:"sources"`
	Build    BuildOpts   `json:"build"`
	Content  ContentOpts `json:"content"`
	Search   SearchOpts  `json:"search"`
}

//go:embed default_mad.json
var bundledDefault []byte

var defaults = Config{
	Protocol: 1,
	Build:    BuildOpts{OutDir: "mad-data", ShardMaxBytes: 4 << 20, ExcludeDirs: []string{".git", ".obsidian", "node_modules", "mad-data", ".code-up"}},
	Content:  ContentOpts{HTML: "iframe", AllowScripts: true},
	Search:   SearchOpts{TopK: 20},
}

// Resolve returns the effective config path by lookup order:
// ./mad.json → ~/.mad/config.json → "" (bundled default).
func Resolve() (string, error) {
	if _, err := os.Stat("mad.json"); err == nil {
		return "mad.json", nil
	}
	home, err := os.UserHomeDir()
	if err == nil {
		p := filepath.Join(home, ".mad", "config.json")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", nil
}

// Load reads path and merges it over the bundled default.
// An empty path means the bundled default (repo mad.json copy).
func Load(path string) (Config, error) {
	cfg := defaults
	raw := bundledDefault
	if path != "" {
		var err error
		raw, err = os.ReadFile(path)
		if err != nil {
			return cfg, err
		}
	}
	if err := json.Unmarshal([]byte(stripComments(string(raw))), &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return finalize(cfg)
}

func finalize(cfg Config) (Config, error) {
	if cfg.Build.OutDir == "" {
		cfg.Build.OutDir = defaults.Build.OutDir
	}
	if cfg.Build.ShardMaxBytes == 0 {
		cfg.Build.ShardMaxBytes = defaults.Build.ShardMaxBytes
	}
	if len(cfg.Build.ExcludeDirs) == 0 {
		cfg.Build.ExcludeDirs = defaults.Build.ExcludeDirs
	}
	if cfg.Content.HTML == "" {
		cfg.Content.HTML = defaults.Content.HTML
	}
	if cfg.Search.TopK == 0 {
		cfg.Search.TopK = defaults.Search.TopK
	}
	if cfg.Protocol == 0 {
		cfg.Protocol = defaults.Protocol
	}
	if cfg.Active == "" && len(cfg.Sources) > 0 {
		cfg.Active = cfg.Sources[0].Key
	}
	seen := make(map[string]bool, len(cfg.Sources))
	for i := range cfg.Sources {
		s := &cfg.Sources[i]
		s.Root = ExpandTilde(s.Root)
		if s.Key == "" || s.Root == "" {
			return cfg, fmt.Errorf("source[%d]: key 与 root 必填", i)
		}
		if seen[s.Key] {
			return cfg, fmt.Errorf("source key 重复：%s", s.Key)
		}
		seen[s.Key] = true
	}
	if cfg.Active != "" && !seen[cfg.Active] {
		return cfg, fmt.Errorf("active 指向未注册源：%s", cfg.Active)
	}
	return cfg, nil
}

// ExpandTilde replaces a leading ~ with the user home directory.
func ExpandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	return p
}

// stripComments removes // line comments outside strings (DESIGN §2.4).
func stripComments(s string) string {
	var b strings.Builder
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			b.WriteByte(c)
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				b.WriteByte('\n')
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
