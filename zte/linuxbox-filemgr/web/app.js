/* LinuxBox 文件管理 · RPKG 插件前端（无框架、无内联脚本，适配宿主 CSP script-src 'self'） */
(function () {
  'use strict';

  // 当前页面所在目录：宿主反代下为 /api/v1/rpkg-ui/<id>/，独立运行为 /。所有接口均使用相对路径。
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  var LS_KEY = 'zteplus.plugin.linuxbox-filemgr.lastPath';

  var ICON_DIR = '<svg viewBox="0 0 16 16" width="16" height="16" fill="currentColor" aria-hidden="true"><path d="M1.5 4A1.5 1.5 0 0 1 3 2.5h3.05c.4 0 .78.16 1.06.44l.9.9c.19.19.44.29.71.29H13A1.5 1.5 0 0 1 14.5 5.6v6.9A1.5 1.5 0 0 1 13 14H3a1.5 1.5 0 0 1-1.5-1.5V4z"/></svg>';
  var ICON_FILE = '<svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.3" aria-hidden="true"><path d="M4 1.8h5.2L12.5 5v9.2H4z" stroke-linejoin="round"/><path d="M9 1.8V5h3.3" stroke-linejoin="round"/></svg>';
  var ICON_LINK = '<svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" aria-hidden="true"><path d="M6.5 9.5l3-3"/><path d="M8.2 4.8l1-1a2.6 2.6 0 0 1 3.7 3.7l-1 1"/><path d="M7.8 11.2l-1 1a2.6 2.6 0 0 1-3.7-3.7l1-1"/></svg>';
  var ICON_OTHER = '<svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="8" cy="8" r="5.2"/><path d="M8 5.6v2.6l1.8 1.2" stroke-linecap="round"/></svg>';

  var state = {
    meta: null,
    path: '/',
    entries: [],
    total: 0,
    disk: null,
    sel: new Set(),
    readonly: false,
    showHidden: true,
    maxEditKB: 512,
    loading: false,
    search: null // { root, q, scanned, truncated, timedOut }
  };

  var editor = null; // { path, name, dirty, textarea, saving }
  var preview = null; // { path, name, size, mtime }
  var els = {};
  var loadSeq = 0;
  var msgTimer = 0;

  // ---------- 工具 ----------

  function $(id) { return document.getElementById(id); }

  function apiURL(name, params) {
    var u = BASE + 'api/' + name;
    if (params) {
      var sp = new URLSearchParams();
      Object.keys(params).forEach(function (k) {
        if (params[k] !== undefined && params[k] !== null) sp.set(k, String(params[k]));
      });
      var q = sp.toString();
      if (q) u += '?' + q;
    }
    return u;
  }

  function api(name, params, opts) {
    return fetch(apiURL(name, params), opts || {}).then(function (res) {
      return res.json().catch(function () { return null; }).then(function (data) {
        if (!res.ok || !data || data.ok === false) {
          var err = new Error((data && (data.message || data.error)) || ('HTTP ' + res.status));
          err.code = data && data.error;
          err.status = res.status;
          err.data = data;
          throw err;
        }
        return data;
      });
    });
  }

  function postJSON(name, params, body) {
    return api(name, params, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body)
    });
  }

  function toast(msg, tone) {
    var sdk = window.ZTEPlusSDK;
    if (sdk && typeof sdk.toast === 'function') {
      try { sdk.toast(msg, tone || 'ok'); } catch (_) { /* ignore */ }
    }
  }

  function syncHeight() {
    var sdk = window.ZTEPlusSDK;
    if (sdk && typeof sdk.syncHeight === 'function') {
      try { sdk.syncHeight(); } catch (_) { /* ignore */ }
    }
  }

  function joinPath(dir, name) {
    if (dir === '/') return '/' + name;
    return dir.replace(/\/+$/, '') + '/' + name;
  }

  function parentOf(p) {
    if (!p || p === '/') return '/';
    var i = p.lastIndexOf('/');
    if (i < 0) return p;
    if (i === 0) return '/';
    var par = p.slice(0, i);
    if (/^[A-Za-z]:$/.test(par)) return par + '/';
    return par;
  }

  function baseName(p) {
    if (!p) return '';
    var s = p.replace(/\/+$/, '');
    var i = s.lastIndexOf('/');
    return i < 0 ? s : s.slice(i + 1);
  }

  function crumbs(p) {
    var out = [];
    if (p === '/') return [{ label: '/', path: '/' }];
    if (p.charAt(0) !== '/') {
      // 仅本地联调出现（Windows 盘符路径），保持面包屑可用
      var idx = p.indexOf('/');
      var drive = idx < 0 ? p : p.slice(0, idx);
      out.push({ label: drive, path: drive + '/' });
      var rest = idx < 0 ? [] : p.slice(idx + 1).split('/').filter(Boolean);
      var acc = drive;
      rest.forEach(function (s) { acc += '/' + s; out.push({ label: s, path: acc }); });
      return out;
    }
    out.push({ label: '/', path: '/' });
    var segs = p.split('/').filter(Boolean);
    var cur = '';
    segs.forEach(function (s) { cur += '/' + s; out.push({ label: s, path: cur }); });
    return out;
  }

  function fmtSize(n) {
    if (n === null || n === undefined) return '—';
    if (n < 1024) return n + ' B';
    var units = ['KiB', 'MiB', 'GiB', 'TiB'];
    var v = n;
    var i = -1;
    do { v /= 1024; i++; } while (v >= 1024 && i < units.length - 1);
    return (v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)) + ' ' + units[i];
  }

  function pad2(n) { return n < 10 ? '0' + n : '' + n; }

  function fmtTime(sec) {
    if (!sec) return '—';
    var d = new Date(sec * 1000);
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  }

  function isImage(name) {
    return /\.(png|jpe?g|gif|webp|bmp|svg|ico|avif)$/i.test(name || '');
  }

  function validateName(v) {
    if (!v) return '名称不能为空';
    if (v === '.' || v === '..') return '名称不能为 . 或 ..';
    if (/[\/\\\u0000]/.test(v)) return '名称不能包含斜杠或空字符';
    if (v.length > 255) return '名称过长（最多 255 个字符）';
    return '';
  }

  // ---------- 提示条 ----------

  function banner(text, tone) {
    var el = els.msg;
    el.textContent = text;
    el.className = 'hint fm-msg ' + (tone === 'ok' ? 'green' : tone === 'err' ? 'red' : tone === 'warn' ? 'amber' : 'blue');
    el.hidden = false;
    if (msgTimer) clearTimeout(msgTimer);
    if (tone !== 'err') {
      msgTimer = setTimeout(function () { el.hidden = true; }, 7000);
    }
    syncHeight();
  }

  // ---------- 渲染 ----------

  function renderMeta() {
    var m = state.meta;
    var bits = ['v' + (m.version || '?'), m.arch || ''];
    if (m.pluginVersion && m.pluginVersion !== m.version) bits.push('插件 ' + m.pluginVersion);
    if (m.usb && m.usb.active) bits.push('USB 数据目录已启用');
    els.sub.textContent = bits.filter(Boolean).join(' · ');
    els.roots.textContent = '';
    (m.roots || []).forEach(function (r) {
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'fm-root';
      b.dataset.path = r.path;
      b.textContent = r.label;
      b.title = r.path;
      b.addEventListener('click', function () { load(r.path); });
      els.roots.appendChild(b);
    });
  }

  function markRoots() {
    var kids = els.roots.children;
    var best = null;
    var bestLen = -1;
    for (var i = 0; i < kids.length; i++) {
      var p = kids[i].dataset.path;
      var hit = state.path === p || (p !== '/' && state.path.indexOf(p + '/') === 0);
      kids[i].classList.remove('active');
      if (hit && p.length > bestLen) { bestLen = p.length; best = kids[i]; }
    }
    if (best) best.classList.add('active');
  }

  function renderCrumb() {
    var hasSel = state.sel.size > 0;
    els.crumb.hidden = hasSel;
    els.selbar.hidden = !hasSel;
    if (hasSel) {
      els.selinfo.textContent = '已选 ' + state.sel.size + ' 项';
      return;
    }
    els.crumb.textContent = '';
    var segs = crumbs(state.path);
    segs.forEach(function (s, i) {
      if (i > 0) {
        var sep = document.createElement('span');
        sep.className = 'fm-sep';
        sep.textContent = '/';
        els.crumb.appendChild(sep);
      }
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'fm-crumb-item' + (i === segs.length - 1 ? ' cur' : '');
      b.textContent = s.label;
      b.title = s.path;
      b.addEventListener('click', function () { load(s.path); });
      els.crumb.appendChild(b);
    });
    els.crumb.scrollLeft = els.crumb.scrollWidth;
  }

  function renderStatus() {
    var s;
    if (state.search) {
      s = '搜索「' + state.search.q + '」：' + state.total + ' 项 · 扫描 ' + state.search.scanned + ' 项';
      if (state.search.truncated) s += state.search.timedOut ? ' · 已截断（超时）' : ' · 结果已截断';
      if (state.sel.size) s += ' · 已选 ' + state.sel.size + ' 项';
      els.stat.textContent = s;
    } else {
      var shown = state.entries.length;
      s = state.total > shown ? ('显示前 ' + shown + ' 项 · 共 ' + state.total + ' 项') : ('共 ' + state.total + ' 项');
      if (state.sel.size) s += ' · 已选 ' + state.sel.size + ' 项';
      els.stat.textContent = s;
    }
    if (state.disk && state.disk.total) {
      els.disk.textContent = '可用 ' + fmtSize(state.disk.free) + ' / 共 ' + fmtSize(state.disk.total);
    } else {
      els.disk.textContent = '';
    }
    els.mode.hidden = !state.readonly;
  }

  function renderSearchBar() {
    if (!state.search) {
      els.searchbar.hidden = true;
      return;
    }
    els.searchbar.hidden = false;
    var t = '在 ' + state.search.root + ' 下搜索「' + state.search.q + '」：找到 ' + state.total + ' 项';
    if (state.search.truncated) {
      t += '（已截断' + (state.search.timedOut ? '，超时' : '') + '，共扫描 ' + state.search.scanned + ' 项）';
    } else {
      t += '，扫描 ' + state.search.scanned + ' 项';
    }
    els.searchinfo.textContent = t;
  }

  function makeOpButton(label, title, cls, onClick, disabled) {
    var b = document.createElement('button');
    b.type = 'button';
    b.className = 'fm-op' + (cls ? ' ' + cls : '');
    b.textContent = label;
    if (title) b.title = title;
    b.disabled = !!disabled;
    b.addEventListener('click', function (ev) { ev.stopPropagation(); onClick(); });
    return b;
  }

  function buildRow(e) {
    var tr = document.createElement('tr');
    tr.dataset.path = e.path;
    if (state.sel.has(e.path)) tr.className = 'sel';

    var tdChk = document.createElement('td');
    tdChk.className = 'fm-col-chk';
    var chk = document.createElement('input');
    chk.type = 'checkbox';
    chk.checked = state.sel.has(e.path);
    chk.setAttribute('aria-label', '选择 ' + e.name);
    chk.addEventListener('change', function () { toggleSel(e.path, chk.checked); });
    tdChk.appendChild(chk);
    tr.appendChild(tdChk);

    var tdName = document.createElement('td');
    var wrap = document.createElement('div');
    wrap.className = 'fm-name';
    var ic = document.createElement('span');
    ic.className = 'fm-ico' + (e.isDir ? ' is-dir' : '');
    ic.innerHTML = e.isDir ? ICON_DIR : (e.kind === 'symlink' ? ICON_LINK : (e.kind === 'file' ? ICON_FILE : ICON_OTHER));
    wrap.appendChild(ic);
    var nb = document.createElement('button');
    nb.type = 'button';
    nb.className = 'fm-name-btn';
    nb.textContent = e.name;
    nb.title = e.name;
    nb.addEventListener('click', function () { activate(e); });
    wrap.appendChild(nb);
    if (e.kind === 'symlink' && e.target) {
      var tg = document.createElement('span');
      tg.className = 'fm-target';
      tg.textContent = '→ ' + e.target;
      tg.title = e.target;
      wrap.appendChild(tg);
    }
    if (state.search && e.rel) {
      var rl = document.createElement('span');
      rl.className = 'fm-rel';
      rl.textContent = e.rel;
      rl.title = e.rel;
      wrap.appendChild(rl);
    }
    tdName.appendChild(wrap);
    tr.appendChild(tdName);

    var tdSize = document.createElement('td');
    tdSize.className = 'fm-size';
    tdSize.textContent = e.isDir ? '—' : fmtSize(e.size);
    tr.appendChild(tdSize);

    var tdMode = document.createElement('td');
    tdMode.className = 'fm-mode';
    tdMode.textContent = e.mode || '';
    tdMode.title = e.mode || '';
    tr.appendChild(tdMode);

    var tdTime = document.createElement('td');
    tdTime.className = 'fm-time';
    tdTime.textContent = fmtTime(e.mtime);
    tr.appendChild(tdTime);

    var tdOps = document.createElement('td');
    var ops = document.createElement('div');
    ops.className = 'fm-ops';
    if (!e.isDir) {
      var a = document.createElement('a');
      a.className = 'fm-op';
      a.href = apiURL('download', { path: e.path });
      a.download = e.name;
      a.textContent = '下载';
      a.title = '下载 ' + e.name;
      a.addEventListener('click', function (ev) { ev.stopPropagation(); });
      ops.appendChild(a);
    }
    if (!e.isDir && isExtractable(e.name)) {
      ops.appendChild(makeOpButton('解压', '解压到同名目录', '', function () { extractEntry(e); }, state.readonly));
    }
    if (e.kind !== 'symlink') {
      ops.appendChild(makeOpButton('权限', '修改权限（chmod）', '', function () { chmodEntry(e); }, state.readonly));
    }
    ops.appendChild(makeOpButton('重命名', '重命名', '', function () { renameEntry(e); }, state.readonly));
    ops.appendChild(makeOpButton('删除', '删除', 'danger', function () { deleteItems([e.path]); }, state.readonly));
    tdOps.appendChild(ops);
    tr.appendChild(tdOps);
    return tr;
  }

  function renderList() {
    var tb = els.list;
    tb.textContent = '';
    if (!state.entries.length) {
      els.empty.hidden = false;
      els.empty.textContent = state.loading ? '加载中…' : (state.search ? '没有匹配的文件或目录' : '空目录');
      els.chkall.checked = false;
      els.chkall.indeterminate = false;
      return;
    }
    els.empty.hidden = true;
    var frag = document.createDocumentFragment();
    state.entries.forEach(function (e) { frag.appendChild(buildRow(e)); });
    tb.appendChild(frag);
    syncChkAll();
  }

  function renderAll() {
    renderCrumb();
    renderSearchBar();
    renderList();
    renderStatus();
    markRoots();
    syncHeight();
  }

  function syncChkAll() {
    var n = state.entries.length;
    var picked = 0;
    state.entries.forEach(function (e) { if (state.sel.has(e.path)) picked++; });
    els.chkall.checked = n > 0 && picked === n;
    els.chkall.indeterminate = picked > 0 && picked < n;
  }

  function toggleSel(p, on) {
    if (on) state.sel.add(p); else state.sel.delete(p);
    var rows = els.list.children;
    for (var i = 0; i < rows.length; i++) {
      rows[i].classList.toggle('sel', state.sel.has(rows[i].dataset.path));
    }
    syncChkAll();
    renderCrumb();
    renderStatus();
    syncHeight();
  }

  // ---------- 数据加载 ----------

  function load(path) {
    var seq = ++loadSeq;
    state.loading = true;
    state.sel = new Set();
    state.search = null;
    if (els.searchbar) els.searchbar.hidden = true;
    if (els.q) els.q.value = '';
    api('list', { path: path, limit: 1000 }).then(function (data) {
      if (seq !== loadSeq) return;
      state.path = data.path;
      state.entries = data.entries || [];
      state.total = data.total || 0;
      state.disk = data.disk || null;
      state.readonly = !!data.readonly;
      try { localStorage.setItem(LS_KEY, state.path); } catch (_) { /* ignore */ }
      els.up.disabled = state.path === '/' || parentOf(state.path) === state.path;
      state.loading = false;
      renderAll();
    }).catch(function (err) {
      if (seq !== loadSeq) return;
      state.loading = false;
      if (err.status === 404 && state.meta && path !== state.meta.startPath) {
        load(state.meta.startPath);
        return;
      }
      state.entries = [];
      state.total = 0;
      renderAll();
      banner('读取目录失败：' + err.message, 'err');
    });
  }

  function reloadView() {
    if (state.search) runSearch(state.search.q, true);
    else load(state.path);
  }

  function runSearch(q, keepSelection) {
    q = (q || '').trim();
    if (!q) {
      if (state.search) clearSearch();
      return;
    }
    var seq = ++loadSeq;
    state.loading = true;
    if (!keepSelection) state.sel = new Set();
    els.searchbar.hidden = false;
    els.searchinfo.textContent = '正在搜索「' + q + '」…';
    api('search', { path: state.path, q: q, limit: 300 }).then(function (data) {
      if (seq !== loadSeq) return;
      state.search = {
        root: data.root,
        q: data.q,
        scanned: data.scanned || 0,
        truncated: !!data.truncated,
        timedOut: !!data.timedOut
      };
      state.entries = data.entries || [];
      state.total = data.total || 0;
      state.loading = false;
      els.msg.hidden = true;
      renderAll();
    }).catch(function (err) {
      if (seq !== loadSeq) return;
      state.loading = false;
      if (!state.search) els.searchbar.hidden = true;
      banner('搜索失败：' + err.message, 'err');
    });
  }

  function clearSearch() {
    state.search = null;
    els.searchbar.hidden = true;
    els.q.value = '';
    load(state.path);
  }

  function refresh() { reloadView(); }

  // ---------- 文件操作 ----------

  function activate(e) {
    if (e.isDir) { load(e.path); return; }
    if (isImage(e.name)) { previewImage(e); return; }
    openPath(e.path, e.name, e.size);
  }

  function doMkdir() {
    askInput({ title: '新建文件夹', label: '文件夹名称', value: '新建文件夹', okText: '创建', validate: validateName }).then(function (name) {
      if (name === null) return;
      postJSON('mkdir', null, { path: joinPath(state.path, name) }).then(function () {
        banner('已创建文件夹 ' + name, 'ok');
        reloadView();
      }).catch(function (err) { banner('新建文件夹失败：' + err.message, 'err'); });
    });
  }

  function doNewFile() {
    askInput({ title: '新建文件', label: '文件名称', value: '新建文件.txt', okText: '创建', validate: validateName }).then(function (name) {
      if (name === null) return;
      var full = joinPath(state.path, name);
      postJSON('write', null, { path: full, content: '' }).then(function () {
        banner('已创建文件 ' + name, 'ok');
        reloadView();
        openPath(full, name, 0);
      }).catch(function (err) { banner('新建文件失败：' + err.message, 'err'); });
    });
  }

  function renameEntry(e) {
    askInput({ title: '重命名', label: '新名称', value: e.name, okText: '重命名', validate: validateName }).then(function (name) {
      if (name === null || name === e.name) return;
      var to = joinPath(parentOf(e.path), name);
      postJSON('rename', null, { from: e.path, to: to }).then(function () {
        banner('已重命名为 ' + name, 'ok');
        reloadView();
      }).catch(function (err) { banner('重命名失败：' + err.message, 'err'); });
    });
  }

  function deleteItems(paths) {
    if (!paths.length) return;
    var names = paths.map(baseName);
    var preview = names.slice(0, 4).join('、') + (names.length > 4 ? ' 等 ' + names.length + ' 项' : '');
    confirmDlg({
      title: '确认删除',
      text: '将永久删除：' + preview + '。删除后无法恢复，是否继续？',
      okText: '删除',
      danger: true
    }).then(function (yes) {
      if (!yes) return;
      postJSON('delete', null, { paths: paths }).then(function (res) {
        banner('已删除 ' + res.results.length + ' 项', 'ok');
        toast('已删除', 'ok');
        reloadView();
      }).catch(function (err) {
        var res = err.data && err.data.results;
        if (!res) { banner('删除失败：' + err.message, 'err'); return; }
        var okN = 0;
        var fails = [];
        res.forEach(function (r) { if (r.ok) okN++; else fails.push(r); });
        var detail = fails.slice(0, 3).map(function (f) {
          return baseName(f.path) + '（' + (f.message || f.error) + '）';
        }).join('、');
        banner('已删除 ' + okN + ' 项；失败 ' + fails.length + ' 项：' + detail + (fails.length > 3 ? ' 等' : ''), 'warn');
        if (okN) reloadView();
      });
    });
  }

  function deleteSelected() {
    deleteItems(Array.from(state.sel));
  }

  // ---------- 打包下载 / 压缩 / 解压 ----------

  function isExtractable(name) {
    return /\.(zip|tar\.gz|tgz|tar|7z|rar)$/i.test(name || '');
  }

  function downloadBlob(blob, filename) {
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = filename;
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    setTimeout(function () {
      if (a.parentNode) a.parentNode.removeChild(a);
      URL.revokeObjectURL(url);
    }, 1500);
  }

  function bulkDownload(paths) {
    if (!paths.length) return;
    var fname = paths.length === 1 ? (baseName(paths[0]) + '.zip') : 'files.zip';
    banner('正在打包 ' + paths.length + ' 项…', 'info');
    fetch(apiURL('download-archive'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths: paths, format: 'zip' })
    }).then(function (res) {
      if (!res.ok) {
        return res.json().catch(function () { return null; }).then(function (d) {
          throw new Error((d && (d.message || d.error)) || ('HTTP ' + res.status));
        });
      }
      var cd = res.headers.get('Content-Disposition') || '';
      var m = /filename\*=UTF-8''([^;]+)/i.exec(cd);
      if (m) { try { fname = decodeURIComponent(m[1]); } catch (_) { /* ignore */ } }
      return res.blob().then(function (blob) {
        downloadBlob(blob, fname);
        banner('已开始下载 ' + fname + '（' + fmtSize(blob.size) + '，' + paths.length + ' 项）', 'ok');
        toast('已打包下载', 'ok');
      });
    }).catch(function (err) {
      banner('打包下载失败：' + err.message, 'err');
    });
  }

  function defaultArchiveName(paths) {
    if (paths.length === 1) {
      var b = baseName(paths[0]);
      if (b) return b + '.zip';
    }
    return 'archive.zip';
  }

  function packSelected() {
    var paths = Array.from(state.sel);
    if (!paths.length) return;
    askInput({
      title: '压缩所选为 ZIP',
      label: '压缩包名称（保存到当前目录）',
      value: defaultArchiveName(paths),
      okText: '压缩',
      validate: validateName
    }).then(function (name) {
      if (name === null) return;
      if (!/\.zip$/i.test(name)) name += '.zip';
      var dest = joinPath(state.path, name);
      banner('正在压缩 ' + paths.length + ' 项…', 'info');
      postJSON('archive', null, { paths: paths, dest: dest, format: 'zip' }).then(function (res) {
        banner('已压缩 ' + res.entries + ' 项（' + res.files + ' 个文件）→ ' + baseName(res.path) + '（' + fmtSize(res.size) + '）', 'ok');
        toast('压缩完成', 'ok');
        state.sel = new Set();
        reloadView();
      }).catch(function (err) {
        banner('压缩失败：' + err.message, 'err');
      });
    });
  }

  function extractEntry(e) {
    function run(overwrite) {
      banner('正在解压 ' + e.name + '…', 'info');
      return postJSON('extract', null, { path: e.path, overwrite: !!overwrite }).then(function (res) {
        var target = baseName(res.dest) || res.dest;
        var msg = '已解压 ' + res.files + ' 个文件到 ' + target + (res.skipped ? '（跳过 ' + res.skipped + ' 项）' : '');
        banner(msg, res.skipped ? 'warn' : 'ok');
        toast('解压完成', 'ok');
        reloadView();
      });
    }
    run(false).catch(function (err) {
      if (err.code === 'exists') {
        confirmDlg({
          title: '目标目录已存在',
          text: (err.message || '目标目录已存在') + '。是否合并覆盖已有文件？',
          okText: '覆盖解压',
          danger: true
        }).then(function (yes) {
          if (!yes) return;
          run(true).catch(function (err2) { banner('解压失败：' + err2.message, 'err'); });
        });
        return;
      }
      banner('解压失败：' + err.message, 'err');
    });
  }

  // ---------- 上传 ----------

  function handleUploadResult(res, files, overwrite) {
    var up = res.uploaded || [];
    var bad = res.failed || [];
    if (!overwrite && up.length === 0 && bad.length > 0 && bad.every(function (f) { return f.error === 'exists'; })) {
      confirmDlg({
        title: '存在同名文件',
        text: bad.length === 1 ? ('「' + bad[0].name + '」已存在，是否覆盖？') : ('有 ' + bad.length + ' 个同名文件已存在，是否全部覆盖？'),
        okText: '覆盖上传',
        danger: true
      }).then(function (yes) {
        if (yes) uploadFiles(files, true);
        else banner('已取消上传（未覆盖同名文件）', 'info');
      });
      return;
    }
    var parts = [];
    if (up.length) parts.push('已上传 ' + up.length + ' 个文件');
    if (bad.length) {
      var detail = bad.slice(0, 3).map(function (f) {
        return (f.name || '？') + '（' + (f.message || f.error) + '）';
      }).join('、');
      parts.push('失败 ' + bad.length + ' 个：' + detail + (bad.length > 3 ? ' 等' : ''));
    }
    if (!parts.length) parts.push('没有可上传的内容');
    banner(parts.join('；'), bad.length ? 'warn' : 'ok');
    if (up.length) {
      toast('已上传 ' + up.length + ' 个文件', 'ok');
      reloadView();
    } else {
      syncHeight();
    }
  }

  function uploadFiles(files, overwrite) {
    if (!files || !files.length) return;
    var fd = new FormData();
    var total = 0;
    for (var i = 0; i < files.length; i++) {
      fd.append('file', files[i], files[i].name);
      total += files[i].size || 0;
    }
    banner('正在上传 ' + files.length + ' 个文件（' + fmtSize(total) + '）…', 'info');
    api('upload', { path: state.path, overwrite: overwrite ? 1 : 0 }, { method: 'POST', body: fd }).then(function (res) {
      handleUploadResult(res, files, overwrite);
    }).catch(function (err) {
      if (err.data && (err.data.uploaded || err.data.failed)) {
        handleUploadResult(err.data, files, overwrite);
        return;
      }
      banner('上传失败：' + err.message, 'err');
    });
  }

  // ---------- 编辑器 / 查看器 ----------

  function setEditorOpen(open) {
    els.editor.hidden = !open;
    syncHeight();
  }

  function setEditorBadge(text, cls) {
    els.editorBadge.textContent = text;
    els.editorBadge.className = 'badge ' + cls;
  }

  function updateEditorDirty() {
    if (!editor) return;
    if (state.readonly) { setEditorBadge('只读模式', 'muted'); return; }
    if (editor.dirty) setEditorBadge('已修改', 'amber'); else setEditorBadge('未修改', 'muted');
  }

  function showEditorBlocked(p, name, size, reason) {
    editor = { path: p, name: name || baseName(p), dirty: false, textarea: null, saving: false };
    els.editorTitle.textContent = editor.name;
    els.editorPath.textContent = p;
    setEditorBadge('仅下载', 'amber');
    els.editorBody.textContent = '';
    var note = document.createElement('div');
    note.className = 'hint amber fm-editor-note';
    note.textContent = (reason || '该文件不支持在线编辑') + (size ? '（' + fmtSize(size) + '）' : '') + '。请下载后查看。';
    els.editorBody.appendChild(note);
    els.editorDl.href = apiURL('download', { path: p });
    els.editorDl.hidden = false;
    els.editorSave.hidden = true;
    els.editorInfo.textContent = '';
    setEditorOpen(true);
  }

  function showEditor(data) {
    editor = { path: data.path, name: baseName(data.path), orig: data.content, dirty: false, textarea: null, saving: false };
    els.editorTitle.textContent = editor.name;
    els.editorPath.textContent = data.path;
    els.editorBody.textContent = '';
    var ta = document.createElement('textarea');
    ta.spellcheck = false;
    ta.wrap = 'off';
    ta.value = data.content;
    ta.setAttribute('aria-label', '文件内容');
    ta.addEventListener('input', function () {
      if (!editor) return;
      editor.dirty = ta.value !== editor.orig;
      updateEditorDirty();
    });
    els.editorBody.appendChild(ta);
    editor.textarea = ta;
    els.editorDl.href = apiURL('download', { path: data.path });
    els.editorDl.hidden = false;
    els.editorSave.hidden = state.readonly;
    els.editorSave.disabled = state.readonly;
    els.editorInfo.textContent = fmtSize(data.size) + ' · ' + fmtTime(data.mtime) + ' · ' + (data.mode || '');
    updateEditorDirty();
    setEditorOpen(true);
    setTimeout(function () {
      try { ta.focus(); ta.setSelectionRange(0, 0); ta.scrollTop = 0; } catch (_) { /* ignore */ }
    }, 0);
  }

  function openPath(p, name, size) {
    var limit = state.maxEditKB * 1024;
    if (size !== undefined && size > limit) {
      showEditorBlocked(p, name, size, '文件超过在线编辑上限 ' + state.maxEditKB + ' KiB');
      return;
    }
    api('read', { path: p }).then(function (data) {
      showEditor(data);
    }).catch(function (err) {
      if (err.code === 'too_large' || err.code === 'binary' || err.code === 'is_dir') {
        showEditorBlocked(p, name, (err.data && err.data.size) || size, err.message);
        return;
      }
      banner('打开文件失败：' + err.message, 'err');
    });
  }

  function closeEditor(force) {
    if (!editor) return;
    if (!force && editor.dirty && editor.textarea) {
      confirmDlg({
        title: '放弃修改？',
        text: '「' + editor.name + '」的修改尚未保存，关闭后将丢失。',
        okText: '放弃并关闭',
        danger: true
      }).then(function (yes) { if (yes) closeEditor(true); });
      return;
    }
    editor = null;
    els.editorBody.textContent = '';
    setEditorOpen(false);
  }

  function saveEditor() {
    if (!editor || !editor.textarea || editor.saving) return;
    if (state.readonly) { banner('插件处于只读模式，无法保存', 'warn'); return; }
    editor.saving = true;
    els.editorSave.disabled = true;
    els.editorInfo.textContent = '正在保存…';
    var sent = editor.textarea.value;
    postJSON('write', null, { path: editor.path, content: sent }).then(function (res) {
      if (!editor) return;
      editor.saving = false;
      editor.orig = sent;
      editor.dirty = editor.textarea ? editor.textarea.value !== editor.orig : false;
      els.editorSave.disabled = state.readonly;
      updateEditorDirty();
      els.editorInfo.textContent = '已保存 · ' + fmtSize(res.size) + ' · ' + fmtTime(res.mtime) + ' · ' + (res.mode || '');
      banner('已保存 ' + editor.name, 'ok');
      toast('已保存 ' + editor.name, 'ok');
      reloadView();
    }).catch(function (err) {
      if (!editor) return;
      editor.saving = false;
      els.editorSave.disabled = state.readonly;
      els.editorInfo.textContent = '';
      banner('保存失败：' + err.message, 'err');
    });
  }

  // ---------- 图片预览 ----------

  function previewImage(e) {
    if (!isImage(e.name)) return;
    preview = { path: e.path, name: e.name, size: e.size || 0, mtime: e.mtime || 0 };
    els.previewTitle.textContent = preview.name;
    els.previewPath.textContent = e.path;
    els.previewPath.title = e.path;
    els.previewDl.href = apiURL('download', { path: e.path });
    els.previewDl.setAttribute('download', e.name);
    els.previewInfo.textContent = fmtSize(preview.size) + ' · ' + fmtTime(preview.mtime);
    var img = els.previewImg;
    img.onload = function () {
      if (!preview) return;
      var dims = (img.naturalWidth && img.naturalHeight) ? (img.naturalWidth + '×' + img.naturalHeight + ' · ') : '';
      els.previewInfo.textContent = fmtSize(preview.size) + ' · ' + dims + fmtTime(preview.mtime);
      syncHeight();
    };
    img.onerror = function () {
      if (!preview) return;
      var nm = preview.name;
      closePreview();
      banner('图片预览失败：无法加载 ' + nm, 'err');
    };
    img.alt = e.name;
    img.src = apiURL('preview', { path: e.path });
    els.preview.hidden = false;
    syncHeight();
  }

  function closePreview() {
    if (!preview) return;
    preview = null;
    els.previewImg.onload = null;
    els.previewImg.onerror = null;
    els.previewImg.removeAttribute('src');
    els.preview.hidden = true;
    syncHeight();
  }

  // ---------- 修改权限（chmod） ----------

  // unixModePreview 由 4 位八进制权限串生成类似 -rw-r--r-- 的可读串。
  function unixModePreview(kindChar, oct) {
    var v = parseInt(oct, 8);
    if (isNaN(v)) return '';
    var s = kindChar || '-';
    var special = v & 0xE00; // setuid 0o4000 / setgid 0o2000 / sticky 0o1000
    for (var g = 0; g < 3; g++) {
      var b = (v >> (6 - g * 3)) & 7;
      s += (b & 4) ? 'r' : '-';
      s += (b & 2) ? 'w' : '-';
      var x = !!(b & 1);
      if (g === 0 && (special & 0x800)) s += x ? 's' : 'S';
      else if (g === 1 && (special & 0x400)) s += x ? 's' : 'S';
      else if (g === 2 && (special & 0x200)) s += x ? 't' : 'T';
      else s += x ? 'x' : '-';
    }
    return s;
  }

  function chmodEntry(e) {
    if (state.readonly) { banner('插件处于只读模式，无法修改权限', 'warn'); return; }
    var rows = [
      { label: '所有者', shift: 6 },
      { label: '用户组', shift: 3 },
      { label: '其他', shift: 0 }
    ];
    var cols = [
      { bit: 4, label: '读' },
      { bit: 2, label: '写' },
      { bit: 1, label: '执行' }
    ];
    var curOct = String(e.modeNum || '0644').replace(/[^0-7]/g, '');
    while (curOct.length < 4) curOct = '0' + curOct;
    if (curOct.length > 4) curOct = curOct.slice(-4);
    var kindChar = (e.mode && e.mode.charAt(0)) || (e.isDir ? 'd' : '-');

    return new Promise(function (resolve) {
      var mask = document.createElement('div');
      mask.className = 'fm-mask';
      var dlg = document.createElement('div');
      dlg.className = 'fm-dialog fm-dlg fm-chmod-dlg';
      dlg.setAttribute('role', 'dialog');
      dlg.setAttribute('aria-modal', 'true');
      dlg.setAttribute('aria-label', '修改权限');
      var h = document.createElement('h2');
      h.textContent = '修改权限 · ' + e.name;
      dlg.appendChild(h);
      var pth = document.createElement('p');
      pth.className = 'fm-muted fm-ellipsis';
      pth.textContent = e.path;
      pth.title = e.path;
      dlg.appendChild(pth);

      var meta = document.createElement('div');
      meta.className = 'fm-chmod-meta';
      var lb0 = document.createElement('span');
      lb0.className = 'fm-chmod-note';
      lb0.textContent = '当前：';
      var curMode = document.createElement('code');
      curMode.className = 'fm-chmod-mode';
      curMode.textContent = ((e.mode || '').trim() || unixModePreview(kindChar, curOct)) + '  ' + curOct;
      var arrow = document.createElement('span');
      arrow.className = 'fm-chmod-note';
      arrow.textContent = '→ 新权限：';
      var newMode = document.createElement('code');
      newMode.className = 'fm-chmod-mode';
      newMode.id = 'fm-chmod-preview';
      meta.appendChild(lb0);
      meta.appendChild(curMode);
      meta.appendChild(arrow);
      meta.appendChild(newMode);
      dlg.appendChild(meta);

      var grid = document.createElement('div');
      grid.className = 'fm-chmod-grid';
      var corner = document.createElement('span');
      grid.appendChild(corner);
      cols.forEach(function (c) {
        var hd = document.createElement('span');
        hd.className = 'fm-chmod-h';
        hd.textContent = c.label;
        grid.appendChild(hd);
      });
      var boxes = [];
      rows.forEach(function (rw) {
        var lb = document.createElement('span');
        lb.className = 'fm-chmod-row';
        lb.textContent = rw.label;
        grid.appendChild(lb);
        cols.forEach(function (c) {
          var cell = document.createElement('label');
          cell.className = 'fm-chmod-cell';
          cell.title = rw.label + c.label;
          var cb = document.createElement('input');
          cb.type = 'checkbox';
          cb.setAttribute('aria-label', rw.label + c.label);
          cb.dataset.bit = String(c.bit << rw.shift);
          cell.appendChild(cb);
          grid.appendChild(cell);
          boxes.push(cb);
        });
      });
      dlg.appendChild(grid);

      var orow = document.createElement('div');
      orow.className = 'fm-chmod-octal';
      var ol = document.createElement('label');
      ol.textContent = '八进制权限';
      ol.setAttribute('for', 'fm-chmod-octal');
      var oi = document.createElement('input');
      oi.type = 'text';
      oi.id = 'fm-chmod-octal';
      oi.inputMode = 'numeric';
      oi.maxLength = 4;
      oi.autocomplete = 'off';
      oi.setAttribute('aria-label', '八进制权限');
      var osc = document.createElement('span');
      osc.className = 'fm-chmod-note';
      osc.textContent = '3–4 位八进制；首位可为特殊位（4 setuid / 2 setgid / 1 sticky）';
      orow.appendChild(ol);
      orow.appendChild(oi);
      orow.appendChild(osc);
      dlg.appendChild(orow);

      var er = document.createElement('div');
      er.className = 'fm-field-err';
      er.hidden = true;
      dlg.appendChild(er);

      var foot = document.createElement('div');
      foot.className = 'fm-dialog-foot';
      var grow = document.createElement('span');
      grow.className = 'fm-grow';
      var cancel = document.createElement('button');
      cancel.type = 'button';
      cancel.className = 'btn';
      cancel.textContent = '取消';
      var ok = document.createElement('button');
      ok.type = 'button';
      ok.className = 'btn primary';
      ok.textContent = '保存';
      foot.appendChild(grow);
      foot.appendChild(cancel);
      foot.appendChild(ok);
      dlg.appendChild(foot);
      mask.appendChild(dlg);
      document.body.appendChild(mask);
      syncHeight();

      var octVal = parseInt(curOct, 8) || 0;
      function pad4(v) {
        var s = v.toString(8);
        while (s.length < 4) s = '0' + s;
        return s;
      }
      function syncFromVal() {
        var sVal = pad4(octVal);
        oi.value = sVal;
        boxes.forEach(function (cb) { cb.checked = (octVal & Number(cb.dataset.bit)) !== 0; });
        newMode.textContent = unixModePreview(kindChar, sVal);
      }
      function clearErr() { er.hidden = true; er.textContent = ''; }
      function showErr(msg) { er.textContent = msg; er.hidden = false; syncHeight(); }

      boxes.forEach(function (cb) {
        cb.addEventListener('change', function () {
          var bits = 0;
          boxes.forEach(function (b) { if (b.checked) bits |= Number(b.dataset.bit); });
          // 保留八进制输入中的特殊位（setuid / setgid / sticky）
          octVal = (octVal & 0xE00) | bits;
          clearErr();
          syncFromVal();
        });
      });
      oi.addEventListener('input', function () {
        var v = oi.value.replace(/\s+/g, '');
        if (/^[0-7]{3,4}$/.test(v)) {
          octVal = parseInt(v, 8);
          clearErr();
          boxes.forEach(function (cb) { cb.checked = (octVal & Number(cb.dataset.bit)) !== 0; });
          newMode.textContent = unixModePreview(kindChar, pad4(octVal));
        } else if (v === '') {
          newMode.textContent = unixModePreview(kindChar, '0000');
        } else {
          newMode.textContent = '—';
        }
      });
      syncFromVal();

      function done(val) {
        document.removeEventListener('keydown', onKey, true);
        mask.remove();
        syncHeight();
        resolve(val);
      }
      function submit() {
        var v = oi.value.trim();
        if (!/^[0-7]{3,4}$/.test(v)) {
          showErr('权限必须是 3–4 位八进制数字（如 644、0755）');
          oi.focus();
          return;
        }
        octVal = parseInt(v, 8);
        ok.disabled = true;
        postJSON('chmod', null, { path: e.path, mode: pad4(octVal) }).then(function (res) {
          done(true);
          banner('已修改权限 ' + e.name + ' → ' + (res.octal || pad4(octVal)), 'ok');
          toast('已修改权限', 'ok');
          reloadView();
        }).catch(function (err) {
          ok.disabled = false;
          showErr('修改权限失败：' + err.message);
        });
      }
      function onKey(ev) {
        if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); done(false); }
      }
      cancel.addEventListener('click', function () { done(false); });
      ok.addEventListener('click', submit);
      oi.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter') { ev.preventDefault(); submit(); }
      });
      document.addEventListener('keydown', onKey, true);
      setTimeout(function () { try { oi.focus(); oi.select(); } catch (_) { /* ignore */ } }, 0);
    });
  }

  // ---------- 通用弹窗 ----------

  function askInput(opts) {
    return new Promise(function (resolve) {
      var mask = document.createElement('div');
      mask.className = 'fm-mask';
      var dlg = document.createElement('div');
      dlg.className = 'fm-dialog fm-dlg';
      dlg.setAttribute('role', 'dialog');
      dlg.setAttribute('aria-modal', 'true');
      dlg.setAttribute('aria-label', opts.title || '输入');
      var h = document.createElement('h2');
      h.textContent = opts.title || '输入';
      dlg.appendChild(h);
      if (opts.label) {
        var lb = document.createElement('label');
        lb.className = 'fm-field-label';
        lb.textContent = opts.label;
        dlg.appendChild(lb);
      }
      var inp = document.createElement('input');
      inp.type = 'text';
      inp.value = opts.value || '';
      inp.placeholder = opts.placeholder || '';
      dlg.appendChild(inp);
      var er = document.createElement('div');
      er.className = 'fm-field-err';
      er.hidden = true;
      dlg.appendChild(er);
      var foot = document.createElement('div');
      foot.className = 'fm-dialog-foot';
      var grow = document.createElement('span');
      grow.className = 'fm-grow';
      var cancel = document.createElement('button');
      cancel.type = 'button';
      cancel.className = 'btn';
      cancel.textContent = '取消';
      var ok = document.createElement('button');
      ok.type = 'button';
      ok.className = 'btn ' + (opts.danger ? 'danger' : 'primary');
      ok.textContent = opts.okText || '确定';
      foot.appendChild(grow);
      foot.appendChild(cancel);
      foot.appendChild(ok);
      dlg.appendChild(foot);
      mask.appendChild(dlg);
      document.body.appendChild(mask);
      syncHeight();

      function done(val) {
        document.removeEventListener('keydown', onKey, true);
        mask.remove();
        syncHeight();
        resolve(val);
      }
      function submit() {
        var v = inp.value.trim();
        var msg = v ? (opts.validate ? opts.validate(v) : '') : '名称不能为空';
        if (msg) { er.textContent = msg; er.hidden = false; inp.focus(); return; }
        done(v);
      }
      function onKey(ev) {
        if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); done(null); }
        else if (ev.key === 'Enter' && document.activeElement === inp) { ev.preventDefault(); submit(); }
      }
      cancel.addEventListener('click', function () { done(null); });
      ok.addEventListener('click', submit);
      document.addEventListener('keydown', onKey, true);
      setTimeout(function () { try { inp.focus(); inp.select(); } catch (_) { /* ignore */ } }, 0);
    });
  }

  function confirmDlg(opts) {
    return new Promise(function (resolve) {
      var mask = document.createElement('div');
      mask.className = 'fm-mask';
      var dlg = document.createElement('div');
      dlg.className = 'fm-dialog fm-dlg';
      dlg.setAttribute('role', 'dialog');
      dlg.setAttribute('aria-modal', 'true');
      dlg.setAttribute('aria-label', opts.title || '确认');
      var h = document.createElement('h2');
      h.textContent = opts.title || '确认';
      dlg.appendChild(h);
      var p = document.createElement('p');
      p.className = 'fm-dialog-text';
      p.textContent = opts.text || '';
      dlg.appendChild(p);
      var foot = document.createElement('div');
      foot.className = 'fm-dialog-foot';
      var grow = document.createElement('span');
      grow.className = 'fm-grow';
      var cancel = document.createElement('button');
      cancel.type = 'button';
      cancel.className = 'btn';
      cancel.textContent = opts.cancelText || '取消';
      var ok = document.createElement('button');
      ok.type = 'button';
      ok.className = 'btn ' + (opts.danger ? 'danger' : 'primary');
      ok.textContent = opts.okText || '确定';
      foot.appendChild(grow);
      foot.appendChild(cancel);
      foot.appendChild(ok);
      dlg.appendChild(foot);
      mask.appendChild(dlg);
      document.body.appendChild(mask);
      syncHeight();

      function done(val) {
        document.removeEventListener('keydown', onKey, true);
        mask.remove();
        syncHeight();
        resolve(val);
      }
      function onKey(ev) {
        if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); done(false); }
        else if (ev.key === 'Enter') { ev.preventDefault(); ev.stopPropagation(); done(true); }
      }
      cancel.addEventListener('click', function () { done(false); });
      ok.addEventListener('click', function () { done(true); });
      document.addEventListener('keydown', onKey, true);
      setTimeout(function () { try { ok.focus(); } catch (_) { /* ignore */ } }, 0);
    });
  }

  // ---------- 事件绑定与初始化 ----------

  function bindEvents() {
    els.up.addEventListener('click', function () { load(parentOf(state.path)); });
    els.refresh.addEventListener('click', refresh);
    els.newdir.addEventListener('click', doMkdir);
    els.newfile.addEventListener('click', doNewFile);
    els.upload.addEventListener('click', function () { els.file.click(); });
    els.file.addEventListener('change', function () {
      var files = Array.prototype.slice.call(els.file.files || []);
      els.file.value = '';
      uploadFiles(files, false);
    });
    els.chkall.addEventListener('change', function () {
      var on = els.chkall.checked;
      if (on) state.entries.forEach(function (e) { state.sel.add(e.path); });
      else state.entries.forEach(function (e) { state.sel.delete(e.path); });
      renderList();
      renderCrumb();
      renderStatus();
      syncHeight();
    });
    els.seldel.addEventListener('click', deleteSelected);
    els.selzip.addEventListener('click', function () { bulkDownload(Array.from(state.sel)); });
    els.selpack.addEventListener('click', packSelected);
    els.searchbtn.addEventListener('click', function () { runSearch(els.q.value); });
    els.q.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter') { ev.preventDefault(); runSearch(els.q.value); }
      else if (ev.key === 'Escape') { ev.preventDefault(); els.q.value = ''; if (state.search) clearSearch(); }
    });
    els.searchclear.addEventListener('click', clearSearch);
    els.selclear.addEventListener('click', function () {
      state.sel = new Set();
      renderList();
      renderCrumb();
      renderStatus();
      syncHeight();
    });

    els.previewX.addEventListener('click', closePreview);
    els.previewClose.addEventListener('click', closePreview);
    els.preview.addEventListener('mousedown', function (ev) {
      if (ev.target === els.preview) closePreview();
    });

    els.editorX.addEventListener('click', function () { closeEditor(false); });
    els.editorClose.addEventListener('click', function () { closeEditor(false); });
    els.editorSave.addEventListener('click', saveEditor);
    els.editor.addEventListener('mousedown', function (ev) {
      if (ev.target === els.editor) closeEditor(false);
    });
    document.addEventListener('keydown', function (ev) {
      if (document.querySelector('.fm-dlg')) return;
      if (!els.preview.hidden) {
        if (ev.key === 'Escape') { ev.preventDefault(); closePreview(); }
        return;
      }
      if (els.editor.hidden || !editor) return;
      if ((ev.ctrlKey || ev.metaKey) && (ev.key === 's' || ev.key === 'S')) {
        ev.preventDefault();
        saveEditor();
      } else if (ev.key === 'Escape') {
        ev.preventDefault();
        closeEditor(false);
      }
    });
  }

  function init() {
    els = {
      sub: $('fm-sub'), mode: $('fm-mode'), roots: $('fm-roots'),
      up: $('fm-up'), crumb: $('fm-crumb'), selbar: $('fm-selbar'), selinfo: $('fm-selinfo'),
      seldel: $('fm-seldel'), selclear: $('fm-selclear'), selzip: $('fm-selzip'), selpack: $('fm-selpack'),
      q: $('fm-q'), searchbtn: $('fm-searchbtn'), searchbar: $('fm-searchbar'),
      searchinfo: $('fm-searchinfo'), searchclear: $('fm-searchclear'),
      newdir: $('fm-newdir'), newfile: $('fm-newfile'), upload: $('fm-upload'), file: $('fm-file'), refresh: $('fm-refresh'),
      msg: $('fm-msg'), chkall: $('fm-chkall'), list: $('fm-list'), empty: $('fm-empty'), stat: $('fm-stat'), disk: $('fm-disk'),
      editor: $('fm-editor'), editorTitle: $('fm-editor-title'), editorPath: $('fm-editor-path'),
      editorBadge: $('fm-editor-badge'), editorX: $('fm-editor-x'), editorBody: $('fm-editor-body'),
      editorInfo: $('fm-editor-info'), editorDl: $('fm-editor-dl'), editorClose: $('fm-editor-close'),
      editorSave: $('fm-editor-save'),
      preview: $('fm-preview'), previewTitle: $('fm-preview-title'), previewPath: $('fm-preview-path'),
      previewImg: $('fm-preview-img'), previewInfo: $('fm-preview-info'), previewDl: $('fm-preview-dl'),
      previewX: $('fm-preview-x'), previewClose: $('fm-preview-close')
    };
    bindEvents();
    api('meta').then(function (meta) {
      state.meta = meta;
      state.path = meta.startPath || '/';
      state.showHidden = !!(meta.config && meta.config.showHidden);
      state.maxEditKB = (meta.config && meta.config.maxEditKB) || 512;
      state.readonly = !!(meta.config && meta.config.readonly);
      renderMeta();
      var saved = '';
      try { saved = localStorage.getItem(LS_KEY) || ''; } catch (_) { /* ignore */ }
      load(saved || state.path);
    }).catch(function (err) {
      els.sub.textContent = '初始化失败';
      banner('初始化失败：' + err.message, 'err');
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
