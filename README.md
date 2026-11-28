# pvc-core

> **Personal Vibe Cognition** —— 通过 agent vibe 认知，学习知识，研究行业。
> 极速的本地 wiki 多源阅读框架：左侧「产 / 学 / 研」三个标签各挂一个 wiki repo，点击即切换；秒级索引、检索毫秒级、双击即读。

**形态**：`pvc` 单一 Go 二进制（索引器 + 内嵌 vanilla JS 阅读器，渲染用 vendored markdown-it），零运行时依赖。**双轨内容**：md 页客户端渲染（可直嵌 HTML/SVG/canvas），**原生 HTML 页一等公民**（原样服务 + iframe 嵌入/全屏接管）——高表现力产物与知识页同树同搜索。**源接线全部在配置文件里，随改随用**：`./pvc.json`（随库内置默认）→ `~/.pvc/config.json` → 改 root 即换任何源，标签语义由你定义。

**内置默认接线（2026-11-29 拍板）**：
- **产** → ai-guru-database/console（五层产业链拆解）
- **学** → [ai-guru-database/wiki](https://github.com/ai-guru-global/ai-guru-database)（3,400+ 页知识库）
- **研** → ai-guru-database/wiki/20_论文精读（论文精读章，子目录即源）

**状态**：🚧 设计定稿 v0.4（M0）——架构、多源模型、数据协议、性能预算见 [docs/DESIGN.md](docs/DESIGN.md)。M1（Go 索引器 + reader）进行前。

```bash
# 目标体验（M1/M2 后可用）
pvc source add 学 /path/to/ai-guru-database/wiki   # 注册源
pvc build                                          # 全量索引 <300ms
pvc open                                           # 三源工作台 → 浏览器
pvc serve /path/to/any-wiki                        # 零构建直读
```

License: MIT
