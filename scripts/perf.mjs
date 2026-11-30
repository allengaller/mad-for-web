// scripts/perf.mjs — PERF-01 真实语料检索延迟基线（TESTPLAN §4.4）。
// 加载真实 mad-data 源产物，用 reader 同款检索跑 golden 查询集（契约集，多为
// 真实语料上的 miss → 全量线性兜底 = 最坏路径）+ 真实命中查询 × N 迭代，
// 输出 p50/p95/p99；预算 p95 <10ms（PLAN P4），超预算退出 1。
// 用法: node scripts/perf.mjs [sourceKey=学] [iters=30]
import { createRequire } from 'node:module';
import { readFileSync, existsSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, '..');
const key = process.argv[2] || '学';
const iters = Math.max(1, +(process.argv[3] || 30));
const goldenPath = join(repo, 'internal', 'indexer', 'testdata', 'golden_search.json');
if (!existsSync(goldenPath)) { console.error('golden 缺失：先跑 go test ./internal/indexer'); process.exit(2); }
const golden = JSON.parse(readFileSync(goldenPath, 'utf8'));

globalThis.window = {};
const require = createRequire(import.meta.url);
require(join(repo, 'mad-data', key, 'index.js'));
require(join(repo, 'mad-data', key, 'inverted.js'));
const index = globalThis.window.__MAD_INDEX__;
const inverted = globalThis.window.__MAD_INVERTED__;
if (!index) { console.error(`产物缺失：先运行 mad build（${key}）`); process.exit(2); }

// ---- reader 同款分词/打分/二级检索（与 scripts/parity.mjs 同源镜像，改必同步） ----
function isCJK(ch) {
  return /[぀-ヿ㐀-䶿一-鿿가-힯]/.test(ch);
}
function tokenize(s) {
  s = String(s || '').toLowerCase();
  const out = [];
  let latin = '';
  const cjk = [];
  const flushL = () => { if (latin) { out.push(latin); latin = ''; } };
  const flushC = () => {
    if (cjk.length === 1) out.push(cjk[0]);
    else for (let i = 0; i + 1 < cjk.length; i++) out.push(cjk[i] + cjk[i + 1]);
    cjk.length = 0;
  };
  for (const ch of s) {
    if (/[a-z0-9]/.test(ch)) { flushC(); latin += ch; }
    else if (isCJK(ch)) { flushL(); cjk.push(ch); }
    else { flushL(); flushC(); }
  }
  flushL(); flushC();
  return out;
}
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
      for (const i of intersect(lists)) {
        const r = recs[i];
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
  hits.sort((a, b) => b.s - a.s);
  return hits.slice(0, topK);
}

// ---- 计时 ----
const queries = [
  ...golden.queries.map(wq => ({ q: wq.q, tag: 'golden' })),
  ...['目标检测', 'transformer', 'RAG 检索', '强化学习'].map(q => ({ q, tag: 'real' })),
];
const samples = { golden: [], real: [] };
for (let i = 0; i < iters; i++) {
  for (const wq of queries) {
    const t0 = process.hrtime.bigint();
    search(wq.q, 20);
    samples[wq.tag].push(Number(process.hrtime.bigint() - t0) / 1e6);
  }
}
function pct(arr, q) {
  const s = [...arr].sort((a, b) => a - b);
  return s[Math.min(s.length - 1, Math.floor(s.length * q))];
}
const all = [...samples.golden, ...samples.real];
const fmt = v => v.toFixed(3);
console.log(`PERF-01 源「${key}」：${index.count} 记录 · ${golden.queries.length} golden + 4 真实查询 × ${iters} 迭代 = ${all.length} 样本`);
for (const tag of ['golden', 'real']) {
  const a = samples[tag];
  console.log(`  ${tag.padEnd(7)} p50=${fmt(pct(a, 0.5))}ms · p95=${fmt(pct(a, 0.95))}ms · p99=${fmt(pct(a, 0.99))}ms`);
}
const p95 = pct(all, 0.95);
console.log(`  合计 p95=${fmt(p95)}ms（预算 <10ms）→ ${p95 < 10 ? 'PASS' : 'FAIL'}`);
process.exit(p95 < 10 ? 0 : 1);
