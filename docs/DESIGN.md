# pvc-core 设计与选型 v0.4.4

> v0.4.4（2026-11-29）：**MDX 评估留档并最终裁决不考虑**（§2.6 末）——表现力结论、不采用的四代价、web components 轻量替代。
> v0.4.3（2026-11-29）：**双轨内容模型**——原生 HTML 升为一等公民（§2.6 新增），md 直嵌 HTML 块放行（html:true + allowScripts）；回答「高表现力 HTML 产物如何进框架」。
> v0.4.2（2026-11-29）：**前台成熟度修订**——md 渲染器自研→vendored markdown-it（§2.2/§2.5），检索库 MiniSearch 记为逃生舱，整体替代品复盘留档。
> v0.4（2026-11-29）：**定位定稿 pvc = Personal Vibe Cognition**——产品形态升级为「产学研三源认知工作台」（§1/§2.1/新增 §2.4）；仓库更名 pvc-wiki → pvc-core。
> v0.3（2026-11-28）：**索引器定稿 Go 单实现**（§2.1/§4/§8/§9 重写）——v0.2 的「双实现契约」被取代：协议 + golden fixture 即契约，Python 退出用户路径。
> v0.2（2026-11-28）：新增 §8 性能工程、§9 工程成熟度。

> 中文简称：pvc-core 设计文档

> **一句话理解**: Personal Vibe Cognition 的核心壳——左侧「产 / 学 / 研」三个标签各挂一个 wiki repo，秒级索引、双击即用、检索毫秒级。

---

## 1. 需求与目标

**定位（v0.4 定稿）：pvc = Personal Vibe Cognition**——通过 agent vibe 认知，学习知识，研究行业。pvc-core 是这一定位的**核心壳（core shell）**：左侧顶部「产 / 学 / 研」三个标签，点击切换到不同的 wiki repo（多源模型，§2.4）。通用阅读框架是内核，三源认知工作台是产品形态——内核服务于形态，两者共用同一套协议。

需求原文反推（2026-11-28）：

- **G1 极速打开**：指向本地 repo 的 wiki 目录（原型场景 `ai-guru-database/wiki/`，3,400+ 文件 / ~20MB），从敲命令到可读 **≤ 5 秒**。
- **G2 双击即用**：索引产物 + 阅读器在 `file://` 下完整可用（ai-guru 项目一贯惯例：portal/console 均为 file:// 双击架构，绕开 fetch/CORS）。
- **G3 通用**：不绑定 ai-guru 特有约定——`name_zh`/`tier`/`category` 等 frontmatter 是**可选增强**而非必需，任何 Markdown 目录树都能开。
- **G4 结构化目录**：也能承载 `ai-guru-database/console/` 这类「层级目录 + 顶层专题」的内容根（五层产业链 md + `_topics.md` + 大事记）。
- **G5 阅读体验极速**：检索毫秒级出结果、翻页无感、万页级库不卡。
- **G6 产学研三源**（v0.4）：左侧顶部三标签 = 三个可配置的 wiki repo 源，点击即切换；标签文案与语义由用户配置决定（产=产业/生产、学=学习知识、研=研究行业只是默认示例），框架不绑定含义。

### 非目标（明确不做）

- 不做编辑器 / 写作流（Obsidian 已覆盖，pvc-core 定位纯阅读）。
- 不做全文搜索引擎级召回（客户端 top-K 截断即可，v1 无分词无倒排）。
- 不做托管部署（不发 Pages、不服务多用户；本地工具属性）。
- 不做源内写入/同步——pvc-core 只读各 wiki repo（写入归各 repo 自己的工具链）。
- 不替代 ai-guru 的 portal（portal 是 ai-guru 专属工作台，含四面联动；pvc-core 是通用框架 + 三源壳）。

---

## 2. 总体架构：单二进制 + 多源三模式

```
~/.pvc/config.json（源注册表：产/学/研 → 各 wiki repo 路径）
        │
┌───────┴───────────────────┐      ┌──────────────────────────────┐
│  索引器 pvc（Go 单二进制）  │      │  阅读器 reader/（vanilla JS， │
│  goroutine 并行 · embed   │ ──→  │  embed 进二进制）             │
│  build → pvc-data/<源>/   │      │  左侧顶部：产/学/研 三标签     │
│  sources.js + shards      │      │  检索 / 树 / 阅读三视图       │
└───────────────────────────┘      └──────────────────────────────┘
        模式①构建离线                    模式②file:// 双击
        模式③serve（内嵌 reader 零构建直读）
```

> 图示版（mermaid 全景 + 分层要点）见 [ARCHITECTURE.md](ARCHITECTURE.md)。

### 2.1 索引器 `pvc`（Go 单实现，v0.3 定稿）

Go 静态二进制，**零运行时依赖**（用户不需要 Python、不需要 Node）：

| 命令 | 行为 | 预算（3,400 页 / 20MB） |
|---|---|---|
| `pvc build <root>` | 扫描 `*.md` → 产 `pvc-data/` | **< 300ms**（增量 < 30ms） |
| `pvc serve <root> [--port]` | `embed` 内嵌 reader，内存索引直读 | 即起即用 |
| `pvc open <root>` | build + 起临时 serve + 开浏览器 | 一条命令到可读 |
| `pvc bench <root>` | 构建/检索 p50/p95/p99 | 进 golden 断言 |
| `pvc source add <标签> <path>` | 注册源（写 `~/.pvc/config.json`，标签即产学研名） | M2 |
| `pvc build`（无参数） | 对源注册表全量构建 + 刷 sources.js 清单 | M2 |
| `pvc watch <root>` | fsnotify 增量重建 | M3 |

Go 的三个决定性优势：**goroutine 并行**遍历解析（20MB IO 并发吃满）；**`embed` 把 reader 打进二进制**——单二进制即完整产品；`GOOS/GOARCH` + goreleaser 一条命令三平台发布。

**极速的关键决策不变：不预转 HTML**——分片存原始 md，渲染在客户端按页进行（v0.4.2 起用 vendored markdown-it，单页 <10ms）。构建退化为「并行 IO + 头部 4KB 正则提 frontmatter + JSON 编码」。

frontmatter 识别（全部可选，缺了不报错）：`title`/`name_zh` → 标题；`summary` → 摘要；`updated`/`created` → 日期；`aliases` → 检索别名；`tier` → 主题色标记。无 frontmatter 的文件回退 H1 → 文件名。

仓库布局：`cmd/pvc/`（入口）· `internal/indexer|protocol|server/` · `web/`（reader，go:embed）· `testdata/`（golden fixture = 契约锚点）。

### 2.2 阅读器 `reader/`

vanilla JS 单页（对齐 portal 生产版架构，无框架无构建链；**Go 只做索引器侧，reader 保持 vanilla JS**——WASM 参与渲染只增复杂度无收益，不动）：

- **三视图**：检索（结果表）/ 树（目录章节）/ 阅读（页内渲染），hash 路由（`#q=` `#read=`）前进后退可用。
- **键盘流**（阅读器的灵魂）：`/` 聚焦检索 → 输入即搜 → `↑↓` 预览选择 → `Enter` 进入阅读 → `Esc` 返回结果 → `[` `]` 上一篇/下一篇（按树序）。
- **数据接线**：复用 portal 已验证的 `<script>` 注入模式（`window.__PVC_*` 全局），`file://` 零 CORS 依赖。
- **客户端 markdown 渲染（v0.4.2 修订：vendor 成熟件）**：**vendored markdown-it**（单文件 min.js 进 `web/vendor/`，pin 版本 + 记录 sha256，MIT）——CommonMark 合规是 3,400 页真实语料的正确性底线，嵌套列表/表格内行内码/转义边界这些坑由战场验证过的解析器兜住；**wikilink（`[[路径|别名]]`，命中→页内阅读/未命中→GitHub blob）与分段懒渲染仍是自研**（markdown-it 插件 API 挂载，打分镜像逻辑不动）。渲染预算放宽 <5ms→**<10ms**（仍远低于可感知阈值，进 bench）。
- **渐进增强（可失败）**：代码高亮走 CDN `highlight.js` 按需加载，离线静默降级为纯文本——portal mermaid 的成熟降级模式。
- **超大页**：> 150KB 的 md 按二级标题分段懒渲染（ai-guru 有 1MB+ 的面试题库页）。

### 2.3 三模式

| 模式 | 场景 | 依赖 |
|---|---|---|
| ① build + file:// 双击 | 主路径，离线可用 | `pvc` 二进制（一次构建） |
| ② build + 本地静态 serve | 想要 URL/刷新体验 | 同上 |
| ③ serve 直读 | 临时看一个库，不想落产物；reader 内嵌二进制 | `pvc`（零构建） |

### 2.4 多源模型（v0.4：产学研三标签）

```
// pvc.json —— 源注册表 = 单一事实源（查找顺序见下）
{
  "protocol": 1,
  "active": "学",
  "sources": [
    { "key": "产", "name": "产业", "root": "~/Documents/GitHub/ai-guru-global/ai-guru-database/console" },
    { "key": "学", "name": "学习", "root": "~/Documents/GitHub/ai-guru-global/ai-guru-database/wiki" },
    { "key": "研", "name": "研究", "root": "~/Documents/GitHub/ai-guru-global/ai-guru-database/wiki/20_论文精读" }
  ],
  "build": {
    "outDir": "pvc-data",
    "shardMaxBytes": 4194304,
    "excludeDirs": [".git", ".obsidian", "node_modules", "pvc-data", ".code-up"]
  },
  "search": { "topK": 20 }
}
```

- **reader 左侧顶部三标签**：渲染自源注册表；点击 = 切换 active 源 → 懒加载该源的 `index.js / tree.js / shards`（单源协议 §3 原封不动，多源只是并排多份数据）。
- **数据落盘**：`pvc build`（无参）对注册表全量构建 → `pvc-data/<源key>/index.js|tree.js|pages/`，外加顶层 `pvc-data/sources.js`（清单：key/名称/页数/asOf/contentHash）。
- **file:// 双击可用保持不变**：sources.js 与各源 index.js 同为 script 注入；未注册的标签显示空态 + `pvc source add` 引导。
- **框架不绑定语义**：标签文案、数量、含义全由配置决定（两个源或第四个源同样成立）——「产学研」是默认约定，不是硬编码。
- **路由**：`#src=学&read=...`——跨源深链可分享可后退；切换源保持检索词不变（跨源对比同一主题是高频动作）。
- **接线定稿（2026-11-29 用户拍板）**：产 → `ai-guru-database/console/`（五层产业链拆解）；学 → `ai-guru-database/wiki/`（3,400 页知识库）；研 → `ai-guru-database/wiki/20_论文精读/`（论文精读章）。「研」是 wiki 的**子目录**——验证「源根 = 任意 md 目录树」；三源同落一个 repo 也完全成立。20_论文精读恰是全库 mermaid 最重的章（243 图），顺带成为渐进增强的最佳试金石。
- **配置文件规范**：①查找顺序 `./pvc.json`（repo 根/当前目录）→ `~/.pvc/config.json` → 内置默认（即随库的 pvc.json，接线已拍板）；②`root` 支持 `~` 展开（`os.UserHomeDir`）与绝对路径，指向**任意 md 目录树**（repo 根或子目录均可）；③支持 `//` 行注释（解析前剥离，零依赖实现）——配置是人手改的文件，可读性优先；④`excludeDirs` 全局可配、源级可覆盖；⑤`pvc source add` 写回当前生效的配置文件。
- **检索范围**：v1 = 按 active 源检索（切源保持检索词）；全源聚合检索留待实际需要（P3，倒排结构天然支持多源 merge）。

### 2.6 双轨内容模型（v0.4.3）：md 与原生 HTML 同源同索引

**行为约定（一句话，2026-11-29 用户原话）**：**识别到 md 文件就 md 解析，识别到 html 文件就直接展示 html。** 本节的 iframe 隔离、全屏接管、配置项等，全部是这句话的工程保障，不改变行为本身。

**问题**：我们的很多产出本来就是**直接手写 HTML**（设计页、可视化、图书页、impeccable 产物）——表现力满格；md→HTML 管线若只认 md，这批内容会被排除在框架外。**解法不是加强 md，而是承认两种内容各有轨道**：

| 轨道 | 内容 | 渲染方式 | 表现力上限 | 适用 |
|---|---|---|---|---|
| **A：md 页** | `*.md` | markdown-it 客户端渲染 + **raw HTML 块直嵌（html:true）** | 版式由阅读器定；嵌入 HTML 后可到「高」（`<style>`/`<svg>`/`<canvas>`+`<script>` 均可进 md 文件） | 知识页/笔记/题库 |
| **B：原生 HTML 页** | `*.html` | **不渲染，原样服务**：reader 内 iframe 嵌入（隔离），一键全屏接管 | **满格**——自带主题/CSS/JS/交互，与浏览器里打开无异 | 设计页/可视化/幻灯/报告 |

**canvas 的正确定位**：canvas = HTML + JS，两轨都装得下（A 轨写进 md 的 HTML 块，B 轨本来就是原生页）。但**多数表现力场景优先级应为 SVG > ECharts/D3(CDN 渐进增强) > canvas**——SVG 声明式、无脚本、文本可检索、离线降级最好；canvas 只在动画/像素级交互场景才必要。

**索引与协议**：B 轨同样入索引（`<title>`/`<h1>`/meta description 提取），index 记录加可选 `k` 字段（`"md"` | `"page"`）；**html 页不进 shard**（原样服务，不走渲染器）——检索/树/阅读 chrome 与 md 完全同一套，**你的高表现力产物从此和知识页共享一个搜索框一棵树**。

**reader 行为**：点开 B 轨条目 → 阅读视图内嵌 `<iframe>`（相对路径 src；沙箱属性默认不启用——本地可信内容），工具行给「全屏接管」「新窗打开」；iframe 内部导航被容器自然隔离，后退键仍归阅读器 hash 路由。

**file:// 兜底**：Chrome/Edge 对 file→file iframe 放行；若浏览器拒绝（少数配置），自动降级「新窗打开」并在 UI 显式标注——两轨都不会静默失败。

**安全姿态**：本地个人工具、内容自产 → A 轨 `html:true` + `allowScripts:true` 默认放行；`--safe` / 配置一键收紧为消毒模式（剥 `on*`/`javascript:`，portal 同款 sanitize）。对外分享产物时才需要 safe。

**配置**（pvc.json 新增）：

```jsonc
"content": { "html": "iframe", "allowScripts": true }   // html 轨：iframe | page | off
```

- `iframe`（默认）：阅读视图内嵌；`page`：点击直接全屏接管；`off`：不索引 html（回到纯 md 库）。
- 典型用法：把高表现力产物放进任意源根（如 ai-guru 的 `wiki/94_可视化/` 章，或任一 wiki 目录）→ `pvc build` → 与 md 同树同搜索。

**MDX 评估（v0.4.4 留档）**：

- **表现力对比**：MDX > 普通 md（组件 + props + imports + 表达式插值，编译期组合）——**这部分结论成立**。但对照双轨模型：表现力**上限** B 轨原生 HTML 无天花板（任意 JS/框架/WebGL），MDX 的上限反而被「你建过/引入过的组件库」框住；MDX 真正的独有优势只有一个——**参数化组件复用**（`<Chart data={…}/>` 写一次处处用）。
- **不采用的四个代价**：①React/JSX 运行时进 reader（推翻 vanilla 壳决策）；②运行时编译重（@mdx-js evaluate + acorn ≈ 200KB+，或回到构建链——两头的红线都撞）；③**内容锁工具链**：MDX 页离开 MDX 工具链无意义，违反「源文件可移植」（我们的 md 要能进 Obsidian/任何地方）；④**与产出形态错位**：我们的高表现力产出是**完整 HTML 工件**（设计页/可视化/图书页），不是组件化文档——MDX 的复用模型服务的是「有组件设计系统的文档团队」，那不是当前形态。
- **同等收益的轻量替代：web components（pvc-elements，触发式）**：若开始沉淀可复用可视化组件，做**自定义元素**（`<pvc-chart data="…">`）vendor 一个 JS——在 A 轨 raw HTML 块里直接用，零构建、零运行时依赖、浏览器原生标准。MDX ~90% 的组件复用收益，0% 工具链成本，且组件随 vanilla 壳一样 embed。
- **最终裁决（2026-11-29 用户确认）：不考虑 MDX，无重评条件**——上述四代价为终审结论，组件复用走 web components（pvc-elements）路线；本节仅作决策记录，防止重复讨论。

### 2.5 前台选型（v0.4 定稿）：vanilla JS，为什么

**结论**：前台 = vanilla JS（ES2020，无框架、无构建链）+ **vendored markdown-it 渲染（v0.4.2 修订）** + 手写设计令牌 CSS。Go 后台管「真相」（索引/协议/服务），前台管「体验」（检索打分镜像 + 渲染），中间用协议 + golden 对拍锁死一致性。

> **v0.4.2 成熟度修订（2026-11-29）**：「更快」复核结论=无（各预算已近可感知极限，剩余收益在实现不在选型）；「更成熟」复核结论=有——自研 200 行 md 渲染器面对 3,400 页真实语料是成熟度最大短板，**换成 vendored markdown-it**（唯一构建为零的合规选择；micromark 依赖多包组合需打包、marked 合规性历史欠账）；「零构建链」≠「零依赖」，vendor 是 Go `vendor/` 同款纪律。

**逐项否决记录**（为什么不是别的）：

| 备选 | 否决理由 |
|---|---|
| React / Vue | 需要 node 构建链（违背 G2 双击即用与 embed 直出）；阅读器是文档 UI——检索表 ≤20 行 + 单页正文替换，**没有 diff 需求**，虚拟 DOM 无用武之地；runtime 体积 30-100KB vs 自研 ~15KB |
| Svelte | 同样需要编译步骤；性能收益在文档场景不可感知 |
| 服务端渲染 / htmx | 每页渲染依赖服务端往返——违背 file:// 离线模式；客户端按页渲染 <5ms 已是极速 |
| Web Components | 浏览器兼容面与 DX 收益不成比例，无框架时只是额外抽象 |
| Tailwind / CSS-in-JS | 引入构建链；手写 tokens 设计令牌（portal 生产版验证过）零依赖且可移植 |
| micromark（md 渲染） | 多包组合需打包才可用——违背零构建链红线 |
| ~~自研 mini renderer~~（v0.4.2 已撤） | 200 行自定义代码对抗 3,400 页真实语料的解析边界（嵌套列表/表格内行内码/转义），成熟度短板——改 vendor markdown-it |

**分工边界**（工程纪律）：

- **Go 后台 = 真相层**：目录扫描、frontmatter、倒排索引、分片、serve、协议版本——一切数据的 single source of truth。
- **JS 前台 = 体验层**：检索打分是 Go 侧打分的**逐位镜像**（golden 对拍断言）；markdown 渲染、视图切换、键盘流；不做任何数据加工（渲染器坏了不影响索引正确性，反之亦然）。
- **通信 = script 注入单机制**：`file://` 与 `http://127.0.0.1` 两模式同一套 `window.__PVC_*` 接线（portal 生产验证）；serve 模式下 fetch/预压缩 .gz 只是可选优化，不是第二套机制。
- **状态 = hash 路由 + 单一 state 对象**：前进/后退/深链免费获得；不引状态库（portal P2 生产版同款模式）。

**其余「更成熟」候选复核（v0.4.2，留档防重复讨论）**：

- **检索库（MiniSearch / FlexSearch）**：成熟且极快，但我们的倒排在 **Go 侧构建期生成**（体积可控 ~+1MB、确定性、golden 对拍锁契约），搬进浏览器构建或耦合其内部 schema 都引入漂移风险。**记为逃生舱**：一旦需要前缀/模糊/同义词检索或 10k+ 页规模，优先评估 MiniSearch（支持 loadJSON 预建索引）。
- **UI 壳微框架（preact + htm，无构建）**：4KB 级、确实无构建链——但三视图 + 两个列表的 UI 复杂度配不上多一层渲染抽象，**维持 vanilla**（活动部件最少原则）。
- **整体替代品复盘**：Obsidian（编辑器，非轻量只读面）、mkdocs-material/Hugo/Zola（分钟级构建+检索弱+无多源标签+原生 wikilink 缺失）、mdBook（同前）——**没有任何现成品同时满足六条红线**（零构建 / file:// 双击 / 多源标签 / 毫秒检索 / wikilink / 单二进制）。结论维持：自建内核 + vendor 成熟部件是正确组合。

---

## 3. 数据协议（v1 定稿）

```
window.__PVC_INDEX__  = {asOf, count, records: [{t, p, s, d, x, k?}]}
  t 标题 · p 相对路径 · s 分区（顶层目录名）· d 日期 · x 摘要(≤300 字)
  k 内容轨（可选，缺省 "md"）："md"=shard 渲染 · "page"=原生 HTML 原样服务（§2.6 B 轨）
window.__PVC_TREE__   = {chapters: [{n, c, p}]}          // 目录树 + 计数
window.__PVC_SHARDS__ = window.__PVC_SHARDS__ || {};      // 懒加载（仅 md 轨）
  __PVC_SHARDS__["<顶层目录>"] = { "<相对路径>": "<原始 md>" }
```

- **分片规则**：顶层目录一个 shard；序列化体积 > 4MB 的章按二级目录再分，切分章名单写进 index 头 `shardSplit`——portal C3 的成熟方案直接复用（ai-guru 实测最坏分片 7.95MB→2.5MB）。
- **打分**（与 reader JS 镜像同一规则）：空格分词 AND 语义；标题精确 8 / 包含 3 / 路径 2 / 摘要 1；top-K=20（portal 是 top5，通用阅读场景放宽）。
- **体积预算**：index ≤ 3MB/万页（portal 实测 4,022 页 1.27MB 同口径）。

---

## 4. 选型对比

| 方案 | 构建 | file:// | 3,400 页索引 | 依赖 | 判定 |
|---|---|---|---|---|---|
| **A′. vanilla JS reader + Go 单实现索引器（v0.3 选定）** | 秒级×1 | ✅ 双击 | **<0.3s** | **0 运行时**（单二进制） | 一次编译处处运行；embed 内嵌 reader=单二进制完整产品；v0.2 的 A/E 双实现方案被取代 |
| B. MkDocs / VitePress / Docusaurus | 分钟级 | 需 server | 慢 | 重 | 违背 G1/G3；mkdocs 全量构建 ai-guru 需分钟级 |
| C. React/Vue SPA | 构建链 | 需产物 | — | node 全家桶 | 过度设计；阅读器 UI 复杂度配不上框架收益 |
| D. File System Access API 目录即选即读 | **0** | 安全上下文行为各浏览器不一 | 前端全量扫描慢 | 0 | P3 彩蛋：作为「手边无 pvc 二进制」的兜底入口 |

**为何不是「直接用 portal」**：portal 与 ai-guru 的 frontmatter 约定、四面数据、mkdocs 口径强耦合；pvc-core 把「秒级索引 + file:// 阅读」这个被验证的内核抽出来做成通用框架，再以三源壳（§2.4）承载个人认知工作台，反过来也能服务其他仓库（如 ai-guru-console 的研究稿、其他项目文档）。

---

## 5. 与 ai-guru 的关系

- **单向抽取**：pvc-core 从 portal 抽取架构模式（script 注入 / shardSplit / 打分镜像 / golden 回归），不回灌、不共享代码——portal 继续服务 ai-guru 生产。
- **三个验收试点**（v0.4 接线定稿）：`ai-guru-database/wiki/`（学，G1 主场景）、`ai-guru-database/console/`（产，G4 结构化目录：五层 md 树 + 顶层专题 md 直读；`data/*.json` 的 dataset 面留 v2）、`ai-guru-database/wiki/20_论文精读/`（研，子目录源 + mermaid 最重章）。
- **不合并仓库**（培训业务方向的既定原则：体系仓库独立）。

---

## 6. 里程碑（v0.3 升级）

> 执行排布（P1–P8 阶段拆解、验收门禁、风险预案）见 [PLAN.md](PLAN.md)。

| 阶段 | 内容 | 验收 |
|---|---|---|
| **M0（已完成）** | repo + 设计定稿（v0.1→v0.4：Go 单实现 + Personal Vibe Cognition 三源定位） | 本文档 |
| **M1** | Go 索引器 `pvc build/bench`（NUL 守卫/确定性构建/增量缓存/倒排一级检索）+ reader 三视图键盘流 + **测试三件**（go test / golden 20 条 / Go↔JS 对拍） | ai-guru wiki 实测：全量 <300ms / 增量 <30ms / file:// 双击全流程 / 检索 p95 <10ms / 对拍逐位相等 |
| **M2** | 源注册表 + 产学研三标签切换（§2.4）+ **双轨内容模型**（html 源扫描/iframe 嵌入/全屏接管，§2.6）+ `pvc serve/open`（embed reader）+ goreleaser 三平台发布 + console 实测 + IndexedDB 缓存 + 超大页懒渲染 + 自托管狗粮 | 三源切换全流程（含跨源深链）/ console 五层树还原正确 / html 产物进树进搜索（iframe+接管双路径）/ 二次访问 0 IO / `go install` 可装可用 / CI 全绿 |
| **M3** | `pvc watch`（fsnotify）/ Web Worker 倒排（触发：50k 页）/ FSA 彩蛋 | 触发条件驱动 |

## 7. 待拍板（留用户决策）

1. **仓库可见性**：本次按 public 创建（框架定位利于开源）；要改 private 一条命令 `gh repo edit allengaller/pvc-core --visibility private`。
2. **阅读主题**：默认跟系统（深浅自适应）还是固定暗色（ai-guru 门户是暗色企业风）。
3. **分发通道**：GitHub Releases 预编译二进制为主、`go install` 为辅——是否再加 Homebrew tap（命令名定 `pvc`，与 Kubernetes PVC 缩写撞名风险接受）。
4. **产学研三源接线**：**已拍板（2026-11-29）**——产 = `ai-guru-database/console`、学 = `ai-guru-database/wiki`、研 = `ai-guru-database/wiki/20_论文精读`（子目录源）。

---

## 8. 性能工程（v0.2 补强）

原则：**极致 = 预算门禁 + 实测校准**，每个数字都进 CI/回归，不凭感觉优化。下表为估算，M1 建立基线后回填实测。

### 8.1 L1 构建层：Go 原生亚秒级（v0.3 定稿）

| 手段 | 说明 | 预期（3,400 页 / 20MB，估算） |
|---|---|---|
| goroutine 并行遍历+解析 | errgroup worker 池分片目录树，IO 并发吃满 | 全量 **<300ms** |
| bytes 级 frontmatter 提取 | 只解头部 4KB 定位 `---` 边界，全文零 decode（分片存原始 bytes） | 并入上项 |
| 紧凑 JSON 编码 | `encoding/json` + `SetEscapeHTML(false)`，一次 encode | 并入上项 |
| **增量构建** | `.pvc-cache.json`（mtime+size 指纹）只处理变更集 | 重构建 **<30ms** |
| **单实现纪律** | 协议（§3）+ golden fixture 即契约，**不留第二实现当"保险"**——契约用对拍测试锁死，比双实现的漂移风险更小 | — |

> v0.2 的「双实现契约」（Python 参考 ↔ Go 加速器）在 v0.3 被取代：Go 直接成为唯一实现。取舍：损失「单文件脚本可读可改」的 hackability，换来 **10× 性能、零运行时分发、单二进制产品形态**；协议冻结 + golden 对拍保证未来任何重写（含 Rust）有据可依。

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

| 指标 | v0.1（及格） | v0.3 Go 定稿目标 |
|---|---|---|
| 全量索引 3,400 页 | <3s | **<300ms** |
| 增量重索引 | 无 | **<30ms** |
| 检索 p95 | <20ms | **<10ms**（倒排一级 <2ms） |
| 首屏可交互 | ~1s | **<300ms** |
| 二次访问分片加载 | 每次全量 | **0**（IndexedDB 命中） |

---

## 9. 工程成熟度（v0.2 补强）

### 9.1 测试三件（M1 全部落地）

1. **go test 表驱动单元**：frontmatter 边界（无 FM/畸形 YAML/BOM）、分片切分（4MB 阈值/shardSplit 正确性）、增量指纹、NUL 隔离；`-race` 进 CI。
2. **golden 检索回归 20 条**：含 `expect_empty` 错误态——portal 成熟模式直接继承。
3. **Go↔JS 打分一致性自动对拍**（portal 从未自动化过的关键一步）：go test 调 `node:test` 跑 reader 同款打分函数，对拍同一 fixture 的 top-K，**必须逐位相等**——打分公式双端镜像历来靠人肉盯，这里变成 CI 断言。fixture 即契约的锚点。

### 9.2 CI 与发布纪律

- **GitHub Actions**：go test（`-race` / `-bench` 烟测）+ golangci-lint + 一致性对拍，go 1.22/1.23 × node 20 矩阵；构建冒烟用**确定性合成 fixture**（生成 3,500 文件，宽预算防 runner 抖动）。
- **确定性构建**：目录遍历排序、产物无随机时间戳（`--no-asOf`）、稳定分片名 → 产物可 diff、可入 git（portal 的 asOf 抖动问题在这根治）。
- **协议版本握手**：产物头 `__PVC_PROTOCOL__` + `contentHash`；reader 遇不认识版本 → 「数据由旧版索引器生成，请重跑 build」横幅，**拒绝静默错读**（portal 曾靠人肉记「改打分三处同步」）。
- 发布：**goreleaser** 一条命令三平台二进制 + checksums + semver tag；`go install github.com/allengaller/pvc-core/cmd/pvc@latest` 与 GitHub Releases 双通道。

### 9.3 健壮性（源自真实事故）

**NUL 守卫**（2026-11-25 ai-guru 事故的直接教训：某工具把 22 个 md 的行内代码就地吞成 NUL，静默进了构建链路）：索引器逐文件做 NUL 字节与 UTF-8 校验——腐蚀文件进**隔离清单**并告警，绝不写入产物；`--strict` 时退出 1 让 CI 拦截。顺带解决「编码不明的脏文件污染整个 shard」这类长尾。

### 9.4 可观测

- build 末尾输出统计表（文件数/字节/分片分布/最大 10 页/隔离清单），`--report json` 机器可读；
- reader 的 shard 缺失、协议不匹配、离线降级均有显式 UI 态（portal 的四态真实化传统）。
