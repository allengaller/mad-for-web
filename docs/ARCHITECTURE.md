# pvc-core 架构图

> 中文简称：pvc-core 架构图

> **一句话理解**: 一张 mermaid 全景——配置、Go 单二进制、数据层、reader 双轨与契约门禁五层的连线关系。

---

## 全景

```mermaid
flowchart TD
    subgraph CFG["配置层 · 单一事实源"]
        PJC["pvc.json<br/>产=console · 学=wiki · 研=wiki/20_论文精读<br/>查找顺序：./pvc.json → ~/.pvc → 内置默认"]
    end

    subgraph BIN["pvc 单二进制 · Go · 零运行时依赖"]
        PIPE["索引器管线<br/>①并行扫描 → ②frontmatter 4KB → ③NUL守卫<br/>→ ④双轨识别 k=md|page → ⑤bigram倒排 → ⑥分片 4MB+shardSplit"]
        SVC["服务面<br/>serve · open · bench · source add · watch"]
        EMB["go:embed reader"]
    end

    subgraph DATA["数据层 · pvc-data/（gitignore 可重建）"]
        SRCJ["sources.js<br/>源清单 + contentHash"]
        IDXJ["index.js ≤1.3MB<br/>闲时解析"]
        TREEJ["tree.js KB 级<br/>先渲染骨架"]
        SHD["shards/*.js ≤4MB<br/>懒加载 · 仅 md 轨"]
    end

    subgraph FE["reader 前台 · vanilla JS 无构建链"]
        TAB["产 / 学 / 研 三标签<br/>切源保持检索词 · #src= 深链"]
        VIEW["检索 / 树 / 阅读 三视图<br/>键盘流 · hash 路由"]
        TRK["A 轨 md → markdown-it 渲染（可直嵌 HTML）<br/>B 轨 html → 不渲染原样展示（iframe+接管）"]
    end

    subgraph GATE["契约与门禁 · 跨层锁死"]
        PROT["协议 __PVC_* · 版本握手 · contentHash"]
        GOLD["golden 20 · 含 expect_empty"]
        PAR["Go↔JS 对拍 · top-K 逐位相等"]
        CIC["CI · -race · 矩阵 · 冒烟预算"]
    end

    PJC -- "pvc build（无参=全量注册表）" --> PIPE
    PIPE --> SRCJ
    PIPE --> IDXJ
    PIPE --> TREEJ
    PIPE --> SHD
    DATA -- "script 注入（file:// 与 http 同机制）" --> TAB
    TAB --> VIEW
    VIEW --> TRK
    EMB -.-> FE
    SVC --- EMB
    PROT -.-> BIN
    PROT -.-> FE
    GOLD -.-> PAR
    PAR -.-> CIC
```

## 各层要点

| 层 | 关键约定 | 出处 |
|---|---|---|
| 配置层 | 源注册表单一事实源；`//` 注容错；`root` 支持任意 md/html 目录树 | DESIGN §2.4 |
| Go 二进制 | 六步管线全并行；增量 <30ms；确定性输出；脏文件隔离 | DESIGN §8.1 / §9.3 |
| 数据层 | sharded script 注入；`k` 区分双轨；html 不进 shard | DESIGN §3 |
| reader | 左顶三标签；A/B 轨渲染；IndexedDB 二次 0 IO；键盘流 | DESIGN §2.2 / §2.6 |
| 契约 | 协议版本握手；golden 与对拍锁死打分；CI 冒烟预算 | DESIGN §9 |

## 性能预算（M 系 Mac 实测待 P2 bench 回填）

全量索引 **<300ms**（极致 ~150ms）· 增量 **<30ms** · 检索 p95 **<10ms**（倒排一级 <2ms）· 首屏 **<300ms** · 单页渲染 **<10ms** · 二次访问 **0 IO**。

---

*Last updated: 2026-11-29*
