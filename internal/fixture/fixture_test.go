package fixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func collect(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDeterministic(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	opt := Options{Files: 300, HTML: 5, Dirty: true, Seed: 7}
	if _, err := Generate(a, opt); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(b, opt); err != nil {
		t.Fatal(err)
	}
	ca, cb := collect(t, a), collect(t, b)
	if len(ca) != len(cb) {
		t.Fatalf("file count drift: %d vs %d", len(ca), len(cb))
	}
	for rel, content := range ca {
		if cb[rel] != content {
			t.Errorf("content drift at %s", rel)
		}
	}
}

func TestCorpusShape(t *testing.T) {
	root := t.TempDir()
	start := time.Now()
	res, err := Generate(root, Options{Files: 3500, HTML: 12, Dirty: true})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("fixture too slow: %s", elapsed)
	}
	if res.Files != 3500+12+3 {
		t.Errorf("file count = %d", res.Files)
	}
	files := collect(t, root)
	if len(files) != res.Files {
		t.Errorf("walk found %d, result says %d", len(files), res.Files)
	}
	// md 正文含中文与表格与代码栅栏
	sample, ok := files[filepath.Join("01_transformer", "001_a.md")]
	_ = sample
	if !ok {
		// 文件名是随机的，改为前缀查找
		found := false
		for rel := range files {
			if strings.HasPrefix(rel, "01_transformer/") && strings.HasSuffix(rel, ".md") {
				sample, ok = files[rel], true
				found = true
				break
			}
		}
		if !found {
			t.Fatal("no md file in 01_transformer")
		}
	}
	if !strings.Contains(sample, "| 指标 | 数值 |") || !strings.Contains(sample, "```go") {
		t.Errorf("md template missing table/code: %s", sample[:120])
	}
	// html 轨存在
	if _, ok := files[filepath.Join("pages_html", "viz-01.html")]; !ok {
		t.Error("html track missing")
	} else if h := files[filepath.Join("pages_html", "viz-01.html")]; !strings.Contains(h, "<title>") {
		t.Error("html page missing <title>")
	}
	// 脏样本存在且确实带 NUL
	nul, ok := files[filepath.Join("_dirty", "nul_code.md")]
	if !ok {
		t.Fatal("NUL specimen missing")
	}
	if !strings.Contains(nul, "\x00") {
		t.Error("NUL specimen has no NUL byte")
	}
	if strings.Contains(nul, "\x00") && len(nul) == 0 {
		t.Error("unreachable")
	}
}

func TestSeedChangesContent(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if _, err := Generate(a, Options{Files: 50, Seed: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(b, Options{Files: 50, Seed: 2}); err != nil {
		t.Fatal(err)
	}
	ca, cb := collect(t, a), collect(t, b)
	same := true
	for rel, content := range ca {
		if cb[rel] != content {
			same = false
			break
		}
	}
	if same {
		t.Error("different seeds produced identical content")
	}
}
