(function () {
  'use strict';

  // 反代前缀推导：/api/v1/rpkg-ui/linuxbox/ 或独立运行时的 /
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  // 顺序即顶部导航顺序，对应后端 moduleDefs。
  var TABS = [
    { key: 'overview', label: '概览' },
    { key: 'files', label: '文件管理' },
    { key: 'terminal', label: '终端' },
    { key: 'jobs', label: '定时任务' },
    { key: 'env', label: '运行环境' },
    { key: 'subsys', label: '子系统' }
  ];

  var MIN_H = 360;
  var MAX_H = 8000;

  var state = {
    active: '',
    frames: {},
    heights: {},
    avail: 640,
    ready: false
  };

  var nav = document.getElementById('lb-nav');
  var view = document.getElementById('lb-view');
  var verEl = document.getElementById('lb-ver');
  var tabEls = {};

  function $(sel) { return document.querySelector(sel); }

  function tabDef(key) {
    for (var i = 0; i < TABS.length; i++) {
      if (TABS[i].key === key) return TABS[i];
    }
    return null;
  }

  function clampH(h) {
    h = Math.round(Number(h) || 0);
    if (h < MIN_H) h = MIN_H;
    if (h > MAX_H) h = MAX_H;
    return h;
  }

  function measureAvail() {
    var top = $('.lb-top');
    var topH = top ? top.getBoundingClientRect().height : 56;
    var h = window.innerHeight - topH - 34;
    if (!isFinite(h) || h < 420) h = 420;
    return Math.round(h);
  }

  function ensureFrame(key) {
    if (state.frames[key]) return state.frames[key];
    var def = tabDef(key);
    if (!def) return null;
    var f = document.createElement('iframe');
    f.className = 'lb-frame';
    f.id = 'lb-frame-' + key;
    f.title = 'LinuxBox ' + def.label;
    f.setAttribute('loading', 'eager');
    f.hidden = true;
    f.src = BASE + def.key + '/';
    view.appendChild(f);
    state.frames[key] = f;
    return f;
  }

  function applyHeight(key) {
    if (key !== state.active) return;
    var f = state.frames[key];
    if (!f) return;
    var h = state.heights[key] || state.avail;
    f.style.height = clampH(h) + 'px';
  }

  function activate(key, opts) {
    opts = opts || {};
    if (!tabDef(key)) key = 'overview';
    if (state.active === key && state.ready) return;
    state.active = key;
    state.ready = true;

    TABS.forEach(function (t) {
      var b = tabEls[t.key];
      if (!b) return;
      var on = t.key === key;
      b.classList.toggle('is-active', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
      b.tabIndex = on ? 0 : -1;
    });

    var frame = ensureFrame(key);
    Object.keys(state.frames).forEach(function (k) {
      var f = state.frames[k];
      if (k === key) {
        f.hidden = false;
      } else {
        f.hidden = true;
      }
    });
    applyHeight(key);

    // 从隐藏切回时主动触发 resize，让 Canvas / xterm 重新测量尺寸。
    window.requestAnimationFrame(function () {
      if (!frame) return;
      applyHeight(key);
      try {
        if (frame.contentWindow) frame.contentWindow.dispatchEvent(new Event('resize'));
      } catch (e) { /* 忽略跨域或未加载完成 */ }
    });

    if (!opts.fromHash) {
      try { history.replaceState(null, '', '#' + key); } catch (e) { /* 忽略 */ }
    }
  }

  function onMessage(ev) {
    if (ev.origin !== location.origin) return;
    var data = ev.data;
    if (!data || typeof data !== 'object') return;
    var fromKey = null;
    Object.keys(state.frames).forEach(function (k) {
      var f = state.frames[k];
      try {
        if (f.contentWindow === ev.source) fromKey = k;
      } catch (e) { /* 忽略 */ }
    });
    if (!fromKey) return;

    if (data.type === 'zteplus-rpkg-height') {
      var h = Number(data.height);
      if (!isFinite(h) || h <= 0) return;
      h = clampH(h);
      state.heights[fromKey] = h;
      if (fromKey === state.active) applyHeight(fromKey);
      return;
    }
    if (data.type === 'zteplus-rpkg-toast') {
      if (window.ZTEPlusSDK && typeof window.ZTEPlusSDK.toast === 'function') {
        window.ZTEPlusSDK.toast(data.message, data.tone);
      }
    }
  }

  function onResize() {
    var avail = measureAvail();
    if (avail > state.avail) state.avail = avail;
    Object.keys(state.frames).forEach(function (k) {
      if (!state.heights[k]) applyHeight(k);
    });
  }

  function onNavKey(ev) {
    var idx = -1;
    for (var i = 0; i < TABS.length; i++) {
      if (TABS[i].key === state.active) { idx = i; break; }
    }
    if (idx < 0) return;
    var next = -1;
    if (ev.key === 'ArrowRight' || ev.key === 'ArrowDown') next = (idx + 1) % TABS.length;
    else if (ev.key === 'ArrowLeft' || ev.key === 'ArrowUp') next = (idx - 1 + TABS.length) % TABS.length;
    else if (ev.key === 'Home') next = 0;
    else if (ev.key === 'End') next = TABS.length - 1;
    if (next < 0) return;
    ev.preventDefault();
    var key = TABS[next].key;
    activate(key);
    if (tabEls[key]) tabEls[key].focus();
  }

  function loadMeta() {
    fetch(BASE + 'api/meta', { credentials: 'same-origin', cache: 'no-store' })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (m) {
        if (!m) return;
        var v = m.pluginVersion || m.version;
        if (v && verEl) verEl.textContent = 'v' + String(v).replace(/^v/i, '');
      })
      .catch(function () { /* 忽略：版本号仅为展示 */ });
  }

  function init() {
    TABS.forEach(function (t) {
      var b = document.getElementById('lb-tab-' + t.key);
      if (!b) return;
      tabEls[t.key] = b;
      b.addEventListener('click', function () { activate(t.key); });
    });
    if (nav) nav.addEventListener('keydown', onNavKey);
    window.addEventListener('message', onMessage);
    window.addEventListener('resize', onResize);

    state.avail = measureAvail();

    window.addEventListener('hashchange', function () {
      var key = String(location.hash || '').replace(/^#/, '');
      if (tabDef(key) && key !== state.active) activate(key, { fromHash: true });
    });

    var initial = String(location.hash || '').replace(/^#/, '');
    if (!tabDef(initial)) initial = 'overview';
    // 即使首次没有哈希也写入 #标签，刷新/分享可直达当前标签。
    activate(initial);
    loadMeta();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
