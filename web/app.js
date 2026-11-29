/* pvc-core reader — vanilla JS，与 Go 索引器共用 §3 协议。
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

  var sources = null;   // window.__PVC_SOURCES__
  var index = null;     // window.__PVC_INDEX__（当前源）
  var tree = null;      // window.__PVC_TREE__
  var inverted = null;  // window.__PVC_INVERTED__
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
      sources = window.__PVC_SOURCES__ || null;
      cb(sources ? null : 'sources-missing');
    }, function () { cb('sources-fail'); });
  }

  function activeInfo() {
    if (!sources || !sources.sources || !sources.sources.length) return null;
    for (var i = 0; i < sources.sources.length; i++) {
      if (sources.sources[i].key === sources.active) return sources.sources[i];
    }
    return sources.sources[0];
  }

  var curKey = null;
  function sourceByKey(key) {
    if (!sources || !sources.sources) return null;
    for (var i = 0; i < sources.sources.length; i++) {
      if (sources.sources[i].key === key) return sources.sources[i];
    }
    return null;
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
      index = window.__PVC_INDEX__ || null;
      inject(base + 'tree.js', function () {
        tree = window.__PVC_TREE__ || null;
        inject(base + 'inverted.js', function () {
          inverted = window.__PVC_INVERTED__ || null;
          curKey = key;
          pathSet = null;
          renderTree(); renderTabs();
          cb(null);
        }, function () {
          inverted = null; curKey = key;
          pathSet = null;
          renderTree(); renderTabs();
          cb(null); // 无倒排（旧产物）→ 线性兜底
        });
      }, function () { cb('tree-fail'); });
    }, function () { cb('index-fail'); });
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
    if (state.p) {
      hits = hits.filter(function (h) { return h.rec.p.indexOf(state.p) === 0; });
    }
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
    if (fsa) { el.innerHTML = '<span class="tab active">📁 本地目录</span>'; return; }
    if (!sources || !sources.sources) { el.innerHTML = ''; return; }
    var h = '';
    for (var i = 0; i < sources.sources.length; i++) {
      var it = sources.sources[i];
      h += '<button type="button" role="tab" class="tab' + (it.key === curKey ? ' active' : '') +
        '" data-key="' + esc(it.key) + '" aria-selected="' + (it.key === curKey) + '">' +
        esc(it.key) + ' · ' + esc(it.name) +
        (it.count ? '<span class="count">' + it.count + '</span>' : '') + '</button>';
    }
    el.innerHTML = h;
  }

  function renderTree() {
    var el = $('tree-nav');
    if (!tree || !tree.chapters) { el.innerHTML = '<p class="r-note">树数据未加载。</p>'; return; }
    var h = '<ul>';
    for (var i = 0; i < tree.chapters.length; i++) {
      var c = tree.chapters[i];
      var sel = state.p === c.p ? ' class="active"' : '';
      h += '<li><button type="button" data-prefix="' + esc(c.p) + '"' + sel + '>' +
        esc(c.n) + '<span class="count">' + c.c + '</span></button></li>';
    }
    h += '</ul>';
    if (state.p) {
      h += '<button type="button" id="clear-prefix" class="btn">清除章节过滤（' + esc(state.p) + '）</button>';
    }
    el.innerHTML = h;
  }

  function renderResults() {
    var hits = state.q ? search(state.q) : [];
    var body = $('results-body');
    var bar = $('statusbar');
    if (!state.q) {
      bar.textContent = fsa ? ('📁 本地目录 · ' + index.count + ' 页 · 输入关键词开始检索（/ 聚焦）')
        : index ? ('当前源 ' + curKey + ' · ' + index.count + ' 页 · 输入关键词开始检索（/ 聚焦）') : '正在加载数据…';
      body.innerHTML = '';
      return;
    }
    bar.innerHTML = '命中 <b>' + hits.length + '</b> 条' +
      (state.p ? ' · 限定章节 <code>' + esc(state.p) + '</code>' : '') +
      (curKey && !fsa ? ' · 源 <b>' + esc(curKey) + '</b>' : '');
    var h = '';
    for (var i = 0; i < hits.length; i++) {
      var r = hits[i].rec;
      h += '<tr class="hit" data-i="' + i + '" data-path="' + esc(r.p) + '"' +
        (i === state.sel ? ' style="background:var(--paper-2)"' : '') + '>' +
        '<td>' + esc(r.t) + (hits[i].alias ? ' <span class="dim" style="color:var(--muted)">（别名命中）</span>' : '') + '</td>' +
        '<td class="p">' + esc(r.p) + '</td>' +
        '<td class="s">' + esc(r.s) + '</td></tr>';
    }
    body.innerHTML = h;
  }

  /* ---------- 双轨阅读 ---------- */
  var pathSet = null;
  function inIndex(p) {
    if (!pathSet) {
      pathSet = {};
      var recs = (index && index.records) || [];
      for (var i = 0; i < recs.length; i++) pathSet[recs[i].p] = true;
    }
    return pathSet[p];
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

  function preprocessMD(text, pageDir) {
    var pc = protectCode(text);
    var t = pc.text;
    t = t.replace(WL_RE, function (_, target, label) {
      label = (label || target).trim();
      var stem = target.replace(/\\/g, '/').split('/').pop().replace(/\.md$/, '');
      if (inIndex(stem) || inIndex(target.replace(/\\/g, '/'))) {
        return '<a class="wl" href="#read=' + encodeURIComponent(normPath(target.replace(/\\/g, '/'))) + '">' + esc(label) + '</a>';
      }
      return '<span class="wikilink-miss" title="未解析：' + esc(target) + '">' + esc(label) + '</span>';
    });
    t = t.replace(/(?<!!)\[([^\]]+)\]\(([^)\s]+)\)/g, function (_, label, target) {
      if (/^(https?:|mailto:|#)/.test(target)) return _;
      var clean = target.split('#')[0];
      if (!clean || !/\.md$/i.test(clean)) return _;
      var abs = normPath(pageDir ? pageDir + '/' + clean : clean);
      if (inIndex(abs)) {
        return '<a href="#read=' + encodeURIComponent(abs) + '">' + esc(label) + '</a>';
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
      var sh = (window.__PVC_SHARDS__ || {})[key];
      cb(sh && sh[path] != null ? null : 'missing', sh ? sh[path] : null);
    }, function () { cb('load-fail'); });
  }

  function fileURL(info, rel) {
    if (ONLINE) return 'src/' + encodeURIComponent(info.key) + '/' + encodeURI(rel);
    return 'file://' + (info.root || '') + '/' + encodeURI(rel);
  }

  function openRead(path) {
    if (fsa) { openReadFsa(path); return; }
    ensureSourceData(function (err0) {
      var info = activeInfo();
      var recs = (index && index.records) || [];
      var rec = null;
      for (var i = 0; i < recs.length; i++) if (recs[i].p === path) { rec = recs[i]; break; }
      setReader(true);
      $('r-crumb').textContent = path;
      $('r-title').textContent = rec ? rec.t : path;
      $('r-body').innerHTML = '';
      $('r-tools').innerHTML = '';
      if (!rec) { $('r-body').innerHTML = '<p class="r-note">该路径不在索引中。</p>'; return; }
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
          $('r-body').innerHTML = '<p class="r-note">分片未加载（' + esc(String(err)) + '）。运行 pvc build 后重试。</p>';
          return;
        }
        if (!md) {
          $('r-body').innerHTML = '<pre class="r-note">markdown-it 未加载：\n' + esc(mdText.slice(0, 4000)) + '</pre>';
          return;
        }
        // 剥 frontmatter（分片存原始文件；渲染从正文开始）
        mdText = mdText.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, '');
        $('r-body').innerHTML = md.render(preprocessMD(mdText, pageDir));
      });
    });
  }

  function openReadFsa(path) {
    var recs = (index && index.records) || [];
    var rec = null;
    for (var i = 0; i < recs.length; i++) if (recs[i].p === path) { rec = recs[i]; break; }
    setReader(true);
    $('r-crumb').textContent = path;
    $('r-title').textContent = rec ? rec.t : path;
    $('r-body').innerHTML = '';
    $('r-tools').innerHTML = '';
    if (!rec) { $('r-body').innerHTML = '<p class="r-note">该路径不在索引中。</p>'; return; }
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
    mdText = mdText.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, '');
    $('r-body').innerHTML = md.render(preprocessMD(mdText, pageDir));
  }

  function setReader(on) {
    $('reader').hidden = !on;
    $('results').hidden = on;
    $('statusbar').hidden = on;
  }

  /* ---------- FSA 彩蛋（DESIGN §4 D）：浏览器直开本地目录，手边无 pvc 二进制时的兜底 ---------- */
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
      if (name.charAt(0) === '.' || name === 'node_modules' || name === 'pvc-data') continue;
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
      var body = stripped, title = '', summary = '', date = '';
      if (fm) {
        body = stripped.slice(fm[0].length);
        var km, keyRe = /^([A-Za-z_]+):\s*(.*)$/gm;
        while ((km = keyRe.exec(fm[1]))) {
          var v = km[2].trim().replace(/^["']|["']$/g, '');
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
    var out = { recs: [], md: {}, files: {}, blobs: {} };
    var t0 = Date.now();
    await fsaWalk(handle, '', 0, out);
    fsa = out;
    index = { protocol: 1, count: out.recs.length, records: out.recs };
    tree = { chapters: fsaChapterCount(out.recs) };
    inverted = null;
    pathSet = null;
    curKey = null;
    state.src = ''; state.read = '';
    renderTabs(); renderTree();
    setReader(false);
    renderResults();
    $('statusbar').textContent = '📁 本地目录「' + handle.name + '」· ' + out.recs.length +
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
    if (state.src && state.src !== defaultSrc) parts.push('src=' + encodeURIComponent(state.src));
    if (state.q) parts.push('q=' + encodeURIComponent(state.q));
    if (state.p) parts.push('p=' + encodeURIComponent(state.p));
    if (state.read) parts.push('read=' + encodeURIComponent(state.read));
    var h = '#' + parts.join('&');
    if (h === '#' || h === location.hash) { apply(); return; }
    location.hash = parts.length ? parts.join('&') : '';
  }
  var defaultSrc = '';
  function apply() {
    state = { q: '', p: '', read: '', src: '', sel: 0 };
    var h = parseHash();
    state.q = h.q; state.p = h.p; state.read = h.read; state.src = h.src;
    if (!document.activeElement || document.activeElement.id !== 'q') $('q').value = state.q;
    if (fsa) { // FSA 模式：数据已在内存，直渲染
      renderTabs(); renderTree();
      if (state.read) { openRead(state.read); return; }
      setReader(false);
      renderResults();
      return;
    }
    ensureSources(function () {
      defaultSrc = (sources && sources.active) || '';
      if (!state.src) state.src = defaultSrc;
      ensureSourceData(function (err0) {
        renderTabs(); renderTree();
        if (err0 === 'no-source') {
          $('statusbar').textContent = '';
          $('results-body').innerHTML = '';
          $('tree-nav').innerHTML = '<p class="r-note">未注册源。运行：<br><code>pvc source add &lt;标签&gt; &lt;目录&gt;</code><br>然后 <code>pvc build</code>。</p>';
          return;
        }
        if (state.read) { openRead(state.read); renderResults(); return; }
        setReader(false);
        renderResults();
      });
    });
  }

  /* ---------- 键盘流 ---------- */
  function bind() {
    window.addEventListener('hashchange', apply);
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
    $('r-back').addEventListener('click', function () { state.read = ''; commit(); });
    document.addEventListener('click', function (e) {
      var tr = e.target.closest ? e.target.closest('tr.hit') : null;
      if (tr) {
        state.read = tr.getAttribute('data-path');
        state.sel = +tr.getAttribute('data-i') || 0;
        commit();
        return;
      }
      var tab = e.target.closest ? e.target.closest('.tab[data-key]') : null;
      if (tab) {
        state.src = tab.getAttribute('data-key'); // 写 hash = 深链可分享（§2.4）
        state.read = '';
        setReader(false);
        commit();
        return;
      }
      var pf = e.target.closest ? e.target.closest('[data-prefix]') : null;
      if (pf) {
        state.p = state.p === pf.getAttribute('data-prefix') ? '' : pf.getAttribute('data-prefix');
        state.sel = 0;
        renderTree(); renderResults(); commit();
        return;
      }
      if (e.target.id === 'clear-prefix') {
        state.p = ''; renderTree(); renderResults(); commit();
      }
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === '/' && document.activeElement !== $('q')) {
        e.preventDefault(); $('q').focus(); $('q').select();
      } else if (e.key === 'Escape' && state.read) {
        state.read = ''; commit();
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
