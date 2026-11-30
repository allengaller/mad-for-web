// Package indexer implements the P2 build pipeline: parallel scan,
// frontmatter extraction, NUL guard, dual-track classification, sharding,
// bigram inverted index and mtime-based incremental rebuilds (DESIGN §8).
package indexer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/allengaller/mad-for-web/internal/config"
	"github.com/allengaller/mad-for-web/internal/protocol"
)

type record = protocol.Record

// Options tune one build run.
type Options struct {
	NoAsOf        bool
	Strict        bool
	HTML          bool
	Exclude       []string
	ShardMaxBytes int64
}

// Stats reports one source build.
type Stats struct {
	Source        string   `json:"source"`
	Files         int      `json:"files"`
	Bytes         int64    `json:"bytes"`
	Records       int      `json:"records"`
	Pages         int      `json:"pages"`
	Shards        int      `json:"shards"`
	ShardsSkipped int      `json:"shardsSkipped"`
	ShardsRemoved int      `json:"shardsRemoved,omitempty"`
	ShardSplit    []string `json:"shardSplit,omitempty"`
	Oversized     []string `json:"oversized,omitempty"`
	Quarantined   []string `json:"quarantined,omitempty"`
	ContentHash   string   `json:"contentHash,omitempty"`
	ElapsedMs     int64    `json:"elapsedMs"`
	FastPath      bool     `json:"fastPath,omitempty"`
}

// BuildAll builds every registered source and writes sources.js.
func BuildAll(cfg config.Config, opt Options) ([]Stats, error) {
	var all []Stats
	for _, src := range cfg.Sources {
		st, err := BuildSource(src, filepath.Join(cfg.Build.OutDir, src.Key), cfg.Build.ExcludeDirs, opt)
		if err != nil {
			return all, fmt.Errorf("源 %s: %w", src.Key, err)
		}
		all = append(all, st)
	}
	return all, writeManifest(cfg, all, opt)
}

func writeManifest(cfg config.Config, stats []Stats, opt Options) error {
	man := protocol.Sources{Protocol: protocol.Version, Active: cfg.Active}
	asOfDate := ""
	if !opt.NoAsOf {
		asOfDate = time.Now().Format("2006-01-02")
	}
	for i, src := range cfg.Sources {
		it := protocol.SourceInfo{Key: src.Key, Name: src.Name, Root: src.Root, Entry: src.Entry}
		if i < len(stats) {
			it.Count = stats[i].Records
			it.AsOf = asOfDate
			it.ContentHash = stats[i].ContentHash
		}
		man.Items = append(man.Items, it)
	}
	return writeJS(filepath.Join(cfg.Build.OutDir, "sources.js"), "window.__MAD_SOURCES__=", man)
}

type task struct {
	rel, abs string
	size     int64
	mtime    int64
}

type parsed struct {
	rec     record
	aliases []string
	hash    string
}

type entry struct {
	rec     record
	aliases []string
	hash    string
}

// BuildSource runs the pipeline for one source into outDir.
// 增量两级：①未变文件零读取（size+mtime 复用记录）；②零变更 + --no-asOf 时
// 连文档缓存都不加载，产物零写入（快路径，缓存拆 meta/docs 两文件）。
func BuildSource(src config.Source, outDir string, exclude []string, opt Options) (Stats, error) {
	start := time.Now()
	st := Stats{Source: src.Key}
	if opt.ShardMaxBytes <= 0 {
		opt.ShardMaxBytes = 4 << 20
	}
	if err := os.MkdirAll(filepath.Join(outDir, "pages"), 0o755); err != nil {
		return st, err
	}
	cachePath := filepath.Join(outDir, "cache.json")
	docsPath := filepath.Join(outDir, "cache-docs.json")

	// ---- 1. walk（排序保确定性；点目录与排除目录跳过） ----
	var tasks []task
	excl := make(map[string]bool, len(exclude))
	for _, e := range exclude {
		excl[e] = true
	}
	walkErr := filepath.WalkDir(src.Root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == src.Root {
				return nil
			}
			if strings.HasPrefix(name, ".") || excl[name] {
				return filepath.SkipDir
			}
			return nil
		}
		var keep bool
		switch strings.ToLower(filepath.Ext(name)) {
		case ".md":
			keep = true
		case ".html":
			keep = opt.HTML
		}
		if !keep {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src.Root, p)
		if err != nil {
			return err
		}
		tasks = append(tasks, task{rel: rel, abs: p, size: info.Size(), mtime: info.ModTime().UnixNano()})
		st.Bytes += info.Size()
		return nil
	})
	if walkErr != nil {
		return st, walkErr
	}
	st.Files = len(tasks)
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].rel < tasks[j].rel })

	// ---- 2. meta 缓存分类：未变文件零读取 ----
	cache, _ := loadCache(cachePath)
	if cache == nil {
		cache = &buildCache{Files: map[string]fileMeta{}, Shards: map[string]shardMeta{}}
	}
	oldQuar := make(map[string]bool, len(cache.Quarantine))
	for _, q := range cache.Quarantine {
		oldQuar[q] = true
	}
	docsPresent := cache.LastCount > 0 || docsExists(docsPath)

	curMeta := make(map[string]fileMeta, len(tasks))
	unchanged := make(map[string]bool, len(tasks))
	var toProcess []task
	for _, t := range tasks {
		fm := fileMeta{Size: t.size, M: t.mtime}
		curMeta[t.rel] = fm
		c, ok := cache.Files[t.rel]
		if docsPresent && ok && c.Size == t.size && c.M == t.mtime {
			fm.Hash = c.Hash
			cache.Files[t.rel] = fm
			unchanged[t.rel] = true
		} else {
			toProcess = append(toProcess, t)
		}
	}
	anyChanged := len(toProcess) > 0 || !docsPresent

	// ---- 3. 变更文件并行处理（读 + 哈希 + 守卫 + 解析） ----
	var mu sync.Mutex
	results := make(map[string]*parsed, len(toProcess))
	newQuar := make(map[string]bool)
	var firstErr error
	if len(toProcess) > 0 {
		nw := runtime.NumCPU()
		if nw > 8 {
			nw = 8
		}
		tch := make(chan task, len(toProcess))
		var wg sync.WaitGroup
		for w := 0; w < nw; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for t := range tch {
					raw, err := os.ReadFile(t.abs)
					if err != nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = fmt.Errorf("%s: %w", t.rel, err)
						}
						mu.Unlock()
						continue
					}
					// NUL / UTF-8 守卫：腐蚀文件进隔离清单，绝不进产物（§9.3）
					if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
						mu.Lock()
						newQuar[t.rel] = true
						mu.Unlock()
						continue
					}
					sum := sha256.Sum256(raw)
					section := topOf(t.rel)
					var rec record
					var aliases []string
					if strings.EqualFold(filepath.Ext(t.rel), ".html") {
						rec = record{Title: htmlTitle(raw, stemOf(t.rel)), Path: t.rel, Section: section, Track: protocol.TrackPage}
					} else {
						meta := parseMD(raw, stemOf(t.rel))
						rec = record{Title: meta.Title, Path: t.rel, Section: section, Date: meta.Date, Summary: meta.Summary}
						aliases = meta.Aliases
					}
					mu.Lock()
					results[t.rel] = &parsed{rec: rec, aliases: aliases, hash: hex.EncodeToString(sum[:])}
					mu.Unlock()
				}
			}()
		}
		for _, t := range toProcess {
			tch <- t
		}
		close(tch)
		wg.Wait()
		if firstErr != nil {
			return st, firstErr
		}
	}

	// ---- 4. 隔离判定 = 本次判腐 ∪ 历史判腐且未变更 ----
	var quarantine []string
	isQuar := func(rel string) bool { return newQuar[rel] || (oldQuar[rel] && unchanged[rel]) }
	for _, t := range tasks {
		if isQuar(t.rel) {
			quarantine = append(quarantine, t.rel)
		}
	}
	sort.Strings(quarantine)

	// ---- 5. 快路径：零变更 + --no-asOf ⇒ 产物零写入 ----
	// 零变更 ⇒ 分片集合不变 ⇒ 不产生新孤儿，孤儿清理只在慢路径执行
	if !anyChanged && opt.NoAsOf && cache.LastCount > 0 {
		_, _, finals, splitSet := groupShards(tasks, isQuar, curMeta, opt.ShardMaxBytes)
		allClean := true
		for _, k := range shardKeys(finals) {
			prev, ok := cache.Shards[k]
			if !ok || !sameManifest(prev.Files, finalsManifest(finals, k, curMeta)) {
				allClean = false
				break
			}
			if _, err := os.Stat(filepath.Join(outDir, "pages", shardFile(k))); err != nil {
				allClean = false
				break
			}
		}
		if allClean {
			st.Shards = len(finals)
			st.ShardsSkipped = len(finals)
			st.ShardSplit = splitKeys(splitSet)
			h := sha256.New()
			for _, t := range tasks {
				fmt.Fprintf(h, "%s %s\n", t.rel, cache.Files[t.rel].Hash)
			}
			st.ContentHash = hex.EncodeToString(h.Sum(nil))
			st.Records = cache.LastCount
			st.Pages = cache.LastPages
			st.FastPath = true
			st.ElapsedMs = time.Since(start).Milliseconds()
			st.Quarantined = cache.Quarantine
			if err := saveCache(cachePath, cache); err != nil {
				return st, err
			}
			if opt.Strict && len(cache.Quarantine) > 0 {
				return st, fmt.Errorf("%d 个文件被隔离（如 %s）——修正后重跑，或去掉 --strict", len(cache.Quarantine), cache.Quarantine[0])
			}
			return st, nil
		}
		// 清单与缓存不符（罕见）：落慢路径
	}

	// ---- 6. 慢路径：加载文档缓存并收敛 ----
	docs, _ := loadDocs(docsPath)
	if docs == nil {
		docs = &docsCache{Records: map[string]record{}, Aliases: map[string][]string{}}
	}
	entries := make(map[string]entry, len(tasks))
	for _, t := range tasks {
		if isQuar(t.rel) {
			continue
		}
		var e entry
		if p := results[t.rel]; p != nil {
			e = entry{rec: p.rec, aliases: p.aliases, hash: p.hash}
		} else if dRec, ok := docs.Records[t.rel]; ok {
			e = entry{rec: dRec, aliases: docs.Aliases[t.rel], hash: cache.Files[t.rel].Hash}
		} else {
			// 文档缓存缺失（罕见）：就地重读
			raw, err := os.ReadFile(t.abs)
			if err != nil {
				return st, err
			}
			meta := parseMD(raw, stemOf(t.rel))
			sum := sha256.Sum256(raw)
			e = entry{rec: record{Title: meta.Title, Path: t.rel, Section: topOf(t.rel), Date: meta.Date, Summary: meta.Summary},
				aliases: meta.Aliases, hash: hex.EncodeToString(sum[:])}
		}
		entries[t.rel] = e
	}
	st, err := finalizeSlow(src, outDir, opt, cache, cachePath, docsPath, docs,
		tasks, results, entries, quarantine, isQuar, curMeta, start)
	if err != nil {
		return st, err
	}
	return st, nil
}

func docsExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// finalizeSlow 完成慢路径：分组 / 分片 / 倒排 / 各产物 / 缓存落盘。
func finalizeSlow(
	src config.Source, outDir string, opt Options,
	cache *buildCache, cachePath, docsPath string, docs *docsCache,
	tasks []task, results map[string]*parsed,
	entries map[string]entry, quarantine []string, isQuar func(string) bool,
	curMeta map[string]fileMeta, start time.Time,
) (Stats, error) {
	st := Stats{Source: src.Key, Files: len(tasks), ElapsedMs: time.Since(start).Milliseconds()}
	for _, t := range tasks {
		st.Bytes += t.size
	}

	// 分组
	var mdRels []string
	for _, t := range tasks {
		if !isQuar(t.rel) && strings.EqualFold(filepath.Ext(t.rel), ".md") {
			mdRels = append(mdRels, t.rel)
		}
	}
	sort.Strings(mdRels)
	_, perFile, _, splitSet := groupShards(tasks, isQuar, curMeta, opt.ShardMaxBytes)
	st.ShardSplit = splitKeys(splitSet)

	// 有效记录（rel 排序 = 倒排 doc 序）
	rels := make([]string, 0, len(entries))
	for rel := range entries {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	records := make([]record, 0, len(rels))
	recIdx := make(map[string]uint32, len(rels))
	for _, rel := range rels {
		recIdx[rel] = uint32(len(records))
		if entries[rel].rec.Track == protocol.TrackPage {
			st.Pages++
		}
		records = append(records, entries[rel].rec)
	}
	st.Records = len(records)

	// 分片：清单未变零写入，脏分片全量重编码
	finals := map[string][]string{}
	for _, rel := range mdRels {
		finals[perFile[rel]] = append(finals[perFile[rel]], rel)
	}
	keys := make([]string, 0, len(finals))
	for k := range finals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	st.Shards = len(keys)

	newShards := make(map[string]shardMeta, len(keys))
	for _, k := range keys {
		man := make(map[string]fileMeta, len(finals[k]))
		for _, rel := range finals[k] {
			man[rel] = curMeta[rel]
		}
		if prev, ok := cache.Shards[k]; ok && sameManifest(prev.Files, man) {
			if _, err := os.Stat(filepath.Join(outDir, "pages", shardFile(k))); err == nil {
				newShards[k] = shardMeta{Files: man}
				st.ShardsSkipped++
				continue
			}
		}
		payload := make(map[string]string, len(finals[k]))
		for _, rel := range finals[k] {
			raw, err := os.ReadFile(filepath.Join(src.Root, rel))
			if err != nil {
				return st, err
			}
			payload[rel] = string(raw)
		}
		enc, err := json.Marshal(payload)
		if err != nil {
			return st, err
		}
		if int64(len(enc)) > opt.ShardMaxBytes {
			st.Oversized = append(st.Oversized, k)
		}
		keyJSON, _ := json.Marshal(k)
		body := "window.__MAD_SHARDS__=window.__MAD_SHARDS__||{};window.__MAD_SHARDS__[" +
			string(keyJSON) + "]=" + string(enc) + ";"
		if err := writeFileAtomic(filepath.Join(outDir, "pages", shardFile(k)), []byte(body)); err != nil {
			return st, err
		}
		newShards[k] = shardMeta{Files: man}
	}
	sort.Strings(st.Oversized)

	// 孤儿分片清理：pages/ 的唯一产出方是本构建，命名或协议变更后不留陈旧 .js
	if entries, err := os.ReadDir(filepath.Join(outDir, "pages")); err == nil {
		keep := make(map[string]bool, len(newShards))
		for k := range newShards {
			keep[shardFile(k)] = true
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".js") || keep[name] {
				continue
			}
			if err := os.Remove(filepath.Join(outDir, "pages", name)); err != nil {
				fmt.Fprintf(os.Stderr, "mad: 清理孤儿分片 %s: %v\n", name, err)
				continue
			}
			st.ShardsRemoved++
		}
	}

	// 倒排：零变更复用，否则全量重建
	var inverted map[string][]uint32
	if len(results) == 0 && docs.Inverted != nil {
		inverted = docs.Inverted
	} else {
		sets := make([][]string, len(records))
		for _, rel := range rels {
			sets[recIdx[rel]] = docTokens(entries[rel].rec, entries[rel].aliases)
		}
		inverted = buildPostings(sets)
	}

	// contentHash
	h := sha256.New()
	for _, rel := range rels {
		fmt.Fprintf(h, "%s %s\n", rel, entries[rel].hash)
	}
	st.ContentHash = hex.EncodeToString(h.Sum(nil))

	// index / inverted / tree 落盘
	idx := protocol.Index{
		Protocol:    protocol.Version,
		Count:       len(records),
		ContentHash: st.ContentHash,
		ShardSplit:  splitKeys(splitSet),
		Records:     records,
	}
	if !opt.NoAsOf {
		idx.AsOf = time.Now().Format("2006-01-02")
	}
	if err := writeJS(filepath.Join(outDir, "index.js"), "window.__MAD_INDEX__=", idx); err != nil {
		return st, err
	}
	if err := writeJS(filepath.Join(outDir, "inverted.js"), "window.__MAD_INVERTED__=", inverted); err != nil {
		return st, err
	}
	if err := writeJS(filepath.Join(outDir, "tree.js"), "window.__MAD_TREE__=", protocol.Tree{Chapters: countChapters(records)}); err != nil {
		return st, err
	}

	// 双缓存落盘
	docs.Records = make(map[string]record, len(entries))
	docs.Aliases = make(map[string][]string, len(entries))
	for rel, e := range entries {
		docs.Records[rel] = e.rec
		if len(e.aliases) > 0 {
			docs.Aliases[rel] = e.aliases
		}
	}
	docs.Inverted = inverted
	if err := saveDocs(docsPath, docs); err != nil {
		return st, err
	}
	cache.Files = curMeta
	newShards2 := map[string]shardMeta{}
	for k, m := range newShards {
		newShards2[k] = m
	}
	for k := range cache.Shards {
		if _, ok := newShards2[k]; !ok {
			delete(cache.Shards, k)
		}
	}
	for k, m := range newShards2 {
		cache.Shards[k] = m
	}
	cache.Quarantine = quarantine
	cache.LastCount = len(records)
	cache.LastPages = st.Pages
	if err := saveCache(cachePath, cache); err != nil {
		return st, err
	}

	st.Quarantined = quarantine
	if opt.Strict && len(quarantine) > 0 {
		return st, fmt.Errorf("%d 个文件被隔离（如 %s）——修正后重跑，或去掉 --strict", len(quarantine), quarantine[0])
	}
	return st, nil
}

// ---- helpers ----

// groupShards returns (md rels sorted, perFile final keys, finals, split keys).
// 预估编码体积 = Σ(size+96)；超限章按二级目录再分（§8.1 / portal C3 口径）。
func groupShards(tasks []task, isQuar func(string) bool, curMeta map[string]fileMeta,
	max int64) (mdRels []string, perFile map[string]string, finals map[string][]string, splitSet map[string]bool) {
	perFile = map[string]string{}
	prelimSize := map[string]int64{}
	for _, t := range tasks {
		if isQuar(t.rel) || !strings.EqualFold(filepath.Ext(t.rel), ".md") {
			continue
		}
		mdRels = append(mdRels, t.rel)
		key := topOf(t.rel)
		perFile[t.rel] = key
		prelimSize[key] += t.size + 96
	}
	sort.Strings(mdRels)
	splitSet = map[string]bool{}
	for k, sz := range prelimSize {
		if k == "_root" || sz <= max {
			continue
		}
		splitSet[k] = true
		subs := map[string]bool{}
		for rel, pk := range perFile {
			if pk == k {
				s := secondOf(rel)
				if s == "" {
					s = "_root"
				}
				subs[s] = true
			}
		}
		subList := make([]string, 0, len(subs))
		for s := range subs {
			subList = append(subList, s)
		}
		sort.Strings(subList)
		for _, s := range subList {
			for _, rel := range mdRels {
				if perFile[rel] == k && (secondOf(rel) == s || (s == "_root" && !strings.Contains(rel, "/"))) {
					perFile[rel] = k + "/" + s
				}
			}
		}
	}
	finals = map[string][]string{}
	for _, rel := range mdRels {
		finals[perFile[rel]] = append(finals[perFile[rel]], rel)
	}
	return mdRels, perFile, finals, splitSet
}

func shardKeys(finals map[string][]string) []string {
	keys := make([]string, 0, len(finals))
	for k := range finals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func finalsManifest(finals map[string][]string, k string, curMeta map[string]fileMeta) map[string]fileMeta {
	man := make(map[string]fileMeta, len(finals[k]))
	for _, rel := range finals[k] {
		man[rel] = curMeta[rel]
	}
	return man
}

func writeJS(path, prefix string, v any) error {
	enc, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, []byte(prefix+string(enc)+";"))
}

func topOf(rel string) string {
	if i := strings.Index(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return "_root"
}

func secondOf(rel string) string {
	parts := strings.SplitN(rel, "/", 3)
	if len(parts) >= 2 {
		return parts[1]
	}
	return ""
}

func stemOf(p string) string {
	b := filepath.Base(p)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

func shardFile(key string) string {
	return strings.ReplaceAll(key, "/", "__") + ".js"
}

func splitKeys(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sameManifest(a, b map[string]fileMeta) bool {
	if len(a) != len(b) {
		return false
	}
	for rel, ma := range a {
		if mb, ok := b[rel]; !ok || ma != mb {
			return false
		}
	}
	return true
}

func countChapters(records []record) []protocol.Chapter {
	counts := map[string]int{}
	for _, r := range records {
		counts[r.Section]++
	}
	order := make([]string, 0, len(counts))
	for s := range counts {
		order = append(order, s)
	}
	sort.Strings(order)
	out := make([]protocol.Chapter, 0, len(order))
	for _, s := range order {
		out = append(out, protocol.Chapter{Name: s, Count: counts[s], Path: s + "/"})
	}
	return out
}
