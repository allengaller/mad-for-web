package indexer

import (
	"strings"
	"unicode"
)

// Tokens splits text into search tokens: latin/digit word runs (lowercased)
// and CJK bigrams. This is the build-side twin of the reader's tokenizer.
func Tokens(s string) []string {
	var out []string
	var latin strings.Builder
	var cjk []rune
	flushLatin := func() {
		if latin.Len() > 0 {
			out = append(out, latin.String())
			latin.Reset()
		}
	}
	flushCJK := func() {
		switch n := len(cjk); {
		case n == 1:
			out = append(out, string(cjk))
		case n >= 2:
			for i := 0; i+1 < n; i++ {
				out = append(out, string(cjk[i:i+2]))
			}
		}
		cjk = cjk[:0]
	}
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			flushCJK()
			latin.WriteRune(r)
		case isCJK(r):
			flushLatin()
			cjk = append(cjk, r)
		default:
			flushLatin()
			flushCJK()
		}
	}
	flushLatin()
	flushCJK()
	return out
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

// buildPostings maps token → ascending doc indices (docs = per-record token sets).
func buildPostings(sets [][]string) postings {
	p := make(postings)
	for i, set := range sets {
		seen := make(map[string]bool, len(set))
		idx := uint32(i)
		for _, t := range set {
			if seen[t] {
				continue
			}
			seen[t] = true
			p[t] = append(p[t], idx)
		}
	}
	return p
}

// docTokens assembles one record's searchable token set (title/path/aliases).
func docTokens(rec record, aliases []string) []string {
	var all []string
	all = append(all, Tokens(rec.Title)...)
	all = append(all, Tokens(rec.Path)...)
	for _, a := range aliases {
		all = append(all, Tokens(a)...)
	}
	return all
}

type postings map[string][]uint32
