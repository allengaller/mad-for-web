// Package protocol defines the reader data contract (DESIGN §3).
// JSON field names are frozen: any change requires a protocol version bump.
package protocol

const Version = 2 // v2：sources 条目新增可选 entry（源默认打开页，DESIGN ADR-09）

// Content tracks (DESIGN §2.6).
const (
	TrackMD   = "md"   // rendered client-side from shards
	TrackPage = "page" // native HTML, served raw
)

// Record is one searchable entry; tags are the wire contract.
type Record struct {
	Title   string `json:"t"`
	Path    string `json:"p"`
	Section string `json:"s"`
	Date    string `json:"d,omitempty"`
	Summary string `json:"x,omitempty"`
	Track   string `json:"k,omitempty"` // empty = md
}

// Index is the header + records written to index.js.
type Index struct {
	Protocol    int      `json:"protocol"`
	AsOf        string   `json:"asOf,omitempty"`
	Count       int      `json:"count"`
	ContentHash string   `json:"contentHash,omitempty"`
	ShardSplit  []string `json:"shardSplit,omitempty"`
	Records     []Record `json:"records"`
}

// Chapter is one top-level directory with its page count.
type Chapter struct {
	Name  string `json:"n"`
	Count int    `json:"c"`
	Path  string `json:"p"`
}

// Tree is the chapter tree written to tree.js.
type Tree struct {
	Chapters []Chapter `json:"chapters"`
}

// SourceInfo is one entry of sources.js.
type SourceInfo struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Count       int    `json:"count"`
	Root        string `json:"root,omitempty"`  // 源根绝对路径（本地工具；B 轨 iframe 直展依赖）
	Entry       string `json:"entry,omitempty"` // 源默认打开页（源内相对路径）
	AsOf        string `json:"asOf,omitempty"`
	ContentHash string `json:"contentHash,omitempty"`
}

// Sources is the manifest written to sources.js.
type Sources struct {
	Protocol int          `json:"protocol"`
	Active   string       `json:"active"`
	Items    []SourceInfo `json:"sources"`
}

// ShardMap is one shard: relative path → raw markdown (md track only).
type ShardMap map[string]string
