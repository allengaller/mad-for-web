/* mad-for-web reader — vanilla JS，与 Go 索引器共用 §3 协议。
 * 打分与分词是 Go 侧镜像（golden 对拍锁死，改必两处同步）：
 *   分词 = 拉丁词元 + CJK bigram；打分 = AND 语义，t 精确 8 / 包含 3 / 路径 2 / 摘要 1，topK。
 * 检索二级管线：倒排一级（title/path/aliases）≥K 即回；不足时摘要线性兜底。
 */
(function () {
  'use strict';

  var state = { q: '', p: '', read: '', src: '', sel: 0 };
  var DATA_BASE = (function () {
    var p = location.pathname.replace(/\\/g, '/');
    return p.indexOf('/app/') >= 0 ? '../' : 'data/';
  })();
  var ONLINE = location.protocol !== 'file:';
  var PROTOCOL = 2; // reader 支持的数据协议（DESIGN §3/§9.2；与 Go protocol 同步，改必两处）

  var sources = null;   // window.__MAD_SOURCES__
  var index = null;     // window.__MAD_INDEX__（当前源）
  var tree = null;      // window.__MAD_TREE__
  var pageTree = null;  // 目录树（由 index.records 的完整路径构建）
  var expanded = {};    // 目录 path -> true（展开态）
  var inverted = null;  // window.__MAD_INVERTED__
  var curKey = null;

  var $ = function (id) { return document.getElementById(id); };
  var mdReady = typeof window.markdownit === 'function';
  var md = mdReady ? window.markdownit({ html: true, linkify: false, breaks: false }) : null;

  /* ---------- 数据注入（file:// 与 http 同机制） ---------- */
  function inject(src, ok, fail) {
    var s = document.createElement('script');
    s.src = src;
    s.onload = ok;
    s.onerror = fail || ok;
    document.head.appendChild(s);
  }

  function ensureSources(cb) {
    if (sources) { cb(null); return; }
    inject(DATA_BASE + 'sources.js', function () {
      sources = window.__MAD_SOURCES__ || null;
      if (!sources) { cb('sources-missing'); return; }
      if (sources.protocol !== PROTOCOL) {
        var got = sources.protocol;
        sources = null;
        showProtocolBanner(got);
        cb('protocol-mismatch');
        return;
      }
      cb(null);
    }, function () { cb('sources-fail'); });
  }

  // 协议握手（DESIGN §9.2）：产物协议 ≠ reader 支持版本 → 顶部横幅 + 拒绝渲染，绝不静默错读
  function showProtocolBanner(got) {
    if (document.getElementById('proto-banner')) return;
    var d = document.createElement('div');
    d.id = 'proto-banner';
    d.setAttribute('role', 'alert');
    d.style.cssText = 'padding:10px 24px;font-size:14px;background:var(--bad);color:#fff;';
    d.textContent = '数据协议不匹配（产物 v' + got + ' ≠ reader v' + PROTOCOL +
      '）：数据由旧版索引器生成，请重跑 build。';
    document.body.insertBefore(d, document.body.firstChild);
  }

  function activeInfo() {
    if (!sources || !sources.sources || !sources.sources.length) return null;
    for (var i = 0; i < sources.sources.length; i++) {
      if (sources.sources[i].key === sources.active) return sources.sources[i];
    }
    return sources.sources[0];
  }

  var lastSrcKey = null; // 上一轮 apply 渲染的源；用于「切源才自动打开 entry」
  function sourceByKey(key) {
    if (!sources || !sources.sources) return null;
    for (var i = 0; i < sources.sources.length; i++) {
      if (sources.sources[i].key === key) return sources.sources[i];
    }
    return null;
  }
  function sourceEntry(key) {
    var it = sourceByKey(key);
    return it && it.entry ? it.entry : '';
  }
  function desiredKey() {
    return (state.src && sourceByKey(state.src) ? state.src : null) ||
      (sources && sources.active) ||
      (sources && sources.sources && sources.sources[0] && sources.sources[0].key) || '';
  }
  function ensureSourceData(cb) {
    if (!sources || !sources.sources || !sources.sources.length) { cb('no-source'); return; }
    var key = desiredKey();
    if (curKey === key) { cb(null); return; }
    var base = DATA_BASE + encodeURIComponent(key) + '/';
    inject(base + 'index.js', function () {
      index = window.__MAD_INDEX__ || null;
      if (index && index.protocol !== PROTOCOL) {
        // 拒绝静默错读：清空全部数据态，仅留横幅
        var got = index.protocol;
        index = null; tree = null; inverted = null; pageTree = null; expanded = {};
        resetPathCaches();
        showProtocolBanner(got);
        cb('protocol-mismatch');
        return;
      }
      var pb = document.getElementById('proto-banner');
      if (pb) pb.parentNode.removeChild(pb); // 换到合法源 → 撤横幅
      pageTree = buildPageTree((index && index.records) || []);
      expanded = {};
      inject(base + 'tree.js', function () {
        tree = window.__MAD_TREE__ || null;
        inject(base + 'inverted.js', function () {
          inverted = window.__MAD_INVERTED__ || null;
          curKey = key;
          resetPathCaches();
          renderTree(); renderTabs();
          cb(null);
        }, function () {
          inverted = null; curKey = key;
          resetPathCaches();
          renderTree(); renderTabs();
          cb(null); // 无倒排（旧产物）→ 线性兜底
        });
      }, function () { cb('tree-fail'); });
    }, function () { index = null; pageTree = null; expanded = {}; cb('index-fail'); });
  }

  /* ---------- 分词（Go Tokens 镜像） ---------- */
  function isCJK(ch) {
    return /[\u4e00-\u9fff\u3400-\u4dbf\u3040-\u30ff\uac00-\ud7af]/.test(ch);
  }
  function tokenize(s) {
    s = String(s || '').toLowerCase();
    var out = [], latin = '', cjk = [];
    function flushL() { if (latin) { out.push(latin); latin = ''; } }
    function flushC() {
      if (cjk.length === 1) out.push(cjk[0]);
      else for (var i = 0; i + 1 < cjk.length; i++) out.push(cjk[i] + cjk[i + 1]);
      cjk = [];
    }
    for (var i = 0; i < s.length; i++) {
      var ch = s[i];
      if (/[a-z0-9]/.test(ch)) { flushC(); latin += ch; }
      else if (isCJK(ch)) { flushL(); cjk.push(ch); }
      else { flushL(); flushC(); }
    }
    flushL(); flushC();
    return out;
  }

  /* ---------- 打分（Go 镜像：AND；t8/t3/p2/x1） ---------- */
  function score(rec, toks) {
    var t = (rec.t || '').toLowerCase();
    var p = (rec.p || '').toLowerCase();
    var x = (rec.x || '').toLowerCase();
    var s = 0;
    for (var i = 0; i < toks.length; i++) {
      var k = toks[i];
      if (t === k) s += 8;
      else if (t.indexOf(k) >= 0) s += 3;
      else if (p.indexOf(k) >= 0) s += 2;
      else if (x.indexOf(k) >= 0) s += 1;
      else return 0;
    }
    return s;
  }

  function intersect(lists) {
    if (!lists.length) return [];
    var a = lists[0];
    for (var i = 1; i < lists.length; i++) {
      var b = lists[i], out = [], x = 0, y = 0;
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

  function search(q) {
    var recs = (index && index.records) || [];
    var toks = tokenize(q);
    if (!toks.length) return [];
    var hits = [];
    if (inverted) {
      var lists = [];
      for (var i = 0; i < toks.length; i++) {
        var l = inverted[toks[i]];
        if (!l || !l.length) { lists = null; break; }
        lists.push(l);
      }
      if (lists) {
        var cand = intersect(lists);
        for (var j = 0; j < cand.length; j++) {
          var r = recs[cand[j]];
          var sc = score(r, toks);
          hits.push({ rec: r, s: sc > 0 ? sc : 0.5, alias: sc === 0 });
        }
      }
    }
    if (hits.length < 20) { // 线性兜底/补充
      var seen = {};
      for (var k2 = 0; k2 < hits.length; k2++) seen[hits[k2].rec.p] = true;
      for (var m = 0; m < recs.length; m++) {
        if (seen[recs[m].p]) continue;
        var s2 = score(recs[m], toks);
        if (s2 > 0) hits.push({ rec: recs[m], s: s2, alias: false });
      }
    }
    hits.sort(function (a, b) { return b.s - a.s; });
    hits = hits.filter(function (h) { return matchPrefix(h.rec); });
    return hits.slice(0, 20);
  }

  /* ---------- 渲染 ---------- */
  var esc = function (s) {
    return String(s == null ? '' : s).replace(/[&<>"]/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c];
    });
  };

  function renderTabs() {
    var el = $('tabs');
    if (fsa) {
      el.innerHTML = '<span class="tab active"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z"/></svg>本地目录</span>';
      measureTopbar();
      return;
    }
    if (!sources || !sources.sources) { el.innerHTML = ''; return; }
    var h = '';
    for (var i = 0; i < sources.sources.length; i++) {
      var it = sources.sources[i];
      h += '<button type="button" role="tab" class="tab' + (it.key === curKey ? ' active' : '') +
        '" data-key="' + esc(it.key) + '" aria-selected="' + (it.key === curKey) + '">' +
        (it.name && it.name !== it.key ? esc(it.key) + ' · ' + esc(it.name) : esc(it.key)) +
        (it.count ? '<span class="count">' + it.count + '</span>' : '') + '</button>';
    }
    el.innerHTML = h;
    measureTopbar();
  }

  // 由索引记录的完整路径构建目录树（章节 → 子目录 → 文件）
  function buildPageTree(records) {
    var root = { name: '', path: '', dirs: {}, files: [], count: 0 };
    for (var i = 0; i < records.length; i++) {
      var r = records[i];
      var parts = String(r.p || '').split('/').filter(Boolean);
      if (!parts.length) continue;
      var node = root, acc = '';
      for (var j = 0; j < parts.length - 1; j++) {
        acc += parts[j] + '/';
        if (!node.dirs[parts[j]]) {
          node.dirs[parts[j]] = { name: parts[j], path: acc, dirs: {}, files: [], count: 0 };
        }
        node = node.dirs[parts[j]];
        node.count++;
      }
      if (isIndexPage(r.p)) { node.index = r; continue; } // _index.md = 目录首页（概览），不当普通文件
      node.files.push({ t: r.t || parts[parts.length - 1], p: r.p });
    }
    return root; // 根级文件直接挂在顶层（不再合成 _root 虚拟分组；legacy #p=_root/ 深链仍兼容）
  }

  function expandAncestors(path) {
    if (!path) return;
    var norm = String(path).replace(/\/+$/, '');
    var parts = norm.split('/');
    var acc = '';
    for (var i = 0; i < parts.length - 1; i++) { acc += parts[i] + '/'; expanded[acc] = true; }
    if (/\/$/.test(String(path))) expanded[norm + '/'] = true;
  }

  // 章节/目录过滤：顶层按 section（兼容 _root），子目录按路径前缀
  function matchPrefix(r) {
    if (!state.p) return true;
    if (state.p === '_root/') return r.s === '_root';
    var inTop = state.p.indexOf('/') === state.p.lastIndexOf('/');
    if (inTop) return r.s === state.p.slice(0, -1);
    return String(r.p).indexOf(state.p) === 0;
  }

  function renderTreeUl(node) {
    var h = '<ul role="group">';
    var names = Object.keys(node.dirs);
    names.sort(function (a, b) { return a.localeCompare(b, 'zh'); });
    for (var i = 0; i < names.length; i++) {
      var d = node.dirs[names[i]];
      var open = !!expanded[d.path];
      var act = state.p === d.path ? ' active' : '';
      h += '<li role="treeitem" aria-expanded="' + open + '">' +
        '<button type="button" class="dir-node' + act + '" data-prefix="' + esc(d.path) + '" aria-expanded="' + open + '">' +
        '<span class="caret" aria-hidden="true">▸</span>' +
        '<span class="name">' + esc(d.name) + '</span>' +
        '<span class="count">' + d.count + '</span></button>';
      if (open) h += renderTreeUl(d);
      h += '</li>';
    }
    if (node.index) {
      var curI = state.read === node.index.p ? ' current' : '';
      h += '<li role="treeitem"><button type="button" class="file-node overview' + curI + '" data-path="' + esc(node.index.p) + '" title="' + esc((node.index.t || '概览') + '（目录概览）') + '">概览</button></li>';
    }
    var files = node.files.slice().sort(function (a, b) { return a.p < b.p ? -1 : a.p > b.p ? 1 : 0; });
    for (var k = 0; k < files.length; k++) {
      var f = files[k];
      var cur = state.read === f.p ? ' current' : '';
      h += '<li role="treeitem"><button type="button" class="file-node' + cur + '" data-path="' + esc(f.p) + '" title="' + esc(f.p) + '">' + esc(f.t) + '</button></li>';
    }
    return h + '</ul>';
  }

  function renderTree() {
    var el = $('tree-nav');
    var clear = $('tree-clear');
    if (!pageTree) {
      // 兜底：旧产物/异常时退回顶层章节
      if (!tree || !tree.chapters) {
        el.innerHTML = '<p class="r-note">树数据未加载。</p>';
        clear.innerHTML = '';
        return;
      }
      var h0 = '<ul>';
      for (var i0 = 0; i0 < tree.chapters.length; i0++) {
        var c0 = tree.chapters[i0];
        var sel0 = state.p === c0.p ? ' class="active"' : '';
        h0 += '<li><button type="button" data-prefix="' + esc(c0.p) + '"' + sel0 + '>' +
          esc(c0.n) + '<span class="count">' + c0.c + '</span></button></li>';
      }
      el.innerHTML = h0 + '</ul>';
    } else {
      expandAncestors(state.p);
      expandAncestors(state.read);
      el.innerHTML = renderTreeUl(pageTree);
    }
    clear.innerHTML = state.p
      ? '<button type="button" id="clear-prefix" class="btn">清除章节过滤</button>'
      : '';
  }

  function chapterName() {
    return state.p ? state.p.replace(/\/$/, '') : '';
  }

  function rowHtml(r, i, alias) {
    return '<tr class="hit" data-i="' + i + '" data-path="' + esc(r.p) + '"' +
      (i === state.sel ? ' style="background:var(--paper-2)"' : '') + '>' +
      '<td>' + esc(r.t) + (alias ? ' <span class="dim" style="color:var(--muted)">（别名命中）</span>' : '') + '</td>' +
      '<td class="p">' + esc(r.p) + '</td>' +
      '<td class="s">' + esc(r.s) + '</td></tr>';
  }

  function renderResults() {
    var body = $('results-body');
    var bar = $('statusbar');
    var table = document.querySelector('.results');
    if (table) table.classList.remove('is-empty');
    if (!state.q && state.p && index) {
      // 章节浏览：无关键词也要列出该章节全部页面（Chapter.Path = Section + '/'，countChapters 同源）
      var name = chapterName();
      var recs0 = index.records || [];
      var h0 = '';
      var n0 = 0;
      for (var i0 = 0; i0 < recs0.length; i0++) {
        if (!matchPrefix(recs0[i0])) continue;
        h0 += rowHtml(recs0[i0], n0, false);
        n0++;
      }
      bar.innerHTML = '章节 <b>' + esc(name) + '</b> · ' + n0 + ' 页 · 输入关键词可在章节内检索（/ 聚焦）';
      body.innerHTML = h0;
      return;
    }
    var hits = state.q ? search(state.q) : [];
    if (!state.q) {
      bar.textContent = fsa ? ('本地目录 · ' + index.count + ' 页 · 输入关键词开始检索（/ 聚焦）')
        : index ? ('当前源 ' + curKey + ' · ' + index.count + ' 页 · 输入关键词开始检索（/ 聚焦）') : '正在加载数据…';
      if (!index) { body.innerHTML = ''; return; }
      if (table) table.classList.add('is-empty');
      body.innerHTML = '<tr><td colspan="3">' + homeHtml() + '</td></tr>';
      return;
    }
    bar.innerHTML = '命中 <b>' + hits.length + '</b> 条' +
      (state.p ? ' · 限定章节 <code>' + esc(state.p) + '</code>' : '') +
      (curKey && !fsa ? ' · 源 <b>' + esc(curKey) + '</b>' : '');
    if (!hits.length) { body.innerHTML = emptyStateHtml(); return; } // 0 命中给引导，不留空表（白屏观感）
    var h = '';
    for (var i = 0; i < hits.length; i++) {
      h += rowHtml(hits[i].rec, i, hits[i].alias);
    }
    body.innerHTML = h;
  }

  // 0 命中空态：说明原因 + 下一步（查看本章全部 / 清除关键词），避免“右侧白屏”观感
  function emptyStateHtml() {
    var h = '<tr><td colspan="3" class="empty-state">' +
      '「' + esc(state.q) + '」' +
      (state.p ? ' 在 <code>' + esc(chapterName() + '/') + '</code>' : ' 在当前源') + ' 无命中。';
    if (state.p) {
      var name = chapterName(), recs = (index && index.records) || [], n = 0;
      for (var i = 0; i < recs.length; i++) if (matchPrefix(recs[i])) n++;
      h += '<button type="button" class="btn" id="empty-clear-q">查看本章全部 ' + n + ' 页</button>';
    } else {
      h += '<button type="button" class="btn" id="empty-clear-q">清除关键词</button>' +
        '<span class="empty-hint">或换源（右上角）后重试</span>';
    }
    return h + '</td></tr>';
  }

  /* ---------- 双轨阅读 ---------- */
  var pathSet = null;
  var stemMap = null;
  function resetPathCaches() { pathSet = null; stemMap = null; }
  function inIndex(p) {
    if (!pathSet) {
      pathSet = {};
      var recs = (index && index.records) || [];
      for (var i = 0; i < recs.length; i++) pathSet[recs[i].p] = true;
    }
    return pathSet[p];
  }
  function buildStemMap() {
    if (stemMap) return stemMap;
    stemMap = {};
    var recs = (index && index.records) || [];
    for (var i = 0; i < recs.length; i++) {
      var base = recs[i].p.split('/').pop().replace(/\.(md|html)$/i, '').toLowerCase();
      if (!(base in stemMap)) stemMap[base] = recs[i].p;
      else if (stemMap[base] !== recs[i].p) stemMap[base] = ''; // 重名歧义 → 不解析
    }
    return stemMap;
  }
  // wikilink/相对链接目标 → 索引内真实路径（带扩展名）；失败返回 null。
  // 索引路径恒带扩展名，而 wiki 链接常省略：先补 .md/.html 精确匹配，再退文件名唯一匹配。
  function resolveWiki(target) {
    var t = normPath(String(target || '').replace(/\\/g, '/'));
    if (!t) return null;
    if (inIndex(t)) return t;
    if (inIndex(t + '.md')) return t + '.md';
    if (inIndex(t + '.html')) return t + '.html';
    var stem = t.split('/').pop().toLowerCase();
    return buildStemMap()[stem] || null;
  }

  var WL_RE = /\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|([^\]]+))?\]\]/g;
  function protectCode(text) {
    var stash = [];
    text = text.replace(/```[\s\S]*?```/g, function (m) { stash.push(m); return '\x00' + (stash.length - 1) + '\x00'; });
    text = text.replace(/`[^`\n]+`/g, function (m) { stash.push(m); return '\x00' + (stash.length - 1) + '\x00'; });
    return { text: text, stash: stash };
  }
  function restoreCode(text, stash) {
    return text.replace(/\x00(\d+)\x00/g, function (_, i) { return stash[+i]; });
  }
  function normPath(p) {
    var parts = p.split('/'), out = [];
    for (var i = 0; i < parts.length; i++) {
      if (parts[i] === '' || parts[i] === '.') continue;
      if (parts[i] === '..') out.pop();
      else out.push(parts[i]);
    }
    return out.join('/');
  }

  function isIndexPage(p) { return /(^|\/)_index\.md$/i.test(String(p || '')); }
  function dirOf(p) {
    var i = String(p).lastIndexOf('/');
    return i < 0 ? '' : String(p).slice(0, i);
  }

  // 剥 frontmatter 并取元信息（层/成熟度/更新等，console 生成页的中文键）
  function splitFrontmatter(text) {
    var m = /^---\r?\n([\s\S]*?)\r?\n---\r?\n?/.exec(text);
    if (!m) return { meta: {}, body: text };
    var meta = {}, lines = m[1].split(/\r?\n/);
    for (var i = 0; i < lines.length; i++) {
      var kv = /^([^:\s]+)\s*:\s*(.*)$/.exec(lines[i]);
      if (kv) meta[kv[1]] = kv[2].replace(/^["']|["']$/g, '').trim();
    }
    return { meta: meta, body: text.slice(m[0].length) };
  }

  // console 对齐：单标题 + 元信息徽章（层/成熟度/更新）；节点键即标题不重复展示
  function applyReaderChrome(rec, path, meta, body) {
    var hasH1 = /^\s*#\s+\S/.test(body || '');
    $('r-title').textContent = rec ? rec.t : path;
    $('r-title').style.display = hasH1 ? 'none' : '';
    var h = '';
    if (meta['层']) h += '<span class="badge" title="层">' + esc(meta['层']) + '</span>';
    if (meta['成熟度']) h += '<span class="badge badge-mat" title="成熟度">' + esc(meta['成熟度']) + '</span>';
    if (meta['更新']) h += '<span class="badge" title="更新">更新 ' + esc(meta['更新']) + '</span>';
    return h ? '<div class="page-meta">' + h + '</div>' : '';
  }

  function readerCrumb(path) {
    if (isIndexPage(path)) {
      var d = dirOf(path);
      return d ? d + '/' : path;
    }
    return path;
  }

  function preprocessMD(text, pageDir) {
    var pc = protectCode(text);
    var t = pc.text;
    t = t.replace(WL_RE, function (_, target, label) {
      label = (label || target).trim();
      var rp = resolveWiki(target);
      if (rp) {
        return '<a class="wl" href="#' + (curKey ? 'src=' + encodeURIComponent(curKey) + '&' : '') + 'read=' + encodeURIComponent(rp) + '">' + esc(label) + '</a>';
      }
      return '<span class="wikilink-miss" title="未解析：' + esc(target) + '">' + esc(label) + '</span>';
    });
    t = t.replace(/(?<!!)\[([^\]]+)\]\(([^)\s]+)\)/g, function (_, label, target) {
      if (/^(https?:|mailto:|#)/.test(target)) return _;
      var clean = target.split('#')[0];
      if (!clean || !/\.(md|html)$/i.test(clean)) return _;
      var abs = normPath(pageDir ? pageDir + '/' + clean : clean);
      var rp = resolveWiki(abs);
      if (rp) {
        return '<a href="#' + (curKey ? 'src=' + encodeURIComponent(curKey) + '&' : '') + 'read=' + encodeURIComponent(rp) + '">' + esc(label) + '</a>';
      }
      return _;
    });
    t = restoreCode(t, pc.stash);
    return t;
  }

  // 分片 key 镜像 Go 分组：top ∈ shardSplit ? top/二级 : top（index 头 shardSplit 是唯一事实源）
  function shardKeyOf(path) {
    var top = path.indexOf('/') >= 0 ? path.slice(0, path.indexOf('/')) : '_root';
    var split = (index && index.shardSplit) || [];
    if (split.indexOf(top) < 0) return top;
    var second = path.split('/')[1];
    return top + '/' + (second || '_root');
  }

  function readFile(path, cb) {
    var key = shardKeyOf(path);
    var file = encodeURIComponent(key.replace(/\//g, '__') + '.js');
    inject(DATA_BASE + encodeURIComponent(curKey) + '/pages/' + file, function () {
      var sh = (window.__MAD_SHARDS__ || {})[key];
      cb(sh && sh[path] != null ? null : 'missing', sh ? sh[path] : null);
    }, function () { cb('load-fail'); });
  }

  function fileURL(info, rel) {
    if (ONLINE) return 'src/' + encodeURIComponent(info.key) + '/' + encodeURI(rel);
    return 'file://' + (info.root || '') + '/' + encodeURI(rel);
  }

  /* ---------- 文章目录（TOC） ---------- */
  var tocLinks = [];
  function tocSlug(text, used) {
    var base = String(text).trim().toLowerCase().replace(/[\s\u3000]+/g, '-').replace(/[^\p{L}\p{N}\-_]/gu, '');
    if (!base) base = 'sec';
    var id = base, n = 2;
    while (used[id]) { id = base + '-' + n++; }
    used[id] = true;
    return id;
  }
  function tocPrefCollapsed() {
    try {
      var v = localStorage.getItem('mad.toc.collapsed');
      if (v === '1') return true;
      if (v === '0') return false;
    } catch (e) {}
    return window.innerWidth < 1080;
  }
  function setTocCollapsed(v) {
    try { localStorage.setItem('mad.toc.collapsed', v ? '1' : '0'); } catch (e) {}
    $('reader').classList.toggle('toc-collapsed', !!v);
    var hide = $('toc-hide'), show = $('toc-show');
    if (hide) hide.setAttribute('aria-expanded', String(!v));
    if (show) show.setAttribute('aria-expanded', String(!v));
  }
  function clearTOC() {
    tocLinks = [];
    var nav = $('toc-nav');
    if (nav) nav.innerHTML = '';
    $('reader').classList.add('toc-empty');
  }
  function buildTOC() {
    var body = $('r-body'), nav = $('toc-nav'), reader = $('reader');
    var heads = body ? body.querySelectorAll('h2, h3, h4') : [];
    var used = {}, h = '';
    tocLinks = [];
    for (var i = 0; i < heads.length; i++) {
      var el = heads[i];
      var text = (el.textContent || '').trim();
      if (!text) continue;
      if (!el.id) el.id = tocSlug(text, used);
      else used[el.id] = true;
      var lv = el.tagName.toLowerCase();
      h += '<a href="#!" data-toc="' + esc(el.id) + '" class="toc-lv-' + lv + '" title="' + esc(text) + '">' + esc(text) + '</a>';
    }
    nav.innerHTML = h;
    tocLinks = Array.prototype.slice.call(nav.children);
    var has = tocLinks.length > 1;
    reader.classList.toggle('toc-empty', !has);
    if (!has) nav.innerHTML = '';
    reader.classList.toggle('toc-collapsed', tocPrefCollapsed());
    updateTocActive();
  }
  function updateTocActive() {
    if (!tocLinks.length) return;
    var reader = $('reader');
    if (!reader || reader.hidden) return;
    var top = ((document.querySelector('.topbar') || {}).offsetHeight || 54) + 24;
    var activeId = tocLinks[0].getAttribute('data-toc');
    for (var i = 0; i < tocLinks.length; i++) {
      var el = document.getElementById(tocLinks[i].getAttribute('data-toc'));
      if (el && el.getBoundingClientRect().top <= top) activeId = tocLinks[i].getAttribute('data-toc');
    }
    // 页面已滚到底时，末节无法顶到视口顶部，直接高亮最后一条
    if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4) {
      activeId = tocLinks[tocLinks.length - 1].getAttribute('data-toc');
    }
    for (var j = 0; j < tocLinks.length; j++) {
      tocLinks[j].classList.toggle('active', tocLinks[j].getAttribute('data-toc') === activeId);
    }
  }

  function openRead(path) {
    if (fsa) { openReadFsa(path); return; }
    ensureSourceData(function (err0) {
      // B 轨 URL 必须用当前加载源（curKey）：非激活源下 activeInfo 会指到别的根 → iframe 404 白屏
      var info = sourceByKey(curKey) || activeInfo();
      var recs = (index && index.records) || [];
      var rec = null;
      for (var i = 0; i < recs.length; i++) if (recs[i].p === path) { rec = recs[i]; break; }
      setReader(true);
      window.scrollTo(0, 0);
      clearTOC();
      $('r-crumb').textContent = readerCrumb(path);
      $('r-title').textContent = rec ? rec.t : path;
      $('r-title').style.display = '';
      $('r-body').innerHTML = '';
      $('r-tools').innerHTML = '';
      if (!rec) { $('r-body').innerHTML = '<p class="r-note">该路径不在索引中。</p>'; return; }
      $('r-body').classList.toggle('has-frame', rec.k === 'page');
      document.body.classList.toggle('page-track', rec.k === 'page');
      var pageDir = path.indexOf('/') >= 0 ? path.slice(0, path.lastIndexOf('/')) : '';
      if (rec.k === 'page') {
        var url = fileURL(info, path);
        $('r-body').innerHTML = '<iframe class="r-frame" src="' + esc(url) + '" title="原生 HTML 页"></iframe>' +
          '<p class="r-note">原生 HTML 直接展示（B 轨）。若浏览器拦截 file:// 内嵌，用右侧入口。</p>';
        $('r-tools').innerHTML = '<a href="' + esc(url) + '" target="_blank" rel="noopener">新窗打开 ↗</a>' +
          '<button type="button" id="r-takeover">全屏接管</button>';
        $('r-takeover').addEventListener('click', function () { location.href = url; });
        return;
      }
      readFile(path, function (err, mdText) {
        if (err) {
          $('r-body').innerHTML = '<p class="r-note">分片未加载（' + esc(String(err)) + '）。运行 mad build 后重试。</p>';
          return;
        }
        if (!md) {
          $('r-body').innerHTML = '<pre class="r-note">markdown-it 未加载：\n' + esc(mdText.slice(0, 4000)) + '</pre>';
          return;
        }
        // console 对齐：剥 frontmatter + 元信息徽章；正文首 H1 存在则隐藏独立标题
        var fm = splitFrontmatter(mdText);
        var metaHtml = applyReaderChrome(rec, path, fm.meta, fm.body);
        $('r-body').innerHTML = metaHtml + md.render(preprocessMD(fm.body, pageDir)) + pagerHtml(path);
        buildTOC();
        enhanceArticle();
      });
    });
  }

  function openReadFsa(path) {
    var recs = (index && index.records) || [];
    var rec = null;
    for (var i = 0; i < recs.length; i++) if (recs[i].p === path) { rec = recs[i]; break; }
    setReader(true);
    window.scrollTo(0, 0);
    clearTOC();
    $('r-crumb').textContent = readerCrumb(path);
    $('r-title').textContent = rec ? rec.t : path;
    $('r-title').style.display = '';
    $('r-body').innerHTML = '';
    $('r-tools').innerHTML = '';
    if (!rec) { $('r-body').innerHTML = '<p class="r-note">该路径不在索引中。</p>'; return; }
    $('r-body').classList.toggle('has-frame', rec.k === 'page');
    document.body.classList.toggle('page-track', rec.k === 'page');
    var pageDir = path.indexOf('/') >= 0 ? path.slice(0, path.lastIndexOf('/')) : '';
    if (rec.k === 'page') {
      if (!fsa.blobs[path]) fsa.blobs[path] = URL.createObjectURL(fsa.files[path]);
      var url = fsa.blobs[path];
      $('r-body').innerHTML = '<iframe class="r-frame" src="' + esc(url) + '" title="原生 HTML 页"></iframe>';
      $('r-tools').innerHTML = '<a href="' + esc(url) + '" target="_blank" rel="noopener">新窗打开 ↗</a>';
      return;
    }
    var mdText = fsa.md[path] || '';
    if (!md) {
      $('r-body').innerHTML = '<pre class="r-note">markdown-it 未加载。</pre>';
      return;
    }
    var metaHtml = applyReaderChrome(rec, path, (fsa.meta && fsa.meta[path]) || {}, mdText);
    $('r-body').innerHTML = metaHtml + md.render(preprocessMD(mdText, pageDir)) + pagerHtml(path);
    buildTOC();
    enhanceArticle();
  }

  function setReader(on) {
    $('reader').hidden = !on;
    $('results').hidden = on;
    $('statusbar').hidden = on;
    document.body.classList.toggle('reading', !!on);
    if (!on) document.body.classList.remove('page-track');
    updateProgress();
  }

  /* ---------- 阅读增强：进度 / 上下列表 / 表格滚动 / 代码复制 / Mermaid ---------- */
  function updateProgress() {
    var bar = document.getElementById('read-progress');
    var reader = $('reader');
    if (!bar || !reader) return;
    var on = !reader.hidden;
    bar.hidden = !on;
    if (!on) return;
    var span = bar.firstElementChild;
    var doc = document.documentElement;
    var max = doc.scrollHeight - window.innerHeight;
    var y = window.scrollY || doc.scrollTop || 0;
    var p = max > 0 ? Math.min(1, Math.max(0, y / max)) : 0;
    if (span) span.style.transform = 'scaleX(' + p.toFixed(4) + ')';
  }

  function homeHtml() {
    return '<div class="home-empty">' +
      '<h2>开始阅读</h2>' +
      '<p>输入关键词开始检索，或从章节树进入；所有页面已本地索引。</p>' +
      '<ul class="home-keys">' +
      '<li><kbd>/</kbd> 检索</li>' +
      '<li><kbd>Enter</kbd> 打开选中结果</li>' +
      '<li><kbd>[</kbd><kbd>]</kbd> 上一篇 / 下一篇</li>' +
      '<li><kbd>Esc</kbd> 返回列表</li>' +
      '</ul></div>';
  }

  function pagerHtml(path) {
    var recs = (index && index.records) || [];
    var i = -1;
    for (var k = 0; k < recs.length; k++) if (recs[k].p === path) { i = k; break; }
    if (i < 0) return '';
    var prev = i > 0 ? recs[i - 1] : null;
    var next = i + 1 < recs.length ? recs[i + 1] : null;
    if (!prev && !next) return '';
    function href(r) {
      return '#' + (curKey ? 'src=' + encodeURIComponent(curKey) + '&' : '') + 'read=' + encodeURIComponent(r.p);
    }
    function item(r, dir, cls) {
      return '<a class="' + cls + '" href="' + esc(href(r)) + '">' +
        '<span class="dir">' + dir + '</span><span class="t">' + esc(r.t || r.p) + '</span></a>';
    }
    return '<nav class="r-pager" aria-label="上下篇">' +
      (prev ? item(prev, '上一篇', 'prev') : '') +
      (next ? item(next, '下一篇', 'next') : '') + '</nav>';
  }

  function wrapTables(root) {
    var tables = root.querySelectorAll('table');
    for (var i = 0; i < tables.length; i++) {
      var t = tables[i];
      if (t.parentNode && t.parentNode.classList && t.parentNode.classList.contains('table-wrap')) continue;
      var w = document.createElement('div');
      w.className = 'table-wrap';
      t.parentNode.insertBefore(w, t);
      w.appendChild(t);
    }
  }

  function copyText(text, cb) {
    function fallback() {
      var ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed'; ta.style.top = '-1000px'; ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (e) {}
      document.body.removeChild(ta);
      return ok;
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () { cb(true); }, function () { cb(fallback()); });
    } else cb(fallback());
  }

  function addCopyButtons(root) {
    var pres = root.querySelectorAll('pre');
    for (var i = 0; i < pres.length; i++) {
      (function (pre) {
        var code = pre.querySelector('code');
        if (!code || pre.querySelector('.copy-btn')) return;
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'copy-btn';
        btn.textContent = '复制';
        btn.setAttribute('aria-label', '复制代码');
        btn.addEventListener('click', function () {
          copyText(code.textContent, function (ok) {
            btn.textContent = ok ? '已复制' : '复制失败';
            setTimeout(function () { btn.textContent = '复制'; }, 1200);
          });
        });
        pre.appendChild(btn);
      })(pres[i]);
    }
  }

  var mermaidWaiters = null;
  function loadMermaid(cb) {
    if (window.mermaid) { cb(null); return; }
    if (mermaidWaiters) { mermaidWaiters.push(cb); return; }
    mermaidWaiters = [cb];
    function flush(err) {
      var list = mermaidWaiters; mermaidWaiters = [];
      for (var i = 0; i < list.length; i++) list[i](err);
    }
    inject('vendor/mermaid.min.js', function () {
      if (!window.mermaid) { flush('load-fail'); return; }
      try {
        var css = getComputedStyle(document.documentElement);
        window.mermaid.initialize({
          startOnLoad: false,
          securityLevel: 'strict',
          theme: 'base',
          fontFamily: css.getPropertyValue('--sans').trim() || 'sans-serif',
          themeVariables: {
            background: '#fafafa',
            primaryColor: '#f1f3f5',
            primaryTextColor: '#343a40',
            primaryBorderColor: '#878e98',
            secondaryColor: '#e9ecef',
            tertiaryColor: '#fafafa',
            lineColor: '#878e98',
            textColor: '#343a40',
            clusterBkg: '#f1f3f5',
            clusterBorder: '#d0d5db',
            edgeLabelBackground: '#fafafa',
            noteBkgColor: '#f1f3f5',
            noteBorderColor: '#d0d5db',
            actorBkg: '#f1f3f5',
            actorBorder: '#878e98',
            actorTextColor: '#343a40',
            signalColor: '#565d68',
            signalTextColor: '#343a40',
            labelBoxBkgColor: '#e9ecef',
            labelBoxBorderColor: '#d0d5db',
            labelTextColor: '#343a40',
            loopTextColor: '#343a40'
          }
        });
      } catch (e) { flush('init-fail'); return; }
      flush(null);
    }, function () { flush('load-fail'); });
  }

  // 兼容旧语料：flowchart 节点标签里的 ()/{} 必须加引号，mermaid 才能解析
  function fixMermaidLabels(src) {
    return String(src).replace(/([\w\u4e00-\u9fff-]+)\[([^\[\]\n]*)\]/g, function (m, id, inner) {
      if (/^[\(\[\{>"']/.test(inner)) return m; // 其他形状或已引用
      if (!/[(){}]/.test(inner)) return m;
      return id + '["' + inner.replace(/"/g, '&quot;') + '"]';
    });
  }

  function renderMermaid(root) {
    var codes = root.querySelectorAll('pre > code.language-mermaid');
    if (!codes.length) return;
    var blocks = [];
    for (var i = 0; i < codes.length; i++) {
      var fig = document.createElement('figure');
      fig.className = 'diagram';
      fig.setAttribute('data-src', codes[i].textContent || '');
      codes[i].parentNode.parentNode.replaceChild(fig, codes[i].parentNode);
      blocks.push(fig);
    }
    loadMermaid(function (err) {
      for (var j = 0; j < blocks.length; j++) {
        (function (fig, n) {
          if (!fig.isConnected) return;
          var src = fig.getAttribute('data-src') || '';
          var id = 'mmd-' + Date.now() + '-' + n;
          function fail(msg) {
            var stray = document.getElementById('d' + id);
            if (stray) stray.parentNode.removeChild(stray);
            if (!fig.isConnected) return;
            fig.innerHTML = '<p class="diagram-error">' + msg + '</p>' +
              '<pre class="mermaid-fallback"><code>' + esc(src) + '</code></pre>';
          }
          if (err) { fail('图表组件加载失败，已显示源码。'); return; }
          var p;
          try { p = window.mermaid.render(id, fixMermaidLabels(src)); } catch (e) { p = Promise.reject(e); }
          p.then(function (out) {
            if (!fig.isConnected) return;
            var svgText = typeof out === 'string' ? out : (out && out.svg);
            if (!svgText) { fail('图表渲染失败，已显示源码。'); return; }
            fig.innerHTML = svgText;
            var svg = fig.querySelector('svg');
            if (svg) {
              svg.setAttribute('role', 'img');
              // 按图自身视口宽度渲染（上限为阅读列 2 倍）：宽图在容器内横向滚动，而不是缩到不可读
              var vb = (svg.getAttribute('viewBox') || '').split(/[ ,]+/);
              var w = parseFloat(vb[2]);
              if (w > 0) {
                var cap = Math.max(720, Math.round((fig.clientWidth || 0) * 2));
                svg.removeAttribute('style');
                svg.setAttribute('width', String(Math.round(Math.min(w, cap))));
              }
            }
          }, function () { fail('图表渲染失败，已显示源码。'); });
        })(blocks[j], j);
      }
    });
  }

  function enhanceArticle() {
    var body = $('r-body');
    if (!body) return;
    wrapTables(body);
    renderMermaid(body);
    addCopyButtons(body);
    requestAnimationFrame(updateProgress);
  }

  /* ---------- FSA 彩蛋（DESIGN §4 D）：浏览器直开本地目录，手边无 mad 二进制时的兜底 ---------- */
  var fsa = null; // { recs, md: {path: text}, files: {path: File}, blobs: {path: url} }
  function fsaSupported() { return typeof window.showDirectoryPicker === 'function'; }

  function fsaChapterCount(records) {
    var counts = {}, order = [];
    for (var i = 0; i < records.length; i++) {
      var s = records[i].s;
      if (!counts[s]) { counts[s] = 0; order.push(s); }
      counts[s]++;
    }
    order.sort();
    return order.map(function (s) { return { n: s, c: counts[s], p: s + '/' }; });
  }

  async function fsaWalk(dirHandle, prefix, depth, out) {
    if (depth > 8) return;
    for await (var entry of dirHandle.values()) {
      var name = entry.name;
      if (name.charAt(0) === '.' || name === 'node_modules' || name === 'mad-data') continue;
      var rel = prefix ? prefix + '/' + name : name;
      if (entry.kind === 'directory') {
        await fsaWalk(entry, rel, depth + 1, out);
        continue;
      }
      var lower = name.toLowerCase();
      if (lower.slice(-3) !== '.md' && lower.slice(-5) !== '.html') continue;
      var file = await entry.getFile();
      var raw = await file.text();
      var section = prefix || '_root';
      if (lower.slice(-5) === '.html') {
        var m = /<title[^>]*>([\s\S]*?)<\/title>/i.exec(raw);
        out.recs.push({ t: m ? m[1].trim() : name, p: rel, s: section, x: '', k: 'page' });
        out.files[rel] = file;
        continue;
      }
      var stripped = raw.replace(/^\uFEFF/, '');
      var fm = /^---\r?\n([\s\S]*?)\r?\n---\r?\n/.exec(stripped);
      var body = stripped, title = '', summary = '', date = '', meta = {};
      if (fm) {
        body = stripped.slice(fm[0].length);
        var km, keyRe = /^([^:\s]+)\s*:\s*(.*)$/gm;
        while ((km = keyRe.exec(fm[1]))) {
          var v = km[2].trim().replace(/^["']|["']$/g, '');
          meta[km[1]] = v;
          if (km[1] === 'title' && !title) title = v;
          else if (km[1] === 'name_zh' && !title) title = v;
          else if (km[1] === 'summary' && !summary) summary = v;
          else if ((km[1] === 'updated' || km[1] === 'created') && !date && /^\d{4}-\d{2}(-\d{2})?$/.test(v)) date = v;
        }
      }
      if (!title) {
        var h = /^#\s+(.+)$/m.exec(body);
        title = h ? h[1].trim() : name.replace(/\.md$/i, '');
      }
      if (!summary) {
        var paras = body.split(/\n\s*\n/);
        for (var pi = 0; pi < paras.length; pi++) {
          var line = paras[pi].trim();
          if (!line || line.charAt(0) === '#' || line === '---') continue;
          if (line.charAt(0) === '>') {
            line = line.replace(/^>\s*/gm, '');
            if (line.indexOf('中文简称') === 0) continue;
          }
          summary = line.replace(/[*_>#~]+|\[\[|\]\]|\[|\]\([^)]*\)/g, '').slice(0, 300);
          break;
        }
      }
      out.recs.push({ t: title, p: rel, s: section, d: date, x: summary, k: 'md' });
      out.md[rel] = body;
      out.meta[rel] = meta;
    }
  }

  async function enterFsa() {
    var handle;
    try {
      handle = await window.showDirectoryPicker({ mode: 'read' });
    } catch (e) {
      return; // 用户取消
    }
    $('statusbar').textContent = '正在索引本地目录…';
    var out = { recs: [], md: {}, meta: {}, files: {}, blobs: {} };
    var t0 = Date.now();
    await fsaWalk(handle, '', 0, out);
    fsa = out;
    index = { protocol: PROTOCOL, count: out.recs.length, records: out.recs };
    var pb = document.getElementById('proto-banner');
    if (pb) pb.parentNode.removeChild(pb);
    tree = { chapters: fsaChapterCount(out.recs) };
    pageTree = buildPageTree(out.recs);
    expanded = {};
    inverted = null;
    resetPathCaches();
    curKey = null;
    lastSrcKey = null;
    state.src = ''; state.read = '';
    renderTabs(); renderTree();
    setReader(false);
    renderResults();
    $('statusbar').textContent = '本地目录「' + handle.name + '」· ' + out.recs.length +
      ' 页 · 索引耗时 ' + (Date.now() - t0) + 'ms（线性检索，无倒排）';
  }

  /* ---------- 路由 ---------- */
  function parseHash() {
    var out = { q: '', p: '', read: '', src: '' };
    location.hash.replace(/^#/, '').split('&').forEach(function (kv) {
      if (!kv) return;
      var i = kv.indexOf('=');
      if (i < 0) return;
      var k = kv.slice(0, i);
      if (k in out) out[k] = decodeURIComponent(kv.slice(i + 1));
    });
    return out;
  }
  function commit() {
    var parts = [];
    // 当前加载源不等于 state.src 时必须写 src：否则切回默认源时 src 被省略，
    // apply() 按 curKey 回填，会「点了没反应」
    if (state.src && (state.src !== defaultSrc || state.src !== curKey)) parts.push('src=' + encodeURIComponent(state.src));
    if (state.q) parts.push('q=' + encodeURIComponent(state.q));
    if (state.p) parts.push('p=' + encodeURIComponent(state.p));
    if (state.read) parts.push('read=' + encodeURIComponent(state.read));
    var target = parts.length ? '#' + parts.join('&') : '';
    // 末态清空必须写回 URL（hash=''）：直接 apply 会从旧 hash 恢复状态，
    // 清除过滤/再点同章节取消选中会“点了没反应”
    if (target === location.hash) { apply(); return; }
    location.hash = target;
  }
  var defaultSrc = '';
  function apply() {
    state = { q: '', p: '', read: '', src: '', sel: 0 };
    var h = parseHash();
    state.q = h.q; state.p = h.p; state.read = h.read; state.src = h.src || curKey || '';
    if (!$('q') || $('q').value !== state.q) $('q').value = state.q;
    if (fsa) { // FSA 模式：数据已在内存，直渲染
      renderTabs(); renderTree();
      if (state.read) { openRead(state.read); return; }
      setReader(false);
      renderResults();
      return;
    }
    ensureSources(function (sErr) {
      defaultSrc = (sources && sources.active) || '';
      if (sErr === 'protocol-mismatch') { renderTabs(); return; } // 顶部 banner 即提示，勿再报「未注册源」
      if (!state.src) state.src = defaultSrc;
      ensureSourceData(function (err0) {
        renderTabs(); renderTree();
        if (err0 === 'no-source') {
          $('statusbar').textContent = '';
          $('results-body').innerHTML = '';
          $('tree-nav').innerHTML = '<p class="r-note">未注册源。运行：<br><code>mad source add &lt;标签&gt; &lt;目录&gt;</code><br>然后 <code>mad build</code>。</p>';
          return;
        }
        if (err0 === 'protocol-mismatch') {
          // 横幅已置顶（showProtocolBanner）；数据态已清空，拒绝渲染
          $('statusbar').textContent = '';
          $('results-body').innerHTML = '';
          return;
        }
        var switched = curKey !== lastSrcKey;
        lastSrcKey = curKey;
        if (state.read) { openRead(state.read); renderResults(); return; }
        // 切源且未指定检索/章节时，落在源的默认打开页（entry）；返回结果不受影响
        var entry = sourceEntry(curKey);
        if (switched && entry && !state.q && !state.p) {
          state.read = entry;
          openRead(entry);
          renderResults();
          return;
        }
        setReader(false);
        renderResults();
      });
    });
  }

  /* ---------- 焦点与顶栏测量 ---------- */
  function focusMain() {
    var m = $('main');
    if (m && typeof m.focus === 'function') m.focus();
  }
  function measureTopbar() {
    var tb = document.querySelector('.topbar');
    if (tb) document.documentElement.style.setProperty('--topbar-h', tb.offsetHeight + 'px');
  }

  /* ---------- 键盘流 ---------- */
  function bind() {
    window.addEventListener('hashchange', apply);
    window.addEventListener('resize', function () { measureTopbar(); updateProgress(); });
    window.addEventListener('load', measureTopbar);
    measureTopbar();
    var timer = null;
    $('q').addEventListener('input', function () {
      clearTimeout(timer);
      timer = setTimeout(function () {
        state.q = $('q').value.trim();
        state.sel = 0;
        if (state.read) { state.read = ''; setReader(false); }
        commit();
      }, 160);
    });
    $('q').addEventListener('keydown', function (e) {
      var n = search(state.q).length;
      if (e.key === 'ArrowDown' && n) { state.sel = Math.min(state.sel + 1, n - 1); renderResults(); e.preventDefault(); }
      else if (e.key === 'ArrowUp' && n) { state.sel = Math.max(state.sel - 1, 0); renderResults(); e.preventDefault(); }
      else if (e.key === 'Enter' && n) {
        var hits = search(state.q);
        var r = hits[Math.min(state.sel, hits.length - 1)].rec;
        state.read = r.p; commit();
      }
    });
    $('q-form').addEventListener('submit', function (e) { e.preventDefault(); });
    $('r-back').addEventListener('click', function () { state.read = ''; commit(); focusMain(); });
    $('toc-hide').addEventListener('click', function () { setTocCollapsed(true); });
    $('toc-show').addEventListener('click', function () { setTocCollapsed(false); });
    $('toc-nav').addEventListener('click', function (e) {
      var a = e.target.closest ? e.target.closest('a[data-toc]') : null;
      if (!a) return;
      e.preventDefault();
      var el = document.getElementById(a.getAttribute('data-toc'));
      if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' });
      for (var i = 0; i < tocLinks.length; i++) tocLinks[i].classList.toggle('active', tocLinks[i] === a);
    });
    var tocTick = false;
    window.addEventListener('scroll', function () {
      if (tocTick) return;
      tocTick = true;
      requestAnimationFrame(function () { tocTick = false; updateTocActive(); updateProgress(); });
    }, { passive: true });
    document.addEventListener('click', function (e) {
      var tr = e.target.closest ? e.target.closest('tr.hit') : null;
      if (tr) {
        state.read = tr.getAttribute('data-path');
        state.sel = +tr.getAttribute('data-i') || 0;
        commit();
        focusMain(); // 阅读器在 main 内：焦点随内容走
        return;
      }
      var tab = e.target.closest ? e.target.closest('.tab[data-key]') : null;
      if (tab) {
        var tabKey = tab.getAttribute('data-key');
        state.src = tabKey; // 写 hash = 深链可分享（§2.4）
        state.p = ''; // 章节过滤是源内前缀，换源即失效
        state.read = sourceEntry(tabKey);
        setReader(false);
        commit();
        focusMain();
        return;
      }
      var pf = e.target.closest ? e.target.closest('[data-prefix]') : null;
      if (pf) {
        // 选章节/目录 = 回列表视图；选中同时展开该层，再点取消选中
        var pfx = pf.getAttribute('data-prefix');
        if (state.p === pfx) {
          state.p = '';
          expanded[pfx] = false;
        } else {
          state.p = pfx;
          expanded[pfx] = true;
        }
        state.sel = 0;
        state.read = '';
        setReader(false);
        renderTree(); renderResults(); commit();
        focusMain();
        return;
      }
      var fn = e.target.closest ? e.target.closest('button.file-node[data-path]') : null;
      if (fn) {
        state.read = fn.getAttribute('data-path');
        commit();
        focusMain();
        return;
      }
      if (e.target.id === 'clear-prefix') {
        state.p = '';
        renderTree(); renderResults(); commit();
        focusMain();
        return;
      }
      if (e.target.id === 'empty-clear-q') {
        // 空态引导：清关键词（保章节），哈希路由回列表态
        state.q = '';
        $('q').value = '';
        state.sel = 0;
        commit();
        focusMain();
      }
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === '/' && document.activeElement !== $('q')) {
        e.preventDefault(); $('q').focus(); $('q').select();
      } else if (e.key === 'Escape' && state.read) {
        state.read = ''; commit(); focusMain();
      } else if ((e.key === '[' || e.key === ']') && state.read) {
        var recs = (index && index.records) || [];
        for (var i = 0; i < recs.length; i++) {
          if (recs[i].p === state.read) {
            var ni = e.key === '[' ? i - 1 : i + 1;
            if (ni >= 0 && ni < recs.length) { state.read = recs[ni].p; commit(); }
            break;
          }
        }
      }
    });
  }

  /* ---------- 启动 ---------- */
  bind();
  if (fsaSupported()) {
    $('fsa-btn').hidden = false;
    $('fsa-btn').addEventListener('click', function () { enterFsa(); });
  }
  apply();
  // serve 模式热重载（M3）：内容变更 → SSE → 刷新（file:// 无此端点，静默跳过）
  if (ONLINE && window.EventSource) {
    try {
      var es = new EventSource('/events');
      es.onmessage = function () { location.reload(); };
    } catch (e) { /* 忽略：SSE 不可用即手动刷新 */ }
  }
})();
