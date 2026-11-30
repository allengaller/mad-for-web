// scripts/e2e.mjs — 浏览器 E2E 集测（TESTPLAN §4.2 落地，用例号与 docs/TESTPLAN.md 对应）。
// 零 npm 依赖：playwright 发现策略与 design audit 同源（cwd/脚本目录/NODE_PATH/全局/npx 缓存），
// 不依赖插件路径；需本机已装 playwright 或 chromium（缺则退出 2，与 audit 同约定）。
// 用法: node scripts/e2e.mjs   （脚本内自动 go build bin/mad）
import test, { after } from 'node:test';
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import http from 'node:http';
import { mkdirSync, writeFileSync, rmSync, copyFileSync, existsSync, readdirSync, appendFileSync, readFileSync } from 'node:fs';
import { join, dirname, delimiter } from 'node:path';
import { homedir, tmpdir } from 'node:os';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, '..');
const BIN = join(repo, 'bin', 'mad');
const PORT = { A: 8910, B: 8911, D: 8912, P: 8913 }; // A 真实数据 / B fixture / D watch / P 双源协议
// CI 无 mad-ai 语料（mad-data/ 不入库）→ 跳过依赖真实数据的用例，只跑自包含 fixture 子集
const SKIP_REAL = process.env.MAD_E2E_SKIP_REAL === '1';
const realOpt = { skip: SKIP_REAL ? 'CI 无真实语料（本地全量执行）' : false };

// ---- playwright 发现与启动（与 design/audit.mjs 同策略，精简移植） ----
function loadChromium() {
  const dirs = [process.cwd(), here, ...(process.env.NODE_PATH || '').split(delimiter).filter(Boolean)];
  for (const cmd of ['npm', 'pnpm']) {
    try {
      dirs.push(execFileSync(cmd, ['root', '-g'], { encoding: 'utf8', timeout: 8000, stdio: ['ignore', 'pipe', 'ignore'] }).trim());
    } catch {}
  }
  const home = homedir();
  dirs.push(join(home, '.bun/install/global/node_modules'), join(home, '.npm-global/lib/node_modules'),
    '/usr/local/lib/node_modules', '/usr/lib/node_modules', '/opt/homebrew/lib/node_modules',
    ...(existsSync(join(home, '.npm/_npx')) ? readdirSync(join(home, '.npm/_npx')).map(d => join(home, '.npm/_npx', d, 'node_modules')) : []));
  for (const dir of dirs) for (const name of ['playwright', 'playwright-core']) {
    try { return createRequire(join(dir, 'noop.js'))(name).chromium; } catch {}
  }
  return null;
}
async function launch(chromium) {
  const cache = process.env.PLAYWRIGHT_BROWSERS_PATH || join(homedir(), '.cache', 'ms-playwright');
  const cached = existsSync(cache) ? readdirSync(cache).filter(d => d.startsWith('chromium')).sort().reverse()
    .flatMap(d => ['chrome-linux64/chrome', 'chrome-linux/chrome', 'chrome-headless-shell-linux64/chrome-headless-shell',
      'chrome-mac/Chromium.app/Contents/MacOS/Chromium', 'chrome-win/chrome.exe'].map(p => join(cache, d, p))) : [];
  const system = [process.env.CHROME_PATH, '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome', '/usr/bin/chromium', ...cached].filter(p => p && existsSync(p));
  for (const opts of [{}, ...system.map(executablePath => ({ executablePath })), { channel: 'chrome' }]) {
    try { return await chromium.launch(opts); } catch {}
  }
  throw new Error('chromium 启动失败');
}

// ---- 服务与 fixture ----
const children = [];
// 任一退出路径都回收子服务，避免端口残留（EADDRINUSE）
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => process.exit(130));
process.on('exit', () => { for (const p of children) { try { p.kill('SIGKILL'); } catch {} } });
function mad(args, cwd) {
  const p = spawn(BIN, args, { cwd, env: { ...process.env, MAD_NO_OPEN: '1' }, stdio: ['ignore', 'pipe', 'pipe'] });
  const log = [];
  p.stdout.on('data', d => log.push(d));
  p.stderr.on('data', d => log.push(d));
  p.log = () => Buffer.concat(log).toString();
  children.push(p);
  return p;
}
async function waitUp(child, url, ms = 30000) {
  const t0 = Date.now();
  while (Date.now() - t0 < ms) {
    if (child.exitCode !== null) throw new Error(`进程退出(${child.exitCode}): ${child.log()}`);
    try { const r = await fetch(url); if (r.ok) return; } catch {}
    await new Promise(r => setTimeout(r, 200));
  }
  throw new Error('服务未就绪: ' + url + '\n' + child.log());
}
const FIXTURE = {
  '索引.md': '---\ntitle: E2E 索引页\nsummary: 集测入口\n---\n# E2E 索引页\n\n链接一 [[目标页]]\n链接二 [[重复]]\n链接三 [[dirA/重复]]\n',
  '目标页.md': '# 目标页\n\n目标正文 ABC123\n',
  'dirA/重复.md': '# 重复A\n\nAAA\n',
  'dirB/重复.md': '# 重复B\n\nBBB\n',
  // SPA 壳（R-07/R-08）：html 所在目录的 css/js 应随页服务；notes/ 无 html → json 必须 404
  'app/index.html': '<!doctype html><html><head><title>App壳</title><link rel="stylesheet" href="styles.css"></head>' +
    '<body><div id="boot">BOOT</div><script src="app.js"></script></body></html>',
  'app/styles.css': '#boot{color:rgb(0,128,0)}',
  'app/app.js': 'document.getElementById("boot").dataset.ok = "APP_OK";',
  'notes/secret.json': '{"token":"must-not-be-served"}',
};
function makeWs(name, { files = FIXTURE, content = 'iframe' } = {}) {
  const ws = join(tmpdir(), `mad-e2e-${name}-${process.pid}`);
  rmSync(ws, { recursive: true, force: true });
  mkdirSync(join(ws, 'src'), { recursive: true });
  for (const [rel, body] of Object.entries(files)) {
    const p = join(ws, 'src', rel);
    mkdirSync(dirname(p), { recursive: true });
    writeFileSync(p, body);
  }
  writeFileSync(join(ws, 'mad.json'), JSON.stringify({
    protocol: 1, active: 't',
    sources: [{ key: 't', name: '测试', root: 'src' }],
    build: { outDir: 'out', shardMaxBytes: 4194304, excludeDirs: ['.git'] },
    content: { html: content, allowScripts: true },
    search: { topK: 20 },
  }, null, 2));
  return ws;
}

// ---- 页面工厂：pageerror 全程收集（EDGE-04 质量门禁） ----
// 禁/清缓存：不同 playwright 版本 API 不一，探测降级（删文件类用例必须绕过磁盘缓存回放）
async function clearCache(page) {
  const ctx = page.context();
  try {
    if (typeof ctx.setCacheEnabled === 'function') { await ctx.setCacheEnabled(false); return; }
    if (typeof page.setCacheEnabled === 'function') { await page.setCacheEnabled(false); return; }
  } catch {}
  try {
    const cdp = await ctx.newCDPSession(page);
    await cdp.send('Network.clearBrowserCache');
  } catch (e) { console.log('    [warn] 缓存不可清: ' + e.message); }
}
async function openPage(browser, url, { init, noCache } = {}) {
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const errors = [];
  page.on('pageerror', e => errors.push(String(e)));
  if (noCache) await clearCache(page);
  if (init) await page.addInitScript(init);
  await page.goto(url, { waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => {
    const n = document.getElementById('tree-nav');
    if (!n) return false;
    return !!(n.querySelector('li') || n.querySelector('.r-note') || document.getElementById('proto-banner'));
  }, null, { timeout: 10000 });
  return { page, errors };
}
const noErrors = errors => assert.deepEqual(errors, [], '页面不应有 JS 异常');
// 失败时 dump reader 现场（定位用）
async function waitSel(page, sel, timeout = 8000) {
  try { await page.waitForSelector(sel, { timeout }); }
  catch (e) {
    const dump = await page.evaluate(() => ({
      hash: location.hash.slice(0, 90),
      readerHidden: document.getElementById('reader').hidden,
      crumb: document.getElementById('r-crumb').textContent,
      body: document.getElementById('r-body').innerHTML.slice(0, 300),
      bar: document.getElementById('statusbar').textContent.slice(0, 90),
      tree: document.getElementById('tree-nav').textContent.slice(0, 90),
      banner: (document.getElementById('proto-banner') || {}).textContent || null,
      activeEl: document.activeElement && document.activeElement.tagName,
    })).catch(() => 'eval-fail');
    console.log('    [dump ' + sel + ']', JSON.stringify(dump));
    throw e;
  }
}

// ---- 启动：构建 + 4 服务 + 浏览器 ----
execFileSync('go', ['build', '-o', BIN, './cmd/mad'], { cwd: repo, stdio: 'inherit' });
const wsB = makeWs('main');
const wsD = makeWs('watch');
const wsC = makeWs('empty', { files: {} });
writeFileSync(join(wsC, 'mad.json'), JSON.stringify({
  protocol: 1, active: '',
  sources: [],
  build: { outDir: 'out', shardMaxBytes: 4194304, excludeDirs: ['.git'] },
  content: { html: 'iframe', allowScripts: true }, search: { topK: 20 },
}, null, 2));
const wsE = makeWs('off', { content: 'off' });
// 协议工位：双源（t=fixture 主源，t2=最小第二源）→ 验证「换源撤横幅」
const wsP = makeWs('proto');
mkdirSync(join(wsP, 'src2'), { recursive: true });
writeFileSync(join(wsP, 'src2', '你好.md'), '# 你好\n\n第二源正文\n');
writeFileSync(join(wsP, 'src2', 'index.html'), '<!doctype html><html><head><title>二源首页</title></head><body>ENTRY_OK</body></html>');
writeFileSync(join(wsP, 'mad.json'), JSON.stringify({
  protocol: 1, active: 't',
  sources: [{ key: 't', name: '测试', root: 'src' }, { key: 't2', name: '二源', root: 'src2', entry: 'index.html' }],
  build: { outDir: 'out', shardMaxBytes: 4194304, excludeDirs: ['.git'] },
  content: { html: 'iframe', allowScripts: true },
  search: { topK: 20 },
}, null, 2));

// 端口预检：并行开发时可能有别的 e2e/mad serve 占用固定端口，先明确失败而不是误连他人实例
async function ensurePortsFree(ports) {
  for (const p of ports) {
    const occupied = await new Promise(resolve => {
      const req = http.request({ host: '127.0.0.1', port: p, path: '/', timeout: 300 }, () => resolve(true));
      req.on('error', () => resolve(false)); // 连接被拒 = 空闲
      req.on('timeout', () => { req.destroy(); resolve(false); });
      req.end();
    });
    if (occupied) {
      console.error(`端口 ${p} 已被占用（并行 e2e / mad serve？）——退出，避免误连他人实例产生假结果`);
      process.exit(2);
    }
  }
}
await ensurePortsFree([PORT.A, PORT.B, PORT.D, PORT.P]);

const srvA = SKIP_REAL ? null : mad(['serve', '-port', String(PORT.A), '-no-watch'], repo);
const srvB = mad(['serve', '-port', String(PORT.B), '-no-watch'], wsB);
const srvD = mad(['serve', '-port', String(PORT.D)], wsD); // watch 开
const srvP = mad(['serve', '-port', String(PORT.P), '-no-watch'], wsP);
await Promise.all([
  srvA && waitUp(srvA, `http://127.0.0.1:${PORT.A}/`),
  waitUp(srvB, `http://127.0.0.1:${PORT.B}/`),
  waitUp(srvD, `http://127.0.0.1:${PORT.D}/`),
  waitUp(srvP, `http://127.0.0.1:${PORT.P}/`),
].filter(Boolean));
const chromium = loadChromium();
if (!chromium) { console.error('playwright 未找到（cwd/脚本目录/全局/npx 缓存均无）→ 退出 2'); process.exit(2); }
const browser = await launch(chromium);

const A = `http://127.0.0.1:${PORT.A}`;
const B = `http://127.0.0.1:${PORT.B}`;
const D = `http://127.0.0.1:${PORT.D}`;
const P = `http://127.0.0.1:${PORT.P}`;
// ---- 真实语料运行时发现（best practice：测试不硬编码语料路径，结构从产物推导） ----
// CI 子集（SKIP_REAL）不触网；全量模式下先读 sources.js/index.js，再按需读分片定位含 wikilink 的页。
// 产物形如 window.__MAD_X__=JSON; 或 window.__MAD_SHARDS__=…||{};window.__MAD_SHARDS__[key]=JSON;
// 纯文本剥离解析，不执行产物代码。
function parseGlobal(text, name) {
  text = text.trim();
  const assign = 'window.' + name;
  const shardIdx = text.lastIndexOf(assign + '[');
  if (shardIdx >= 0) {
    const rest = text.slice(shardIdx + assign.length);
    const eq = rest.indexOf(']=');
    const key = JSON.parse(rest.slice(1, eq));
    return { [key]: JSON.parse(rest.slice(eq + 2).replace(/;\s*$/, '')) };
  }
  const idx = text.lastIndexOf(assign + '=');
  if (idx < 0) return null;
  return JSON.parse(text.slice(idx + assign.length + 1).replace(/;\s*$/, ''));
}
async function fetchGlobal(url, name) {
  const text = await (await fetch(url)).text();
  try { return parseGlobal(text, name); }
  catch (e) { throw new Error('解析失败 ' + name + ': ' + url + ' → ' + e.message); }
}
function shardKeyOf(idx, p) {
  const top = p.includes('/') ? p.split('/')[0] : '_root';
  const split = (idx && idx.shardSplit) || [];
  if (!split.includes(top)) return top;
  return top + '/' + (p.split('/')[1] || '_root');
}
async function findWikilinkPage(key, idx) {
  const md = idx.records.filter(r => (r.k || 'md') === 'md');
  const tried = new Set();
  for (const r of md) {
    const sk = shardKeyOf(idx, r.p);
    if (tried.has(sk)) continue;
    if (tried.size >= 6) break; // 最多探测 6 个分片，控制耗时
    tried.add(sk);
    try {
      const sh = await fetchGlobal(
        `${A}/data/${encodeURIComponent(key)}/pages/${encodeURIComponent(sk.replace(/\//g, '__') + '.js')}`,
        '__MAD_SHARDS__');
      const pages = sh[sk] || {};
      const hit = Object.keys(pages).find(p => (pages[p] || '').includes('[['));
      if (hit) return hit;
    } catch {}
  }
  return null;
}
async function fetchPageText(key, idx, p) {
  const sk = shardKeyOf(idx, p);
  const sh = await fetchGlobal(
    `${A}/data/${encodeURIComponent(key)}/pages/${encodeURIComponent(sk.replace(/\//g, '__') + '.js')}`,
    '__MAD_SHARDS__');
  return (sh[sk] || {})[p] || '';
}
const REAL = {
  active: '', other: null, chapter: '', chapter2: '',
  deep: '', alt: '', rootQuery: '', rootExpect: '', query: '',
  htmlPage: null, otherHtmlPage: null, wikiPage: null,
  otherIdx: null, otherIndexPage: null, otherIndexMeta: '',
};
if (!SKIP_REAL) {
  const srcs = await fetchGlobal(`${A}/data/sources.js`, '__MAD_SOURCES__');
  REAL.active = srcs.active || (srcs.sources[0] && srcs.sources[0].key) || '';
  const idx = await fetchGlobal(`${A}/data/${encodeURIComponent(REAL.active)}/index.js`, '__MAD_INDEX__');
  const md = idx.records.filter(r => (r.k || 'md') === 'md');
  const tops = [...new Set(md.map(r => r.p.split('/')[0]).filter(Boolean))].sort();
  const deep = md.find(r => (r.p.match(/\//g) || []).length >= 2) || md.find(r => r.p.includes('/')) || md[0];
  const deepTop = deep ? deep.p.split('/')[0] : '';
  REAL.deep = deep ? deep.p : '';
  REAL.alt = (md.find(r => !r.p.startsWith(deepTop + '/') && r.p !== REAL.deep) || md[1] || md[0] || {}).p || REAL.deep;
  const tops2 = tops.filter(t => t !== deepTop);
  REAL.chapter = (tops2[0] || tops[0] || '') + '/';
  REAL.chapter2 = (tops2.find(t => t + '/' !== REAL.chapter) || tops[tops.length - 1] || '') + '/';
  const rootRec = md.find(r => !r.p.includes('/'));
  if (rootRec) {
    REAL.rootQuery = rootRec.p.split('/').pop();
    REAL.rootExpect = REAL.rootQuery;
  }
  const titleRec = md.find(r => r.t && [...r.t].filter(c => /[\u4e00-\u9fff]/.test(c)).length >= 2);
  REAL.query = titleRec ? [...titleRec.t].filter(c => /[\u4e00-\u9fff]/.test(c)).slice(0, 4).join('') : '';
  REAL.htmlPage = (idx.records.find(r => r.k === 'page') || {}).p || null;
  REAL.wikiPage = await findWikilinkPage(REAL.active, idx);
  REAL.other = (srcs.sources.find(s => s.key !== REAL.active) || {}).key || null;
  if (REAL.other) {
    try {
      const oidx = await fetchGlobal(`${A}/data/${encodeURIComponent(REAL.other)}/index.js`, '__MAD_INDEX__');
      REAL.otherIdx = oidx;
      REAL.otherHtmlPage = (oidx.records.find(r => r.k === 'page') || {}).p || null;
      // console 对齐用例：优先找含「成熟度」的 _index.md 目录首页做样例
      const idxPages = oidx.records.filter(r => /(^|\/)_index\.md$/i.test(r.p)).slice(0, 8);
      for (const r of idxPages) {
        try {
          const raw = await fetchPageText(REAL.other, oidx, r.p);
          const fm = /^---\r?\n([\s\S]*?)\r?\n---/.exec(raw);
          if (fm && /^成熟度\s*:/m.test(fm[1])) { REAL.otherIndexPage = r.p; REAL.otherIndexMeta = raw; break; }
        } catch {}
      }
      if (!REAL.otherIndexPage && idxPages[0]) {
        REAL.otherIndexPage = idxPages[0].p;
        try { REAL.otherIndexMeta = await fetchPageText(REAL.other, oidx, idxPages[0].p); } catch {}
      }
    } catch {}
  }
  console.log(`    真实语料发现: 源=${REAL.active} 其他源=${REAL.other} 章节=${REAL.chapter}+${REAL.chapter2} 深链=${REAL.deep} 根页=${REAL.rootQuery} 查询=${REAL.query} html=${REAL.htmlPage} wiki=${REAL.wikiPage}`);
}

after(async () => {
  await browser.close().catch(() => {});
  for (const p of children) { try { p.kill('SIGTERM'); } catch {} }
  for (const ws of [wsB, wsD, wsC, wsE, wsP]) rmSync(ws, { recursive: true, force: true });
});

// ================= TESTPLAN 用例 =================
test('mad e2e（TESTPLAN §3/§4）', async t => {

  await t.test('R-01 非激活源 HTML 页 B 轨不再白屏', REAL.other && REAL.otherHtmlPage ? realOpt : { skip: '真实语料缺 html 记录' }, async () => {
    const { page, errors } = await openPage(browser,
      `${A}/#src=${encodeURIComponent(REAL.other)}&read=` + encodeURIComponent(REAL.otherHtmlPage));
    await waitSel(page, 'iframe.r-frame');
    const info = await page.evaluate(() => {
      const f = document.querySelector('iframe.r-frame');
      let inner = '';
      try { inner = (f.contentDocument && f.contentDocument.body ? f.contentDocument.body.textContent : ''); } catch { inner = 'BLOCKED'; }
      return { src: decodeURIComponent(f.getAttribute('src')), inner: inner.slice(0, 200) };
    });
    assert.ok(info.src.startsWith('src/' + REAL.other + '/'), `iframe src 应指向当前源，got ${info.src}`);
    assert.ok(!info.inner.includes('not indexed'), '不应 404');
    assert.ok(info.inner.length > 30, 'B 轨正文应渲染');
    noErrors(errors);
    await page.close();
  });

  await t.test('R-02+UI-07 章节点击列出全章节页，aria-live 播报', REAL.chapter ? realOpt : { skip: '真实语料无章节' }, async () => {
    const { page, errors } = await openPage(browser, `${A}/#p=` + encodeURIComponent(REAL.chapter));
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 8000 });
    const rows = await page.locator('tr.hit').count();
    const btnCount = Number(await page.locator(`#tree-nav button[data-prefix="${REAL.chapter}"] .count`).innerText());
    assert.equal(rows, btnCount, '列表行数 = 树计数');
    const bar = await page.locator('#statusbar').innerText();
    assert.ok(bar.includes('章节 ' + REAL.chapter.replace(/\/$/, '')) && bar.includes(String(rows)), `状态栏: ${bar}`);
    assert.equal(await page.locator('#statusbar').getAttribute('aria-live'), 'polite');
    const cls = await page.locator(`#tree-nav button[data-prefix="${REAL.chapter}"]`).getAttribute('class') || '';
    assert.ok(cls.split(/\s+/).includes('active'), `章节选中态: ${cls}`);
    noErrors(errors);
    await page.close();
  });

  await t.test('R-03 wikilink 全解析可跳转', REAL.wikiPage ? realOpt : { skip: '真实语料未找到含 wikilink 的页' }, async () => {
    const { page, errors } = await openPage(browser, A + '/#read=' + encodeURIComponent(REAL.wikiPage));
    await waitSel(page, '#r-body h1');
    const n = await page.locator('#r-body a.wl').count();
    const miss = await page.locator('#r-body .wikilink-miss').count();
    assert.ok(n >= 1, `wikilink ≥1，got ${n}`);
    // 未解析链接是正确行为（目标页可能不存在），只作信息输出；回归点是「带扩展名/不带扩展名都能解析出可跳转链接」
    if (miss) console.log(`    [info] ${REAL.wikiPage} 含 ${miss} 个指向缺失目标的 wikilink（预期行为）`);
    const before = await page.locator('#r-crumb').innerText();
    await page.locator('#r-body a.wl').first().click();
    await page.waitForTimeout(600);
    const afterCrumb = await page.locator('#r-crumb').innerText();
    assert.notEqual(afterCrumb, before, '点击应跳转');
    await waitSel(page, '#r-body h1');
    noErrors(errors);
    await page.close();
  });

  await t.test('R-04 _root 章节检索命中（路径前缀修复）', REAL.rootQuery ? realOpt : { skip: '真实语料缺根级 md 记录' }, async () => {
    // 查询 = 根级页文件名（AND 分词压窄候选集，避免万级语料下被 top-K 截断挤出）
    const { page, errors } = await openPage(browser, `${A}/#p=${encodeURIComponent('_root/')}&q=${encodeURIComponent(REAL.rootQuery)}`);
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 8000 });
    const paths = await page.locator('tr.hit td.p').allInnerTexts();
    assert.ok(paths.some(p => p.endsWith(REAL.rootExpect)), `应命中 ${REAL.rootExpect}，got ${JSON.stringify(paths)}`);
    noErrors(errors);
    await page.close();
  });

  await t.test('R-05a 阅读器态点章节立即退出并切章', REAL.deep ? realOpt : { skip: '真实语料为空' }, async () => {
    const { page, errors } = await openPage(browser, A + '/#read=' + encodeURIComponent(REAL.deep));
    await waitSel(page, '#reader:not([hidden])');
    await page.locator(`#tree-nav button[data-prefix="${REAL.chapter}"]`).click();
    await page.waitForFunction(() => document.getElementById('reader').hidden === true, null, { timeout: 5000 });
    const rows = await page.locator('tr.hit').count();
    assert.ok(rows > 0, '应列出新章节页');
    assert.ok(decodeURIComponent(await page.evaluate(() => location.hash)).includes('p=' + REAL.chapter));
    noErrors(errors);
    await page.close();
  });

  await t.test('R-05b+UI-06 清除章节过滤（末态清空修复）', REAL.chapter ? realOpt : { skip: '真实语料无章节' }, async () => {
    const { page, errors } = await openPage(browser, `${A}/#p=` + encodeURIComponent(REAL.chapter));
    const clear = page.locator('#clear-prefix');
    await clear.waitFor({ timeout: 5000 });
    assert.ok(await clear.evaluate(el => !!el.closest('.side')), '按钮应在侧栏');
    await clear.click();
    await page.waitForFunction(() => location.hash === '', null, { timeout: 5000 });
    assert.equal(await page.locator('#tree-nav button.active').count(), 0, '选中态应清除');
    assert.equal(await page.locator('#clear-prefix').count(), 0, '按钮应消失');
    noErrors(errors);
    await page.close();
  });

  await t.test('R-05c 再点同章节取消选中（toggle-off）', REAL.chapter2 ? realOpt : { skip: '真实语料无第二章节' }, async () => {
    const { page, errors } = await openPage(browser, `${A}/#p=` + encodeURIComponent(REAL.chapter2));
    const btn = page.locator(`#tree-nav button[data-prefix="${REAL.chapter2}"]`);
    await btn.waitFor({ timeout: 5000 });
    await btn.click();
    await page.waitForFunction(() => location.hash === '', null, { timeout: 5000 });
    assert.equal(await page.locator('#tree-nav button.active').count(), 0);
    noErrors(errors);
    await page.close();
  });

  await t.test('R-06 0命中查询+章节 → 空态引导非白屏，一键看本章全部', REAL.chapter2 ? realOpt : { skip: '真实语料无第二章节' }, async () => {
    const CH = REAL.chapter2.replace(/\/$/, '');
    const { page, errors } = await openPage(browser,
      `${A}/#q=` + encodeURIComponent('不存在的词xyz9') + '&p=' + encodeURIComponent(REAL.chapter2));
    await page.waitForSelector('#empty-clear-q', { timeout: 8000 });
    const bar = await page.locator('#statusbar').innerText();
    assert.ok(bar.includes('命中 0'), `状态栏应报 0 命中: ${bar}`);
    const msg = await page.locator('.empty-state').innerText();
    assert.ok(msg.includes('无命中') && msg.includes(CH), `空态应说明原因: ${msg}`);
    assert.equal(await page.locator('tr.hit').count(), 0, '不应有结果行');
    await page.locator('#empty-clear-q').click();
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 8000 });
    const rows = await page.locator('tr.hit').count();
    const btnCount = Number(await page.locator(`#tree-nav button[data-prefix="${REAL.chapter2}"] .count`).innerText());
    assert.equal(rows, btnCount, '应列出本章全部页');
    assert.equal(await page.locator('#q').inputValue(), '', '关键词应清除');
    assert.ok(!(await page.evaluate(() => location.hash)).includes('q='), 'hash 应去掉 q');
    noErrors(errors);
    await page.close();
    // 无章节分支：清除关键词 → 基线态
    const { page: p2, errors: e2 } = await openPage(browser, `${A}/#q=` + encodeURIComponent('不存在的词xyz9'));
    await p2.waitForSelector('#empty-clear-q', { timeout: 8000 });
    const msg2 = await p2.locator('.empty-state').innerText();
    assert.ok(msg2.includes('无命中') && msg2.includes('清除关键词'), `空态: ${msg2}`);
    await p2.locator('#empty-clear-q').click();
    await p2.waitForFunction(() => (document.getElementById('statusbar').textContent || '').includes('当前源'),
      null, { timeout: 8000 });
    assert.equal(await p2.locator('#q').inputValue(), '');
    noErrors(e2);
    await p2.close();
  });

  await t.test('UI-01+UI-05 检索开页 + 焦点随视图到 main', REAL.query ? realOpt : { skip: '无法从语料推导检索词' }, async () => {
    const { page, errors } = await openPage(browser, A + '/#');
    await page.locator('#q').fill(REAL.query);
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 5000 });
    await page.locator('tr.hit').first().click();
    await waitSel(page, '#r-body h1');
    assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.id), 'main', '焦点应在 main');
    // 文章目录（TOC）：空态与链接数严格一致；有目录时 scroll-spy 恰高亮一条
    const toc = await page.evaluate(() => ({
      links: document.querySelectorAll('#toc-nav a').length,
      empty: document.getElementById('reader').classList.contains('toc-empty'),
    }));
    assert.equal(toc.links === 0, toc.empty, `TOC 空态应与链接数一致: ${JSON.stringify(toc)}`);
    if (toc.links > 1) {
      assert.equal(await page.locator('#toc-nav a.active').count(), 1, '滚动高亮应恰有一条');
    }
    noErrors(errors);
    await page.close();
  });

  await t.test('UI-02 激活源 B 轨 iframe 正常', REAL.htmlPage ? realOpt : { skip: '活跃源无 html 记录' }, async () => {
    const { page, errors } = await openPage(browser, `${A}/#read=` + encodeURIComponent(REAL.htmlPage));
    await waitSel(page, 'iframe.r-frame');
    const inner = await page.evaluate(() => {
      try { return (document.querySelector('iframe.r-frame').contentDocument.body.textContent || '').slice(0, 60); }
      catch { return 'BLOCKED'; }
    });
    assert.ok(inner !== 'not indexed' && inner.length > 5, `iframe 内容: ${inner}`);
    const tools = await page.locator('#r-tools a[href^="src/"]').count();
    assert.ok(tools >= 1, '新窗打开入口应指向 src/');
    noErrors(errors);
    await page.close();
  });

  await t.test('UI-03 源切换换树换计数', REAL.other ? realOpt : { skip: '无第二注册源' }, async () => {
    const { page, errors } = await openPage(browser, A + '/#');
    const firstBefore = await page.locator('#tree-nav button').first().innerText();
    await page.locator(`.tab[data-key="${REAL.other}"]`).click();
    await page.waitForFunction(b => {
      const el = document.querySelector('#tree-nav button');
      return el && !el.innerText.startsWith(b);
    }, firstBefore, { timeout: 5000 });
    const bar = await page.locator('#statusbar').innerText();
    assert.ok(bar.includes('当前源 ' + REAL.other), `状态栏: ${bar}`);
    assert.equal(await page.locator(`.tab[data-key="${REAL.other}"]`).getAttribute('class'), 'tab active');
    noErrors(errors);
    await page.close();
  });

  await t.test('UI-04 目录 sticky：滚动 800px 侧栏不动', REAL.chapter ? realOpt : { skip: '真实语料无章节' }, async () => {
    const { page, errors } = await openPage(browser, `${A}/#p=` + encodeURIComponent(REAL.chapter));
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 8000 });
    const before = await page.evaluate(() => document.querySelector('.side').getBoundingClientRect().y);
    await page.evaluate(() => window.scrollTo(0, 800));
    await page.waitForTimeout(300);
    const after = await page.evaluate(() => ({ y: document.querySelector('.side').getBoundingClientRect().y, sy: window.scrollY }));
    assert.ok(after.sy > 500, `已滚动 ${after.sy}`);
    assert.ok(Math.abs(after.y - before) <= 1, `侧栏 y 应不变: ${before} → ${after.y}`);
    noErrors(errors);
    await page.close();
  });

  await t.test('UI-10 console 对齐：_index 概览 + 单标题 + 元信息徽章', REAL.otherIndexPage ? realOpt : { skip: '真实语料无 _index.md' }, async () => {
    const { page, errors } = await openPage(browser,
      `${A}/#src=${encodeURIComponent(REAL.other)}&read=` + encodeURIComponent(REAL.otherIndexPage));
    await waitSel(page, '#r-body h1');
    const h1 = await page.locator('#reader .reader-doc h1:visible').count();
    assert.equal(h1, 1, `可见 h1 应恰一条（单标题），got ${h1}`);
    const crumb = await page.locator('#r-crumb').innerText();
    assert.ok(!/_index\.md$/i.test(crumb) && crumb.endsWith('/'), `面包屑应为目录名: ${crumb}`);
    assert.ok(await page.locator('#tree-nav .file-node.overview').count() >= 1, '树中应有「概览」入口');
    const fm = /^---\r?\n([\s\S]*?)\r?\n---/.exec(REAL.otherIndexMeta || '');
    const keys = fm ? ['层', '成熟度', '更新'].filter(k => new RegExp('^' + k + '\\s*:', 'm').test(fm[1])) : [];
    assert.ok(keys.includes('成熟度'), `示例 _index 应含成熟度，got ${keys.join('/') || '无'}`);
    const badges = await page.locator('.page-meta .badge').count();
    assert.equal(badges, keys.length, `徽章数应与 frontmatter 一致（${keys.join('/')}）`);
    noErrors(errors);
    await page.close();
  });

  await t.test('键盘流：/ 聚焦 · ↑↓ Enter 开页 · Esc 返回 · [ ] 翻页', REAL.query ? realOpt : { skip: '无法从语料推导检索词' }, async () => {
    const { page, errors } = await openPage(browser, A + '/#');
    await page.keyboard.press('/');
    assert.equal(await page.evaluate(() => document.activeElement.id), 'q', '/ 应聚焦搜索框');
    await page.locator('#q').fill(REAL.query);
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 5000 });
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await waitSel(page, '#r-body h1');
    assert.ok((await page.evaluate(() => location.hash)).includes('read='));
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => document.getElementById('reader').hidden === true, null, { timeout: 5000 });
    // 重开后 [ ] 翻页
    await page.locator('tr.hit').first().click();
    await waitSel(page, '#r-body h1');
    const r1 = decodeURIComponent(await page.evaluate(() => location.hash));
    await page.keyboard.press(']');
    await page.waitForTimeout(500);
    const r2 = decodeURIComponent(await page.evaluate(() => location.hash));
    assert.notEqual(r2, r1, '] 应翻到下一页');
    await page.keyboard.press('[');
    await page.waitForTimeout(500);
    assert.equal(decodeURIComponent(await page.evaluate(() => location.hash)), r1, '[ 应翻回');
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-01a CLI 空源 serve 显式报错（非静默）', async () => {
    let out = '', status = 0;
    try {
      execFileSync(BIN, ['serve', '-port', '8999', '-no-watch'], { cwd: wsC, env: { ...process.env, MAD_NO_OPEN: '1' }, stdio: 'pipe' });
    } catch (e) {
      status = e.status;
      out = String(e.stderr || '') + String(e.stdout || '');
    }
    assert.notEqual(status, 0, '空源应非零退出');
    assert.ok(out.includes('未注册任何源'), `应有明确报错: ${out.slice(0, 120)}`);
  });

  await t.test('EDGE-01b sources.js 不可达 → reader 显式提示态（非白屏）', realOpt, async () => {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
    const errors = [];
    page.on('pageerror', e => errors.push(String(e)));
    await page.route('**/sources.js', route => route.abort());
    await page.goto(A + '/#', { waitUntil: 'domcontentloaded' });
    await page.waitForFunction(() => {
      const n = document.getElementById('tree-nav');
      return n && n.textContent.includes('未注册源');
    }, null, { timeout: 8000 });
    const txt = await page.locator('#tree-nav').innerText();
    assert.ok(txt.includes('mad source add'), `应有修复指引: ${txt.slice(0, 80)}`);
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-02 分片缺失 → 显式降级文案（非白屏）', async () => {
    const { page, errors } = await openPage(browser, `${B}/#read=` + encodeURIComponent('索引.md'), { noCache: true });
    await waitSel(page, '#r-body h1');
    const shard = join(wsB, 'out/t/pages/_root.js');
    assert.ok(existsSync(shard), `分片应存在: ${shard}`);
    const bak = shard + '.bak';
    copyFileSync(shard, bak);
    try {
      rmSync(shard);
      await clearCache(page); // 关键：清掉首载写入的分片缓存，否则 reload 回放已删文件
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.waitForFunction(() => {
        const b = document.getElementById('r-body');
        return b && b.textContent.includes('分片未加载');
      }, null, { timeout: 8000 });
    } catch (e) {
      const dump = await page.evaluate(() => ({
        hash: location.hash.slice(0, 60),
        body: document.getElementById('r-body').innerHTML.slice(0, 300),
        crumb: document.getElementById('r-crumb').textContent,
      })).catch(() => 'eval-fail');
      console.log('    [dump 分片]', JSON.stringify(dump));
      throw e;
    } finally {
      copyFileSync(bak, shard);
      rmSync(bak, { force: true });
    }
    await page.reload({ waitUntil: 'domcontentloaded' });
    await waitSel(page, '#r-body h1');
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-03 协议不匹配横幅 + 拒绝渲染 + 换源撤横幅', async () => {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
    const errors = [];
    page.on('pageerror', e => errors.push(String(e)));
    await page.route('**/data/t/index.js', async route => {
      const res = await route.fetch();
      const body = (await res.text()).replace(/"protocol":\s*\d+/, '"protocol":99');
      await route.fulfill({ response: res, body });
    });
    await page.goto(`${P}/#`, { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('#proto-banner', { timeout: 8000 });
    const banner = await page.locator('#proto-banner').innerText();
    assert.equal(await page.locator('#proto-banner').getAttribute('role'), 'alert');
    assert.ok(banner.includes('99') && banner.includes('重跑 build'), `横幅: ${banner}`);
    assert.equal(await page.locator('#tree-nav li').count(), 0, '拒绝渲染树');
    assert.equal((await page.locator('#statusbar').innerText()).trim(), '', '拒绝渲染结果');
    // 换到合法源 → 横幅撤下
    await page.unroute('**/data/t/index.js');
    await page.locator('.tab[data-key="t2"]').click();
    await page.waitForFunction(() => !document.getElementById('proto-banner') &&
      document.querySelectorAll('#tree-nav li').length > 0, null, { timeout: 8000 });
    noErrors(errors);
    await page.close();
  });

  await t.test('SRC-01 源 entry：切源自落默认页，返回结果回列表，再点标签重开', async () => {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
    const errors = [];
    page.on('pageerror', e => errors.push(String(e)));
    await page.goto(`${P}/#`, { waitUntil: 'domcontentloaded' });
    await page.locator('.tab[data-key="t2"]').click();
    await page.waitForSelector('.r-frame', { timeout: 8000 });
    const src = await page.locator('.r-frame').getAttribute('src');
    assert.ok(src.includes('src/t2/index.html'), `iframe src=${src}`);
    // 返回结果 → 列表视图，默认页不再可见（iframe 仅隐藏，沿用既有 reader 行为）
    await page.locator('#r-back').click();
    await page.waitForFunction(() => document.getElementById('reader').hidden, null, { timeout: 8000 });
    assert.equal(await page.locator('.r-frame').isVisible(), false, '回列表后默认页不可见');
    // 再点已激活标签 → 重新打开默认页
    await page.locator('.tab[data-key="t2"]').click();
    await page.waitForSelector('.r-frame', { timeout: 8000 });
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-03b sources.js 协议不匹配同样拦截渲染', async () => {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
    const errors = [];
    page.on('pageerror', e => errors.push(String(e)));
    await page.route('**/data/sources.js', async route => {
      const res = await route.fetch();
      const body = (await res.text()).replace(/"protocol":\s*\d+/, '"protocol":99');
      await route.fulfill({ response: res, body });
    });
    await page.goto(`${P}/#`, { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('#proto-banner', { timeout: 8000 });
    assert.equal(await page.locator('#proto-banner').getAttribute('role'), 'alert');
    assert.equal(await page.locator('.tab').count(), 0, '不渲染任何源标签');
    assert.equal(await page.locator('#tree-nav li').count(), 0, '不渲染树');
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-04 检索边界（空/单字/超长/特殊字符/emoji）零异常', realOpt, async () => {
    const { page, errors } = await openPage(browser, A + '/#');
    for (const q of ['', '的', 'x'.repeat(300), '<>";\'&|`', '😀🎉', '目标检测']) {
      await page.locator('#q').fill(q);
      await page.waitForTimeout(300); // debounce 160ms
      const bar = await page.locator('#statusbar').innerText();
      assert.ok(bar.length > 0, `q=${q.slice(0, 12)} 状态栏应有内容`);
      assert.ok(await page.locator('#tree-nav li').count() > 0, '树应保持渲染');
    }
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-05 重名 wikilink 歧义 → miss 不跳错页', async () => {
    const { page, errors } = await openPage(browser, `${B}/#read=` + encodeURIComponent('索引.md'));
    await waitSel(page, '#r-body h1');
    const links = await page.locator('#r-body a.wl').evaluateAll(as => as.map(a => decodeURIComponent(a.getAttribute('href'))));
    assert.ok(links.some(h => h.includes('目标页.md')), `唯一目标应解析: ${JSON.stringify(links)}`);
    assert.ok(links.some(h => h.includes('dirA/重复.md')), `带路径应解析: ${JSON.stringify(links)}`);
    const miss = await page.locator('#r-body .wikilink-miss').count();
    assert.equal(miss, 1, '裸重名 [[重复]] 应落 miss');
    const missTitle = await page.locator('#r-body .wikilink-miss').first().getAttribute('title');
    assert.ok(missTitle.includes('重复'), `miss 应标注未解析: ${missTitle}`);
    noErrors(errors);
    await page.close();
  });

  await t.test('EDGE-06 watch 闭环：改文件 → SSE reload ≤6s', async () => {
    const chunks = [];
    const got = new Promise((resolve, reject) => {
      const req = http.get(D + '/events', res => {
        res.on('data', c => {
          chunks.push(c.toString());
          if (chunks.join('').includes('data: reload')) { req.destroy(); resolve(); }
        });
        res.on('error', reject);
      });
      req.on('error', reject);
      setTimeout(() => { req.destroy(); reject(new Error('SSE 超时: ' + JSON.stringify(chunks.join('')))); }, 6000);
    });
    await new Promise(r => setTimeout(r, 500)); // 等 : ping
    appendFileSync(join(wsD, 'src/目标页.md'), '\n\n追加内容 WATCH42\n');
    await got;
    assert.ok(chunks.join('').includes('data: reload'));
  });

  await t.test('MODE-01 file:// 双击全流程（三视图 + B 轨兜底）', realOpt, async () => {
    const url = pathToFileURL(join(repo, 'mad-data/app/index.html')).href;
    const { page, errors } = await openPage(browser, url);
    const chapters = await page.locator('#tree-nav li').count();
    assert.ok(chapters >= 20, `树应渲染真实章节，got ${chapters}`);
    await page.locator('#q').fill(REAL.query || 'README');
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length > 0, null, { timeout: 5000 });
    await page.locator('tr.hit').first().click();
    await waitSel(page, '#r-body h1');
    // B 轨：file:// iframe 可能被浏览器拦 → 有内容或有新窗兜底，二者必居其一
    if (REAL.htmlPage) {
      await page.goto(url + '#read=' + encodeURIComponent(REAL.htmlPage),
        { waitUntil: 'domcontentloaded' });
      await waitSel(page, 'iframe.r-frame');
      const b = await page.evaluate(() => {
        let inner = '';
        try { inner = (document.querySelector('iframe.r-frame').contentDocument.body.textContent || '').slice(0, 40); }
        catch { inner = 'BLOCKED'; }
        const fallback = !!document.querySelector('#r-tools a[href^="file://"]');
        return { inner, fallback };
      });
      assert.ok(b.inner !== 'BLOCKED' ? b.inner.length > 0 : b.fallback, `B 轨内容或兜底: ${JSON.stringify(b)}`);
    }
    noErrors(errors);
    await page.close();
  });

  await t.test('MODE-02 FSA 假句柄：walk/索引/检索/双轨（真实选择器需人工）', realOpt, async () => {
    const fakeInit = () => {
      window.showDirectoryPicker = async () => ({
        name: 'fake-wiki',
        async *values() {
          yield {
            kind: 'file', name: '假句柄笔记.md',
            async getFile() { return new File(['# 假句柄标题\n\n正文内容 FSA9527\n'], '假句柄笔记.md', { type: 'text/markdown' }); },
          };
        },
      });
    };
    const { page, errors } = await openPage(browser, A + '/#', { init: fakeInit });
    const fsaBtn = page.locator('#fsa-btn');
    assert.ok(await fsaBtn.isVisible(), 'FSA 按钮应显示');
    await fsaBtn.click();
    await page.waitForFunction(() => (document.getElementById('statusbar').textContent || '').includes('fake-wiki'),
      null, { timeout: 8000 });
    assert.equal(await page.locator('#tree-nav li').count(), 1, '应有 _root 章节');
    await page.locator('#q').fill('FSA9527');
    await page.waitForFunction(() => document.querySelectorAll('tr.hit').length === 1, null, { timeout: 5000 });
    await page.locator('tr.hit').first().click();
    await waitSel(page, '#r-body h1');
    const body = await page.locator('#r-body').innerText();
    assert.ok(body.includes('正文内容 FSA9527'), '假句柄 md 应渲染');
    noErrors(errors);
    await page.close();
  });

  await t.test('R-07+R-08 index.html 不再 301 白屏，html 目录静态资源随页服务', async () => {
    const { page, errors } = await openPage(browser, `${B}/#read=` + encodeURIComponent('app/index.html'));
    await waitSel(page, 'iframe.r-frame');
    const st = await page.evaluate(() => {
      const f = document.querySelector('iframe.r-frame');
      let d = null;
      try { d = f.contentDocument; } catch { return { blocked: true }; }
      if (!d) return { blocked: true };
      const boot = d.getElementById('boot');
      return {
        blocked: false,
        src: f.getAttribute('src'),
        sheets: d.styleSheets.length,
        ok: boot ? boot.dataset.ok || null : null,
        text: (d.body.textContent || '').slice(0, 60),
      };
    });
    assert.ok(!st.blocked, 'iframe 应可读（同源）');
    assert.ok(!String(st.text).includes('not indexed'), `不应 404: ${st.text}`);
    assert.ok(st.sheets >= 1, `styles.css 应加载: ${JSON.stringify(st)}`);
    assert.equal(st.ok, 'APP_OK', `app.js 应执行: ${JSON.stringify(st)}`);
    const cssStatus = await page.evaluate(async () => (await fetch('src/t/app/styles.css')).status);
    assert.equal(cssStatus, 200, '资源直取 200');
    const secret = await page.evaluate(async () => (await fetch('src/t/notes/secret.json')).status);
    assert.equal(secret, 404, '非应用目录 json 必须拦截');
    noErrors(errors);
    await page.close();
  });

  await t.test('MODE-04-off content.html=off 构建不收 html（page 模式挂起）', async () => {
    execFileSync(BIN, ['build'], { cwd: wsE, env: { ...process.env, MAD_NO_OPEN: '1' }, stdio: 'pipe' });
    const idx = readFileSync(join(wsE, 'out/t/index.js'), 'utf8');
    assert.ok(!idx.includes('"k":"page"'), 'off 模式不应有 page 记录');
    assert.ok(idx.includes('索引.md'), 'md 记录应保留');
  });

  await t.test('PERF-02 单页渲染 <10ms（markdown-it 实测）', realOpt, async () => {
    const init = () => {
      // init 先于 <head> 的 markdown-it 执行：用 setter 拦截「赋值时刻」，不能当场读 window.markdownit
      let factory = null;
      Object.defineProperty(window, 'markdownit', {
        configurable: true,
        get() { return factory; },
        set(v) {
          factory = function (...a) {
            const inst = v.apply(this, a);
            const r = inst.render.bind(inst);
            window.__renderTimes = [];
            inst.render = (...b) => {
              const t0 = performance.now();
              const out = r(...b);
              window.__renderTimes.push(performance.now() - t0);
              return out;
            };
            return inst;
          };
        },
      });
    };
    const { page, errors } = await openPage(browser, A + '/#read=' + encodeURIComponent(REAL.deep), { init });
    await waitSel(page, '#r-body h1');
    const t1 = await page.evaluate(() => window.__renderTimes || []);
    assert.ok(t1.length >= 1, '应有渲染计时');
    // 第二页（不同体量）
    await page.goto(A + '/#read=' + encodeURIComponent(REAL.alt), { waitUntil: 'domcontentloaded' });
    await waitSel(page, '#r-body h1');
    const t2 = await page.evaluate(() => window.__renderTimes || []);
    const all = [...t1, ...t2];
    const max = Math.max(...all);
    console.log(`    PERF-02 渲染耗时: ${all.map(v => v.toFixed(2) + 'ms').join(' · ')}（预算 <10ms）`);
    assert.ok(max < 10, `单页渲染 ${max.toFixed(2)}ms ≥10ms`);
    noErrors(errors);
    await page.close();
  });

  // ---- 挂起项（功能/部署前置未满足，如实登记） ----
  await t.test('MODE-03 Pages 线上冒烟', { skip: '需 push 触发 demo.yml 部署后对线上域名执行' }, async () => {});
  await t.test('MODE-02 真实目录选择器', { skip: '原生选择器需人工（自动化已用假句柄覆盖逻辑）' }, async () => {});
  await t.test('MODE-04 content.html=page 全屏模式', { skip: '功能未实现：需 sources.js 扩展 htmlMode（协议扩展决策）' }, async () => {});
  await t.test('MODE-05 IndexedDB 二次访问 0 IO', { skip: '功能未实现' }, async () => {});
  await t.test('UI-08 gzip/ETag', { skip: '功能未实现' }, async () => {});
});
