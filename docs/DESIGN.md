# mad-for-web 设计与选型 v0.8

> v0.8（2026-12-09）：**阅读体验修订**——正文 17px/1.8、72ch 阅读列，标题/表格/代码/引用块重设；首页空态、阅读进度、文末上/下篇；Mermaid 改为 vendored 10.9.8 懒加载渲染（旧标签自动补引号），错误回退源码；reader/data/src 统一 `no-store` 防止升级后读旧壳。
> v0.7（2026-11-30）：**源默认页 entry（协议 v2，additive）**——`mad.json` 源可声明 `entry` 默认打开页，切换到该源自动打开（产 → `console/index.html`）；检索、章节与「返回结果」行为不变。
> v0.6（2026-11-30）：**稳定性与工程化加固**——原子写、孤儿分片清理、serve 缺失源降级（`--strict` 兜底）、watch 错误上浮、协议握手补全（sources/index 双重校验 + Go↔JS 常量对拍）；文档重构为「ARCH 图册 + 本文 ADR + PLAN 台账 + TESTPLAN 唯一测试源」。
> v0.5（2026-11-30）：**产品标识统一 pvc → mad**——MAD = My Apex Destination（我最终的目的地 / 我的巅峰归宿）；二进制 / 配置 / 数据目录 / 协议全局量（`__MAD_*`）全部更名；仓库更名 pvc-core → mad-for-web。
> v0.4.4（2026-11-29）：**MDX 评估留档并最终裁决不考虑**（ADR-05）——表现力结论、不采用的四代价、web components 轻量替代。
> v0.4.3（2026-11-29）：**双轨内容模型**（ADR-04）——原生 HTML 升为一等公民，md 直嵌 HTML 块放行。
> v0.4.2（2026-11-29）：**前台成熟度修订**（ADR-03）——md 渲染器自研→vendored markdown-it；检索库 MiniSearch 记为逃生舱。
> v0.4（2026-11-29）：**定位升级为产学研三源认知工作台**（ADR-07）；仓库更名 pvc-wiki → pvc-core。
> v0.3（2026-11-28）：**索引器定稿 Go 单实现**（ADR-06）。
> v0.2（2026-11-28）：性能工程、工程成熟度（已迁入 ARCHITECTURE / TESTPLAN）。

> **一句话理解**：My Apex Destination 的核心壳——左侧「产 / 学 / 研」三个标签各挂一个 wiki repo，秒级索引、双击即用、检索毫秒级。
> 本文是**决策记录（ADR）**：只记「选了什么、为什么、放弃了什么」。机制与数据流见 [ARCHITECTURE.md](ARCHITECTURE.md)；测试与基线见 [TESTPLAN.md](TESTPLAN.md)；进度见 [PLAN.md](PLAN.md)。

---

## 1. 定位与目标

**mad = My Apex Destination（我最终的目的地 / 我的巅峰归宿）**——通过 agent vibe 认知，学习知识，研究行业。mad-for-web 是这一定位的**核心壳**：通用阅读框架是内核，多源认知工作台是产品形态，两者共用同一套协议。

需求反推（2026-11-28）：

- **G1 极速打开**：指向本地 wiki 目录（当前实测 10,045 个 md，2026-11-30 快照），从敲命令到可读 **≤ 5 秒**。
- **G2 双击即用**：索引产物 + reader 在 `file://` 下完整可用（绕开 fetch/CORS）。
- **G3 通用**：不绑定特定 frontmatter 约定——`name_zh`/`tier` 等是可选增强，任何 Markdown 目录树都能开。
- **G4 结构化目录**：承载「层级目录 + 顶层专题」型内容根（五层产业链 md + `_topics.md` + 大事记）。
- **G5 阅读体验极速**：检索毫秒级、翻页无感、万页级库不卡。
- **G6 多源（v0.4）**：左侧多标签 = 多个可配置 wiki 源，点击即切换；标签语义由配置决定，框架不硬编码。

**非目标**：不做编辑器/写作流（Obsidian 已覆盖）；不做搜索引擎级召回（倒排一级 + top-K 截断）；不做多用户托管服务（Pages Demo 仅为自文档展示）；不做源内写入/同步（只读各 wiki repo）。

---

## 2. 决策索引（ADR）

| ID | 决策 | 版本 |
|---|---|---|
| ADR-01 | 单二进制：Go 索引器 + `go:embed` reader，零运行时依赖 | v0.1 |
| ADR-02 | 不预转 HTML：分片存原始 md，客户端渲染 | v0.1 |
| ADR-03 | 前台 vanilla JS + vendored markdown-it（否决框架与自研渲染器） | v0.4.2 |
| ADR-04 | 双轨内容：md 渲染轨 + 原生 HTML 原样服务轨 | v0.4.3 |
| ADR-05 | 不考虑 MDX；组件复用走 web components | v0.4.4 |
| ADR-06 | 索引器 Go 单实现（放弃 Python 双实现） | v0.3 |
| ADR-07 | 多源注册表 + 产学研三源接线定稿 | v0.4 |
| ADR-08 | watch 用 2s 轮询而非 fsnotify | M3 |
| ADR-09 | 协议 v2 + 双重握手（sources/index + 常量对拍） | v0.1 / v0.6 / v0.7 |
| ADR-10 | 稳定性防线：原子写 / 孤儿清理 / 缺失源降级 / watch 告警 | v0.6 |
| ADR-11 | Mermaid 懒加载渲染：vendored 10.9.8 + 旧标签兼容修复 | v0.8 |

### ADR-01 单二进制 + embed

**决策**：`mad` 一个静态 Go 二进制即完整产品——索引器、server、内嵌 reader（`go:embed web/`）。
**理由**：用户不需要 Python/Node；`GOOS/GOARCH` + goreleaser 一条命令三平台发布；单文件分发（`go install` / Releases 双通道）。
**后果**：reader 改动需重新编译二进制；换来部署与心智成本归零。

### ADR-02 不预转 HTML

**决策**：分片存**原始 md**，渲染在客户端按页进行。
**理由**：构建退化为「并行 IO + 头部 4KB frontmatter + 紧凑 JSON」；渲染延迟（<10ms）远低于预转带来的构建膨胀与产物体积。
**后果**：md 直嵌 HTML/SVG/canvas 依赖客户端 `html:true` 放行（见 ADR-04 安全姿态）。

### ADR-03 前台选型：vanilla JS + vendored markdown-it

**决策**：ES2020 无框架、无构建链；md 渲染用 **vendored markdown-it**（单文件 min.js，pin 版本 + sha256 校验，CI `shasum -c`）；手写设计令牌 CSS。
**理由（v0.4.2 成熟度修订）**：自研 200 行渲染器面对真实语料（嵌套列表/表格内行内码/转义）是最大短板；markdown-it 是唯一「构建为零」的合规选择。「零构建链」≠「零依赖」——vendor 是 Go `vendor/` 同款纪律。
**否决记录**：React/Vue（构建链 + 虚拟 DOM 无收益）、Svelte（编译步骤）、SSR/htmx（依赖服务端往返，违背 file://）、Web Components（抽象收益不成比例）、Tailwind/CSS-in-JS（构建链）、micromark（多包需打包）。检索库 MiniSearch/FlexSearch 记为**逃生舱**（需要前缀/模糊/同义词或 10k+ 页时评估）。
**分工边界**：Go = 真相层（扫描/倒排/分片/协议）；JS = 体验层（打分**逐位镜像** + 渲染 + 键盘流）；通信只有 script 注入一种机制（`window.__MAD_*`）。

### ADR-04 双轨内容模型

**行为约定（2026-11-29 用户原话）**：**识别到 md 文件就 md 解析，识别到 html 文件就直接展示 html。** iframe 隔离、全屏接管、配置项全部是这句话的工程保障。

| 轨道 | 内容 | 渲染 | 表现力 | 适用 |
|---|---|---|---|---|
| A：md 页 | `*.md` | markdown-it + raw HTML 块直嵌 | 高（可嵌 style/svg/canvas/script） | 知识页/笔记/题库 |
| B：原生 HTML 页 | `*.html` | **不渲染，原样服务**：iframe 嵌入 + 全屏接管 + 新窗 | 满格 | 设计页/可视化/幻灯 |

- **索引**：B 轨同样入索引（title/h1/meta description），记录带 `k:"page"`；**html 不进 shard**（原样服务）。
- **file:// 兜底**：浏览器拒绝 file→file iframe 时自动降级「新窗打开」并显式标注，不静默失败。
- **canvas 定位**：优先级 SVG > ECharts/D3（CDN 渐进增强）> canvas；canvas 只在动画/像素级交互时必要。
- **安全姿态**：本地个人工具、内容自产 → `html:true` + `allowScripts:true` 默认放行；`--safe` 消毒模式列入 v2 backlog（未实现，不宣称）。
- **配置**：`content.html = "iframe" | "off"`；`page` 全屏模式列入 v2 backlog（需协议扩展 `htmlMode`）。

### ADR-05 MDX：不考虑（终审）

- **表现力对比**：MDX 的独有优势只有「参数化组件复用」；表现力上限被 B 轨原生 HTML 反超。
- **四个不采用代价**：①React/JSX 运行时进 reader（推翻 vanilla 壳）；②运行时编译 ~200KB+ 或回到构建链（两头撞红线）；③内容锁工具链，违反源文件可移植；④与「完整 HTML 工件」的产出形态错位。
- **轻量替代**：web components（`<mad-chart data="…">`）——~90% 组件复用收益、0% 工具链成本，随 vanilla 壳 embed。
- **最终裁决（2026-11-29 用户确认）**：不考虑 MDX，无重评条件。

### ADR-06 索引器 Go 单实现

**决策**：v0.3 起 Go 为唯一实现，删除 Python 参考实现的双实现方案。
**理由**：goroutine 并行遍历解析；10× 性能、零运行时分发、单二进制形态；协议 + golden fixture 即契约，「单实现 + 对拍测试」比双实现漂移风险更小。
**后果**：损失单文件脚本的 hackability；未来任何重写（含 Rust）以协议与对拍为据。

### ADR-07 多源注册表与产学研接线

**决策**：`mad.json` 为源注册表单一事实源；reader 多标签渲染自注册表。

```jsonc
// mad.json（节选）
{
  "protocol": 1,
  "active": "学",
  "sources": [
    { "key": "产", "name": "产业", "root": "~/Documents/GitHub/allengaller/mad-ai/console", "entry": "console/index.html" },
    { "key": "学", "name": "学习", "root": "~/Documents/GitHub/allengaller/mad-ai/wiki" },
    { "key": "研", "name": "研究", "root": "~/Documents/GitHub/allengaller/mad-ai/wiki/20_论文精读" },
    { "key": "禅", "name": "禅修", "root": "~/Documents/GitHub/zenx-global/zenx-database/content" }
  ],
  "build": { "outDir": "mad-data", "shardMaxBytes": 4194304, "excludeDirs": [".git", ".obsidian", "node_modules", "mad-data"] }
}
```

- **查找顺序**：`./mad.json` → `~/.mad/config.json` → 内置默认（随库 mad.json）；`source add` 写回当前生效文件。
- **配置规范**：`root` 支持 `~` 与绝对路径，指向任意 md 目录树；支持 `//` 行注释；`excludeDirs` 全局可配。
- **源默认页（v0.7）**：源可选声明 `entry`（源内相对路径，须在索引内）；切换到该源自动打开默认页；「返回结果」回列表，检索/章节视图不受影响；无 `entry` 的源行为不变。
- **接线定稿（2026-11-29 用户拍板）**：产 → `mad-ai/console`；学 → `mad-ai/wiki`；研 → `mad-ai/wiki/20_论文精读`（子目录源，验证「源根 = 任意目录树」）。
- **v0.6 补充**：serve 启动时 `active` 指向失效源会自动回退首个存活源；缺失源默认跳过（ADR-10）。
- **检索范围**：v1 = 按 active 源检索（切源保持检索词）；全源聚合检索列入 v2 backlog（倒排天然支持 merge）。

### ADR-08 watch：2s 轮询而非 fsnotify

**决策**：watch 用 2s 轮询 + contentHash 对比 + SSE 推送。
**理由**：零依赖红线内 fsnotify 需要平台事件库；轮询实现简单、跨平台一致，2s 对个人 wiki 场景足够。
**后果**：变更感知延迟 ≤2s（预算断言 ≤6s）；v0.6 起构建错误按源去重上浮 stderr、恢复时提示，轮询不因单源故障中断。

### ADR-09 协议 v2 与双重握手

**决策**：产物以 script 全局量注入，协议版本写入 `sources.js` 与各源 `index.js`；reader 双重校验。

| 全局量 | 内容 |
|---|---|
| `__MAD_SOURCES__` | `{protocol, active, sources:[{key,name,count,root,asOf,contentHash,entry?}]}` |
| `__MAD_INDEX__` | `{protocol, asOf, count, contentHash, shardSplit, records:[{t,p,s,d,x,k?}]}` |
| `__MAD_TREE__` | `{chapters:[{n,c,p}]}` |
| `__MAD_INVERTED__` | `{token: [postings]}` |
| `__MAD_SHARDS__[key]` | `{相对路径: 原始 md}`（懒加载；html 不进 shard） |

- **握手**：`sources.protocol` 或 `index.protocol` ≠ reader `PROTOCOL` → 顶部 banner（role=alert）+ 拒绝渲染；切到合法源撤横幅。
- **v0.7 协议 v2（additive）**：sources 条目新增可选 `entry`（源默认页）；Go/JS 常量同步升 2，旧产物由双重握手拦截并提示重跑 build。
- **常量同步**：Go `protocol.Version` 与 `web/app.js` `PROTOCOL` 由 `TestReaderProtocolConstantInSync` 交叉断言。
- **分片规则**：顶层目录 1 shard；序列化 >4MB 的章按二级目录再分，切分名单进 `index.shardSplit`。
- **打分**：空格分词 AND；标题精确 8 / 包含 3 / 路径 2 / 摘要 1；topK=20；Go↔JS 逐位对拍（`scripts/parity.mjs`）。

### ADR-10 稳定性防线（v0.6）

**触发事故**：①协议全局量改名（`__PVC_*`→`__MAD_*`）后增量缓存未失效 → 分片“跳写”保留旧协议，reader 报「分片未加载」；②上游仓库重组（`ai-guru-database`→`mad-ai`）后源路径失效 → `mad serve` 整体启动失败；③watch 构建错误静默吞掉。

**决策与后果**：

| 防线 | 决策 | 后果 |
|---|---|---|
| 缓存版本 | `cacheVersion` 升 v2；产物格式/协议变化必须 +1 | 升级即全量重写，慢一次换正确 |
| 原子写 | 所有产物与缓存 temp+rename（Windows Remove 重试） | 无半写产物；崩溃/被杀不留坏文件 |
| 孤儿清理 | build 慢路径对 `pages/` 做差集删除，`shardsRemoved` 计数 | 陈旧分片不再残留；只动构建专属目录 |
| 缺失源降级 | serve 默认警告跳过（全缺才报错）；`--strict` fail-fast；显式 `--source` 缺失仍报错 | 单源失效不拖垮服务；配置错误可用 `--strict` 在 CI 暴露；`mad build` 保持 fail-fast |
| watch 告警 | 错误按源去重上浮 stderr，恢复时提示 | 轮询不中断、日志不刷屏 |

每条防线均有回归测试（映射见 TESTPLAN §2.3）。

### ADR-11 Mermaid 懒加载渲染（v0.8）

**背景**：语料约 2,900 页含 Mermaid（wiki 1,572 / industry 1,174 / research 89 / book 59 / career 40），此前 reader 将图以源码块裸露，图示无法阅读。

**决策**：页面出现 ```mermaid 代码块时才注入 `vendor/mermaid.min.js`（10.9.8，MIT，sha256 pin），渲染为 SVG 嵌入阅读列；失败保留源码并给出提示。
- **按需加载**：无图页面零成本，`file://` 与离线均可渲染。
- **兼容修复**：旧式 flowchart 标签中未加引号的 `()`/`{}` 由 reader 保守补引号（仅当标签含这些字符且非其他形状语法），不改变节点与形状语义；仍解析失败则回退源码。
- **失败清理**：mermaid 渲染失败会注入报错图节点，reader 在回退时一并移除。
- **缓存**：serve 对 reader 资产、`/data/`、`/src/` 统一 `Cache-Control: no-store`——升级二进制或 watch 重建后浏览器不会读旧壳/旧数据。

**后果**：vendor +3.3MB（仅在含图页面加载）；`mad build` 的 `copyReader` 将 vendor 一并写入 `mad-data/app/`，双击产物同样可用。

---

## 3. 选型对比（为什么自建）

| 方案 | 构建 | file:// | 索引速度 | 依赖 | 判定 |
|---|---|---|---|---|---|
| **A′. vanilla JS reader + Go 索引器（选定）** | 秒级×1 | ✅ 双击 | **<0.3s** | 0 运行时 | 单二进制完整产品 |
| B. MkDocs / VitePress / Docusaurus | 分钟级 | 需 server | 慢 | 重 | 违背 G1/G3 |
| C. React/Vue SPA | 构建链 | 需产物 | — | node 全家桶 | 过度设计 |
| D. File System Access API | 0 | 浏览器行为不一 | 全量扫描慢 | 0 | 彩蛋级兜底（已落地 FSA 假句柄路径） |

**为何不是直接用 portal**：portal 与 ai-guru 的 frontmatter/四面数据/mkdocs 口径强耦合；本项目只抽取「秒级索引 + file:// 阅读」内核，做成通用框架 + 多源壳。

---

## 4. 与 ai-guru 的关系

- **单向抽取**：架构模式（script 注入 / shardSplit / 打分镜像 / golden 回归）来自 portal，不回灌、不共享代码。
- **验收试点（v0.4 接线定稿）**：`mad-ai/wiki`（学，G1 主场景）、`mad-ai/console`（产，G4 结构化目录）、`mad-ai/wiki/20_论文精读`（研，子目录源 + mermaid 最重章）。
- **不合并仓库**（培训业务方向的既定原则：体系仓库独立）。

---

## 5. 待拍板与 v2 backlog

**待拍板**：
1. 仓库可见性：当前 public；如需 private：`gh repo edit allengaller/mad-for-web --visibility private`。
2. 阅读主题：默认跟随系统（深浅自适应）还是固定暗色。
3. 分发通道：Releases + `go install` 已定；是否加 Homebrew tap（命令名 `mad` 的撞名风险需接受）。

**v2 backlog（未实现，不宣称）**：`content.html=page` 全屏模式（协议需 `htmlMode` 扩展）、IndexedDB 分片缓存（二次访问 0 IO）、gzip/ETag 预压缩、`--safe` 消毒模式、Web Worker 倒排（50k 页触发）、全源聚合检索。