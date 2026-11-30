package protocol

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// The snapshot below is the wire contract: field order and names are frozen.
func TestIndexSnapshot(t *testing.T) {
	idx := Index{
		Protocol:    2,
		AsOf:        "2026-11-29",
		Count:       2,
		ContentHash: "abc123",
		ShardSplit:  []string{"20_论文精读"},
		Records: []Record{
			{Title: "倒排索引", Path: "学/20_论文精读/a.md", Section: "20_论文精读", Date: "2026-11-29", Summary: "秒级索引"},
			{Title: "设计页", Path: "产/site.html", Section: "产", Track: TrackPage},
		},
	}
	want := `{"protocol":2,"asOf":"2026-11-29","count":2,"contentHash":"abc123","shardSplit":["20_论文精读"],"records":[{"t":"倒排索引","p":"学/20_论文精读/a.md","s":"20_论文精读","d":"2026-11-29","x":"秒级索引"},{"t":"设计页","p":"产/site.html","s":"产","k":"page"}]}`
	got, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("wire contract drift:\n got: %s\nwant: %s", got, want)
	}
}

func TestRecordOmitEmpty(t *testing.T) {
	r := Record{Title: "A", Path: "B", Section: "C"}
	got, _ := json.Marshal(r)
	want := `{"t":"A","p":"B","s":"C"}`
	if string(got) != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestTreeAndSourcesSnapshot(t *testing.T) {
	tree := Tree{Chapters: []Chapter{{Name: "05_大模型", Count: 158, Path: "05_大模型/"}}}
	got, _ := json.Marshal(tree)
	want := `{"chapters":[{"n":"05_大模型","c":158,"p":"05_大模型/"}]}`
	if string(got) != want {
		t.Errorf("tree drift: %s", got)
	}
	src := Sources{Protocol: 2, Active: "学", Items: []SourceInfo{
		{Key: "学", Name: "学习", Count: 3400},
		{Key: "产", Name: "产业", Count: 594, Entry: "console/index.html"},
	}}
	got, _ = json.Marshal(src)
	want = `{"protocol":2,"active":"学","sources":[{"key":"学","name":"学习","count":3400},{"key":"产","name":"产业","count":594,"entry":"console/index.html"}]}`
	if string(got) != want {
		t.Errorf("sources drift: %s", got)
	}
}

// Go 与 reader 的协议常量必须同步修改（DESIGN §9.2 握手）
func TestReaderProtocolConstantInSync(t *testing.T) {
	raw, err := os.ReadFile("../../web/app.js")
	if err != nil {
		t.Fatalf("读取 web/app.js: %v", err)
	}
	m := regexp.MustCompile(`PROTOCOL\s*=\s*(\d+)`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("web/app.js 未找到 PROTOCOL 常量")
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if n != Version {
		t.Fatalf("web/app.js PROTOCOL=%d ≠ protocol.Version=%d（改协议必须两处同步）", n, Version)
	}
}
