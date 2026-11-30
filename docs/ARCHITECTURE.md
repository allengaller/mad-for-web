# mad-for-web 架构解析

> 本文是架构**事实源**（diagram 优先）。决策与理由见 [DESIGN.md](DESIGN.md)，测试与基线见 [TESTPLAN.md](TESTPLAN.md)。
> 更新：2026-11-30（v0.6 稳定性加固）。图下锚点以「文件:符号」标注实现位置，行号会漂移故不引用。

## 1. 系统全景

```mermaid
flowchart LR
  subgraph SRC["源（只读 · 注册表可配任意源）"]
    A1["mad-ai/console"]
    A2["mad-ai/wiki"]
    A3["mad-ai/wiki/20_论文精读"]
    A4["zenx-database/content"]
  end
  subgraph BIN["mad 单二进制（Go · 零运行时依赖）"]
    CFG["config<br/>解析 / 查找 / upsert"]
    IDX["indexer<br/>扫描 → 倒排 → 分片"]
    SRV["server<br/>/data /src /events"]
    EMB["webfs<br/>go:embed web/"]
  end
  subgraph OUT["产物（可重建 · gitignore）"]
    D1["mad-data/源/index.js · tree.js · inverted.js"]
    D2["mad-data/源/pages/*.js（分片）"]
    D3["mad-data/app/（reader 资产）"]
  end
  RD["reader（vanilla JS）<br/>三视图 · 目录树 · TOC · 键盘流 · 双轨阅读"]
  SRC --> IDX
  CFG --> IDX
  IDX --> OUT
  EMB --> D3
  OUT --> RD
  SRV --> RD
```

锚点：`cmd/mad/main.go`、`internal/{config,indexer,server}/`、`webfs.go`。

## 2. 源注册表解析链

```mermaid
flowchart TD
  A["./mad.json（项目内）"] -- 存在则优先 --> C["config.Load<br/>// 注释剥离 · ~ 展开"]
  B["~/.mad/config.json（用户级）"] -- 其次 --> C
  D["内置默认（go:embed default_mad.json）"] -- 兜底 --> C
  C --> E["校验 sources 非空"]
  E --> F["serve：逐源 os.Stat<br/>缺失 → 警告跳过 / --strict 失败 / 全缺报错"]
  E --> G["source add · upsert 写回生效文件"]
```

锚点：`internal/config/config.go`（Resolve/Load/ExpandTilde）、`internal/config/upsert.go`、`internal/server/server.go`（Handler 源过滤）。

配置示例见 DESIGN §ADR-07；`active` 指向的源被跳过后自动回退到首个存活源。

## 3. 构建流水线

```mermaid
flowchart TD
  W["WalkDir 扫描<br/>排除 excludeDirs 与点目录"] --> M["size+mtime 元数据 diff"]
  M -- "新增/修改" --> P["worker 池并行读取 + sha256"]
  P --> N{"NUL / UTF-8 守卫"}
  N -- "坏文件" --> Q["隔离清单 quarantine<br/>--strict 退出 1"]
  N -- "正常" --> R["frontmatter 提取 + 双轨分类<br/>md → 渲染轨 · html → page 轨"]
  M -- "未变" --> U["复用 cache.json 元数据（零读取）"]
  R --> I["分词（CJK bigram + latin）<br/>倒排落 cache-docs.json"]
  U --> I
  I --> S{"分片分组<br/>顶层目录 1 shard；序列化 >4MB 二级再分"}
  S --> W2["写产物（原子写 temp+rename）<br/>index / inverted / tree / pages/*.js / sources.js"]
  W2 --> O["孤儿分片清理<br/>pages/ 差集删除（shardsRemoved 计数）"]
```

锚点：`internal/indexer/indexer.go`（BuildSource / groupShards）、`internal/indexer/atomic.go`。
并行粒度：扫描与读取解析走 worker 池；写产物为单 goroutine 确定性序列（产物可 diff）。

## 4. 增量缓存决策

```mermaid
flowchart TD
  L["loadCache(cache.json)"] --> V{"v == cacheVersion ?"}
  V -- "否" --> FULL["视作无缓存 → 全量重写（协议/格式升级路径）"]
  V -- "是" --> D{"有新增/修改文件？"}
  D -- "否" --> AS{"--no-asOf ?"}
  AS -- "是" --> FAST["快路径：产物零写入<br/>ShardsSkipped=全部分片 · FastPath=true"]
  AS -- "否" --> REWRITE["重写 index/tree/inverted<br/>分片仍按 manifest 跳写"]
  D -- "是" --> SLOW["慢路径：加载 cache-docs.json<br/>增量收敛倒排 → 分片级跳写"]
```

锚点：`internal/indexer/cache.go`（cacheVersion）、`internal/indexer/indexer.go`（快/慢路径）。

> `cacheVersion` 的纪律：产物格式或协议全局量变化必须 +1（v2 即 `__PVC_*` → `__MAD_*`），否则旧分片会被“跳写”保留，reader 读取失败。

## 5. 产物布局

```text
mad-data/
├── sources.js                 # window.__MAD_SOURCES__（protocol + active + 源清单，源可带默认页 entry）
├── index.html                 # 入口重定向 → app/
├── app/                       # reader 静态资产（build 时从 embed 拷贝刷新）
└── <源key>/
    ├── index.js               # window.__MAD_INDEX__（protocol/asOf/count/contentHash/shardSplit/records）
    ├── inverted.js            # window.__MAD_INVERTED__（倒排 postings）
    ├── tree.js                # window.__MAD_TREE__（章节树 + 计数）
    ├── cache.json             # 增量元数据：files(size/mtime/hash) + shards manifest + quarantine
    ├── cache-docs.json        # 文档级缓存：records / aliases / inverted
    └── pages/
        └── <shard key>.js     # window.__MAD_SHARDS__[key]；key 中 "/" 编码为 "__"
```

写入均为 temp+rename 原子替换；`pages/` 是构建专属目录，非当前分片集合的 `.js` 会被清理。

## 6. 协议与握手

```mermaid
sequenceDiagram
  participant R as reader
  participant D as mad-data
  R->>D: sources.js
  D-->>R: __MAD_SOURCES__（protocol 字段）
  alt sources.protocol ≠ PROTOCOL
    R->>R: 顶部 banner「数据协议不匹配，请重跑 build」+ 拒绝渲染
  else 匹配
    R->>D: <源>/index.js
    D-->>R: __MAD_INDEX__（protocol 字段）
    alt index.protocol ≠ PROTOCOL
      R->>R: banner + 清空数据态，拒绝渲染
    else 匹配
      R->>D: tree.js / inverted.js
      R->>D: pages/<shard>.js（按 shardKeyOf 懒加载）
    end
  end
```

锚点：`web/app.js`（ensureSources / ensureSourceData / showProtocolBanner）、`internal/protocol/protocol.go`（Version）。
Go 与 JS 的协议常量由 `internal/protocol/protocol_test.go` 交叉断言（读 `web/app.js` 比对 `protocol.Version`），两端改必同步。

## 7. 检索与打分

```mermaid
flowchart LR
  Q["查询串"] --> T["tokenize<br/>CJK bigram · latin word"]
  T --> P["倒排 postings<br/>交集 + AND 语义"]
  P --> S["打分镜像<br/>标题精确 8 / 包含 3 / 路径 2 / 摘要 1"]
  S --> K["topK=20 → 结果列表"]
  P -- "一级命中 < K" --> L["摘要线性兜底（预 lowercase）"]
  L --> K
  G["golden_search.json（20 条，含 expect_empty）"] -.契约.-> S
  JS["scripts/parity.mjs（JS 镜像）"] -.逐位对拍.-> G
```

锚点：`internal/indexer/search.go`、`web/app.js`（search）、`scripts/parity.mjs`；对拍入口 `TestSearchContract`。

## 8. serve / watch / SSE

```mermaid
sequenceDiagram
  participant CLI as mad serve
  participant H as Handler
  participant W as watchLoop（2s 轮询）
  participant B as broker
  participant BR as browser
  CLI->>H: 源过滤（缺失→警告跳过；--strict→失败）
  H->>H: BuildAll（增量构建 + 写 sources.js）
  CLI->>BR: GET /（内嵌 reader）
  BR->>H: /data/* · /src/<key>/<rel>
  loop 每 2s
    W->>W: pollOnce 逐源 BuildSource
    alt contentHash 变化
      W->>B: pub("reload")
      B-->>BR: SSE /events → 页面 reload
    else 构建出错
      W->>W: stderr 告警（按源去重），继续轮询；恢复时提示
    end
  end
```

HTTP 路由：

| 路由 | 内容 | 说明 |
|---|---|---|
| `/` | 内嵌 reader | `go:embed web/` |
| `/data/` | 构建产物 | `mad-data/` 静态文件 |
| `/src/<key>/<rel>` | 源文件白名单 | md/html 全放行；css/js/图片仅限含 html 的目录（含子目录） |
| `/events` | SSE | `reload` 事件驱动浏览器刷新 |

锚点：`internal/server/server.go`（Serve / Handler / watchLoop / pollOnce）、`web/app.js`（EventSource）。

## 9. CI / Release / Demo

```mermaid
flowchart LR
  PUSH["push / PR"] --> T1["go-tests（Go 1.25 / 1.27）<br/>gofmt → go vet → go test -race"]
  PUSH --> T2["frontend-reader<br/>node --check（app.js + scripts/*.mjs）<br/>vendor sha256 -c"]
  PUSH --> T3["e2e（fixture 子集）<br/>MAD_E2E_SKIP_REAL=1"]
  TAG["tag v*"] --> REL["release<br/>gofmt + vet + test → goreleaser 三平台"]
  MAIN["push main"] --> DEMO["demo（Pages）<br/>自索引 README/docs → deploy"]
```

锚点：`.github/workflows/{ci,demo,release}.yml`、`.goreleaser.yaml`。

## 10. reader UI：目录树与文章目录（v0.6）

```mermaid
flowchart LR
  IDX["index.records（完整路径）"] --> BT["buildPageTree<br/>dirs（count=递归页数）+ files"]
  BT --> RT["renderTreeUl<br/>dir-node[data-prefix] · file-node[data-path]<br/>role=tree / aria-expanded"]
  RT -- "点击目录" --> P["#p=&lt;dir&gt;/ 过滤<br/>顶层按 s 字段，子目录按路径前缀"]
  RT -- "点击文件" --> RD["#read=&lt;path&gt; 阅读"]
  P --> EXP["expanded 展开态<br/>expandAncestors 同步当前 p/read"]
  MD["r-body 渲染后的 h2/h3/h4"] --> TOC["#toc-nav 文章目录<br/>空态 toc-empty · 滚动高亮 · 点击跳转"]
```

- **目录树**：由 `index.records` 的完整路径构建（章节 → 子目录 → 文件）；根级文件归入 `_root` 章（与 Go `countChapters` 同源）；`tree.js` 保留为降级兜底（pageTree 缺失时回退顶层章节）。
- **文章目录**：渲染完成后从 `#r-body` 的 h2–h4 自动提取（>1 条才显示）；折叠偏好记忆 `localStorage['mad.toc.collapsed']`，窄屏（<1080px）默认折叠；`toc-hide`/`toc-show` 切换 `#reader.toc-collapsed`。
- **console 对齐（v0.7）**：正文首个 H1 存在时隐藏独立页标题（单标题）；`_index.md` 作为目录「概览」入口（树中不重复显示为同名文件，面包屑以目录名收尾）；根级文件不再归入 `_root` 虚拟分组（legacy `#p=_root/` 深链仍兼容）；frontmatter 的 层 / 成熟度 / 更新 渲染为标题下元信息徽章。
- **章节过滤兼容**：顶层目录按记录 `s` 字段匹配（含 `_root`），子目录按路径前缀匹配。

锚点：`web/app.js`（buildPageTree / renderTreeUl / renderTree / matchPrefix / buildTOC / setTocCollapsed / updateTocActive）、`web/index.html`（#tree-nav / #tree-clear / #toc / #toc-show / #toc-hide）。

## 11. 可靠性防线（v0.6）

| 防线 | 机制 | 锚点 |
|---|---|---|
| 协议握手 | sources / index 双重校验；不匹配 banner + 拒渲染 | `web/app.js` |
| 缓存版本 | `cacheVersion` 变更强制全量重写 | `internal/indexer/cache.go` |
| 原子写 | temp+rename（Windows Remove 后重试），无半写产物 | `internal/indexer/atomic.go` |
| 孤儿清理 | `pages/` 差集删除，`shardsRemoved` 计数进输出 | `internal/indexer/indexer.go` |
| NUL 守卫 | NUL/UTF-8 校验 → 隔离清单；`--strict` 拦截 CI | `internal/indexer/indexer.go` |
| 缺失源降级 | serve 警告跳过；全缺报错；`--strict` fail-fast | `internal/server/server.go` |
| watch 告警 | 构建错误去重上浮 stderr，不中断轮询 | `internal/server/server.go` |
| 路径白名单 | `/src/` 仅 md/html + 应用目录静态资源，防任意读 | `internal/server/server.go` |
| 确定性构建 | 排序遍历 · 稳定分片名 · `--no-asOf` 可 diff | `internal/indexer/indexer.go` |

回归测试映射见 [TESTPLAN.md §2.3](TESTPLAN.md)。