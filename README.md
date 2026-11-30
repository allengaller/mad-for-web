# mad-for-web

> **MAD = My Apex Destination（我最终的目的地 / 我的巅峰归宿）**——通过 agent vibe 认知，学习知识，研究行业。
> 极速的本地 wiki 多源阅读框架：左侧「产 / 学 / 研」多源切换；秒级索引、毫秒级检索、双击即读。

**官网**：<https://allengaller.github.io/mad-for-web-site/> · **在线体验（Live Demo）**：<https://allengaller.github.io/mad-for-web/>

**形态**：`mad` 单一 Go 二进制（索引器 + 内嵌 vanilla JS reader，渲染用 vendored markdown-it），零运行时依赖、零构建链。**双轨内容**：md 客户端渲染（可直嵌 HTML/SVG/canvas），原生 HTML 页一等公民（原样服务 + iframe 嵌入/全屏接管）。**源接线全部在 `mad.json`**，随改随用。

## 快速开始

```bash
go install github.com/allengaller/mad-for-web/cmd/mad@latest

mad source add 学 ~/Documents/GitHub/allengaller/mad-ai/wiki   # 注册源（写 mad.json）
mad build        # 全量索引：本机 4 源 11,575 文件约 0.5s；零变更增量 <30ms
mad open         # build + serve + 打开浏览器（一条命令到可读）
```

| 命令 | 作用 |
|---|---|
| `mad config` | 打印生效配置（`./mad.json` → `~/.mad/config.json` → 内置默认） |
| `mad build [--strict] [--no-asOf] [--source k]` | 索引产物写 `mad-data/`；strict=隔离文件即失败，no-asOf=产物可 diff |
| `mad serve [--port 8765] [--strict]` | 内嵌 reader 零构建直读 + watch/SSE 热刷新；缺源默认警告跳过 |
| `mad open` | build + serve + 开浏览器 |
| `mad watch` | 后台增量巡检（2s 轮询，变更即重建） |
| `mad bench` | 合成语料构建/检索延迟基准（p50/p95/p99） |

**file:// 双击**：`mad build` 后双击 `mad-data/app/index.html`，无需任何服务。**在线 Demo**：<https://allengaller.github.io/mad-for-web/>（本仓 README/docs 自托管狗粮，main 推送自动更新）。

## 文档

| 文档 | 定位 |
|---|---|
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | 架构事实源：diagram 优先（构建流水线 / 协议握手 / 运行时 / 可靠性防线） |
| [docs/DESIGN.md](docs/DESIGN.md) | ADR 决策记录：定位目标、选型与否决、接线定稿、MDX 裁决 |
| [docs/PLAN.md](docs/PLAN.md) | 里程碑状态台账（已完成 / 部分 / 挂起） |
| [docs/TESTPLAN.md](docs/TESTPLAN.md) | 测试唯一事实源：分层、用例、基线、CI 门禁 |

License: MIT