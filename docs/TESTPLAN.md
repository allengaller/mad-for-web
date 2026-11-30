# 集测方案（TESTPLAN）

> 测试**唯一事实源**：分层、用例、基线、门禁。决策见 [DESIGN.md](DESIGN.md)，架构见 [ARCHITECTURE.md](ARCHITECTURE.md)，进度见 [PLAN.md](PLAN.md)。
> 最近全量执行：**2026-11-30**（v0.6 稳定性回归落地；语料：4 源 11,575 文件 / 11,561 记录 —— mad-ai 三源 + zenx-database，持续增长中）。

## 0. 分层模型

```mermaid
flowchart TD
  L4["L4 非功能：bench / perf.mjs / e2e PERF<br/>构建 <300ms · 检索 p95 <10ms · 渲染 <10ms · 分片 ≤4MB"]
  L3["L3 浏览器 E2E：scripts/e2e.mjs（零依赖 playwright）<br/>R 回归锁 / UI / EDGE / MODE / PERF"]
  L2["L2 HTTP 集成：server_test（httptest）+ 真二进制冒烟<br/>路由 /src 白名单 / 缺失源降级 / SSE"]
  L1["L1 契约：TestSearchContract<br/>golden 20 + Go↔JS 逐位对拍 + 预算断言"]
  L0["L0 单元：go test ./...（CI -race）<br/>config / fixture / indexer / protocol / server"]
  L4 --> L3 --> L2 --> L1 --> L0
```

| 层 | 内容 | 载体 | CI |
|---|---|---|---|
| L0 单元 | 配置/分词打分/分片/增量/协议快照/稳定性回归 | `go test ./...`（`-race`） | ✅ go-tests |
| L1 契约 | golden 20 检索回归 + Go↔JS 逐位对拍 + 预算 | `TestSearchContract` → `scripts/parity.mjs` | ✅ 内联 |
| L2 HTTP | 路由/白名单/静态资产/SSE/缺失源降级 | `server_test`（httptest） | ✅ |
| L3 浏览器 | 三视图/键盘流/双轨/多源/深链/协议横幅 | `scripts/e2e.mjs` | ✅ e2e 子集 |
| L4 非功能 | 构建/检索/渲染预算、真实语料规模 | `mad bench` + `scripts/perf.mjs` + e2e 内嵌 | ✅ 本地门禁 |

## 1. 套件清单

| 套件 | 文件 | 覆盖 |
|---|---|---|
| config | `config_test.go` / `upsert_test.go` | 注释剥离、`~` 展开、内置默认与仓库 mad.json 逐字节一致、查找顺序、upsert |
| fixture | `fixture_test.go` | 构建确定性、语料形状、种子变更 |
| indexer | `indexer_test.go` | fixture 构建、`--strict` NUL 隔离、分片切分、增量跳过、**缓存版本失效 / 孤儿清理（v0.6）** |
| 检索契约 | `search_test.go` | golden 20（含 `expect_empty`）+ 调 `node scripts/parity.mjs` 逐位对拍 + 预算（node 不在则 skip） |
| protocol | `protocol_test.go` | wire 快照（index/tree/sources）+ **Go↔JS 协议常量对拍（v0.6）** |
| server | `server_test.go` | 路由 / `/src/` 白名单、**缺失源降级 / 全缺报错 / `--strict` / watch 告警去重（v0.6）** |
| E2E | `scripts/e2e.mjs` | 34 测试（R 回归锁 / UI+键盘 / EDGE / MODE / PERF 分组；含人工与未实现 skip 项） |
| 性能 | `scripts/perf.mjs` | 真实语料检索 p50/p95/p99 + 预算门禁（exit 1） |
| **回归入口** | **`scripts/regress.sh`** | **单一命令：gofmt → vet → test -race（-count=1）→ JS 语法 → e2e 子集；`REAL=1` 追加全量 e2e + 真实语料 perf** |
| **配置同步** | **`scripts/sync-default.sh`** | **`mad.json` → `internal/config/default_mad.json`（嵌入默认逐字节一致契约）** |

## 2. 执行记录（2026-11-30）

| 项 | 命令 | 结果 |
|---|---|---|
| 竞态全量 | `go test -race ./...` | ✅ 5 包全绿 |
| 静态检查 | `gofmt -l .` / `go vet ./...` | ✅ 干净 |
| 合成 bench（契约预算断言） | `TestSearchContract`（3,500 文件确定性语料） | ✅ 全量重建 **127ms**（<300ms）· 检索 **p95 1.27ms**（<10ms） |
| 真实构建 | `mad build`（4 源） | ✅ **~0.5s** · 11,575 文件 / 11,561 记录 / 101 分片（学 单源全量重写 569ms） |
| PERF-01 真实语料检索 | `node scripts/perf.mjs 学 30` | ✅ 10,036 记录 · 720 样本：golden p50 4.24 / p95 4.84ms；真实命中 p50 4.24 / p95 5.25ms；**合计 p95 4.97ms**（<10ms）→ PASS |
| E2E 全量 | `node scripts/e2e.mjs` | ✅ **29 过 / 0 挂 / 5 跳**（跳=2 人工 + 3 未实现，见 §4） |
| E2E CI 子集 | `MAD_E2E_SKIP_REAL=1 node scripts/e2e.mjs` | ✅ **10 过 / 0 挂 / 24 跳** |
| PERF-02 单页渲染 | e2e 内嵌（markdown-it 打点） | ✅ 通过（历史档 5.40ms < 10ms，2026-11-29） |
| EDGE-06 watch 闭环 | e2e：起 watch 服务 → 改源文件 | ✅ SSE `reload` ≤6s |

### 2.3 v0.6 稳定性回归（新增）

| 测试 | 断言 | 对应防线 |
|---|---|---|
| `TestCacheVersionInvalidationRewritesShards` | 旧版缓存（v=1）→ 全量重写，`ShardsSkipped=0`，分片含 `__MAD_SHARDS__` | 缓存版本纪律 |
| `TestOrphanShardCleanup` | 预置孤儿分片被删除，`ShardsRemoved≥1`，无 `.tmp-*` 残留 | 孤儿清理 + 原子写 |
| `TestServeMissingSourceDegraded` | 单源缺失：启动成功、manifest 不含缺源、active 回退、`/src/缺/...` 404 | 缺失源降级 |
| `TestServeAllSourcesMissing` | 全部缺失 → 报错 | 缺失源降级 |
| `TestServeStrictMissingSource` | `Strict` 模式缺失源 → 报错 | `--strict` |
| `TestPollOnceWarnsAndContinues` | watch 首轮告警、同一错误去重、循环不中断 | watch 告警 |
| `TestReaderProtocolConstantInSync` | `web/app.js` `PROTOCOL` == `protocol.Version` | 协议常量同步 |
| e2e `EDGE-03` | index.protocol=99 → banner + 拒渲染 + 换源撤横幅（**CI 实跑**） | 协议握手 |
| e2e `EDGE-03b` | sources.protocol=99 → banner + 无标签无树（**CI 实跑**） | 协议握手 |

### 2.4 v0.7 源默认页（新增）

| 测试 | 断言 | 对应能力 |
|---|---|---|
| e2e `SRC-01` | 切到带 `entry` 的源自动打开默认页（iframe src 含 `/src/t2/index.html`）；「返回结果」回列表不重开；再点标签重开 | 源默认页（协议 v2） |
| `TestLoadRepoConfig` | 仓库 `mad.json` 产源 `entry=console/index.html` | 配置 |
| `TestTreeAndSourcesSnapshot` | sources wire 含可选 `entry`（omitempty，字段顺序冻结） | 协议 v2 |

## 3. 用例总表（e2e）

> 纪律：bug 修复必须带回归用例号，先失败后修复再转绿。`realOpt` 用例依赖真实语料 → CI 子集跳过、本地全量执行。
> **防漂移**：真实语料用例在启动时从产物动态发现章节 / 深链页 / 根级查询页 / 检索词 / html 页 / wikilink 页（不硬编码语料路径），并打印「真实语料发现:」诊断行；e2e 启动前做端口预检（8910–8913），并行实例存在时明确退出而非误连。

### 3.1 回归锁（真实 bug → 用例）

| ID | 缺陷 | 断言要点 | 状态 |
|---|---|---|---|
| R-01 | 非激活源 HTML 页 iframe 用激活源 key → 404 白屏 | iframe `src` 前缀=当前源 key，正文非 "not indexed" | ✅ |
| R-02 | 无关键词时章节点击右侧空白 | 列表行数=树计数，状态栏/active 态/aria-live | ✅ |
| R-03 | wikilink 不带扩展名恒解析失败 | 解析出可跳转链接（`a.wl`≥1）且点击跳转；指向缺失目标的 `wikilink-miss` 为预期行为（仅信息输出） | ✅ |
| R-04 | `_root` 章节按路径前缀过滤恒 0 命中 | 按 `s` 字段过滤；查询 `README.md`（AND 分词压窄候选集）命中 README 系根页 | ✅ |
| R-05 | 阅读器态点目录不动 / 末态清空回滚 | 退出阅读器切章 / 清除按钮 / 同章节 toggle-off | ✅ ×3 |
| R-06 | 0 命中查询+章节白屏观感 | 空态说明 +「查看本章全部 N 页」/「清除关键词」+ 换源提示 | ✅ ×2 |
| R-07 | `/src/` 对 `/index.html` 结尾路径 301→目录→404 | `ServeContent` 绕过 ServeFile 重定向；真源 index.html 200 | ✅ |
| R-08 | `/src/` 白名单漏 css/js → SPA 壳无样式无脚本 | html 目录（含子目录）静态资源随页服务；无 html 目录仍全拦 | ✅ |

### 3.2 主流程与布局

| ID | 场景 | 状态 |
|---|---|---|
| UI-01/05 | 检索开页 + 焦点随视图到 `main` + TOC 空态/链接一致性 | ✅ |
| UI-02 | 激活源 B 轨 iframe + `/src/` 新窗入口 | ✅ |
| UI-03 | 源切换换树换计数、tab active | ✅ |
| UI-04 | 目录 sticky：滚动 800px 侧栏不动 | ✅ |
| UI-06/07 | 清除按钮位置 / 状态栏 `aria-live` 播报 | ✅（并入 R-05b / R-02） |
| UI-09 | 源默认页 `entry`：切源自落 / 返回结果 / 重开（e2e `SRC-01`） | ✅ |
| UI-10 | console 对齐：`_index` 概览入口 / 单标题 / 元信息徽章 / 面包屑目录收尾 | ✅ |
| 键盘流 | `/` 聚焦 · `↑↓ Enter` 开页 · `Esc` 返回 · `[ ]` 翻页 | ✅ |

### 3.3 健壮性与边界（EDGE）

| ID | 场景 | 结果 |
|---|---|---|
| EDGE-01a | 空源 config `mad serve` | ✅ 非零退出 + 明确报错 |
| EDGE-01b | `sources.js` 不可达 | ✅ reader 显式提示 + 修复指引（非白屏） |
| EDGE-02 | 分片删除后开页 | ✅ 「分片未加载」降级文案（需禁缓存绕过磁盘回放） |
| EDGE-03 | index 协议不匹配 | ✅ banner role=alert + 拒渲染 + 换源撤横幅（双源 fixture，CI 实跑） |
| EDGE-03b | sources 协议不匹配 | ✅ banner + 无标签无树（v0.6，CI 实跑） |
| EDGE-04 | 检索边界（空/单字 CJK/超长/特殊字符/emoji） | ✅ 零 JS 异常 |
| EDGE-05 | 重名 wikilink 歧义 | ✅ 唯一/带路径解析为链接，裸重名落 miss |
| EDGE-06 | watch 端到端 | ✅ 改文件 → SSE `reload` ≤6s |

### 3.4 模式矩阵与非功能

| ID | 场景 | 状态 |
|---|---|---|
| MODE-01 | `file://` 双击全流程（三视图 + B 轨兜底） | ✅ |
| MODE-02 | FSA 本地目录：假句柄自动化 | ✅ 逻辑覆盖；⏳ 真实选择器需人工 |
| MODE-03 | Pages 线上冒烟 | ⏳ push 后对线上域名执行 |
| MODE-04-off | `content.html=off` 构建不收 html | ✅ |
| MODE-04 | `content.html=page` 全屏 | ⛔ 功能未实现（协议扩展 `htmlMode`，v2） |
| MODE-05 | IndexedDB 二次访问 0 IO | ⛔ 功能未实现（v2） |
| UI-08 | gzip/ETag | ⛔ 功能未实现（v2） |
| PERF-01 | 真实语料检索 p95 | ✅ 1.78ms < 10ms（§2） |
| PERF-02 | 单页渲染 | ✅ < 10ms（§2） |

## 4. 缺口与挂起

- ⛔ 功能未实现（v2 backlog）：MODE-04 page 全屏、MODE-05 IndexedDB、UI-08 gzip/ETag。
- ⏳ 人工/环境：MODE-02 真实目录选择器；MODE-03 Pages 线上冒烟（deploy 后）。
- 无新增未覆盖的高风险路径；协议/缓存/清理/降级四条防线均已有 Go 回归或 e2e 用例。

## 5. 门禁与节奏

- **PR 前（本地）**：`./scripts/regress.sh`（gofmt → vet → test -race → JS 语法 → e2e 子集，单入口）；有真实语料时 `REAL=1 ./scripts/regress.sh`（追加全量 e2e + perf）。
- **配置改动后**：`./scripts/sync-default.sh`（否则 `TestBundledDefaultMatchesRepo` 会拦下）。
- **CI（push/PR）**：`ci.yml` 三 job —— go-tests（矩阵 1.25/1.27：gofmt → vet → test -race）· frontend-reader（`node --check` app + scripts；vendor `shasum -a 256 -c`）· e2e（fixture 子集）。
- **发布（tag）**：`release.yml` —— gofmt + vet + test → goreleaser 三平台。
- **预算门禁**：构建 <300ms（合成 3,500 文件；真实 10k 文件 <1s）· 检索 p95 <10ms（合成 + 真实双测，真实 10k 记录实测 7.06ms）· 单页渲染 <10ms · 分片 ≤4MB。
- **bug 纪律**：修复必须新增/激活对应回归用例号，PR 描述引用。

---

*Last updated: 2026-11-30（v0.6 稳定性回归 + 文档重构）；挂起项须注明原因与解锁条件。*