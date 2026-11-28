// scripts/parity.mjs — Go↔JS 检索逐位对拍（node:test）。
// 用法: node scripts/parity.mjs <dataDir> <goldenSearch.json>
// 加载同一 fixture 构建产物（index.js/inverted.js），用 reader 同款逻辑
// 重算每条 golden 查询的 top-K，与 Go 参考实现落盘的期望逐位比较。
import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';

const require = createRequire(import.meta.url);
const dataDir = process.argv[2];
const goldenPath = process.argv[3];
if (!dataDir || !goldenPath) {
  console.error('用法: node scripts/parity.mjs <dataDir> <golden.json>');
  process.exit(2);
}

globalThis.window = {};
require(path.join(dataDir, 'index.js'));
require(path.join(dataDir, 'inverted.js'));
const index = globalThis.window.__PVC_INDEX__;
const inverted = globalThis.window.__PVC_INVERTED__;
if (!index || !inverted) {
  console.error('产物缺失：先运行 pvc build / fixture 构建');
  process.exit(2);
}
const golden = JSON.parse(readFileSync(goldenPath, 'utf8'));

// ---- reader 同款分词（Go Tokens 镜像） ----
function isCJK(ch) {
  return /[\u4e00-\u9fff\u3400-\u4dbf\u3040-\u30ff\uac00-\ud7af]/.test(ch);
}
function tokenize(s) {
  s = String(s || '').toLowerCase();
  const out = [];
  let latin = '';
  let cjk = [];
  const flushL = () => { if (latin) { out.push(latin); latin = ''; } };
  const flushC = () => {
    if (cjk.length === 1) out.push(cjk[0]);
    else for (let i = 0; i + 1 < cjk.length; i++) out.push(cjk[i] + cjk[i + 1]);
    cjk = [];
  };
  for (const ch of s) {
    if (/[a-z0-9]/.test(ch)) { flushC(); latin += ch; }
    else if (isCJK(ch)) { flushL(); cjk.push(ch); }
    else { flushL(); flushC(); }
  }
  flushL(); flushC();
  return out;
}

// ---- reader 同款打分（AND；t8/t3/p2/x1） ----
function score(rec, toks) {
  const t = (rec.t || '').toLowerCase();
  const p = (rec.p || '').toLowerCase();
  const x = (rec.x || '').toLowerCase();
  let s = 0;
  for (const k of toks) {
    if (t === k) s += 8;
    else if (t.includes(k)) s += 3;
    else if (p.includes(k)) s += 2;
    else if (x.includes(k)) s += 1;
    else return 0;
  }
  return s;
}

function intersect(lists) {
  let a = lists[0];
  for (let i = 1; i < lists.length; i++) {
    const b = lists[i];
    const out = [];
    let x = 0, y = 0;
    while (x < a.length && y < b.length) {
      if (a[x] === b[y]) { out.push(a[x]); x++; y++; }
      else if (a[x] < b[y]) x++;
      else y++;
    }
    a = out;
    if (!a.length) break;
  }
  return a;
}

// ---- reader 同款二级检索（倒排∩ + 线性补充 + 稳定排序） ----
function search(q, topK) {
  const recs = index.records;
  const toks = tokenize(q);
  if (!toks.length) return [];
  const hits = [];
  const seen = {};
  if (inverted) {
    const lists = [];
    let ok = true;
    for (const t of toks) {
      const l = inverted[t];
      if (!l || !l.length) { ok = false; break; }
      lists.push(l);
    }
    if (ok) {
      for (const idx of intersect(lists)) {
        const r = recs[idx];
        const sc = score(r, toks);
        hits.push({ r, s: sc > 0 ? sc : 0.5 });
        seen[r.p] = true;
      }
    }
  }
  if (hits.length < topK) {
    for (const r of recs) {
      if (seen[r.p]) continue;
      const s = score(r, toks);
      if (s > 0) hits.push({ r, s });
    }
  }
  hits.sort((a, b) => b.s - a.s); // 稳定排序（ES2019+）
  return hits.slice(0, topK).map(h => h.r.p);
}

for (const wq of golden.queries) {
  test(`parity: ${wq.q}`, () => {
    const got = search(wq.q, 20);
    assert.deepEqual(got, wq.top, `top-K 漂移（got ${got.length} 条）`);
  });
}
