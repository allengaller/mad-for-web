package indexer

import (
	"encoding/json"
	"os"
)

// 产物格式/协议全局量变化时必须 +1，强制全量重写（v2: __PVC_* → __MAD_*）
const cacheVersion = 2

type fileMeta struct {
	Size int64  `json:"s"`
	M    int64  `json:"m"` // ModTime UnixNano
	Hash string `json:"h,omitempty"`
}

type shardMeta struct {
	Files map[string]fileMeta `json:"files"`
}

// buildCache is the incremental meta state (mad-data/<src>/cache.json).
// Deliberately small: the zero-changed fast path loads ONLY this file.
type buildCache struct {
	Version    int                  `json:"v"`
	Files      map[string]fileMeta  `json:"files"`
	Shards     map[string]shardMeta `json:"shards"`
	Quarantine []string             `json:"quarantine,omitempty"`
	LastCount  int                  `json:"lastCount"`
	LastPages  int                  `json:"lastPages"`
}

// docsCache is the per-document state (cache-docs.json), loaded only when
// something changed. Inverted postings persist here for reuse.
type docsCache struct {
	Version  int                 `json:"v"`
	Records  map[string]record   `json:"records"`
	Aliases  map[string][]string `json:"aliases,omitempty"`
	Inverted map[string][]uint32 `json:"inverted,omitempty"`
}

func loadCache(path string) (*buildCache, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var c buildCache
	if json.Unmarshal(raw, &c) != nil || c.Version != cacheVersion {
		return nil, false
	}
	return &c, true
}

func saveCache(path string, c *buildCache) error {
	c.Version = cacheVersion
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, raw)
}

func loadDocs(path string) (*docsCache, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var d docsCache
	if json.Unmarshal(raw, &d) != nil || d.Version != cacheVersion {
		return nil, false
	}
	return &d, true
}

func saveDocs(path string, d *docsCache) error {
	d.Version = cacheVersion
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, raw)
}
