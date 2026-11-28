# pvc-core 开发计划 v1

> 中文简称：pvc-core 开发计划

> **一句话理解**: 把 DESIGN.md 的 M1/M2 里程碑拆成 8 个独立可验收的阶段，依赖链清晰、每阶段一提交，总量 ~5-6 人日。

---

## 阶段总览

| 阶段 | 内容 | 估算 | 归属 |
|---|---|---|---|
| P1 骨架与协议冻结 | Go module + 配置解析 + 协议结构体 + fixture 生成器 | 0.5d | M1 |
| P2 索引器核心 | 并行扫描 / frontmatter / NUL 守卫 / 分片 / 倒排 / 增量 | 1d | M1 |
| P3 reader 最小可用 | 三视图 + 键盘流 + markdown-it + 双轨阅读 | 1d | M1 |
| P4 检索与对拍 | JS 打分镜像 + golden 20 + Go↔JS 逐位对拍 + bench | 0.5d | M1 |
| P5 CI 门禁 | Actions 矩阵 + 冒烟预算 + lint | 0.5d | M1 |
| P6 serve/open/embed | go:embed + 零构建直读 + 一条命令 | 0.5d | M2 |
| P7 多源三标签 | sources.js + 切源 UI + 深链 + source add | 0.5d | M2 |
| P8 打磨与发布 | IndexedDB / 协议握手 UI / 狗粮 / goreleaser | 1d | M2 |

**依赖链**：P1 → P2 → (P3 ∥ P4 线性打分部分) → P5 → P6 → P7 → P8。P3 可先用线性检索跑通，P4 再升级倒排——两阶段解耦，不互相阻塞。

---

## P1 骨架与协议冻结（0.5d）

**任务**：
1. `go mod init github.com/allengaller/pvc-core`；目录：`cmd/pvc/` `internal/{config,indexer,protocol,server}/` `web/` `testdata/`
2. `internal/config`：pvc.json 解析——`//` 注释剥离、`~` 展开、查找顺序（`./pvc.json` → `~/.pvc/config.json` → 内置默认）、excludeDirs 覆盖链
3. `internal/protocol`：index/tree/shards/sources 结构体，JSON tag 与 DESIGN §3 字段**逐字一致**（含 `k` 双轨字段）
4. `testdata/gen`：确定性合成语料生成器（3,500 文件：分层目录 + 表格 + 代码块 + 少量脏文件[NUL / 畸形 FM / BOM]）

**验收**：加载仓内 pvc.json 成功；协议结构体 marshal 快照与 §3 字段一致（快照测试）；fixture 两次生成 diff 为空且 <1s。

---

## P2 索引器核心（1d）

**任务**：
1. errgroup worker 池并行遍历解析；md + html **双轨识别**（`k: "md"|"page"`）
2. frontmatter 头部 4KB 提取（title/name_zh/summary/updated/created/aliases/tier，全可选，无 FM 回退 H1→文件名）
3. **NUL/UTF-8 守卫** → 隔离清单 + 告警；`--strict` 退出 1
4. 分片：顶层目录一 shard、>4MB 二级再分 + `shardSplit`；**html 不进 shard**
5. 倒排 bigram 索引（title/path/aliases，≈+1MB 预算）
6. 增量缓存 `.pvc-cache.json`（mtime+size 指纹）；确定性输出（排序遍历、`--no-asOf`、稳定分片名）
7. build 末尾统计表（文件数/字节/分片分布/最大 10 页/隔离清单）+ `--report json`

**验收**：ai-guru wiki 真实运行全量 **<300ms**、增量 **<30ms**；NUL fixture 被隔离不进产物；分片体积全部 ≤4MB；单测绿。

---

## P3 reader 最小可用（1d）

**任务**：
1. `web/` 三件套：index.html / app.js / tokens.css（portal 生产版架构移植，暗色企业风延续）
2. **vendor markdown-it**（pin 版本 + sha256 记档）+ wikilink 插件 + `allowScripts` 直嵌
3. script 注入接线（`window.__PVC_*`）；检索/树/阅读三视图；hash 路由；键盘流全套（`/` `↑↓` `Enter` `Esc` `[` `]`）
4. 双轨阅读：md 渲染（>150KB 按二级标题分段懒渲染）/ html **iframe + 全屏接管 + 新窗兜底**

**验收**：`file://` 双击全流程跑通真实 pvc-data；三视图手测 + playwright 截图冒烟（渲染/双轨/键盘各一）。

---

## P4 检索与对拍（0.5d）

**任务**：
1. JS 打分镜像（AND 语义、t8/t3/p2/x1、topK=20）+ 二级管线（倒排一级 ≥K 即返回 / 摘要线性兜底）
2. golden 20 条（含 `expect_empty`）Go 侧生成 → node:test 消费**同一 fixture**
3. **Go↔JS top-K 逐位对拍断言**（CI 锁死打分契约）
4. `pvc bench`：p50/p95/p99 查询延迟 + 单页渲染耗时，写进 golden

**验收**：对拍逐位相等；查询 p95 <10ms；单页渲染 <10ms；全部门禁数值落盘。

---

## P5 CI 门禁（0.5d）

**任务**：
1. `.github/workflows/ci.yml`：go test（`-race`）+ golden + 对拍 + 构建冒烟（fixture、宽预算防 runner 抖动）+ golangci-lint；matrix go 1.22/1.23 × node 20
2. **ai-guru ci.yml 教训前置**：依赖安装先于测试执行（不复刻「没装 pytest 跑 pytest」的事故）

**验收**：CI 首跑即绿；冒烟预算能拦住 >10× 的性能回归。

---

## P6 serve/open/embed（0.5d）

**任务**：
1. `go:embed web/` + serve 模式：gzip/ETag/内存索引；html 轨原样服务（含 `content.html=page` 全屏模式）
2. `pvc open` = build + 临时 serve + 开浏览器（一条命令到可读）

**验收**：serve 零构建直读任一源；open 一条命令全流程；http 模式 iframe html 与 file:// 行为一致。

---

## P7 多源三标签（0.5d）

**任务**：
1. `sources.js` 清单（key/name/页数/asOf/contentHash）
2. reader 左顶产/学/研三标签 + 懒加载切源 + `#src=` 跨源深链 + **切源保持检索词** + 未注册源空态引导
3. `pvc source add` 写回生效配置文件

**验收**：产/学/研真实三源全流程（console / wiki / 20_论文精读）；深链可分享可后退；双轨内容在任一标签下可搜可读。

---

## P8 打磨与发布准备（1d）

**任务**：
1. IndexedDB 分片缓存（contentHash 失效，Safari 降级直读）；协议版本握手横幅；隔离清单 UI 态
2. CDN highlight.js 渐进增强（离线静默降级）；`--report json`
3. README 快速开始换真实命令；自托管狗粮（本仓 docs/ 用 pvc-core 阅读 + Pages demo）
4. goreleaser 配置 + 首个 release tag（macOS/Linux/Windows 三平台）

**验收**：M2 全部门禁通过；goreleaser dry-run 三平台产物正常。

---

## 风险与预案

| 风险 | 触发 | 预案 |
|---|---|---|
| 全量索引 >300ms | M1 实测 | profile 区分遍历 vs JSON encode；先放宽 <500ms 收 M1，优化排 M2 |
| 倒排体积 >1MB | build 统计表 | 降级 title-only bigram + path 词元 |
| file:// iframe 被拒 | 浏览器差异 | 已设计：新窗打开 + 显式标注（不静默失败） |
| 真实语料脏文件 | ISS-105 家族 | NUL/编码守卫 + 隔离清单已覆盖；断链属链接层不进索引范围 |
| markdown-it vendor 需网络 | 首次 vendor | 手动下载一次入库，此后离线可用 |

---

## 完成定义

- **M1（P1–P5）**：真实 ai-guru wiki 上——全量 <300ms / 增量 <30ms / file:// 双击全流程 / golden 20 通过 / Go↔JS 对拍逐位相等 / CI 绿。
- **M2（P6–P8）**：serve+open 可用 / 三源标签全流程（含双轨）/ IndexedDB 二次访问 0 IO / goreleaser 三平台产物。
- **节奏**：每阶段一提交（pathspec 限定自有文件）、push 后跑 CI；阶段验收不过不进下一阶段。

---

*Last updated: 2026-11-29*
