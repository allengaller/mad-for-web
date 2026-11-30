package indexer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/allengaller/mad-for-web/internal/protocol"
)

// SearchRecords is the Go reference implementation of the reader's search
// (two-stage pipeline: inverted AND-intersect → linear supplement). The JS
// side (web/app.js + scripts/parity.mjs) must produce byte-identical top-K
// ordering — golden files and the parity runner lock this contract.
func SearchRecords(recs []record, inverted map[string][]uint32, q string, topK int) []record {
	toks := Tokens(q)
	if len(toks) == 0 {
		return nil
	}
	type hit struct {
		r record
		s float64
	}
	var hits []hit
	seen := make(map[string]bool)
	if inverted != nil {
		lists := make([][]uint32, 0, len(toks))
		ok := true
		for _, t := range toks {
			l := inverted[t]
			if len(l) == 0 {
				ok = false
				break
			}
			lists = append(lists, l)
		}
		if ok {
			for _, idx := range intersectUint32(lists) {
				r := recs[idx]
				s := float64(scoreRecord(r, toks))
				if s == 0 {
					s = 0.5 // 仅别名命中（倒排含 aliases，打分不含——底线分）
				}
				hits = append(hits, hit{r, s})
				seen[r.Path] = true
			}
		}
	}
	if len(hits) < topK {
		for _, r := range recs {
			if seen[r.Path] {
				continue
			}
			if s := scoreRecord(r, toks); s > 0 {
				hits = append(hits, hit{r, float64(s)})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].s > hits[j].s })
	if len(hits) > topK {
		hits = hits[:topK]
	}
	out := make([]record, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.r)
	}
	return out
}

// scoreRecord mirrors app.js score(): AND semantics, t 精确 8 / 包含 3 / 路径 2 / 摘要 1.
func scoreRecord(r record, toks []string) int {
	t := strings.ToLower(r.Title)
	p := strings.ToLower(r.Path)
	x := strings.ToLower(r.Summary)
	s := 0
	for _, k := range toks {
		switch {
		case t == k:
			s += 8
		case strings.Contains(t, k):
			s += 3
		case strings.Contains(p, k):
			s += 2
		case strings.Contains(x, k):
			s += 1
		default:
			return 0
		}
	}
	return s
}

func intersectUint32(lists [][]uint32) []uint32 {
	if len(lists) == 0 {
		return nil
	}
	a := lists[0]
	for _, b := range lists[1:] {
		var out []uint32
		x, y := 0, 0
		for x < len(a) && y < len(b) {
			switch {
			case a[x] == b[y]:
				out = append(out, a[x])
				x++
				y++
			case a[x] < b[y]:
				x++
			default:
				y++
			}
		}
		a = out
		if len(a) == 0 {
			break
		}
	}
	return a
}

// GoldenQueries is the frozen 20-query regression set (§9.1 测试三件).
// 最后两条保证空结果（expect_empty 语义）。
func GoldenQueries() []string {
	return []string{
		"注意力",
		"推理优化",
		"transformer",
		"KV Cache",
		"倒排索引",
		"大模型",
		"缓存",
		"协议",
		"基准测试",
		"分片",
		"采样",
		"知识库",
		"注意力 缓存",
		"推理 KV",
		"transformer 推理优化",
		"大模型 KV Cache",
		"01_",
		"采样 协议 知识库",
		"量子占卜xyz",
		"zzzzqqq",
	}
}

// LoadForSearch reads index.js + inverted.js back for search/bench use.
func LoadForSearch(outDir string) ([]record, map[string][]uint32, error) {
	var idx protocol.Index
	if err := loadJS(filepath.Join(outDir, "index.js"), "window.__MAD_INDEX__=", &idx); err != nil {
		return nil, nil, err
	}
	var inv map[string][]uint32
	if err := loadJS(filepath.Join(outDir, "inverted.js"), "window.__MAD_INVERTED__=", &inv); err != nil {
		return nil, nil, err
	}
	return idx.Records, inv, nil
}

func loadJS(path, prefix string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(raw)
	if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, ";") {
		return fmt.Errorf("产物形状不对: %s", path)
	}
	return json.Unmarshal([]byte(s[len(prefix):len(s)-1]), v)
}
