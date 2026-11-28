// Package fixture generates the deterministic synthetic corpus used by
// tests and CI smoke runs (DESIGN §9.2). Same options ⇒ byte-identical output.
package fixture

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
)

// Options control corpus shape. Zero fields fall back to documented defaults.
type Options struct {
	Files int  // md files (default 3500, spread over 20 top dirs)
	HTML  int  // native html pages (default 0)
	Dirty bool // NUL / broken-frontmatter / BOM specimens
	Seed  uint64
}

// Result reports what was written.
type Result struct {
	Files int
	Bytes int64
}

var keywords = []string{"transformer", "推理优化", "倒排索引", "大模型", "知识库",
	"分片", "缓存", "协议", "基准测试", "注意力", "KV Cache", "采样"}

// Generate writes the corpus under root and reports counts.
func Generate(root string, opt Options) (Result, error) {
	if opt.Files <= 0 {
		opt.Files = 3500
	}
	if opt.Seed == 0 {
		opt.Seed = 42
	}
	rng := rand.New(rand.NewPCG(opt.Seed, opt.Seed^0x9e3779b979e9215f))
	var res Result

	write := func(rel, content string) error {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
		res.Files++
		res.Bytes += int64(len(content))
		return nil
	}

	const topDirs = 20
	per := opt.Files / topDirs
	for d := 0; d < topDirs; d++ {
		top := fmt.Sprintf("%02d_%s", d+1, keywords[d%len(keywords)])
		for i := 0; i < per; i++ {
			title := fmt.Sprintf("%s_%s_%03d", keywords[rng.IntN(len(keywords))], keywords[rng.IntN(len(keywords))], i+1)
			rel := filepath.Join(top, fmt.Sprintf("%03d_%s.md", i+1, slug(rng)))
			if err := write(rel, mdPage(rng, top, title)); err != nil {
				return res, err
			}
		}
	}
	for h := 0; h < opt.HTML; h++ {
		title := fmt.Sprintf("可视化页 %02d", h+1)
		rel := filepath.Join("pages_html", fmt.Sprintf("viz-%02d.html", h+1))
		if err := write(rel, htmlPage(title)); err != nil {
			return res, err
		}
	}
	if opt.Dirty {
		specimens := []struct{ rel, body string }{
			{"_dirty/nul_code.md", "```go\nfmt.Println(\x00corrupted\x00)\n```\n"},
			{"_dirty/broken_fm.md", "---\ntitle: 没有闭合\nbody 仍在继续\n"},
			{"_dirty/bom.md", "\xef\xbb\xbf---\ntitle: BOM 页\n---\n\n正文\n"},
		}
		for _, s := range specimens {
			if err := write(s.rel, s.body); err != nil {
				return res, err
			}
		}
	}
	return res, nil
}

func pick(rng *rand.Rand) string { return keywords[rng.IntN(len(keywords))] }

func slug(rng *rand.Rand) string {
	const cs = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	for i := range b {
		b[i] = cs[rng.IntN(len(cs))]
	}
	return string(b)
}

func mdPage(rng *rand.Rand, chapter, title string) string {
	kw := pick(rng)
	var b []byte
	b = fmt.Appendf(b, "---\ntitle: %s\nsummary: \"%s 的速览笔记，覆盖 %s 与 %s。\"\nupdated: 2026-%02d-%02d\n---\n\n",
		title, chapter, kw, pick(rng), 1+rng.IntN(12), 1+rng.IntN(28))
	b = fmt.Appendf(b, "# %s\n\n> 中文简称：%s\n\n> **一句话理解**: %s。\n\n---\n\n", title, title, sentence(rng))
	b = append(b, "| 指标 | 数值 |\n|---|---|\n"...)
	for i := 0; i < 3; i++ {
		b = fmt.Appendf(b, "| %s | %d ms |\n", pick(rng), 1+rng.IntN(500))
	}
	b = fmt.Appendf(b, "\n```go\nfunc %s() int { return %d }\n```\n\n相关：[[%s]]、[[%s]]。\n\n*Last updated: 2026-11-29*\n",
		slug(rng), 1+rng.IntN(500), kw, pick(rng))
	return string(b)
}

func sentence(rng *rand.Rand) string {
	return fmt.Sprintf("%s 是 %s 的关键路径，%s 与 %s 共同决定其上限", pick(rng), pick(rng), pick(rng), pick(rng))
}

func htmlPage(title string) string {
	return "<!doctype html>\n<html lang=\"zh\"><head><meta charset=\"utf-8\"><title>" + title +
		"</title></head>\n<body><h1>" + title + "</h1><p>原生 HTML 双轨样页。</p></body></html>\n"
}
