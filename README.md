# pvc-wiki

> 极速的本地 wiki 通用阅读框架：指向任何仓库的 Markdown 目录，秒级索引，双击即读。

**定位**：零依赖（Python stdlib 索引器 + vanilla JS 阅读器）、`file://` 双击可用、不绑定任何项目的 frontmatter 约定。原型场景是 3,400+ 页的 [ai-guru-database/wiki/](https://github.com/ai-guru-global/ai-guru-database) 知识库。

**状态**：🚧 设计定稿（M0）——架构、选型、数据协议见 [docs/DESIGN.md](docs/DESIGN.md)。M1 实现进行前。

```bash
# 目标体验（M1 后可用）
python3 pvc.py build /path/to/your-repo/wiki   # <3s 索引 → 自动打开阅读器
python3 pvc.py serve /path/to/your-repo/console # 零构建直读模式
```

License: MIT
