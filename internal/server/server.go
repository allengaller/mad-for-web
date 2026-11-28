// Package server serves the embedded reader over localhost: in-memory/temp
// built data under /data/ and raw source files under /src/<key>/<rel>
// (DESIGN §2.3 模式③ 零构建直读；B 轨直展依赖 /src/ 路由).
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

	pvcwebfs "github.com/allengaller/pvc-core"
	"github.com/allengaller/pvc-core/internal/config"
	"github.com/allengaller/pvc-core/internal/indexer"
)

// Options control one serve session.
type Options struct {
	Addr     string // 默认 127.0.0.1:8765
	Open     bool   // 启动后打开浏览器
	TempRoot string // 非空 = 零构建直读该目录（临时 key「临时」）；空 = 服务配置源
	Source   string // 仅服务/构建指定源 key（TempRoot 为空时生效）
}

// Serve builds (temp or configured) and blocks serving until interrupted.
func Serve(cfg config.Config, opt Options) error {
	if opt.Addr == "" {
		opt.Addr = "127.0.0.1:8765"
	}
	handler, sources, err := Handler(cfg, opt)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", opt.Addr)
	if err != nil {
		return err
	}
	url := "http://" + opt.Addr + "/"
	fmt.Printf("✓ pvc serve → %s（%d 个源 · Ctrl-C 退出）\n", url, len(sources))
	if opt.Open {
		openBrowser(url)
	}
	return http.Serve(ln, handler)
}

// Handler builds (temp or configured) and returns the full http handler.
// Exported-for-test; Serve wraps it with listener + browser.
func Handler(cfg config.Config, opt Options) (http.Handler, []config.Source, error) {
	var dataRoot string
	sources := cfg.Sources
	if opt.TempRoot != "" {
		tmp, err := os.MkdirTemp("", "pvc-serve-*")
		if err != nil {
			return nil, nil, err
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
			return nil, nil, fmt.Errorf("临时构建: %w", err)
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
				return nil, nil, fmt.Errorf("未注册源：%s", opt.Source)
			}
			sub := cfg
			sub.Sources = one
			if _, err := indexer.BuildAll(sub, buildOpt); err != nil {
				return nil, nil, err
			}
			sources = one
		} else if _, err := indexer.BuildAll(cfg, buildOpt); err != nil {
			return nil, nil, err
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
		return nil, nil, err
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
	return mux, sources, nil
}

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
