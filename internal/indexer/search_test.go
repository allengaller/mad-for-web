package indexer

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/allengaller/mad-for-web/internal/config"
	"github.com/allengaller/mad-for-web/internal/fixture"
)

type goldenFile struct {
	Corpus struct {
		Files int `json:"files"`
		Seed  int `json:"seed"`
	} `json:"corpus"`
	Queries []goldenQuery `json:"queries"`
}

type goldenQuery struct {
	Q     string   `json:"q"`
	Top   []string `json:"top"`
	Empty bool     `json:"empty"`
}

// buildContractCorpus builds the deterministic fixture corpus once for the
// whole P4 contract (golden + parity + budgets).
func buildContractCorpus(t *testing.T) (root, dataDir, goldenPath, repoRoot string) {
	t.Helper()
	root = t.TempDir()
	if _, err := fixture.Generate(root, fixture.Options{Files: 3500, HTML: 12, Dirty: true}); err != nil {
		t.Fatal(err)
	}
	dataDir = filepath.Join(t.TempDir(), "mad-data", "bench")
	st, err := BuildSource(config.Source{Key: "bench", Name: "基准", Root: root}, dataDir, nil, Options{HTML: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("corpus build: %d files / %d records / %d shards / %dms",
		st.Files, st.Records, st.Shards, st.ElapsedMs)
	repoRoot, err = filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root, dataDir, filepath.Join(repoRoot, "internal", "indexer", "testdata", "golden_search.json"), repoRoot
}

func wantEmpty(q string) bool { return q == "量子占卜xyz" || q == "zzzzqqq" }

// TestSearchContract = golden 20（含 expect_empty）+ Go↔JS node 对拍 + 预算断言。
func TestSearchContract(t *testing.T) {
	root, dataDir, goldenPath, repoRoot := buildContractCorpus(t)
	recs, inv, err := LoadForSearch(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3500+12+3-1 { // nul_code.md 被隔离
		t.Fatalf("records = %d, want 3514", len(recs))
	}

	// ---- golden：Go 参考实现生成期望 top-K，落盘存档 ----
	queries := GoldenQueries()
	if len(queries) != 20 {
		t.Fatalf("golden queries = %d, want 20", len(queries))
	}
	g := goldenFile{Queries: []goldenQuery{}}
	for _, q := range queries {
		top := []string{}
		for _, r := range SearchRecords(recs, inv, q, 20) {
			top = append(top, r.Path)
		}
		if empty := wantEmpty(q); empty != (len(top) == 0) {
			t.Errorf("query %q: empty=%v but len(top)=%d", q, empty, len(top))
		}
		g.Queries = append(g.Queries, goldenQuery{Q: q, Top: top, Empty: len(top) == 0})
	}
	g.Corpus.Files = 3515
	g.Corpus.Seed = 42

	if os.Getenv("MAD_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.MarshalIndent(g, "", "  ")
		if err := os.WriteFile(goldenPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("golden updated → %s", goldenPath)
		return
	}
	rawGolden, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("golden 不存在（先 MAD_UPDATE_GOLDEN=1 go test 生成）: %v", err)
	}
	var want goldenFile
	if err := json.Unmarshal(rawGolden, &want); err != nil {
		t.Fatal(err)
	}

	// ---- golden 比对（Go 实现不得漂移） ----
	for i, wq := range want.Queries {
		if wq.Q != queries[i] {
			t.Fatalf("golden 查询表漂移 at %d: %q vs %q", i, wq.Q, queries[i])
		}
		got := []string{}
		for _, r := range SearchRecords(recs, inv, wq.Q, 20) {
			got = append(got, r.Path)
		}
		if len(got) != len(wq.Top) {
			t.Errorf("query %q: got %d hits, want %d", wq.Q, len(got), len(wq.Top))
			continue
		}
		for j := range got {
			if got[j] != wq.Top[j] {
				t.Errorf("query %q: top[%d] drift\n got: %s\nwant: %s", wq.Q, j, got[j], wq.Top[j])
			}
		}
	}

	// ---- Go↔JS 逐位对拍（node:test 消费同一 fixture 产物 + 同一 golden） ----
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node 不可用，跳过 JS 对拍")
	}
	cmd := exec.Command("node", filepath.Join(repoRoot, "scripts", "parity.mjs"), dataDir, goldenPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("JS 对拍失败:\n%s", out)
	} else {
		t.Logf("parity: %s", out)
	}

	// ---- 预算断言（race 构建失真跳过；CI 上放宽，本地严线） ----
	if raceEnabled {
		t.Log("-race 构建：绝对预算失真，跳过（正确性已由 golden/对拍覆盖）")
		return
	}
	buildBudget, p95Budget := time.Duration(300*time.Millisecond), 10*time.Millisecond
	if os.Getenv("CI") != "" {
		buildBudget, p95Budget = 2*time.Second, 50*time.Millisecond
	}
	samples := []time.Duration{}
	for iter := 0; iter < 20; iter++ {
		for _, q := range queries {
			t0 := time.Now()
			SearchRecords(recs, inv, q, 20)
			samples = append(samples, time.Since(t0))
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	p95 := samples[len(samples)*95/100]
	if p95 > p95Budget {
		t.Errorf("检索 p95 = %s > 预算 %s", p95, p95Budget)
	} else {
		t.Logf("检索 p95 = %s（预算 %s）✓", p95, p95Budget)
	}
	// 全量重建预算（全新输出目录 = 真全量：读+解析+编码+写盘）
	t0 := time.Now()
	freshOut := filepath.Join(t.TempDir(), "out")
	if _, err := BuildSource(config.Source{Key: "bench", Name: "基准", Root: root}, freshOut, nil, Options{HTML: true, NoAsOf: true}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(t0); elapsed > buildBudget {
		t.Errorf("全量重建 = %s > 预算 %s", elapsed, buildBudget)
	} else {
		t.Logf("全量重建 = %s（预算 %s）✓", elapsed, buildBudget)
	}
}
