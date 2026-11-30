#!/usr/bin/env bash
# 回归单一入口：静态检查 + 竞态单测 + 语法检查 + e2e 子集。
# REAL=1 追加全量 e2e（真实语料，结构运行时发现）与真实语料 perf（需先 mad build）。
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== gofmt =="
out="$(gofmt -l .)"
if [ -n "$out" ]; then echo "gofmt 未通过:"; echo "$out"; exit 1; fi

echo "== go vet =="
go vet ./...

echo "== go test -race（-count=1 防缓存掩盖） =="
go test -count=1 -race ./...

echo "== reader / scripts 语法 =="
node --check web/app.js
for f in scripts/*.mjs; do node --check "$f"; done

echo "== e2e（fixture 子集，CI 同款） =="
MAD_E2E_SKIP_REAL=1 node scripts/e2e.mjs

if [ "${REAL:-0}" = "1" ]; then
  echo "== e2e（全量真实语料） =="
  node scripts/e2e.mjs
  echo "== perf（真实语料） =="
  node scripts/perf.mjs "${MAD_PERF_SRC:-学}" 30
fi

echo "✓ 回归通过"