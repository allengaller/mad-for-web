package indexer

import (
	"bufio"
	"bytes"
	"regexp"
	"strings"
)

var (
	fmRe    = regexp.MustCompile(`(?s)\A---\r?\n(.*?)\r?\n---\r?\n`)
	fmKeyRe = regexp.MustCompile(`(?m)^([A-Za-z_]+):\s*(.*)$`)
	h1Re    = regexp.MustCompile(`(?m)^#\s+(.+)$`)
	titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	dateRe  = regexp.MustCompile(`^\d{4}-\d{2}(-\d{2})?$`)
	mdNoise = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)|\[[^\]]*\]\([^)]*\)|` + "`{1,3}[^`]*`{1,3}" + `|[*_>#~]+`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// pageMeta is the parsed view of one md/html file.
type pageMeta struct {
	Title    string
	Summary  string
	Date     string
	Aliases  []string
	HasFM    bool
	BrokenFM bool
}

// parseMD extracts frontmatter fields and body-derived fallbacks.
// All fields are optional; files without frontmatter fall back to H1/stem.
func parseMD(raw []byte, stem string) pageMeta {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	meta := pageMeta{}
	body := raw
	if m := fmRe.FindSubmatchIndex(raw); m != nil {
		meta.HasFM = true
		fm := string(raw[m[2]:m[3]])
		body = raw[m[1]:]
		meta.Aliases = parseAliases(fmKey(fm, "aliases"))
		meta.Title = firstNonEmpty(fmKey(fm, "title"), fmKey(fm, "name_zh"))
		meta.Summary = fmKey(fm, "summary")
		meta.Date = firstDate(fmKey(fm, "updated"), fmKey(fm, "created"))
	} else if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("---")) {
		meta.BrokenFM = true
	}
	if meta.Title == "" {
		meta.Title = fallbackTitle(body, stem)
	}
	if meta.Summary == "" {
		meta.Summary = firstParagraph(body)
	}
	return meta
}

func fmKey(fm, key string) string {
	for _, m := range fmKeyRe.FindAllStringSubmatch(fm, -1) {
		if strings.EqualFold(m[1], key) {
			return strings.Trim(strings.TrimSpace(m[2]), `"'`)
		}
	}
	return ""
}

func parseAliases(v string) []string {
	v = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(v), "["), "]")
	if v == "" {
		return nil
	}
	var out []string
	for _, a := range strings.Split(v, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

func firstDate(vals ...string) string {
	for _, v := range vals {
		if dateRe.MatchString(v) && len(v) >= 10 {
			return v[:10]
		}
	}
	return ""
}

func fallbackTitle(body []byte, stem string) string {
	if m := h1Re.FindSubmatch(body); m != nil {
		return strings.TrimSpace(string(m[1]))
	}
	return stem
}

// firstParagraph skips headers/fences, drops 中文简称 repeats, keeps 一句话理解.
func firstParagraph(body []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var para strings.Builder
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line == "---" {
			if para.Len() > 0 {
				break // 段落结束
			}
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "```") {
			continue
		}
		if strings.HasPrefix(line, ">") {
			line = strings.TrimLeft(strings.TrimLeft(line, ">"), " ")
			if strings.HasPrefix(line, "中文简称") {
				continue
			}
		}
		para.WriteString(" " + line)
		if para.Len() >= 24 {
			break
		}
	}
	p := mdNoise.ReplaceAllString(para.String(), " ")
	p = spaceRe.ReplaceAllString(strings.TrimSpace(p), " ")
	r := []rune(p)
	if len(r) > 300 {
		r = r[:300]
	}
	return string(r)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func htmlTitle(raw []byte, stem string) string {
	if m := titleRe.FindSubmatch(raw); m != nil {
		return strings.TrimSpace(string(m[1]))
	}
	return stem
}
