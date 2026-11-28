// Package server serves the embedded reader over localhost: in-memory/temp
// built data under /data/ and raw source files under /src/<key>/<rel>
// (DESIGN §2.3 模式③ 零构建直读；B 轨直展依赖 /src/ 路由).
// M3：watch 轮询增量重建 + SSE 自动刷新（零依赖，不用 fsnotify）。
package server

import (
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	pvcwebfs "github.com/allengaller/pvc-core"
	"github.com/allengaller/pvc-core/internal/config"
	"github.com/allengaller/pvc-core/internal/indexer"
)

// Options control one serve session.
type Options struct {
	Addr     string // 默认 127.0.0.1:8765
	Open     bool   // 启动后打开浏览器
	Watch    bool   // 轮询增量重建 + SSE 自动刷新浏览器（默认开）
	TempRoot string // 非空 = 零构建直读该目录（临时 key「临时」）；空 = 服务配置源
	Source   string // 仅服务/构建指定源 key（TempRoot 为空时生效）
}

// Serve builds (temp or configured) and blocks serving until interrupted.
func Serve(cfg config.Config, opt Options) error {
	if opt.Addr == "" {
		opt.Addr = "127.0.0.1:8765"
	}
	handler, sources, dataRoot, err := Handler(cfg, opt)
	if err != nil {
		return err
	}
	var br *broker
	if opt.Watch {
		br = newBroker()
		go watchLoop(sources, dataRoot, cfg.Build.ExcludeDirs,
			cfg.Build.ShardMaxBytes, cfg.Content.HTML != "off", br)
	}
	mux := handler.(*http.ServeMux)
	if br != nil {
		mux.HandleFunc("/events", sseHandler(br))
	}
	ln, err := net.Listen("tcp", opt.Addr)
	if err != nil {
		return err
	}
	url := "http://" + opt.Addr + "/"
	watchNote := ""
	if opt.Watch {
		watchNote = " · watch 开"
	}
	fmt.Printf("✓ pvc serve → %s（%d 个源%s · Ctrl-C 退出）\n", url, len(sources), watchNote)
	if opt.Open {
		openBrowser(url)
	}
	return http.Serve(ln, mux)
}

// Handler builds (temp or configured) and returns the full http handler.
// Exported-for-test; Serve wraps it with listener + browser + watch.
func Handler(cfg config.Config, opt Options) (http.Handler, []config.Source, string, error) {
	var dataRoot string
	sources := cfg.Sources
	if opt.TempRoot != "" {
		tmp, err := os.MkdirTemp("", "pvc-serve-*")
		if err != nil {
			return nil, nil, "", err
		}
		single := config.Config{
			Protocol: cfg.Protocol,
			Active:   "临时",
			Sources:  []config.Source{{Key: "临时", Name: filepath.Base(opt.TempRoot), Root: opt.TempRoot}},
			Build:    cfg.Build,
		}
		single.Build.OutDir = tmp
		if _, err := indexer.BuildAll(single, indexer.Options{
			HTML: true, NoAsOf: true, Exclude: cfg.Build.ExcludeDirs, ShardMaxBytes: cfg.Build.ShardMaxBytes,
		}); err != nil {
			return nil, nil, "", fmt.Errorf("临时构建: %w", err)
		}
		dataRoot = tmp
		sources = single.Sources
	} else {
		buildOpt := indexer.Options{
			HTML: cfg.Content.HTML != "off", NoAsOf: false,
			Exclude: cfg.Build.ExcludeDirs, ShardMaxBytes: cfg.Build.ShardMaxBytes,
		}
		if opt.Source != "" {
			var one []config.Source
			for _, s := range cfg.Sources {
				if s.Key == opt.Source {
					one = append(one, s)
				}
			}
			if len(one) == 0 {
				return nil, nil, "", fmt.Errorf("未注册源：%s", opt.Source)
			}
			sub := cfg
			sub.Sources = one
			if _, err := indexer.BuildAll(sub, buildOpt); err != nil {
				return nil, nil, "", err
			}
			sources = one
		} else if _, err := indexer.BuildAll(cfg, buildOpt); err != nil {
			return nil, nil, "", err
		}
		dataRoot = cfg.Build.OutDir
	}

	// /src/<key>/<rel> 允许清单：仅索引过的 md/html（防任意文件读取）
	allow := map[string]string{}
	for _, s := range sources {
		filepath.WalkDir(s.Root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if err != nil {
					return err
				}
				if p != s.Root && (strings.HasPrefix(d.Name(), ".") || containsAny(d.Name(), cfg.Build.ExcludeDirs)) {
					return filepath.SkipDir
				}
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext != ".md" && ext != ".html" {
				return nil
			}
			rel, err := filepath.Rel(s.Root, p)
			if err != nil {
				return err
			}
			allow[s.Key+"/"+rel] = p
			return nil
		})
	}

	sub, err := fs.Sub(pvcwebfs.FS, "web")
	if err != nil {
		return nil, nil, "", err
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(sub)))
	mux.Handle("/data/", http.StripPrefix("/data/", http.FileServer(http.Dir(dataRoot))))
	mux.HandleFunc("/src/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/src/")
		abs, ok := allow[rel]
		if !ok {
			http.Error(w, "not indexed", http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, abs)
	})
	return mux, sources, dataRoot, nil
}

// ---- M3 watch：轮询增量重建 + SSE 广播（零依赖，不用 fsnotify） ----

// pollOnce runs one incremental pass over every source; reports whether any
// source's contentHash changed (first pass only seeds the baseline).
func pollOnce(sources []config.Source, dataRoot string, exclude []string,
	shardMax int64, html bool, last map[string]string) bool {
	changed := false
	for _, s := range sources {
		st, err := indexer.BuildSource(s, filepath.Join(dataRoot, s.Key), exclude,
			indexer.Options{HTML: html, NoAsOf: true, Exclude: exclude, ShardMaxBytes: shardMax})
		if err != nil {
			continue
		}
		if last[s.Key] != "" && st.ContentHash != last[s.Key] {
			changed = true
		}
		last[s.Key] = st.ContentHash
	}
	return changed
}

func watchLoop(sources []config.Source, dataRoot string, exclude []string,
	shardMax int64, html bool, br *broker) {
	last := map[string]string{}
	pollOnce(sources, dataRoot, exclude, shardMax, html, last) // 播种基线
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if pollOnce(sources, dataRoot, exclude, shardMax, html, last) {
			br.pub("reload")
		}
	}
}

type broker struct {
	mu   sync.Mutex
	subs map[chan string]struct{}
}

func newBroker() *broker {
	return &broker{subs: make(map[chan string]struct{})}
}

func (b *broker) sub() chan string {
	ch := make(chan string, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *broker) unsub(ch chan string) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

func (b *broker) pub(msg string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- msg:
		default: // 慢消费者丢帧即可
		}
	}
}

func sseHandler(br *broker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch := br.sub()
		defer b_unsub(br, ch)
		fmt.Fprint(w, ": ping\n\n")
		fl.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", msg)
				fl.Flush()
			}
		}
	}
}

// b_unsub 间接包装便于 defer 使用（避免与 unsub 重名混淆）。
func b_unsub(b *broker, ch chan string) { b.unsub(ch) }

func containsAny(name string, list []string) bool {
	for _, v := range list {
		if name == v {
			return true
		}
	}
	return false
}

func openBrowser(url string) {
	if os.Getenv("PVC_NO_OPEN") == "1" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
