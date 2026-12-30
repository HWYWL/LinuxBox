(function () {
  'use strict';

  // 反代前缀推导：/api/v1/rpkg-ui/linuxbox-dashboard/ 或独立运行时的 /
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  var $ = function (id) { return document.getElementById(id); };

  var state = {
    meta: null,
    snap: null,
    history: [],
    historyMax: 60,
    intervalS: 2,
    updatedAt: 0,
    timer: 0,
    loading: false,
    noticeTimer: 0,
    hostLoaded: false,
    hostStatus: null,
    hostPlugins: null,
    hostCtx: null,
    hostDeadline: 0,
    renderCount: 0,
    fmt: null,
    fmtTimer: 0,
    noticeHoldUntil: 0
  };

  var DEFAULT_THRESHOLDS = { cpuWarnPct: 90, memWarnPct: 85, diskWarnPct: 90, tempWarnC: 75 };

  // ---------------- 基础工具 ----------------

  function mk(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = String(text);
    return e;
  }

  function setText(id, text, title) {
    var el = $(id);
    if (!el) return;
    var s = (text === undefined || text === null || text === '') ? '—' : String(text);
    el.textContent = s;
    el.title = title !== undefined ? String(title) : (s.length > 14 ? s : '');
  }

  function clearNode(el) {
    if (!el) return;
    while (el.firstChild) el.removeChild(el.firstChild);
  }

  function pad2(n) { return (n < 10 ? '0' : '') + n; }

  function fmtClock(ms) {
    var d = new Date(ms);
    return pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds());
  }

  function fmtBytes(n) {
    n = Number(n) || 0;
    var units = ['B', 'KB', 'MB', 'GB', 'TB'];
    var i = 0;
    while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
    if (i === 0) return Math.round(n) + ' B';
    var s = n >= 100 ? n.toFixed(0) : (n >= 10 ? n.toFixed(1) : n.toFixed(2));
    return s + ' ' + units[i];
  }

  function fmtRate(n) { return fmtBytes(n) + '/s'; }

  function fmtUptime(sec) {
    sec = Math.max(0, Math.floor(Number(sec) || 0));
    var d = Math.floor(sec / 86400);
    var h = Math.floor((sec % 86400) / 3600);
    var m = Math.floor((sec % 3600) / 60);
    var s = sec % 60;
    if (d > 0) return d + ' 天 ' + h + ' 时';
    if (h > 0) return h + ' 时 ' + m + ' 分';
    if (m > 0) return m + ' 分 ' + s + ' 秒';
    return s + ' 秒';
  }

  function fmtDurShort(sec) {
    sec = Math.max(0, Math.round(Number(sec) || 0));
    if (sec < 60) return sec + ' 秒';
    if (sec < 3600) return Math.round(sec / 60) + ' 分钟';
    return (sec / 3600).toFixed(1) + ' 小时';
  }

  function thresholds() {
    var t = (state.meta && state.meta.thresholds) || {};
    return {
      cpuWarnPct: Number(t.cpuWarnPct) || DEFAULT_THRESHOLDS.cpuWarnPct,
      memWarnPct: Number(t.memWarnPct) || DEFAULT_THRESHOLDS.memWarnPct,
      diskWarnPct: Number(t.diskWarnPct) || DEFAULT_THRESHOLDS.diskWarnPct,
      tempWarnC: Number(t.tempWarnC) || DEFAULT_THRESHOLDS.tempWarnC
    };
  }

  function levelOf(pct, warnAt, midAt) {
    if (pct >= warnAt) return 'hot';
    if (pct >= midAt) return 'warn';
    return 'ok';
  }

  function setPill(id, lv, text) {
    var el = $(id);
    if (!el) return;
    el.className = 'db-pill ' + lv;
    el.textContent = text;
  }

  function setTileLevel(id, lv) {
    var el = $(id);
    if (!el) return;
    el.classList.toggle('is-hot', lv === 'hot');
    el.classList.toggle('is-warn', lv === 'warn');
  }

  // ---------------- 提示条 ----------------

  function showNotice(msg, tone, autoHideMs) {
    var box = $('db-notice');
    if (!box) return;
    box.className = 'hint db-notice' + (tone === 'err' ? ' red' : (tone === 'warn' ? ' amber' : ''));
    $('db-notice-text').textContent = String(msg || '');
    box.hidden = false;
    if (state.noticeTimer) { clearTimeout(state.noticeTimer); state.noticeTimer = 0; }
    state.noticeHoldUntil = autoHideMs ? (Date.now() + autoHideMs) : 0;
    if (autoHideMs) {
      state.noticeTimer = setTimeout(function () {
        state.noticeTimer = 0;
        state.noticeHoldUntil = 0;
        box.hidden = true;
      }, autoHideMs);
    }
  }

  function hideNotice() {
    var box = $('db-notice');
    if (box) box.hidden = true;
    if (state.noticeTimer) { clearTimeout(state.noticeTimer); state.noticeTimer = 0; }
    state.noticeHoldUntil = 0;
  }

  // ---------------- HTTP ----------------

  function api(path, opts) {
    return fetch(BASE + path, Object.assign({ credentials: 'same-origin', cache: 'no-store' }, opts || {}))
      .then(function (res) {
        return res.text().then(function (txt) {
          var data = null;
          try { data = JSON.parse(txt); } catch (e) { /* 非 JSON */ }
          if (!res.ok) {
            var msg = (data && (data.message || data.error)) || ('HTTP ' + res.status);
            throw new Error(msg);
          }
          if (!data || typeof data !== 'object') throw new Error('响应格式异常');
          return data;
        });
      });
  }

  // 宿主接口：优先用 bridge.js 注入的 ZTEPlusSDK，独立运行时直接同源请求（失败即视为不支持）。
  function hostApi(path) {
    try {
      if (window.ZTEPlusSDK && typeof window.ZTEPlusSDK.api === 'function') {
        return Promise.resolve(window.ZTEPlusSDK.api(path));
      }
      return fetch(path, { credentials: 'same-origin', cache: 'no-store' }).then(function (res) {
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.json();
      });
    } catch (e) {
      return Promise.reject(e);
    }
  }

  function historyRequestPoints() {
    return (state.meta && state.meta.historyPoints) ? state.meta.historyPoints : 0;
  }

  // ---------------- 画布绘图 ----------------

  function cssVar(name) {
    var v = '';
    try { v = getComputedStyle(document.documentElement).getPropertyValue(name).trim(); } catch (e) { /* 忽略 */ }
    return v || '#888888';
  }

  function palette() {
    return {
      cpu: cssVar('--db-chart-cpu'),
      mem: cssVar('--db-chart-mem'),
      temp: cssVar('--db-chart-temp'),
      rx: cssVar('--db-chart-rx'),
      tx: cssVar('--db-chart-tx'),
      line: cssVar('--db-line'),
      muted: cssVar('--db-muted'),
      text: cssVar('--db-soft')
    };
  }

  function setupCanvas(canvas, cssHeight) {
    var dpr = window.devicePixelRatio || 1;
    var w = Math.max(10, Math.round(canvas.clientWidth || 300));
    var h = Math.max(10, Math.round(cssHeight || canvas.clientHeight || 40));
    var cw = Math.round(w * dpr), ch = Math.round(h * dpr);
    if (canvas.width !== cw) canvas.width = cw;
    if (canvas.height !== ch) canvas.height = ch;
    var ctx = canvas.getContext('2d');
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    return { ctx: ctx, w: w, h: h };
  }

  function drawSparkEmpty(ctx, w, h, pal) {
    ctx.save();
    ctx.strokeStyle = pal.line;
    ctx.lineWidth = 1;
    if (ctx.setLineDash) ctx.setLineDash([3, 3]);
    ctx.beginPath();
    ctx.moveTo(2, Math.round(h / 2) + 0.5);
    ctx.lineTo(w - 2, Math.round(h / 2) + 0.5);
    ctx.stroke();
    ctx.restore();
  }

  function drawSpark(id, series, opts) {
    var canvas = $(id);
    if (!canvas) return;
    var c = setupCanvas(canvas, 40);
    var ctx = c.ctx, w = c.w, h = c.h, pal = palette();
    opts = opts || {};
    var all = [];
    var n = 0;
    series.forEach(function (s) {
      if (!s.values) return;
      s.values.forEach(function (v) { if (isFinite(v)) all.push(v); });
      if (s.values.length > n) n = s.values.length;
    });
    if (!all.length) { drawSparkEmpty(ctx, w, h, pal); return; }
    var max = opts.fixedMax || Math.max.apply(null, all);
    if (opts.minMax && max < opts.minMax) max = opts.minMax;
    if (!(max > 0)) max = 1;
    max *= 1.15;
    var padX = 1, padY = 4;
    function px(i) { return padX + (w - padX * 2) * (n <= 1 ? 1 : i / (n - 1)); }
    function py(v) { return h - padY - (h - padY * 2) * Math.max(0, Math.min(1, v / max)); }
    series.forEach(function (s) {
      var vals = s.values || [];
      if (!vals.length) return;
      var off = n - vals.length;
      ctx.save();
      ctx.strokeStyle = s.color;
      ctx.lineWidth = 1.6;
      ctx.lineJoin = 'round';
      ctx.lineCap = 'round';
      if (vals.length > 1) {
        ctx.beginPath();
        var first = true;
        vals.forEach(function (v, i) {
          var x = px(off + i), y = py(v);
          if (first) { ctx.moveTo(x, y); first = false; } else ctx.lineTo(x, y);
        });
        ctx.lineTo(px(n - 1), h);
        ctx.lineTo(px(off), h);
        ctx.closePath();
        ctx.globalAlpha = 0.10;
        ctx.fillStyle = s.color;
        ctx.fill();
        ctx.globalAlpha = 1;
        ctx.beginPath();
        first = true;
        vals.forEach(function (v, i) {
          var x = px(off + i), y = py(v);
          if (first) { ctx.moveTo(x, y); first = false; } else ctx.lineTo(x, y);
        });
        ctx.stroke();
      } else {
        ctx.beginPath();
        ctx.arc(px(n - 1), py(vals[0]), 2, 0, Math.PI * 2);
        ctx.fillStyle = s.color;
        ctx.fill();
      }
      ctx.restore();
    });
  }

  function chartFont() { return '10px ui-monospace, SFMono-Regular, Menlo, Consolas, monospace'; }

  function niceMax(v) {
    if (!(v > 0)) return 1024;
    var exp = Math.pow(10, Math.floor(Math.log(v) / Math.LN10));
    var f = v / exp;
    var nf = f <= 1 ? 1 : (f <= 2 ? 2 : (f <= 5 ? 5 : 10));
    return nf * exp;
  }

  function drawTrendSys(hist) {
    var canvas = $('db-trend-sys');
    if (!canvas) return;
    var c = setupCanvas(canvas, 140);
    var ctx = c.ctx, w = c.w, h = c.h, pal = palette();
    var padL = 32, padR = 10, padT = 8, padB = 18;
    var plotW = Math.max(10, w - padL - padR), plotH = Math.max(10, h - padT - padB);

    // 网格 + Y 轴刻度 0/25/50/75/100
    ctx.save();
    ctx.font = chartFont();
    ctx.fillStyle = pal.muted;
    ctx.strokeStyle = pal.line;
    ctx.lineWidth = 1;
    ctx.textAlign = 'right';
    ctx.textBaseline = 'middle';
    for (var g = 0; g <= 4; g++) {
      var val = g * 25;
      var y = Math.round(padT + plotH - plotH * (val / 100)) + 0.5;
      ctx.globalAlpha = g === 0 ? 1 : 0.75;
      ctx.beginPath();
      ctx.moveTo(padL, y);
      ctx.lineTo(w - padR, y);
      ctx.stroke();
      ctx.globalAlpha = 1;
      ctx.fillText(String(val), padL - 6, y);
    }
    ctx.restore();

    if (!hist || hist.length < 2) {
      ctx.save();
      ctx.font = '11px "PingFang SC", "Microsoft YaHei UI", system-ui, sans-serif';
      ctx.fillStyle = pal.muted;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(hist && hist.length === 1 ? '正在采集第 2 个采样点…' : '等待采样数据…', padL + plotW / 2, padT + plotH / 2);
      ctx.restore();
      return;
    }

    // X 轴首尾时间
    ctx.save();
    ctx.font = chartFont();
    ctx.fillStyle = pal.muted;
    ctx.textBaseline = 'alphabetic';
    ctx.textAlign = 'left';
    ctx.fillText(fmtClock(hist[0].t), padL, h - 3);
    ctx.textAlign = 'right';
    ctx.fillText(fmtClock(hist[hist.length - 1].t), w - padR, h - 3);
    ctx.restore();

    drawLineArea(ctx, hist, 'cpu', pal.cpu, 100, padL, padT, plotW, plotH);
    drawLineArea(ctx, hist, 'mem', pal.mem, 100, padL, padT, plotW, plotH);
  }

  function drawLineArea(ctx, hist, key, color, maxVal, padL, padT, plotW, plotH) {
    var n = hist.length;
    if (n < 2) return;
    function pt(p, i) {
      var v = Math.max(0, Math.min(1, (Number(p[key]) || 0) / maxVal));
      return [padL + plotW * (i / (n - 1)), padT + plotH - plotH * v];
    }
    var pts = hist.map(pt);
    // 面积
    ctx.save();
    ctx.beginPath();
    ctx.moveTo(pts[0][0], pts[0][1]);
    for (var i = 1; i < pts.length; i++) ctx.lineTo(pts[i][0], pts[i][1]);
    ctx.lineTo(pts[n - 1][0], padT + plotH);
    ctx.lineTo(pts[0][0], padT + plotH);
    ctx.closePath();
    ctx.globalAlpha = 0.10;
    ctx.fillStyle = color;
    ctx.fill();
    ctx.restore();
    // 折线
    ctx.save();
    ctx.beginPath();
    ctx.moveTo(pts[0][0], pts[0][1]);
    for (var j = 1; j < pts.length; j++) ctx.lineTo(pts[j][0], pts[j][1]);
    ctx.strokeStyle = color;
    ctx.lineWidth = 1.8;
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';
    ctx.stroke();
    // 末端圆点
    ctx.beginPath();
    ctx.arc(pts[n - 1][0], pts[n - 1][1], 2.3, 0, Math.PI * 2);
    ctx.fillStyle = color;
    ctx.fill();
    ctx.restore();
  }

  function drawTrendNet(hist) {
    var canvas = $('db-trend-net');
    if (!canvas) return;
    var c = setupCanvas(canvas, 140);
    var ctx = c.ctx, w = c.w, h = c.h, pal = palette();
    var padL = 54, padR = 10, padT = 8, padB = 18;
    var plotW = Math.max(10, w - padL - padR), plotH = Math.max(10, h - padT - padB);

    var rawMax = 0;
    (hist || []).forEach(function (p) {
      rawMax = Math.max(rawMax, Number(p.rx) || 0, Number(p.tx) || 0);
    });
    var maxV = niceMax(rawMax);

    // 网格 + Y 轴刻度
    ctx.save();
    ctx.font = chartFont();
    ctx.fillStyle = pal.muted;
    ctx.strokeStyle = pal.line;
    ctx.lineWidth = 1;
    ctx.textAlign = 'right';
    ctx.textBaseline = 'middle';
    for (var g = 0; g <= 4; g++) {
      var y = Math.round(padT + plotH - plotH * (g / 4)) + 0.5;
      ctx.globalAlpha = g === 0 ? 1 : 0.75;
      ctx.beginPath();
      ctx.moveTo(padL, y);
      ctx.lineTo(w - padR, y);
      ctx.stroke();
      ctx.globalAlpha = 1;
      ctx.fillText(g === 0 ? '0' : fmtRate(maxV * g / 4), padL - 6, y);
    }
    ctx.restore();

    if (!hist || hist.length < 2) {
      ctx.save();
      ctx.font = '11px "PingFang SC", "Microsoft YaHei UI", system-ui, sans-serif';
      ctx.fillStyle = pal.muted;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(hist && hist.length === 1 ? '正在采集第 2 个采样点…' : '等待采样数据…', padL + plotW / 2, padT + plotH / 2);
      ctx.restore();
      return;
    }

    ctx.save();
    ctx.font = chartFont();
    ctx.fillStyle = pal.muted;
    ctx.textBaseline = 'alphabetic';
    ctx.textAlign = 'left';
    ctx.fillText(fmtClock(hist[0].t), padL, h - 3);
    ctx.textAlign = 'right';
    ctx.fillText(fmtClock(hist[hist.length - 1].t), w - padR, h - 3);
    ctx.restore();

    drawLineArea(ctx, hist, 'rx', pal.rx, maxV, padL, padT, plotW, plotH);
    drawLineArea(ctx, hist, 'tx', pal.tx, maxV, padL, padT, plotW, plotH);
  }

  // ---------------- 渲染：磁贴 ----------------

  function renderTiles() {
    var snap = state.snap;
    var meta = state.meta || {};
    var th = thresholds();
    var supported = meta.supported !== false;
    if (!snap) return;

    // CPU
    if (!supported) {
      setText('db-cpu-val', '—'); setText('db-cpu-sub', '当前平台不支持 /proc 采集');
      setPill('db-cpu-pill', 'muted', '不可用'); setTileLevel('tile-cpu', '');
      drawSparkEmptyCanvas('db-cpu-spark');
    } else {
      var cpu = snap.cpu || {};
      var cpuPct = Number(cpu.usagePct) || 0;
      var lv = levelOf(cpuPct, th.cpuWarnPct, 70);
      setText('db-cpu-val', cpuPct.toFixed(1));
      setText('db-cpu-sub', (cpu.cores || meta.static && meta.static.cores || '—') + ' 核 · 负载 ' +
        (Number(cpu.load1) || 0).toFixed(2) + ' / ' + (Number(cpu.load5) || 0).toFixed(2) + ' / ' + (Number(cpu.load15) || 0).toFixed(2));
      setPill('db-cpu-pill', lv, lv === 'hot' ? '偏高' : (lv === 'warn' ? '中高' : '正常'));
      setTileLevel('tile-cpu', lv);
      drawSpark('db-cpu-spark', [{ values: histValues('cpu'), color: palette().cpu }], { minMax: 20 });
    }

    // 内存
    var mem = snap.mem || {};
    if (supported && mem.totalBytes > 0) {
      var memPct = Number(mem.usedPct) || 0;
      var lvMem = levelOf(memPct, th.memWarnPct, 70);
      setText('db-mem-val', memPct.toFixed(1));
      var memSub = '已用 ' + fmtBytes(mem.usedBytes) + ' / 共 ' + fmtBytes(mem.totalBytes);
      memSub += mem.swapTotalBytes > 0 ? ' · 交换 ' + fmtBytes(mem.swapUsedBytes) : ' · 无交换';
      setText('db-mem-sub', memSub);
      setPill('db-mem-pill', lvMem, lvMem === 'hot' ? '偏高' : (lvMem === 'warn' ? '中高' : '正常'));
      setTileLevel('tile-mem', lvMem);
      drawSpark('db-mem-spark', [{ values: histValues('mem'), color: palette().mem }], { fixedMax: 100 });
    } else {
      setText('db-mem-val', '—'); setText('db-mem-sub', supported ? '无法读取内存信息' : '当前平台不支持 /proc 采集');
      setPill('db-mem-pill', 'muted', supported ? '无数据' : '不可用'); setTileLevel('tile-mem', '');
      drawSparkEmptyCanvas('db-mem-spark');
    }

    // 存储空间：根分区可写时看根分区，否则选剩余最多的可写闪存分区（如 /Plugin），避免只读根分区显示 100% 误导
    var disks = Array.isArray(snap.disks) ? snap.disks : [];
    var root = null;
    var bestDisk = null;
    for (var i = 0; i < disks.length; i++) {
      var di = disks[i];
      if (di.mount === '/') root = di;
      if (di.totalBytes > 0 && !di.readOnly && !di.formattable && !/^\/mnt(\/|$)/.test(di.mount || '')) {
        if (!bestDisk || (Number(di.availBytes) || 0) > (Number(bestDisk.availBytes) || 0)) bestDisk = di;
      }
    }
    var primary = (root && !root.readOnly && (Number(root.availBytes) || 0) > 0) ? root : (bestDisk || root || disks[0] || null);
    var fill = $('db-disk-fill');
    if (primary && primary.totalBytes > 0) {
      var dPct = Number(primary.usedPct) || 0;
      var lvDisk = levelOf(dPct, th.diskWarnPct, 75);
      setText('db-disk-val', dPct.toFixed(1));
      setText('db-disk-sub', '已用 ' + fmtBytes(primary.usedBytes) + ' / 共 ' + fmtBytes(primary.totalBytes) + (primary.readOnly ? ' · 只读' : ''));
      setText('db-disk-note-left', (primary.fsType || '挂载') + ' · ' + primary.mount);
      setText('db-disk-note-right', '可用 ' + fmtBytes(primary.availBytes));
      setPill('db-disk-pill', lvDisk, lvDisk === 'hot' ? '告急' : (lvDisk === 'warn' ? '偏高' : '充足'));
      setTileLevel('tile-disk', lvDisk);
      if (fill) {
        fill.style.width = Math.max(0, Math.min(100, dPct)) + '%';
        fill.className = lvDisk === 'ok' ? '' : lvDisk;
      }
    } else {
      setText('db-disk-val', '—'); setText('db-disk-sub', supported ? '未获取到挂载点' : '当前平台不支持容量采集');
      setText('db-disk-note-left', '—'); setText('db-disk-note-right', '—');
      setPill('db-disk-pill', 'muted', '无数据'); setTileLevel('tile-disk', '');
      if (fill) { fill.style.width = '0'; fill.className = ''; }
    }
    renderDiskExt(disks, th);

    // 温度
    var sensors = (snap.temp && Array.isArray(snap.temp.sensors)) ? snap.temp.sensors : [];
    if (supported && sensors.length) {
      var tMax = Number(snap.temp.maxC) || 0;
      var lvTemp = levelOf(tMax, th.tempWarnC, Math.max(0, th.tempWarnC - 10));
      setText('db-temp-val', tMax.toFixed(1));
      setText('db-temp-sub', sensors.length > 1 ? snap.temp.sensor + ' 等 ' + sensors.length + ' 个传感器' : snap.temp.sensor);
      setPill('db-temp-pill', lvTemp, lvTemp === 'hot' ? '偏高' : (lvTemp === 'warn' ? '微热' : '正常'));
      setTileLevel('tile-temp', lvTemp);
      drawSpark('db-temp-spark', [{ values: histValues('temp'), color: palette().temp }], { minMax: 30 });
    } else {
      setText('db-temp-val', '—'); setText('db-temp-sub', supported ? '未检测到温度传感器' : '当前平台不支持温度采集');
      setPill('db-temp-pill', 'muted', '无传感器'); setTileLevel('tile-temp', '');
      drawSparkEmptyCanvas('db-temp-spark');
    }

    // 网络
    var net = snap.net || {};
    if (supported) {
      var rxBps = Number(net.rxBps) || 0, txBps = Number(net.txBps) || 0;
      var downEl = $('db-net-down'), upEl = $('db-net-up');
      if (downEl) downEl.textContent = fmtBytes(rxBps);
      if (upEl) upEl.textContent = fmtBytes(txBps);
      setText('db-net-sub', '累计 ↓ ' + fmtBytes(net.rxBytes) + ' · ↑ ' + fmtBytes(net.txBytes));
      var ifN = Array.isArray(net.ifaces) ? net.ifaces.length : 0;
      setPill('db-net-pill', 'muted', ifN ? ifN + ' 个接口' : '无接口');
      var pal = palette();
      drawSpark('db-net-spark', [
        { values: histValues('rx'), color: pal.rx },
        { values: histValues('tx'), color: pal.tx }
      ], { minMax: 4096 });
    } else {
      var dEl = $('db-net-down'), uEl = $('db-net-up');
      if (dEl) dEl.textContent = '—';
      if (uEl) uEl.textContent = '—';
      setText('db-net-sub', '当前平台不支持 /proc/net/dev 采集');
      setPill('db-net-pill', 'muted', '不可用');
      drawSparkEmptyCanvas('db-net-spark');
    }

    // 系统运行
    var st = meta.static || {};
    if (supported || snap.uptimeS > 0) {
      setText('db-uptime-val', fmtUptime(snap.uptimeS));
      var procN = snap.processCount || 0;
      var upSub = '进程 ' + procN + ' 个';
      var pluginSummary = pluginCounts();
      if (pluginSummary) upSub += ' · 插件 ' + pluginSummary.running + '/' + pluginSummary.total + ' 运行';
      setText('db-uptime-sub', upSub);
      setPill('db-uptime-pill', 'ok', st.hostname || meta.hostname || '在线');
    } else {
      setText('db-uptime-val', '—');
      setText('db-uptime-sub', '当前平台不支持运行时间采集');
      setPill('db-uptime-pill', 'muted', '不可用');
    }
    setText('db-chip-kernel', '内核 ' + (st.kernel || '—'));
    setText('db-chip-arch', (st.arch || meta.goarch || '—') + (st.cores ? ' · ' + st.cores + ' 核' : ''));
  }

  function drawSparkEmptyCanvas(id) {
    var canvas = $(id);
    if (!canvas) return;
    var c = setupCanvas(canvas, 40);
    drawSparkEmpty(c.ctx, c.w, c.h, palette());
  }

  function histValues(key) {
    var out = [];
    (state.history || []).forEach(function (p) {
      var v = Number(p[key]);
      if (isFinite(v)) out.push(v);
    });
    return out;
  }

  // ---------------- 渲染：趋势 ----------------

  function renderTrend() {
    var hist = state.history || [];
    var meta = state.meta || {};
    var maxPts = state.historyMax || meta.historyPoints || 60;
    var iv = meta.intervalS || state.intervalS || 2;
    var sub = $('db-trend-sub');
    if (sub) {
      sub.textContent = hist.length
        ? '最近 ' + hist.length + ' / ' + maxPts + ' 个采样点 · 每 ' + iv + ' 秒采样一次 · 覆盖约 ' + fmtDurShort(hist.length * iv)
        : '等待采样数据…';
    }
    drawTrendSys(hist);
    drawTrendNet(hist);
  }

  // ---------------- 渲染：系统信息 ----------------

  function renderInfo() {
    var meta = state.meta;
    if (!meta) return;
    var snap = state.snap || {};
    var st = meta.static || {};
    var ctx = state.hostCtx || {};
    var hostParts = [];
    hostParts.push(meta.hostVersion ? 'ZTEPlus ' + meta.hostVersion : '独立运行');
    if (meta.hwTier) hostParts.push('硬件档 ' + meta.hwTier);
    if (meta.storageTier) hostParts.push('存储档 ' + meta.storageTier);
    var hostShort = [meta.hostVersion ? 'ZTEPlus ' + meta.hostVersion : '独立运行'];
    if (meta.hwTier) hostShort.push(meta.hwTier);
    if (meta.storageTier) hostShort.push(meta.storageTier);
    var lan = meta.lanIP || '';
    if (!lan) {
      lan = ctx.lan_ip || ctx.lan_cidr || '';
      if (ctx.lan_ip && ctx.lan_cidr && String(ctx.lan_cidr).indexOf(ctx.lan_ip) !== 0) {
        lan = ctx.lan_ip + ' · ' + ctx.lan_cidr;
      }
    }
    var mem = snap.mem || {};
    var swap = mem.swapTotalBytes > 0
      ? '已用 ' + fmtBytes(mem.swapUsedBytes) + ' / ' + fmtBytes(mem.swapTotalBytes)
      : '未启用';
    var cpuModel = st.cpuModel || '';
    setText('db-i-hostname', meta.hostname || st.hostname || '—');
    setText('db-i-model', st.model || '—');
    setText('db-i-os', st.os || '—');
    setText('db-i-kernel', st.kernel || '—');
    setText('db-i-arch', st.arch || meta.goarch || '—');
    setText('db-i-cpu', cpuModel || '—');
    setText('db-i-cores', (st.cores || (snap.cpu && snap.cpu.cores) || meta.static && meta.static.cores || '—') + ' 核');
    setText('db-i-uptime', snap.uptimeS ? fmtUptime(snap.uptimeS) : '—');
    setText('db-i-load', snap.cpu
      ? (Number(snap.cpu.load1) || 0).toFixed(2) + ' / ' + (Number(snap.cpu.load5) || 0).toFixed(2) + ' / ' + (Number(snap.cpu.load15) || 0).toFixed(2)
      : '—');
    setText('db-i-mem', mem.totalBytes > 0
      ? fmtBytes(mem.usedBytes) + ' / ' + fmtBytes(mem.totalBytes) + '（' + (Number(mem.usedPct) || 0).toFixed(1) + '%）'
      : '—');
    setText('db-i-swap', swap);
    setText('db-i-procs', snap.processCount ? String(snap.processCount) : '—');
    setText('db-i-lan', lan || '—');
    setText('db-i-host', hostShort.join(' · '), '宿主版本 / 硬件档 / 存储档：' + hostParts.join('，'));
    var ver = 'v' + (meta.version || '0.0.0');
    if (meta.pluginVersion && meta.pluginVersion !== meta.version) ver += ' · 宿主登记 ' + meta.pluginVersion;
    setText('db-i-ver', ver);
    setText('db-i-interval', meta.intervalS + ' 秒 · 历史 ' + meta.historyPoints + ' 点');
    var badge = $('db-info-badge');
    if (badge) {
      badge.textContent = (meta.goos || 'linux') + '/' + (meta.goarch || '—');
      badge.className = 'badge ' + (meta.supported === false ? 'amber' : 'muted') + ' db-info-badge';
    }
  }

  // renderDiskExt 在「存储空间」磁贴中列出外置存储（/mnt 下的 U 盘 / 移动硬盘），
  // 避免磁贴主数字只反映闪存（/Plugin）而看不到已插入的 U 盘。
  function renderDiskExt(disks, th) {
    var box = $('db-disk-ext');
    if (!box) return;
    clearNode(box);
    var ext = [];
    for (var i = 0; i < disks.length; i++) {
      var d = disks[i];
      if (!d || !/^\/mnt\/.+/.test(d.mount || '')) continue;
      if (!(Number(d.totalBytes) > 0)) continue;
      ext.push(d);
    }
    if (!ext.length) { box.hidden = true; return; }
    box.hidden = false;
    ext.forEach(function (d) {
      var pct = Number(d.usedPct) || 0;
      var lv = levelOf(pct, th.diskWarnPct, 75);
      var item = mk('div', 'db-disk-ext-item');
      var head = mk('div', 'db-disk-ext-head');
      var name = mk('span', 'db-disk-ext-name');
      name.appendChild(mk('b', '', 'U 盘'));
      name.appendChild(mk('span', 'db-disk-ext-mount', d.mount));
      head.appendChild(name);
      head.appendChild(mk('span', 'db-disk-ext-meta', (d.fsType || '未知') + ' · ' + pct.toFixed(1) + '%' + (d.readOnly ? ' · 只读' : '')));
      item.appendChild(head);
      var bar = mk('div', 'db-bar db-disk-ext-bar');
      var f = mk('i', lv === 'ok' ? '' : lv, '');
      f.style.width = Math.max(0, Math.min(100, pct)) + '%';
      bar.appendChild(f);
      item.appendChild(bar);
      var val = mk('div', 'db-tile-note db-disk-ext-note');
      val.appendChild(mk('span', '', '已用 ' + fmtBytes(d.usedBytes) + ' / 共 ' + fmtBytes(d.totalBytes)));
      val.appendChild(mk('span', '', '可用 ' + fmtBytes(d.availBytes)));
      item.appendChild(val);
      box.appendChild(item);
    });
  }

  // ---------------- 渲染：存储挂载 ----------------

  function fillFmtPanel(panel) {
    var f = state.fmt;
    if (!panel || !f) return;
    clearNode(panel);
    panel.className = 'db-fmt-panel' + (f.phase === 'error' ? ' is-error' : '');
    if (f.phase === 'confirm') {
      var warn = mk('div', 'db-fmt-warn');
      warn.appendChild(mk('b', '', '危险操作：格式化会清空 ' + f.mount + '（' + (f.device || 'U 盘') + '）上的全部数据'));
      warn.appendChild(mk('div', '', '当前文件系统 ' + (f.fsType || '未知') + '，已用 ' + fmtBytes(f.usedBytes) + ' / 共 ' + fmtBytes(f.totalBytes) +
        '。格式化为 ext4 后原有文件无法恢复，完成后会重新挂载到原路径 ' + f.mount + '。'));
      panel.appendChild(warn);
      var lab = mk('label', 'db-fmt-check');
      var cb = mk('input');
      cb.type = 'checkbox';
      cb.id = 'db-fmt-ok';
      cb.checked = !!f.checked;
      cb.addEventListener('change', function () {
        f.checked = cb.checked;
        var btn = $('db-fmt-confirm');
        if (btn) btn.disabled = !f.checked;
      });
      lab.appendChild(cb);
      lab.appendChild(mk('span', '', '我已了解数据会被全部清空，确认将该 U 盘格式化为 ext4'));
      panel.appendChild(lab);
      var actions = mk('div', 'db-fmt-actions');
      var cancel = mk('button', 'db-fmt-cancel', '取消');
      cancel.type = 'button';
      cancel.addEventListener('click', closeFormatPanel);
      var ok = mk('button', 'db-fmt-confirm', '确认格式化');
      ok.type = 'button';
      ok.id = 'db-fmt-confirm';
      ok.disabled = !f.checked;
      ok.addEventListener('click', confirmFormat);
      actions.appendChild(cancel);
      actions.appendChild(ok);
      panel.appendChild(actions);
    } else if (f.phase === 'running') {
      var row = mk('div', 'db-fmt-progress');
      row.appendChild(mk('span', 'db-fmt-spin'));
      var txt = mk('div', 'db-fmt-progress-text');
      txt.appendChild(mk('div', 'db-fmt-step', f.message || '正在格式化…'));
      txt.appendChild(mk('div', 'db-fmt-sub', '格式化期间请勿拔出 U 盘或关闭页面'));
      row.appendChild(txt);
      panel.appendChild(row);
    } else if (f.phase === 'error') {
      panel.appendChild(mk('div', 'db-fmt-error', f.error || '格式化失败'));
      var actions2 = mk('div', 'db-fmt-actions');
      var close = mk('button', 'db-fmt-cancel', '关闭');
      close.type = 'button';
      close.addEventListener('click', closeFormatPanel);
      actions2.appendChild(close);
      panel.appendChild(actions2);
    }
  }

  function updateFmtPanel() {
    var panel = $('db-fmt-panel');
    if (panel) fillFmtPanel(panel);
  }

  function openFormatPanel(d) {
    if (state.fmt && (state.fmt.phase === 'confirm' || state.fmt.phase === 'running')) return;
    state.fmt = {
      mount: d.mount, device: d.device, fsType: d.fsType,
      totalBytes: d.totalBytes, usedBytes: d.usedBytes,
      phase: 'confirm', checked: false, step: 'prepare', message: '', error: ''
    };
    renderMounts();
  }

  function closeFormatPanel() {
    if (state.fmtTimer) { clearTimeout(state.fmtTimer); state.fmtTimer = 0; }
    state.fmt = null;
    renderMounts();
  }

  function scheduleFmtPoll() {
    if (state.fmtTimer) { clearTimeout(state.fmtTimer); state.fmtTimer = 0; }
    state.fmtTimer = setTimeout(fmtPollOnce, 600);
  }

  function refreshAfterFormat() {
    if (state.loading) { setTimeout(refreshAfterFormat, 300); return; }
    manualRefresh();
  }

  function fmtPollOnce() {
    state.fmtTimer = 0;
    if (!state.fmt || state.fmt.phase !== 'running') return;
    api('api/format/status').then(function (r) {
      if (!state.fmt) return;
      var st = (r && r.status) || {};
      if (st.state === 'running') {
        state.fmt.pollErrors = 0;
        state.fmt.step = st.step || '';
        state.fmt.message = st.message || '正在格式化…';
        updateFmtPanel();
        scheduleFmtPoll();
      } else if (st.state === 'done') {
        var mnt = state.fmt.mount;
        state.fmt = null;
        showNotice('已将 ' + mnt + ' 格式化为 ext4 并重新挂载', '', 6000);
        if (state.timer) { clearTimeout(state.timer); state.timer = 0; }
        refreshAfterFormat();
      } else if (st.state === 'error') {
        state.fmt.phase = 'error';
        state.fmt.error = st.error || st.message || '格式化失败';
        updateFmtPanel();
      } else {
        state.fmt.phase = 'error';
        state.fmt.error = '未获取到格式化状态（任务可能已被中断）';
        updateFmtPanel();
      }
    }).catch(function (e) {
      if (!state.fmt) return;
      state.fmt.pollErrors = (state.fmt.pollErrors || 0) + 1;
      if (state.fmt.pollErrors <= 5) { scheduleFmtPoll(); return; }
      state.fmt.phase = 'error';
      state.fmt.error = '查询格式化状态失败：' + (e && e.message ? e.message : e);
      updateFmtPanel();
    });
  }

  function confirmFormat() {
    var f = state.fmt;
    if (!f || f.phase !== 'confirm' || !f.checked) return;
    f.phase = 'running';
    f.step = 'prepare';
    f.message = '正在启动格式化…';
    updateFmtPanel();
    api('api/format', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mount: f.mount, fs: 'ext4' })
    }).then(function (r) {
      if (!state.fmt || state.fmt !== f) return;
      var st = (r && r.status) || {};
      if (st.state === 'done') {
        var mnt = f.mount;
        state.fmt = null;
        showNotice('已将 ' + mnt + ' 格式化为 ext4 并重新挂载', '', 6000);
        if (state.timer) { clearTimeout(state.timer); state.timer = 0; }
        refreshAfterFormat();
        return;
      }
      if (st.state === 'error') {
        f.phase = 'error';
        f.error = st.error || st.message || '格式化失败';
        updateFmtPanel();
        return;
      }
      f.message = st.message || '正在格式化…';
      updateFmtPanel();
      scheduleFmtPoll();
    }).catch(function (e) {
      if (!state.fmt || state.fmt !== f) return;
      f.phase = 'error';
      f.error = '启动格式化失败：' + (e && e.message ? e.message : e);
      updateFmtPanel();
    });
  }

  function renderMounts() {
    var snap = state.snap;
    var box = $('db-mounts');
    if (!box || !snap) return;
    // 确认面板/进度展示期间不重建列表，避免定时刷新清掉勾选状态与进度
    if (state.fmt && $('db-fmt-panel')) {
      updateFmtPanel();
      return;
    }
    var disks = Array.isArray(snap.disks) ? snap.disks : [];
    var th = thresholds();
    clearNode(box);
    var badge = $('db-disk-badge');
    if (badge) badge.textContent = disks.length ? disks.length + ' 个挂载' : '无数据';
    if (!disks.length) {
      box.appendChild(mk('div', 'db-empty', '未获取到挂载点信息'));
      return;
    }
    disks.forEach(function (d) {
      var pct = Number(d.usedPct) || 0;
      var lv = levelOf(pct, th.diskWarnPct, 75);
      var wrap = mk('div', 'db-mount');
      var head = mk('div', 'db-mount-head');
      head.appendChild(mk('span', 'db-mount-path', d.mount || '—'));
      head.appendChild(mk('span', 'db-mount-meta',
        (d.fsType || '未知文件系统') + ' · ' + pct.toFixed(1) + '%' + (d.readOnly ? ' · 只读' : '')));
      if (d.formattable) {
        var fbtn = mk('button', 'db-fmt-btn', '格式化为 ext4');
        fbtn.type = 'button';
        fbtn.title = '清空该 U 盘全部数据并格式化为 ext4，完成后重新挂载到原路径';
        fbtn.addEventListener('click', function () { openFormatPanel(d); });
        head.appendChild(fbtn);
      }
      wrap.appendChild(head);
      var bar = mk('div', 'db-bar');
      var fill = mk('i', lv === 'ok' ? '' : lv, '');
      fill.style.width = Math.max(0, Math.min(100, pct)) + '%';
      bar.appendChild(fill);
      wrap.appendChild(bar);
      var val = mk('div', 'db-mount-val');
      val.appendChild(mk('span', '', '已用 ' + fmtBytes(d.usedBytes) + ' / 共 ' + fmtBytes(d.totalBytes)));
      val.appendChild(mk('span', 'db-mount-pct', '可用 ' + fmtBytes(d.availBytes)));
      wrap.appendChild(val);
      if (state.fmt && state.fmt.mount === d.mount) {
        var panel = mk('div', 'db-fmt-panel');
        panel.id = 'db-fmt-panel';
        fillFmtPanel(panel);
        wrap.appendChild(panel);
      }
      box.appendChild(wrap);
    });
  }

  // ---------------- 渲染：温度传感器 ----------------

  function renderSensors() {
    var snap = state.snap;
    var box = $('db-sensors');
    var empty = $('db-sensors-empty');
    if (!box || !snap) return;
    var sensors = (snap.temp && Array.isArray(snap.temp.sensors)) ? snap.temp.sensors : [];
    var th = thresholds();
    clearNode(box);
    var badge = $('db-sensor-badge');
    if (badge) badge.textContent = sensors.length ? sensors.length + ' 个' : '无';
    if (!sensors.length) {
      box.hidden = true;
      if (empty) {
        empty.hidden = false;
        empty.textContent = (state.meta && state.meta.supported === false) ? '当前平台不支持温度采集' : '未检测到温度传感器';
      }
      return;
    }
    box.hidden = false;
    if (empty) empty.hidden = true;
    sensors.forEach(function (s) {
      var t = Number(s.tempC) || 0;
      var lv = levelOf(t, th.tempWarnC, Math.max(0, th.tempWarnC - 10));
      var row = mk('div', 'db-sensor');
      row.appendChild(mk('span', 'db-sensor-name', s.name || '传感器'));
      var barWrap = mk('div', 'db-bar db-sensor-bar');
      var fill = mk('i', lv === 'ok' ? '' : lv, '');
      var pct = Math.max(0, Math.min(100, ((t - 20) / 80) * 100));
      fill.style.width = pct.toFixed(0) + '%';
      barWrap.appendChild(fill);
      row.appendChild(barWrap);
      row.appendChild(mk('span', 'db-sensor-val' + (lv === 'ok' ? '' : ' ' + lv), t.toFixed(1) + '°C'));
      box.appendChild(row);
    });
  }

  // ---------------- 渲染：进程 Top ----------------

  function renderProcs() {
    var snap = state.snap;
    var body = $('db-procs');
    if (!body || !snap) return;
    var procs = Array.isArray(snap.topProcs) ? snap.topProcs : [];
    var empty = $('db-procs-empty');
    var badge = $('db-proc-badge');
    clearNode(body);
    if (badge) badge.textContent = procs.length ? 'Top ' + procs.length + ' / 共 ' + (snap.processCount || procs.length) : '无数据';
    if (!procs.length) {
      if (empty) {
        empty.hidden = false;
        empty.textContent = (state.meta && state.meta.supported === false) ? '当前平台不支持进程采集' : '暂无法读取进程列表';
      }
      return;
    }
    if (empty) empty.hidden = true;
    procs.forEach(function (p) {
      var tr = mk('tr');
      tr.appendChild(mk('td', 'db-proc-pid', p.pid));
      var nameTd = mk('td');
      var name = mk('span', 'db-proc-name', p.name || '—');
      name.title = (p.name || '') + '（PID ' + p.pid + '）';
      nameTd.appendChild(name);
      tr.appendChild(nameTd);
      var cpu = Number(p.cpuPct) || 0;
      tr.appendChild(mk('td', 'db-proc-cpu db-col-num' + (cpu < 0.05 ? ' zero' : ''), cpu < 0.05 ? '0.0%' : cpu.toFixed(1) + '%'));
      tr.appendChild(mk('td', 'db-proc-mem db-col-num', fmtBytes(p.rssBytes)));
      body.appendChild(tr);
    });
  }

  // ---------------- 渲染：插件与宿主 ----------------

  function pluginStateInfo(it) {
    var st = String(it.state || '').toLowerCase();
    var health = String(it.health_state || '').toLowerCase();
    if (it.running || st === 'running') {
      if (health && health !== 'healthy' && health !== 'ok') return { text: '健康异常', pill: 'warn', dot: 'warn' };
      return { text: '运行中', pill: 'ok', dot: 'running' };
    }
    if (st === 'failed') return { text: '异常', pill: 'hot', dot: 'failed' };
    if (st === 'backoff') return { text: '重启中', pill: 'warn', dot: 'warn' };
    if (st === 'waiting_usb') return { text: '等待 USB', pill: 'warn', dot: 'warn' };
    if (st === 'usb_detached') return { text: 'USB 已断开', pill: 'hot', dot: 'failed' };
    if (st === 'stopped') return { text: '已停止', pill: 'muted', dot: '' };
    return { text: st || '未知', pill: 'muted', dot: '' };
  }

  var FAMILY_ORDER = { 'linuxbox': 0, 'linuxbox-dashboard': 1, 'linuxbox-filemgr': 2, 'linuxbox-jobs': 3, 'linuxbox-terminal': 4, 'linuxbox-runtime': 5, 'linuxbox-subsys': 6 };

  var MODE_TEXT = { bypass: '旁路模式', explicit: '显式代理', hybrid: '混合模式', tun_only: 'TUN 模式' };

  function modeText(m) {
    var k = String(m || '').toLowerCase();
    return MODE_TEXT[k] || m || '—';
  }

  function pluginItemsFiltered() {
    if (!state.hostPlugins || !Array.isArray(state.hostPlugins.items)) return null;
    var showAll = !!(state.meta && state.meta.showAllPlugins);
    var items = state.hostPlugins.items.filter(function (it) {
      var id = it && it.id ? String(it.id) : '';
      return !!(it && id && (showAll || id === 'linuxbox' || id.indexOf('linuxbox-') === 0));
    });
    items.sort(function (a, b) {
      var ao = FAMILY_ORDER[a.id] !== undefined ? FAMILY_ORDER[a.id] : 50;
      var bo = FAMILY_ORDER[b.id] !== undefined ? FAMILY_ORDER[b.id] : 50;
      if (ao !== bo) return ao - bo;
      var an = (a.manifest && a.manifest.name) || a.id;
      var bn = (b.manifest && b.manifest.name) || b.id;
      return String(an).localeCompare(String(bn), 'zh-CN');
    });
    return items;
  }

  function pluginCounts() {
    var items = state.hostPlugins && Array.isArray(state.hostPlugins.items) ? state.hostPlugins.items : null;
    if (!items) return null;
    var total = 0, running = 0;
    items.forEach(function (it) {
      if (!it) return;
      total++;
      if (it.running || String(it.state || '').toLowerCase() === 'running') running++;
    });
    return { total: total, running: running };
  }

  function pluginRow(it) {
    var info = pluginStateInfo(it);
    var mf = it.manifest || {};
    var row = mk('div', 'db-plugin');
    row.appendChild(mk('span', 'db-plugin-dot ' + info.dot, ''));
    var main = mk('div', 'db-plugin-main');
    var nameLine = mk('div', 'db-plugin-name');
    nameLine.appendChild(mk('span', '', mf.name || it.id));
    if (it.id === 'linuxbox' || it.id === 'linuxbox-dashboard') nameLine.appendChild(mk('span', 'db-plugin-tag', '当前'));
    main.appendChild(nameLine);
    var bits = [it.id];
    if (mf.version) bits.push('v' + mf.version);
    if (it.pid) bits.push('PID ' + it.pid);
    main.appendChild(mk('div', 'db-plugin-sub', bits.join(' · ')));
    row.appendChild(main);
    row.appendChild(mk('span', 'db-pill ' + info.pill, info.text));
    if (it.rss_bytes) row.appendChild(mk('span', 'db-plugin-rss', fmtBytes(it.rss_bytes)));
    var href = it.web_ui_path || ('/api/v1/rpkg-ui/' + encodeURIComponent(it.id || '') + '/');
    var a = mk('a', 'db-plugin-open', '打开 ↗');
    a.href = href;
    a.target = '_blank';
    a.rel = 'noopener';
    a.title = '在新标签页打开插件界面';
    row.appendChild(a);
    return row;
  }

  function hostKvRow(label, value) {
    var item = mk('div', 'db-kv-item');
    item.appendChild(mk('dt', '', label));
    var dd = mk('dd', '', value === undefined || value === null || value === '' ? '—' : value);
    dd.title = dd.textContent;
    item.appendChild(dd);
    return item;
  }

  function renderHost() {
    var badge = $('db-host-badge');
    var plugBox = $('db-plugins');
    var plugHint = $('db-plugins-hint');
    var plugSum = $('db-plugins-sum');
    var hostBox = $('db-host');
    var hostHint = $('db-host-hint');
    var hostNote = $('db-host-note');
    var alertsBox = $('db-alerts');
    if (!badge || !plugBox) return;

    var st = state.hostStatus;
    var ctx = state.hostCtx || {};
    var hostVer = (st && st.version) || ctx.version || '';
    if (st || state.hostPlugins || state.hostCtx) {
      badge.textContent = hostVer ? 'ZTEPlus ' + hostVer : '已连接宿主';
      badge.className = 'badge teal db-host-badge';
    } else {
      badge.textContent = '独立模式';
      badge.className = 'badge muted db-host-badge';
    }

    // LinuxBox 套件插件列表
    clearNode(plugBox);
    if (plugSum) plugSum.textContent = '';
    var items = pluginItemsFiltered();
    if (!state.hostLoaded) {
      if (plugHint) { plugHint.hidden = false; plugHint.textContent = '正在读取宿主插件信息…'; }
      if (hostHint) hostHint.hidden = true;
    } else if (!items) {
      if (plugHint) {
        plugHint.hidden = false;
        plugHint.textContent = '未获取到宿主插件列表：独立运行或未登录宿主时仅展示本页指标；在 ZTEPlus 宿主内会自动读取。';
      }
    } else if (!items.length) {
      if (plugHint) {
        plugHint.hidden = false;
        plugHint.textContent = (state.meta && state.meta.showAllPlugins)
          ? '宿主尚未安装任何插件。'
          : '未发现 LinuxBox 插件（linuxbox / linuxbox-*）；可在插件设置中开启「显示全部插件」。';
      }
      if (plugSum) plugSum.textContent = '0 个';
    } else {
      if (plugHint) plugHint.hidden = true;
      var running = 0;
      items.forEach(function (it) {
        if (it.running || String(it.state || '').toLowerCase() === 'running') running++;
        plugBox.appendChild(pluginRow(it));
      });
      var sumText = items.length + ' 个 · ' + running + ' 运行';
      if (st && st.plugins && st.plugins.memory_cap_mb) {
        sumText += ' · 内存 ' + (st.plugins.memory_used_mb || 0) + '/' + st.plugins.memory_cap_mb + ' MB';
      }
      if (plugSum) plugSum.textContent = sumText;
    }

    // 宿主概览
    clearNode(hostBox);
    if (hostNote) hostNote.textContent = '';
    if (alertsBox) { clearNode(alertsBox); alertsBox.hidden = true; }
    if (st) {
      if (hostHint) hostHint.hidden = true;
      var core = st.core || {};
      var dev = st.devices || {};
      var wan = st.wan || {};
      var ad = st.adblock || {};
      hostBox.appendChild(hostKvRow('运行模式', modeText(st.mode)));
      hostBox.appendChild(hostKvRow('核心状态', (core.driver ? core.driver + ' · ' : '') + (core.running ? '运行中' : (core.state || '未运行'))));
      hostBox.appendChild(hostKvRow('WAN 接口', wan.iface || '—'));
      hostBox.appendChild(hostKvRow('WAN 实时', '↓ ' + fmtRate(wan.rx_bps) + ' · ↑ ' + fmtRate(wan.tx_bps)));
      hostBox.appendChild(hostKvRow('在线设备', (dev.online !== undefined && dev.online !== null ? dev.online : '—') + ' / ' + (dev.total !== undefined && dev.total !== null ? dev.total : '—')));
      hostBox.appendChild(hostKvRow('广告过滤', ad.enabled ? (ad.paused ? '已暂停' : '已开启') : '未开启'));
      hostBox.appendChild(hostKvRow('安全模式', st.safe_mode ? '已触发' : '未触发'));
      if (hostNote) {
        hostNote.textContent = 'ZTEPlus ' + (st.version || '—') + (st.uptime_seconds ? ' · 运行 ' + fmtUptime(st.uptime_seconds) : '');
      }
      var alerts = Array.isArray(st.alerts) ? st.alerts : [];
      if (alerts.length && alertsBox) {
        alertsBox.hidden = false;
        alerts.slice(0, 3).forEach(function (a) {
          var lv = String((a && a.level) || '').toLowerCase();
          var red = lv === 'error' || lv === 'critical' || lv === 'danger' || lv === 'high';
          var item = mk('div', 'db-alert' + (red ? ' red' : ''));
          item.appendChild(mk('span', 'db-alert-dot', ''));
          item.appendChild(mk('span', '', (a && (a.message || a.code || a.title)) || '宿主告警'));
          alertsBox.appendChild(item);
        });
        if (alerts.length > 3) {
          alertsBox.appendChild(mk('div', 'db-alert', '另有 ' + (alerts.length - 3) + ' 条告警未显示'));
        }
      }
    } else {
      if (hostNote) hostNote.textContent = hostVer ? 'ZTEPlus ' + hostVer : '';
      if (hostHint) {
        hostHint.hidden = false;
        hostHint.textContent = state.hostLoaded
          ? '未获取到宿主状态接口（/api/v1/status）：独立运行或未登录宿主时仅显示本地指标；在 ZTEPlus 宿主内会自动展示。'
          : '正在读取宿主状态…';
      }
    }
  }

  // ---------------- 渲染入口 ----------------

  function applyOverview(data) {
    if (!data || !data.snapshot) return;
    state.snap = data.snapshot;
    state.history = Array.isArray(data.history) ? data.history : [];
    if (data.historyMax) state.historyMax = data.historyMax;
    if (data.intervalS) state.intervalS = data.intervalS;
    state.updatedAt = Date.now();
    state.renderCount++;
    renderTiles();
    renderTrend();
    renderInfo();
    renderMounts();
    renderSensors();
    renderProcs();
    renderHost();
    updateUpdated();
    renderFoot();
  }

  function renderFoot() {
    var meta = state.meta || {};
    var left = $('db-foot-left');
    var right = $('db-foot-right');
    if (left) {
      left.textContent = '数据来源：/proc · /sys' + (meta.supported === false ? '（当前平台不支持）' : '') +
        ' · linuxbox-dashboard v' + (meta.version || '0.0.0');
    }
    if (right) {
      right.textContent = '自动刷新 ' + (meta.intervalS || state.intervalS || 2) + ' 秒 · 历史 ' + (meta.historyPoints || state.historyMax || 60) + ' 点';
    }
  }

  function updateUpdated() {
    var el = $('db-updated');
    if (!el) return;
    if (!state.updatedAt) { el.textContent = '等待数据…'; return; }
    var ago = Math.max(0, Math.round((Date.now() - state.updatedAt) / 1000));
    el.textContent = '更新于 ' + fmtClock(state.updatedAt) + ' · ' + (ago <= 1 ? '刚刚' : ago + ' 秒前');
  }

  function redrawCharts() {
    if (!state.snap) return;
    renderTiles();
    renderTrend();
  }

  // ---------------- 宿主信息 ----------------

  function loadHostInfo() {
    state.hostDeadline = Date.now() + 10000;
    return Promise.all([
      hostApi('/api/v1/rpkg-sdk/context').catch(function () { return null; }),
      hostApi('/api/v1/rpkg').catch(function () { return null; }),
      hostApi('/api/v1/status').catch(function () { return null; })
    ]).then(function (arr) {
      state.hostCtx = (arr[0] && typeof arr[0] === 'object') ? arr[0] : null;
      state.hostPlugins = (arr[1] && Array.isArray(arr[1].items)) ? arr[1] : null;
      var st = arr[2];
      state.hostStatus = (st && typeof st === 'object' && !Array.isArray(st) && (st.version || st.core || st.wan || st.plugins)) ? st : null;
      state.hostLoaded = true;
      if (!state.hostPlugins && !state.hostStatus) state.hostDeadline = Date.now() + 20000;
      renderTiles();
      renderHost();
      renderInfo();
      updateUpdated();
    });
  }

  // ---------------- 刷新循环 ----------------

  function scheduleNext() {
    if (state.timer) { clearTimeout(state.timer); state.timer = 0; }
    if (document.hidden) return;
    var iv = ((state.meta && state.meta.intervalS) || state.intervalS || 2) * 1000;
    state.timer = setTimeout(function () { state.timer = 0; poll(); }, iv);
  }

  function setBusy(b) {
    var btn = $('db-refresh');
    if (!btn) return;
    btn.disabled = b;
    btn.classList.toggle('is-busy', b);
  }

  function afterLoad() {
    state.loading = false;
    setBusy(false);
    updateUpdated();
    if (Date.now() >= state.hostDeadline) {
      loadHostInfo().catch(function () { /* 已内部降级 */ });
    }
    scheduleNext();
  }

  function poll() {
    if (state.loading) return;
    state.loading = true;
    setBusy(true);
    api('api/overview?points=' + historyRequestPoints())
      .then(function (data) {
        if (!data || !data.snapshot) throw new Error('响应格式异常');
        applyOverview(data);
        if (Date.now() > state.noticeHoldUntil) hideNotice();
        afterLoad();
      })
      .catch(function (err) {
        showNotice('刷新概览失败：' + (err && err.message ? err.message : err) + '（稍后自动重试）', 'err');
        afterLoad();
      });
  }

  function manualRefresh() {
    if (state.loading) return;
    state.loading = true;
    setBusy(true);
    api('api/refresh?points=' + historyRequestPoints(), { method: 'POST' })
      .then(function (data) {
        if (!data || !data.snapshot) throw new Error('响应格式异常');
        applyOverview(data);
        if (Date.now() > state.noticeHoldUntil) hideNotice();
        state.hostDeadline = 0;
        afterLoad();
      })
      .catch(function (err) {
        showNotice('刷新失败：' + (err && err.message ? err.message : err), 'err', 6000);
        afterLoad();
      });
  }

  function loadMeta() {
    return api('api/meta')
      .then(function (m) {
        if (!m || !m.ok) throw new Error('meta 响应异常');
        state.meta = m;
        state.historyMax = m.historyPoints || state.historyMax;
        state.intervalS = m.intervalS || state.intervalS;
        setupHeader();
        renderInfo();
        renderFoot();
        if (m.supported === false) {
          showNotice('当前平台（' + (m.goos || '未知') + '）不支持读取 /proc 与 /sys，指标将为空；请在 Linux 设备上运行本插件。', 'warn');
        }
        poll();
      })
      .catch(function (err) {
        showNotice('加载插件信息失败：' + (err && err.message ? err.message : err) + '，3 秒后重试', 'err');
        setTimeout(loadMeta, 3000);
      });
  }

  function setupHeader() {
    var m = state.meta;
    if (!m) return;
    var host = m.hostname || (m.static && m.static.hostname) || '设备';
    setText('db-sub', host + ' · LinuxBox 概览 · v' + (m.version || '0.0.0'));
    var mode = $('db-mode');
    if (mode) {
      mode.hidden = false;
      mode.textContent = (m.goos || 'linux') + '/' + (m.goarch || '—');
    }
  }

  // ---------------- 事件与主题 ----------------

  function watchTheme() {
    if (typeof MutationObserver !== 'undefined') {
      try {
        new MutationObserver(function () { redrawCharts(); }).observe(document.documentElement, {
          attributes: true,
          attributeFilter: ['data-theme']
        });
      } catch (e) { /* 忽略 */ }
    }
    try {
      var mq = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)');
      if (mq && mq.addEventListener) mq.addEventListener('change', function () { redrawCharts(); });
    } catch (e) { /* 忽略 */ }
  }

  var resizeTimer = 0;
  function onResize() {
    if (resizeTimer) clearTimeout(resizeTimer);
    resizeTimer = setTimeout(function () {
      resizeTimer = 0;
      redrawCharts();
    }, 120);
  }

  function init() {
    $('db-refresh').addEventListener('click', manualRefresh);
    $('db-notice-x').addEventListener('click', hideNotice);
    window.addEventListener('resize', onResize);
    document.addEventListener('visibilitychange', function () {
      if (!document.hidden) poll();
      else if (state.timer) { clearTimeout(state.timer); state.timer = 0; }
    });
    window.addEventListener('online', function () { poll(); });
    watchTheme();
    setInterval(updateUpdated, 1000);
    updateUpdated();
    loadMeta();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
