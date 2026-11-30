# mad-for-web 开发台账（PLAN）

> 定位：里程碑进度与证据台账。验收标准以 [TESTPLAN.md](TESTPLAN.md) 为唯一事实源；决策见 [DESIGN.md](DESIGN.md)；架构见 [ARCHITECTURE.md](ARCHITECTURE.md)。
> 更新：2026-11-30（v0.7）。

## 状态矩阵

| ID | 主题 | 状态 | 证据 |
|---|---|---|---|
| M0 | 设计定稿 | ✅ | DESIGN 变更记录（v0.1 → v0.6） |
| P1 | 骨架与协议冻结 | ✅ | `internal/protocol` 快照测试；`internal/config` 测试 |
| P2 | 索引器核心 | ✅ | `internal/indexer`；`mad build` 4 源 11,575 文件 ~0.5s（3.5k 文件基线 <300ms，2026-11-30 快照） |
| P3 | reader 最小可用 | ✅ | `web/`；e2e R-01…R-08、UI-*、键盘流 |
| P4 | 检索与对拍 | ✅ | `TestSearchContract` + `scripts/parity.mjs` + `golden_search.json` |
| P5 | CI 门禁 | ✅ | `ci.yml`：gofmt → vet → test -race；frontend；e2e 子集 |
| P6 | serve / open / embed | ✅ | `webfs.go`；`server_test`；e2e MODE-01 |
| P7 | 多源三标签 | ✅ | `sources.js`；e2e UI-03；`source add` / upsert |
| P8 | 打磨与发布 | ⚠️ 部分 | goreleaser / demo Pages / 协议横幅 / 自托管狗粮 ✅；IndexedDB、gzip/ETag、page 全屏 ⛔（见 backlog） |
| M3 | watch | ✅（轮询实现） | `watchLoop` 2s + SSE；e2e EDGE-06 |
| M4 | 稳定性与文档加固（v0.6） | ✅ | 原子写 / 孤儿清理 / 缺失源降级 / 握手补全 / 回归测试 / 文档重构（ARCHITECTURE 重写） |
| M5 | 源默认页 entry（v0.7 / 协议 v2） | ✅ | `config.Source.Entry` → `sources.js`；切源自落；e2e `SRC-01` |

## 挂起与未完成（v2 backlog）

- `content.html=page` 全屏模式（需协议扩展 `htmlMode`；当前仅 `iframe` / `off`）
- IndexedDB 分片缓存（二次访问 0 IO）
- gzip/ETag 预压缩
- `--safe` 消毒模式
- Web Worker 倒排（50k 页触发）
- 人工验收项：MODE-02 真实目录选择器；MODE-03 Pages 线上冒烟（push 后）

## 风险与预案

| 风险 | 触发 | 预案 |
|---|---|---|
| 全量索引 >300ms | 语料增长 | profile 遍历 vs JSON encode；先放宽预算再优化 |
| 倒排体积 >1MB | build 统计 | 降级 title-only bigram + path 词元 |
| file:// iframe 被拒 | 浏览器差异 | 新窗打开 + 显式标注（不静默失败） |
| 脏文件进链路 | 编码事故 | NUL/UTF-8 守卫 + 隔离清单 + `--strict` |
| 源路径失效 | 仓库重组 | serve 警告跳过（全缺报错）+ `--strict`；启动日志显式 |

## 纪律

- 每阶段一提交（pathspec 限定）；push 跑 CI；阶段验收不过不进下一阶段。
- bug 修复必须带回归用例号（见 TESTPLAN §3.1）。
- 原始 P1–P8 拆解（人日估算等）已退役，达成情况以上表为准。