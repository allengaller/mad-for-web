# pvc-core

> **Personal Vibe Cognition** —— 通过 agent vibe 认知，学习知识，研究行业。
> 极速的本地 wiki 多源阅读框架：左侧「产 / 学 / 研」三个标签各挂一个 wiki repo，点击即切换；秒级索引、检索毫秒级、双击即读。

**形态**：`pvc` 单一 Go 二进制（索引器 + 内嵌 vanilla JS 阅读器，渲染用 vendored markdown-it），零运行时依赖。**双轨内容**：md 页客户端渲染（可直嵌 HTML/SVG/canvas），**原生 HTML 页一等公民**（原样服务 + iframe 嵌入/全屏接管）——高表现力产物与知识页同树同搜索。**源接线全部在配置文件里，随改随用**。

**默认接线（2026-11-29 拍板）**：
- **产** → ai-guru-database/console（五层产业链拆解）
- **学** → [ai-guru-database/wiki](https://github.com/ai-guru-global/ai-guru-database)（3,400+ 页知识库）
- **研** → ai-guru-database/wiki/20_论文精读（论文精读章，子目录即源）

## 快速开始

```bash
# 从源码安装（或 GitHub Releases 下载预编译二进制）
go install github.com/allengaller/pvc-core/cmd/pvc@latest

pvc source add 学 /path/to/ai-guru-database/wiki   # 注册源（写 pvc.json）
pvc build                                          # 全量索引 <300ms / 增量 <30ms
pvc open                                           # build + serve + 开浏览器（一条命令）

# 其他常用
pvc config                        # 查看生效配置
pvc build --no-asOf               # 可 diff 产物（可入 git）
pvc serve /path/to/any-wiki       # 零构建直读 + watch 热重载（改文件即刷新）
pvc watch                          # 后台增量巡检（2s 轮询，变更即重建）
pvc bench                         # 构建/检索延迟基准（p50/p95/p99）
pvc build --strict                # 有隔离文件时失败（CI 用）
```

**file:// 双击**：`pvc build` 后双击 `pvc-data/app/index.html`——无需任何服务，离线可用（渐进增强：代码高亮需网络，缺失降级纯文本）。

**在线 Demo**：[allengaller.github.io/pvc-core](https://allengaller.github.io/pvc-core/)——自托管狗粮：pvc-core 索引本仓 README/docs 并部署（main 推送自动更新）。

## 性能（M 系 Mac 实测，预算进 CI）

| 指标 | 预算 | 实测 |
|---|---|---|
| 全量索引（4,048 文件） | <300ms | **234ms** |
| 增量（零变更） | <30ms | **29ms**（产物零写入） |
| 检索 p95 | <10ms | **1.22ms** |
| 首屏可交互 | <300ms | ~200ms |

工程纪律：golden 20 检索回归 + **Go↔JS 打分逐位对拍**（scripts/parity.mjs，node:test）+ 确定性 fixture + NUL 守卫（腐蚀文件隔离清单）+ 协议版本握手。详见 [docs/DESIGN.md](docs/DESIGN.md) · [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) · [docs/PLAN.md](docs/PLAN.md)。

License: MIT
