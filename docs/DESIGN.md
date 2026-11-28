# pvc-wiki 设计与选型 v0.2

> v0.2（2026-11-28）：新增 §8 性能工程、§9 工程成熟度；里程碑同步升级。

> 中文简称：pvc-wiki 设计文档

> **一句话理解**: 一个零依赖、秒级索引、双击即用的本地 wiki 通用阅读器——指向任何仓库的 Markdown 目录就能检索和阅读。

---

## 1. 需求与目标

从需求原文反推（2026-11-28）：

- **G1 极速打开**：指向本地 repo 的 wiki 目录（原型场景 `ai-guru-database/wiki/`，3,400+ 文件 / ~20MB），从敲命令到可读 **≤ 5 秒**。
- **G2 双击即用**：索引产物 + 阅读器在 `file://` 下完整可用（ai-guru 项目一贯惯例：portal/console 均为 file:// 双击架构，绕开 fetch/CORS）。
- **G3 通用**：不绑定 ai-guru 特有约定——`name_zh`/`tier`/`category` 等 frontmatter 是**可选增强**而非必需，任何 Markdown 目录树都能开。
- **G4 结构化目录**：也能承载 `ai-guru-database/console/` 这类「层级目录 + 顶层专题」的内容根（五层产业链 md + `_topics.md` + 大事记）。
- **G5 阅读体验极速**：检索毫秒级出结果、翻页无感、万页级库不卡。

### 非目标（明确不做）

- 不做编辑器 / 写作流（Obsidian 已覆盖，pvc-wiki 定位纯阅读）。
- 不做全文搜索引擎级召回（客户端 top-K 截断即可，v1 无分词无倒排）。
- 不做托管部署（不发 Pages、不服务多用户；本地工具属性）。
- 不替代 ai-guru 的 portal（portal 是 ai-guru 专属工作台，含四面联动；pvc-wiki 是通用框架）。

---

## 2. 总体架构：双引擎三模式

```
┌─────────────────────────┐      ┌──────────────────────────────┐
│  索引器 pvc.py（Python 3 │      │  阅读器 reader/（vanilla JS） │
│  stdlib 单文件，零依赖）  │ ──→  │  index.html + app.js + css   │
│                          │      │  检索 / 树 / 阅读三视图       │
│  build → pvc-data/*.js  │      │  hash 路由 · 键盘优先         │
└─────────────────────────┘      └──────────────────────────────┘
        模式①构建离线                    模式②file:// 双击
        模式③serve（可选，零构建直读）
```

### 2.1 索引器 `pvc.py`

单文件、仅 stdlib（`pathlib/re/json/argparse/http.server`）：

| 命令 | 行为 | 预算 |
|---|---|---|
| `python3 pvc.py build <root>` | 扫描 `*.md` → 产 `pvc-data/`；打开 reader | 3,400 页 **< 3s** |
| `python3 pvc.py serve <root> [--port 8765]` | 内存索引 + 零构建直读（fetch 模式） | 即起即用 |
| `python3 pvc.py watch <root>` | 增量重建（mtime 对比），P2 | — |

**极速的关键决策：不预转 HTML。** portal 的 `build_portal.py` 全量 md→HTML 转换是构建耗时大头；pvc-wiki 分片直接存**原始 md**，渲染移到客户端按页进行（单页 < 5ms），构建退化为「读文件 + 正则提 frontmatter + JSON dump」纯 IO 操作。

frontmatter 识别（全部可选，缺了不报错）：`title`/`name_zh` → 标题；`summary` → 摘要；`updated`/`created` → 日期；`aliases` → 检索别名；`tier` → 主题色标记。无 frontmatter 的文件回退 H1 → 文件名。

### 2.2 阅读器 `reader/`

vanilla JS 单页（对齐 portal 生产版架构，无框架无构建链）：

- **三视图**：检索（结果表）/ 树（目录章节）/ 阅读（页内渲染），hash 路由（`#q=` `#read=`）前进后退可用。
- **键盘流**（阅读器的灵魂）：`/` 聚焦检索 → 输入即搜 → `↑↓` 预览选择 → `Enter` 进入阅读 → `Esc` 返回结果 → `[` `]` 上一篇/下一篇（按树序）。
- **数据接线**：复用 portal 已验证的 `<script>` 注入模式（`window.__PVC_*` 全局），`file://` 零 CORS 依赖。
- **客户端 markdown 渲染**：自研 ~200 行 mini renderer——标题/列表/表格/代码块/行内码/引用/图片/普通链接/**wikilink**（`[[路径|别名]]`，命中索引→页内阅读，未命中→GitHub blob 回退）。不引 marked/micromark：体积与可控性考虑，且 ai-guru 语料特性（中文、表格重、wikilink）自研反而更贴。
- **渐进增强（可失败）**：代码高亮走 CDN `highlight.js` 按需加载，离线静默降级为纯文本——portal mermaid 的成熟降级模式。
- **超大页**：> 150KB 的 md 按二级标题分段懒渲染（ai-guru 有 1MB+ 的面试题库页）。

### 2.3 三模式

| 模式 | 场景 | 依赖 |
|---|---|---|
| ① build + file:// 双击 | 主路径，离线可用 | Python（一次构建） |
| ② build + 本地静态 serve | 想要 URL/刷新体验 | 同上 + http.server |
| ③ serve 直读 | 临时看一个库，不想落产物 | 无（零构建） |

---

## 3. 数据协议（v1 定稿）

```
window.__PVC_INDEX__  = {asOf, count, records: [{t, p, s, d, x}]}
  t 标题 · p 相对路径 · s 分区（顶层目录名）· d 日期 · x 摘要(≤300 字)
window.__PVC_TREE__   = {chapters: [{n, c, p}]}          // 目录树 + 计数
window.__PVC_SHARDS__ = window.__PVC_SHARDS__ || {};      // 懒加载
  __PVC_SHARDS__["<顶层目录>"] = { "<相对路径>": "<原始 md>" }
```

- **分片规则**：顶层目录一个 shard；序列化体积 > 4MB 的章按二级目录再分，切分章名单写进 index 头 `shardSplit`——portal C3 的成熟方案直接复用（ai-guru 实测最坏分片 7.95MB→2.5MB）。
- **打分**（与 reader JS 镜像同一规则）：空格分词 AND 语义；标题精确 8 / 包含 3 / 路径 2 / 摘要 1；top-K=20（portal 是 top5，通用阅读场景放宽）。
- **体积预算**：index ≤ 3MB/万页（portal 实测 4,022 页 1.27MB 同口径）。

---

## 4. 选型对比

| 方案 | 构建 | file:// | 3,400 页索引 | 依赖 | 判定 |
|---|---|---|---|---|---|
| **A. vanilla JS reader + Python stdlib 索引器（选定）** | 秒级×1 | ✅ 双击 | <3s | **0** | 复用 portal 验证过的架构，风险最低 |
| B. MkDocs / VitePress / Docusaurus | 分钟级 | 需 server | 慢 | 重 | 违背 G1/G3；mkdocs 全量构建 ai-guru 需分钟级 |
| C. React/Vue SPA | 构建链 | 需产物 | — | node 全家桶 | 过度设计；阅读器 UI 复杂度配不上框架收益 |
| D. File System Access API 目录即选即读 | **0** | 安全上下文行为各浏览器不一 | 前端全量扫描慢 | 0 | P3 彩蛋：作为「无 Python 环境」的兜底入口 |
| E. Go/Rust 单二进制索引器 | 编译+分发 | server 可 | ~0.1s | 二进制 | **不作为备胎、作为可选加速器**（§8.1 双实现契约）：PATH 探测到就用，探测不到退 Python；协议不变 |

**为何不是「直接用 portal」**：portal 与 ai-guru 的 frontmatter 约定、四面数据、mkdocs 口径强耦合；pvc-wiki 把「秒级索引 + file:// 阅读」这个被验证的内核抽出来做成通用框架，反过来也能服务其他仓库（如 ai-guru-console 的研究稿、其他项目文档）。

---

## 5. 与 ai-guru 的关系

- **单向抽取**：pvc-wiki 从 portal 抽取架构模式（script 注入 / shardSplit / 打分镜像 / golden 回归），不回灌、不共享代码——portal 继续服务 ai-guru 生产。
- **两个验收试点**：`ai-guru-database/wiki/`（G1 主场景）与 `ai-guru-database/console/`（G4 结构化目录：五层 md 树 + 顶层专题 md 直读；`data/*.json` 的 dataset 面留 v2）。
- **不合并仓库**（培训业务方向的既定原则：体系仓库独立）。

---

## 6. 里程碑（v0.2 升级）

| 阶段 | 内容 | 验收 |
|---|---|---|
| **M0（已完成）** | repo + 本设计定稿（v0.1→v0.2） | 本文档 |
| **M1** | `pvc.py build`（含 NUL 守卫/确定性构建/增量缓存）+ 倒排一级检索 + reader 三视图键盘流 + **测试三件**（pytest 单元 / golden 20 条 / Py↔JS 一致性对拍） | ai-guru wiki 实测：索引 <3s（优化后冲 <1.5s）/ file:// 双击全流程 / 检索 p95 <10ms / 一致性对拍逐位相等 |
| **M2** | console 内容根实测 + serve 模式（预压缩 .gz）+ 超大页懒渲染 + IndexedDB 分片缓存 + 自托管狗粮（本仓 docs/ 挂 Pages demo） | console 五层树还原正确 / 二次访问零重复加载 / CI 三线绿 |
| **M3** | `pvc-native` 加速器评估（Go，触发条件：Python 索引 >1.5s）/ Web Worker 倒排（触发：50k 页）/ FSA 彩蛋 | 触发条件驱动 |

## 7. 待拍板（留用户决策）

1. **仓库可见性**：本次按 public 创建（框架定位利于开源）；要改 private 一条命令 `gh repo edit allengaller/pvc-wiki --visibility private`。
2. **阅读主题**：默认跟系统（深浅自适应）还是固定暗色（ai-guru 门户是暗色企业风）。
3. **`pvc` 命令名**：脚本名用 `pvc.py` 还是 `pvcwiki.py`（避免与 Kubernetes 的 PVC 缩写混淆）。

---

## 8. 性能工程（v0.2 补强）

原则：**极致 = 预算门禁 + 实测校准**，每个数字都进 CI/回归，不凭感觉优化。下表为估算，M1 建立基线后回填实测。

### 8.1 L1 构建层：秒级 → 亚秒级

| 手段 | 说明 | 预期收益（3,400 页 / 20MB，估算） |
|---|---|---|
| 基线预算 | v0.1 的 <3s 是及格线，不是终点 | — |
| `os.scandir` 单次遍历 | 不走 `rglob` 二次 stat；目录/文件一次扫完 | -20~30% |
| bytes 级 frontmatter 提取 | 只解头部 4KB 再定位 `---` 边界，全文不 decode（仅分片存原始 bytes） | -30~40% |
| 紧凑 JSON 落盘 | `separators=(",", ":")` + `ensure_ascii=False`，一次 dump | -10% |
| **增量构建** | `.pvc-cache.json` 记录 mtime+size 指纹，重建只处理变更集 | 重构建 **<100ms** |
| **双实现契约** | `pvc.py`（参考实现）↔ `pvc-native`（可选加速器，Go 实现，PATH 探测发现即用） | native ~**0.2s** |

**双实现契约**是关键工程决策：CLI 参数与产物协议（§3）都不变，实现可替换可并存——性能极致（native 0.2s）与零依赖分发（Python 3s 兜底）不必二选一，M3 按触发条件启动。

### 8.2 L2 数据层：首屏无感

- **两级加载**：`tree.js`（KB 级）先到先渲染骨架与树导航；`index.js`（~1.3MB）经 `requestIdleCallback` 闲时解析——首屏 <300ms，索引就绪 <500ms，全程无感。
- **IndexedDB 分片缓存**：index 头带 `contentHash`，reader 命中即跳过 shard 加载——**二次访问零重复 IO**（Chrome/Edge file:// 可用；Safari 检测降级为直读）。
- **预压缩**：build 同时产出 `*.gz`（stdlib gzip，零依赖），serve 模式带 `Content-Encoding` 直发——线上传输体积 -70%。

### 8.3 L3 检索层：毫秒级管线

- **二级检索管线**（v0.1 线性打分的升级）：
  - 一级（构建期倒排索引）：CJK **bigram** + 拉丁词元，只覆盖 title/path/aliases（不进摘要，控体积 ≈ +1MB）→ 命中数 ≥K 直接返回，典型 **<2ms**；中文短语查询从「整段子串匹配」升级为词元命中——这同时修掉 v0.1 对中文查询的一个隐性弱点。
  - 二级（摘要线性兜底）：一级结果不足 K 时线性扫摘要（预 lowercase 落盘，查询期零正则），<20ms 封顶。
- **预算进回归**：`--bench` 输出 p50/p95/p99 查询延迟，golden 断言 p95 <10ms；CI 跑宽预算冒烟（runner 有抖动，本地严线）。
- 规模触发器：50k 页以上倒排迁入 Web Worker（P3，按需）。

### 8.4 极致量级对照（估算，M1 回填）

| 指标 | v0.1（及格） | v0.2 Python 极致 | v0.2 native |
|---|---|---|---|
| 全量索引 3,400 页 | <3s | **<1.5s** | ~0.2s |
| 增量重索引 | 无 | **<100ms** | ~30ms |
| 检索 p95 | <20ms | **<10ms**（一级 <2ms） | 同左 |
| 首屏可交互 | ~1s | **<300ms** | 同左 |
| 二次访问分片加载 | 每次全量 | **0**（IndexedDB 命中） | 同左 |

---

## 9. 工程成熟度（v0.2 补强）

### 9.1 测试三件（M1 全部落地）

1. **pytest 单元**：frontmatter 边界（无 FM/畸形 YAML/BOM）、分片切分（4MB 阈值/shardSplit 正确性）、增量指纹、NUL 隔离。
2. **golden 检索回归 20 条**：含 `expect_empty` 错误态——portal 成熟模式直接继承。
3. **Py↔JS 打分一致性自动对拍**（portal 从未自动化过的关键一步）：pytest 调 `node:test` 跑 reader 同款打分函数，对拍同一 fixture 的 top-K，**必须逐位相等**——打分公式双端镜像历来靠人肉盯，这里变成 CI 断言。

### 9.2 CI 与发布纪律

- **GitHub Actions**：pytest + 一致性对拍 + node:test，py3.11/3.12/3.13 × node 20 矩阵；构建冒烟用**确定性合成 fixture**（生成 3,500 文件，宽预算防 runner 抖动）。
- **确定性构建**：目录遍历排序、产物无随机时间戳（`--no-asOf`）、稳定分片名 → 产物可 diff、可入 git（portal 的 asOf 抖动问题在这根治）。
- **协议版本握手**：产物头 `__PVC_PROTOCOL__` + `contentHash`；reader 遇不认识版本 → 「数据由旧版索引器生成，请重跑 build」横幅，**拒绝静默错读**（portal 曾靠人肉记「改打分三处同步」）。
- 发布：semver tag + CHANGELOG；`pvc.py` 单文件自包含，`cp` 即安装。

### 9.3 健壮性（源自真实事故）

**NUL 守卫**（2026-11-25 ai-guru 事故的直接教训：某工具把 22 个 md 的行内代码就地吞成 NUL，静默进了构建链路）：索引器逐文件做 NUL 字节与 UTF-8 校验——腐蚀文件进**隔离清单**并告警，绝不写入产物；`--strict` 时退出 1 让 CI 拦截。顺带解决「编码不明的脏文件污染整个 shard」这类长尾。

### 9.4 可观测

- build 末尾输出统计表（文件数/字节/分片分布/最大 10 页/隔离清单），`--report json` 机器可读；
- reader 的 shard 缺失、协议不匹配、离线降级均有显式 UI 态（portal 的四态真实化传统）。
