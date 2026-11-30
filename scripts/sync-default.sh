#!/usr/bin/env bash
# 同步内置默认配置：仓库 mad.json → internal/config/default_mad.json
# 纪律：mad.json 是用户配置，embed 的默认值必须与之一致（TestBundledDefaultMatchesRepo 断言）。
set -euo pipefail
cd "$(dirname "$0")/.."
cp mad.json internal/config/default_mad.json
echo "✓ 已同步 mad.json → internal/config/default_mad.json"