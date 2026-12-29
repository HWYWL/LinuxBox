/* LinuxBox 终端 · RPKG 插件前端（无框架、无内联脚本，适配宿主 CSP script-src 'self'） */
(function () {
  'use strict';

  // 当前页面所在目录：宿主反代下为 /api/v1/rpkg-ui/linuxbox-terminal/，独立运行为 /。所有接口与资源均使用相对路径。
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  var FONT_MIN = 12;
  var FONT_MAX = 20;
  var STORE_FONT = 'lbxTerm.fontSize';

  // 终端配色：与 style.css 的 --tm-term-bg 保持一致
  var PALETTES = {
    light: {
      background: '#ffffff', foreground: '#1f2329',
      cursor: '#1663ed', cursorAccent: '#ffffff',
      selectionBackground: 'rgba(22, 99, 237, 0.22)',
      black: '#1f2329', red: '#c0392b', green: '#1f8a4c', yellow: '#9a6700',
      blue: '#1663ed', magenta: '#8250df', cyan: '#0e7490', white: '#6b7280',
      brightBlack: '#57606a', brightRed: '#e05252', brightGreen: '#2da44e', brightYellow: '#bf8700',
      brightBlue: '#409cff', brightMagenta: '#a475f9', brightCyan: '#0891b2', brightWhite: '#8c959f'
    },
    dark: {
      background: '#0f1115', foreground: '#e6e8ec',
      cursor: '#5b9dff', cursorAccent: '#0f1115',
      selectionBackground: 'rgba(91, 157, 255, 0.30)',
      black: '#1f2329', red: '#ff7b72', green: '#4ecf8f', yellow: '#e3b341',
      blue: '#58a9ff', magenta: '#bc8cff', cyan: '#39c5cf', white: '#c9d1d9',
      brightBlack: '#6e7681', brightRed: '#ffa198', brightGreen: '#56d364', brightYellow: '#f2cc60',
      brightBlue: '#79b9ff', brightMagenta: '#d2a8ff', brightCyan: '#56d4dd', brightWhite: '#f0f6fc'
    }
  };

  // 移动端辅助按键 → 终端字节序列
  var AUX_KEYS = {
    esc: '\x1b', tab: '\t',
    ctrlc: '\x03', ctrld: '\x04', ctrlz: '\x1a', ctrll: '\x0c',
    up: '\x1b[A', down: '\x1b[B', left: '\x1b[D', right: '\x1b[C'
  };

  var state = {
    meta: null,
    enabled: false,
    pty: false,
    maxSessions: 3,
    shells: [],
    defaultShell: '',
    selectedShell: '',
    scrollback: 2000,
    fontSize: 14,
    sessions: [],
    active: null,
    seq: 0,
    fitPending: false,
    noticeTimer: 0
  };
  var els = {};
  var encoder = (typeof TextEncoder !== 'undefined') ? new TextEncoder() : null;

  // ---------- 工具 ----------

  function $(id) { return document.getElementById(id); }

  function mk(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = String(text);
    return e;
  }

  function clampInt(v, lo, hi) {
    v = parseInt(v, 10);
    if (isNaN(v)) return lo;
    return Math.max(lo, Math.min(hi, v));
  }

  function apiURL(name) { return BASE + 'api/' + name; }

  function api(name, opts) {
    return fetch(apiURL(name), opts || {}).then(function (res) {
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

  function loadStoredFont() {
    try {
      var v = window.localStorage.getItem(STORE_FONT);
      return v ? parseInt(v, 10) : 0;
    } catch (e) { return 0; }
  }

  function saveStoredFont(n) {
    try { window.localStorage.setItem(STORE_FONT, String(n)); } catch (e) { /* 隐私模式忽略 */ }
  }

  function currentTheme() {
    return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light';
  }

  function applyTheme() {
    var palette = PALETTES[currentTheme()] || PALETTES.light;
    state.sessions.forEach(function (s) {
      try { s.term.options.theme = palette; } catch (e) { /* 终端已销毁 */ }
    });
  }

  // ---------- 提示条 ----------

  function showNotice(msg, tone) {
    if (!els.notice) return;
    els.noticeText.textContent = String(msg || '');
    els.notice.className = 'hint tm-notice ' + (tone === 'err' ? 'red' : tone === 'ok' ? '' : 'amber');
    els.notice.hidden = false;
    if (state.noticeTimer) clearTimeout(state.noticeTimer);
    state.noticeTimer = setTimeout(function () { hideNotice(); }, 12000);
  }

  function hideNotice() {
    if (state.noticeTimer) { clearTimeout(state.noticeTimer); state.noticeTimer = 0; }
    if (els.notice) els.notice.hidden = true;
  }

  // ---------- 终端会话 ----------

  function activeCount() {
    var n = 0;
    state.sessions.forEach(function (s) {
      if (s.status === 'open' || s.status === 'connecting') n += 1;
    });
    return n;
  }

  function exitText(sess) {
    var e = sess.exit || {};
    if (e.signal) return '已结束 · 信号 ' + e.signal + '（退出码 ' + e.code + '）';
    return '已结束 · 退出码 ' + (e.code === undefined ? 0 : e.code);
  }

  function closeMessage(ev) {
    var code = ev && ev.code;
    if (code === 4001) return '空闲超时，已断开连接';
    if (code === 4002) return '会话已被管理员终止';
    if (code === 1001) return '插件已停止，会话已关闭';
    if (code === 1000) return '连接已结束';
    if (code === 1006) return '无法连接终端服务（可能已停用或并发会话已达上限）';
    return '连接已断开（代码 ' + (code === undefined ? 1006 : code) + '）';
  }

  function sendControl(sess, obj) {
    var ws = sess.ws;
    if (!ws || ws.readyState !== 1) return;
    try { ws.send(JSON.stringify(obj)); } catch (e) { /* 连接已断 */ }
  }

  function sendInput(sess, data) {
    var ws = sess.ws;
    if (!ws || ws.readyState !== 1 || !data) return;
    try {
      if (encoder) {
        ws.send(encoder.encode(data));
      } else {
        var arr = new Uint8Array(data.length);
        for (var i = 0; i < data.length; i++) arr[i] = data.charCodeAt(i) & 0xff;
        ws.send(arr);
      }
    } catch (e) { /* 连接已断 */ }
  }

  function writeLocalLine(sess, text) {
    try { sess.term.write('\r\n\x1b[2m' + text + '\x1b[0m\r\n'); } catch (e) { /* 已销毁 */ }
  }

  function newTerminal() {
    var term = new window.Terminal({
      fontFamily: "'JetBrains Mono','Cascadia Mono',Menlo,Consolas,'DejaVu Sans Mono','Liberation Mono',monospace",
      fontSize: state.fontSize,
      lineHeight: 1.15,
      letterSpacing: 0,
      scrollback: state.scrollback,
      cursorBlink: true,
      cursorStyle: 'block',
      theme: PALETTES[currentTheme()] || PALETTES.light,
      allowTransparency: false,
      convertEol: false,
      macOptionIsMeta: true,
      rightClickSelectsWord: true,
      scrollOnUserInput: true,
      smoothScrollDuration: 0
    });
    var fit = new window.FitAddon.FitAddon();
    term.loadAddon(fit);
    return { term: term, fit: fit };
  }

  function buildTab(sess) {
    var tab = mk('div', 'tm-tab');
    tab.setAttribute('role', 'tab');
    tab.setAttribute('data-key', String(sess.key));
    tab.title = sess.name;
    tab.addEventListener('click', function (e) {
      if (e.target && e.target.closest && e.target.closest('.tm-tab-x')) return;
      activate(sess);
    });
    var dot = mk('span', 'tm-tab-dot');
    dot.setAttribute('aria-hidden', 'true');
    var name = mk('span', 'tm-tab-name', sess.name);
    var x = mk('button', 'tm-tab-x', '✕');
    x.type = 'button';
    x.title = '关闭会话';
    x.setAttribute('aria-label', '关闭 ' + sess.name);
    x.addEventListener('click', function (e) {
      e.stopPropagation();
      closeTab(sess);
    });
    tab.appendChild(dot);
    tab.appendChild(name);
    tab.appendChild(x);
    return tab;
  }

  function createTab() {
    state.seq += 1;
    var sess = {
      key: state.seq,
      name: '终端 ' + state.seq,
      term: null, fit: null, ws: null,
      wrapEl: null, tabEl: null,
      status: 'connecting',
      sessionId: '', shell: '', pid: 0, cols: 0, rows: 0,
      exit: null, closeInfo: null, userClosed: false
    };
    var t = newTerminal();
    sess.term = t.term;
    sess.fit = t.fit;

    var wrap = mk('div', 'tm-pane');
    wrap.setAttribute('data-key', String(sess.key));
    els.stage.appendChild(wrap);
    sess.wrapEl = wrap;
    sess.term.open(wrap);

    sess.term.onData(function (data) { sendInput(sess, data); });
    sess.term.onBinary(function (data) {
      var ws = sess.ws;
      if (!ws || ws.readyState !== 1) return;
      var arr = new Uint8Array(data.length);
      for (var i = 0; i < data.length; i++) arr[i] = data.charCodeAt(i) & 0xff;
      try { ws.send(arr); } catch (e) { /* 连接已断 */ }
    });

    sess.tabEl = buildTab(sess);
    els.tabs.appendChild(sess.tabEl);
    state.sessions.push(sess);
    activate(sess);
    return sess;
  }

  function activate(sess) {
    if (!sess) return;
    state.active = sess;
    state.sessions.forEach(function (s) {
      if (s.wrapEl) s.wrapEl.classList.toggle('is-active', s === sess);
      if (s.tabEl) s.tabEl.classList.toggle('is-active', s === sess);
    });
    updateEmpty();
    updateChrome();
    requestAnimationFrame(function () {
      if (state.active !== sess) return;
      fitSession(sess, true);
      try { sess.term.focus(); } catch (e) { /* 忽略 */ }
    });
  }

  function fitSession(sess, force) {
    if (!sess || !sess.term || !sess.wrapEl) return;
    if (!sess.wrapEl.classList.contains('is-active')) return;
    if (sess.wrapEl.clientWidth < 40 || sess.wrapEl.clientHeight < 40) return;
    try { sess.fit.fit(); } catch (e) { return; }
    var cols = sess.term.cols;
    var rows = sess.term.rows;
    if (cols < 2 || rows < 1) return;
    if (!force && cols === sess.cols && rows === sess.rows) return;
    sess.cols = cols;
    sess.rows = rows;
    sendControl(sess, { type: 'resize', cols: cols, rows: rows });
    updateChrome();
  }

  function scheduleFit() {
    if (state.fitPending) return;
    state.fitPending = true;
    requestAnimationFrame(function () {
      state.fitPending = false;
      if (state.active) fitSession(state.active, false);
    });
  }

  function handleServerMessage(sess, text) {
    var msg;
    try { msg = JSON.parse(text); } catch (e) { return; }
    if (!msg || !msg.type) return;
    switch (msg.type) {
      case 'session':
        sess.sessionId = msg.id || '';
        sess.shell = msg.shell || '';
        sess.pid = msg.pid || 0;
        if (msg.cols) sess.cols = msg.cols;
        if (msg.rows) sess.rows = msg.rows;
        sess.status = 'open';
        if (sess.tabEl) sess.tabEl.title = sess.name + ' · ' + sess.shell + ' · PID ' + sess.pid;
        hideNotice();
        fitSession(sess, true);
        updateChrome();
        break;
      case 'exit':
        sess.exit = msg;
        sess.status = 'exited';
        writeLocalLine(sess, msg.signal ? '[进程已结束：信号 ' + msg.signal + ']' : '[进程已结束：退出码 ' + msg.code + ']');
        updateChrome();
        break;
      case 'closed':
        sess.closeInfo = msg;
        sess.status = 'closed';
        if (msg.message) writeLocalLine(sess, '[' + msg.message + ']');
        updateChrome();
        break;
      case 'error':
        sess.closeInfo = { reason: msg.code || 'error', message: msg.message || '会话启动失败' };
        sess.status = 'closed';
        if (msg.message) writeLocalLine(sess, '[' + msg.message + ']');
        updateChrome();
        break;
      default:
        break;
    }
  }

  function connectSession(sess) {
    var wsUrl = (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + BASE + 'api/ws';
    var q = [];
    var sh = state.selectedShell || state.defaultShell || '';
    if (sh) q.push('shell=' + encodeURIComponent(sh));
    if (sess.cols > 0 && sess.rows > 0) {
      q.push('cols=' + sess.cols);
      q.push('rows=' + sess.rows);
    }
    if (q.length) wsUrl += '?' + q.join('&');

    var ws;
    try { ws = new WebSocket(wsUrl); } catch (e) { return false; }
    ws.binaryType = 'arraybuffer';
    sess.ws = ws;
    sess.status = 'connecting';
    sess.sessionId = '';
    sess.shell = '';
    sess.pid = 0;
    sess.exit = null;
    sess.closeInfo = null;
    updateChrome();

    ws.onmessage = function (ev) {
      if (sess.ws !== ws) return;
      if (typeof ev.data === 'string') {
        handleServerMessage(sess, ev.data);
      } else {
        try { sess.term.write(new Uint8Array(ev.data)); } catch (e) { /* 已销毁 */ }
      }
    };
    ws.onclose = function (ev) {
      if (sess.ws !== ws) return;
      sess.ws = null;
      if (sess.userClosed) return;
      if (sess.status === 'open' || sess.status === 'connecting') {
        if (sess.status === 'connecting' && !sess.closeInfo) {
          sess.closeInfo = { reason: 'connect_failed', message: closeMessage(ev) };
        } else if (!sess.closeInfo) {
          sess.closeInfo = { reason: 'closed', message: closeMessage(ev) };
        }
        sess.status = 'closed';
        writeLocalLine(sess, '[连接已断开：' + sess.closeInfo.message + ']');
      }
      updateChrome();
    };
    ws.onerror = function () { /* onclose 会跟进处理 */ };
    return true;
  }

  function newSession() {
    if (!state.enabled) {
      showNotice('Web 终端已在插件设置中停用，可在插件设置中重新启用', 'warn');
      return null;
    }
    if (!state.pty) {
      showNotice('当前环境不支持 PTY（仅 Linux 设备可用）', 'err');
      return null;
    }
    if (activeCount() >= state.maxSessions) {
      showNotice('并发终端会话已达上限（' + state.maxSessions + '），请先关闭空闲标签页', 'warn');
      return null;
    }
    var sess = createTab();
    if (!connectSession(sess)) {
      sess.status = 'closed';
      sess.closeInfo = { reason: 'connect_failed', message: '无法建立 WebSocket 连接' };
      writeLocalLine(sess, '[连接已断开：无法建立 WebSocket 连接]');
      updateChrome();
    }
    return sess;
  }

  function reconnectSession(sess) {
    if (!sess) return;
    if (!state.enabled) {
      showNotice('Web 终端已在插件设置中停用，可在插件设置中重新启用', 'warn');
      return;
    }
    if (!state.pty) {
      showNotice('当前环境不支持 PTY（仅 Linux 设备可用）', 'err');
      return;
    }
    if (sess.status === 'connecting' || sess.status === 'open') return;
    if (activeCount() >= state.maxSessions) {
      showNotice('并发终端会话已达上限（' + state.maxSessions + '），请先关闭空闲标签页', 'warn');
      return;
    }
    try { sess.term.reset(); } catch (e) { /* 忽略 */ }
    sess.cols = 0;
    sess.rows = 0;
    sess.userClosed = false;
    updateChrome();
    if (!connectSession(sess)) {
      sess.status = 'closed';
      sess.closeInfo = { reason: 'connect_failed', message: '无法建立 WebSocket 连接' };
      updateChrome();
      return;
    }
    requestAnimationFrame(function () {
      if (state.active === sess) {
        fitSession(sess, true);
        try { sess.term.focus(); } catch (e) { /* 忽略 */ }
      }
    });
  }

  function closeTab(sess) {
    sess.userClosed = true;
    var ws = sess.ws;
    sess.ws = null;
    if (ws) {
      try {
        if (ws.readyState === 0 || ws.readyState === 1) ws.close(1000, 'closed by user');
      } catch (e) { /* 忽略 */ }
    }
    var idx = state.sessions.indexOf(sess);
    if (idx >= 0) state.sessions.splice(idx, 1);
    try { sess.term.dispose(); } catch (e) { /* 忽略 */ }
    if (sess.wrapEl && sess.wrapEl.parentNode) sess.wrapEl.parentNode.removeChild(sess.wrapEl);
    if (sess.tabEl && sess.tabEl.parentNode) sess.tabEl.parentNode.removeChild(sess.tabEl);
    if (state.active === sess) {
      state.active = null;
      var next = state.sessions[idx] || state.sessions[idx - 1] || null;
      if (next) {
        activate(next);
        return;
      }
    }
    updateEmpty();
    updateChrome();
  }

  function handleAuxKey(name) {
    var data = AUX_KEYS[name];
    var sess = state.active;
    if (!data || !sess || sess.status !== 'open') return;
    sendInput(sess, data);
    try { sess.term.focus(); } catch (e) { /* 忽略 */ }
  }

  function applyFontSize(size) {
    size = clampInt(size, FONT_MIN, FONT_MAX);
    if (size === state.fontSize) return;
    state.fontSize = size;
    saveStoredFont(size);
    state.sessions.forEach(function (s) {
      try { s.term.options.fontSize = size; } catch (e) { /* 忽略 */ }
    });
    updateChrome();
    if (state.active) {
      requestAnimationFrame(function () { if (state.active) fitSession(state.active, false); });
    }
  }

  // ---------- 界面状态 ----------

  function updateEmpty() {
    if (!els.empty) return;
    var show = state.sessions.length === 0;
    els.empty.hidden = !show;
    if (!show) return;
    if (!state.pty) {
      els.emptyTitle.textContent = '当前环境不支持终端';
      els.emptyDesc.textContent = 'Web 终端仅在 Linux 设备上可用（需要 /dev/ptmx 伪终端）。';
      els.emptyNew.hidden = true;
    } else if (!state.enabled) {
      els.emptyTitle.textContent = 'Web 终端已停用';
      els.emptyDesc.textContent = '在插件设置中开启「启用 Web 终端」后，即可在这里连接设备的登录 Shell。';
      els.emptyNew.hidden = true;
    } else {
      els.emptyTitle.textContent = '还没有打开的终端会话';
      els.emptyDesc.textContent = '点击「新建终端」连接设备上的登录 Shell。';
      els.emptyNew.hidden = false;
    }
  }

  function updateChrome() {
    if (!els.newBtn) return;
    var busy = activeCount();
    var limitReached = busy >= state.maxSessions;
    var blocked = !state.enabled || !state.pty;
    els.newBtn.disabled = blocked || limitReached;
    var tip = '新建终端会话';
    if (!state.enabled) tip = 'Web 终端已在插件设置中停用';
    else if (!state.pty) tip = '当前环境不支持 PTY（仅 Linux 设备可用）';
    else if (limitReached) tip = '并发终端会话已达上限（' + state.maxSessions + '），请先关闭空闲标签页';
    els.newBtn.title = tip;
    els.emptyNew.disabled = blocked || limitReached;

    els.fontVal.textContent = String(state.fontSize);
    els.fontDec.disabled = state.fontSize <= FONT_MIN;
    els.fontInc.disabled = state.fontSize >= FONT_MAX;

    state.sessions.forEach(function (s) {
      if (!s.tabEl) return;
      var cls = 'tm-tab';
      if (s === state.active) cls += ' is-active';
      if (s.status === 'open') cls += ' is-open';
      else if (s.status === 'connecting') cls += ' is-connecting';
      s.tabEl.className = cls;
      s.tabEl.setAttribute('aria-selected', s === state.active ? 'true' : 'false');
    });

    var s = state.active;
    var reconnectAllowed = state.enabled && state.pty;
    els.reconnect.hidden = true;
    if (!s) {
      els.dot.className = 'tm-dot';
      els.stat.textContent = '未连接';
    } else if (s.status === 'connecting') {
      els.dot.className = 'tm-dot is-connecting';
      els.stat.textContent = '正在连接…';
    } else if (s.status === 'open') {
      els.dot.className = 'tm-dot is-open';
      els.stat.textContent = '已连接 · ' + s.shell + ' · PID ' + s.pid + ' · ' + s.cols + '×' + s.rows;
    } else if (s.status === 'exited' && s.exit) {
      els.dot.className = 'tm-dot';
      els.stat.textContent = exitText(s);
      els.reconnect.hidden = !reconnectAllowed;
    } else {
      els.dot.className = 'tm-dot';
      els.stat.textContent = s.closeInfo && s.closeInfo.message ? ('已断开 · ' + s.closeInfo.message) : '已断开';
      els.reconnect.hidden = !reconnectAllowed;
    }
  }

  // ---------- 初始化 ----------

  function setupIdentity(m) {
    var host = m.hostname || '';
    var ver = m.version || '';
    els.sub.textContent = (host ? host + ' · ' : '') + 'LinuxBox 终端 · v' + ver;
    if (m.root) {
      els.idbadge.textContent = 'root' + (host ? '@' + host : '');
      els.idbadge.className = 'badge tm-idbadge is-root';
      els.idbadge.hidden = false;
    } else if (typeof m.uid === 'number' && m.uid >= 0) {
      els.idbadge.textContent = 'uid ' + m.uid;
      els.idbadge.className = 'badge muted tm-idbadge';
      els.idbadge.hidden = false;
    } else {
      els.idbadge.hidden = true;
    }
    els.tip.textContent = (m.root ? '会话以 root 权限运行，请谨慎操作' : '会话以普通用户权限运行') + (ver ? ' · v' + ver : '');
  }

  function setupShellPicker() {
    var shells = state.shells || [];
    els.shell.innerHTML = '';
    if (shells.length <= 1) {
      els.shellpick.hidden = true;
      state.selectedShell = state.defaultShell || shells[0] || '';
      return;
    }
    shells.forEach(function (p) {
      var opt = document.createElement('option');
      opt.value = p;
      opt.textContent = p;
      els.shell.appendChild(opt);
    });
    var sel = state.defaultShell || shells[0];
    els.shell.value = sel;
    if (els.shell.value !== sel) els.shell.value = shells[0];
    state.selectedShell = els.shell.value;
    els.shellpick.hidden = false;
    els.shell.addEventListener('change', function () {
      state.selectedShell = els.shell.value;
    });
  }

  function loadMeta() {
    api('meta').then(function (m) {
      state.meta = m;
      state.enabled = m.enabled !== false;
      state.pty = m.pty !== false;
      state.maxSessions = m.maxSessions || 3;
      state.shells = m.shells || [];
      state.defaultShell = m.defaultShell || '';
      state.scrollback = m.scrollback || 2000;
      var stored = loadStoredFont();
      state.fontSize = clampInt(stored || m.fontSize || 14, FONT_MIN, FONT_MAX);
      setupIdentity(m);
      setupShellPicker();
      if (!state.enabled) showNotice('Web 终端已在插件设置中停用，可在插件设置中重新启用', 'warn');
      updateChrome();
      updateEmpty();
      if (state.enabled && state.pty) newSession();
    }).catch(function (err) {
      showNotice('加载插件信息失败：' + (err && err.message ? err.message : err), 'err');
      updateEmpty();
      updateChrome();
    });
  }

  function applyPageHeight() {
    var vh = window.innerHeight || 640;
    var embedded = false;
    try {
      if (window.parent && window.parent !== window && window.parent.innerHeight) {
        vh = window.parent.innerHeight;
        embedded = true;
      }
    } catch (e) { /* 跨域宿主：退回自身视口高度 */ }
    var h = Math.round(vh - (embedded ? 150 : 96));
    h = Math.max(380, Math.min(780, h));
    els.wrap.style.height = h + 'px';
    scheduleFit();
  }

  function bindEvents() {
    els.newBtn.addEventListener('click', function () { newSession(); });
    els.emptyNew.addEventListener('click', function () { newSession(); });
    els.reconnect.addEventListener('click', function () { if (state.active) reconnectSession(state.active); });
    els.noticeX.addEventListener('click', function () { hideNotice(); });
    els.fontDec.addEventListener('click', function () { applyFontSize(state.fontSize - 1); });
    els.fontInc.addEventListener('click', function () { applyFontSize(state.fontSize + 1); });

    els.keys.addEventListener('click', function (e) {
      var btn = e.target && e.target.closest ? e.target.closest('.tm-key') : null;
      if (btn) handleAuxKey(btn.getAttribute('data-key'));
    });
    els.stage.addEventListener('click', function () {
      if (state.active && state.active.status === 'open') {
        try { state.active.term.focus(); } catch (e) { /* 忽略 */ }
      }
    });

    if (typeof ResizeObserver !== 'undefined') {
      try { new ResizeObserver(function () { scheduleFit(); }).observe(els.stage); } catch (e) { /* 忽略 */ }
    }
    window.addEventListener('resize', applyPageHeight);
    if (window.visualViewport && window.visualViewport.addEventListener) {
      window.visualViewport.addEventListener('resize', scheduleFit);
    }
    try {
      if (window.parent && window.parent !== window) {
        window.parent.addEventListener('resize', applyPageHeight);
      }
    } catch (e) { /* 跨域宿主忽略 */ }
    document.addEventListener('visibilitychange', function () {
      if (!document.hidden) scheduleFit();
    });
  }

  function watchTheme() {
    if (typeof MutationObserver === 'undefined') return;
    try {
      new MutationObserver(function () { applyTheme(); }).observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['data-theme']
      });
    } catch (e) { /* 忽略 */ }
  }

  function init() {
    els = {
      wrap: $('tm-wrap'), sub: $('tm-sub'), idbadge: $('tm-idbadge'),
      shellpick: $('tm-shellpick'), shell: $('tm-shell'),
      newBtn: $('tm-new'), notice: $('tm-notice'), noticeText: $('tm-notice-text'), noticeX: $('tm-notice-x'),
      tabs: $('tm-tabs'), fontDec: $('tm-font-dec'), fontInc: $('tm-font-inc'), fontVal: $('tm-fontval'),
      stage: $('tm-stage'), empty: $('tm-empty'), emptyTitle: $('tm-empty-title'), emptyDesc: $('tm-empty-desc'),
      emptyNew: $('tm-empty-new'), keys: $('tm-keys'), dot: $('tm-dot'), stat: $('tm-stat'),
      reconnect: $('tm-reconnect'), tip: $('tm-tip')
    };
    bindEvents();
    watchTheme();
    applyTheme();
    applyPageHeight();

    if (!window.Terminal || !window.FitAddon || !window.FitAddon.FitAddon) {
      showNotice('终端组件（xterm.js）加载失败，请刷新页面重试', 'err');
      els.emptyTitle.textContent = '终端组件加载失败';
      els.emptyDesc.textContent = '未能加载内嵌的 xterm.js 资源，请刷新页面或重新安装插件。';
      els.empty.hidden = false;
      els.newBtn.disabled = true;
      return;
    }
    loadMeta();
  }

  init();
})();
