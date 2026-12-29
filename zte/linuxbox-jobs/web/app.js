/* LinuxBox 定时任务 · RPKG 插件前端（无框架、无内联脚本，适配宿主 CSP script-src 'self'） */
(function () {
  'use strict';

  // 当前页面所在目录：宿主反代下为 /api/v1/rpkg-ui/linuxbox-jobs/，独立运行为 /。所有接口均使用相对路径。
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  var state = {
    meta: null,
    jobs: [],
    editingId: null,
    logsJob: null,
    jobsRaw: '',
    pendingRuns: {}, // id -> { name }
    bootedAt: 0
  };
  var els = {};
  var msgTimer = 0;
  var pollTimer = 0;
  var logTimer = 0;

  // ---------- 工具 ----------

  function $(id) { return document.getElementById(id); }

  function mk(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = String(text);
    return e;
  }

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

  function sendJSON(method, name, params, body) {
    return api(name, params, {
      method: method,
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

  function pad2(n) { return n < 10 ? '0' + n : '' + n; }

  function parseDate(v) {
    if (!v) return null;
    var d = new Date(v);
    return isNaN(d.getTime()) ? null : d;
  }

  function fmtDateTime(v) {
    var d = parseDate(v);
    if (!d) return '—';
    var now = new Date();
    var s = pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
    if (d.getFullYear() !== now.getFullYear()) s = d.getFullYear() + '-' + s;
    return s;
  }

  function fmtFull(v) {
    var d = parseDate(v);
    if (!d) return '—';
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' +
      pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds());
  }

  function fmtDur(ms) {
    if (ms === undefined || ms === null || isNaN(ms)) return '—';
    if (ms < 1000) return ms + ' ms';
    if (ms < 60000) return (ms / 1000).toFixed(1) + ' s';
    return Math.floor(ms / 60000) + ' 分 ' + Math.round((ms % 60000) / 1000) + ' 秒';
  }

  // 相对时间：next=true 表示未来时刻（"后"），否则为过去（"前"）
  function relText(v, now, next) {
    var d = parseDate(v);
    if (!d) return '';
    var diff = Math.round((d.getTime() - now.getTime()) / 1000);
    var past = !next;
    if (next) {
      if (diff <= 0) return '即将运行';
      if (diff < 60) return diff + ' 秒后';
      if (diff < 3600) return Math.round(diff / 60) + ' 分钟后';
      if (diff < 86400) return Math.round(diff / 3600) + ' 小时后';
      return Math.round(diff / 86400) + ' 天后';
    }
    diff = -diff;
    if (diff < 5) return '刚刚';
    if (diff < 60) return diff + ' 秒前';
    if (diff < 3600) return Math.round(diff / 60) + ' 分钟前';
    if (diff < 86400) return Math.round(diff / 3600) + ' 小时前';
    return Math.round(diff / 86400) + ' 天前';
  }

  function isAbsPath(p) {
    return p.charAt(0) === '/' || /^[A-Za-z]:[\\/]/.test(p);
  }

  function banner(msg, tone) {
    els.msg.textContent = msg;
    els.msg.className = 'hint jb-msg' + (tone ? ' ' + tone : '');
    els.msg.hidden = false;
    if (msgTimer) clearTimeout(msgTimer);
    msgTimer = setTimeout(function () { els.msg.hidden = true; }, tone === 'red' ? 9000 : 5000);
  }

  // ---------- 渲染 ----------

  function renderMeta() {
    var m = state.meta;
    if (!m) return;
    var usb = !!(m.dirs && m.dirs.usbDataDir);
    els.sub.textContent = 'LinuxBox 定时任务 · v' + m.version + (usb ? ' · USB 数据目录已启用' : ' · 数据目录：' + ((m.dirs && m.dirs.dataDir) || ''));
    if (m.config && m.config.enabled) {
      els.sched.textContent = '调度运行中';
      els.sched.className = 'badge jb-sched-on';
    } else {
      els.sched.textContent = '调度已暂停（仅手动）';
      els.sched.className = 'badge muted';
    }
    els.sched.hidden = false;
    var def = (m.config && m.config.defaultTimeoutS) || 60;
    els.timeoutDef.textContent = String(def);
    els.timeout.placeholder = String(def);
    els.dest.placeholder = '默认：' + (((m.config && m.config.backupDir) || ''));
    updateClock();
  }

  function updateClock() {
    var now = new Date();
    els.now.textContent = '当前 ' + fmtFull(now.toISOString()) + (state.meta && state.meta.timezone && state.meta.timezone.name ? ' · ' + state.meta.timezone.name : '');
  }

  function badge(text, cls) {
    return mk('span', 'badge ' + cls, text);
  }

  function renderRow(j) {
    var now = new Date();
    var tr = mk('tr');
    tr.setAttribute('data-id', j.id);
    if (!j.enabled) tr.className = 'off';

    // 名称 + 动作摘要
    var tdName = mk('td', 'jb-td-name');
    var nm = mk('div', 'jb-jobname');
    nm.appendChild(mk('span', '', j.name));
    if (!j.enabled) nm.appendChild(badge('已停用', 'jb-badge-off'));
    tdName.appendChild(nm);
    tdName.appendChild(mk('div', 'jb-jobact', j.actionText || ''));
    tdName.lastChild.title = j.actionText || '';
    tr.appendChild(tdName);

    // 调度
    var tdSched = mk('td', 'jb-td-sched');
    tdSched.appendChild(mk('div', 'jb-schedtext', j.scheduleText || ''));
    tr.appendChild(tdSched);

    // 下次运行
    var tdNext = mk('td', 'jb-td-next');
    var nextWrap = mk('div');
    if (j.running) {
      var r = mk('span', 'jb-running');
      r.appendChild(mk('span', 'jb-spin'));
      r.appendChild(mk('span', '', '运行中…'));
      nextWrap.appendChild(r);
    } else if (!j.enabled) {
      nextWrap.appendChild(mk('span', 'jb-time', '—'));
    } else if (j.nextRunAt) {
      var rel = relText(j.nextRunAt, now, true);
      nextWrap.appendChild(mk('div', 'jb-time', fmtDateTime(j.nextRunAt)));
      var relEl = mk('span', 'jb-rel' + (/即将|秒后$/.test(rel) ? ' soon' : ''), rel);
      nextWrap.appendChild(relEl);
    } else {
      nextWrap.appendChild(mk('span', 'jb-time', '—'));
    }
    tdNext.appendChild(nextWrap);
    tr.appendChild(tdNext);

    // 上次运行
    var tdLast = mk('td', 'jb-td-last');
    if (j.lastRunAt) {
      var wrap = mk('div', 'jb-last');
      wrap.appendChild(badge(j.lastOk ? '成功' : '失败', j.lastOk ? 'jb-badge-ok' : 'jb-badge-fail'));
      var t = fmtDateTime(j.lastRunAt);
      var dur = j.lastDurationMs ? ' · ' + fmtDur(j.lastDurationMs) : '';
      wrap.appendChild(mk('span', '', t + dur));
      wrap.appendChild(mk('span', 'jb-last-rel', relText(j.lastRunAt, now, false)));
      var msgEl = mk('span', 'jb-last-msg', j.lastMessage || '');
      msgEl.title = j.lastMessage || '';
      wrap.appendChild(msgEl);
      tdLast.appendChild(wrap);
    } else {
      tdLast.appendChild(mk('span', 'jb-time', '尚未运行'));
    }
    tr.appendChild(tdLast);

    // 操作
    var tdOps = mk('td', 'jb-td-ops');
    var ops = mk('div', 'jb-ops');
    var bRun = mk('button', 'jb-op', '立即运行');
    bRun.type = 'button';
    bRun.title = '按当前定义立即执行一次，不影响调度';
    bRun.disabled = !!j.running;
    bRun.addEventListener('click', function () { runNow(j.id); });
    ops.appendChild(bRun);

    var bEdit = mk('button', 'jb-op', '编辑');
    bEdit.type = 'button';
    bEdit.addEventListener('click', function () {
      var cur = findJob(j.id);
      if (cur) openJobDialog(cur);
    });
    ops.appendChild(bEdit);

    var bLogs = mk('button', 'jb-op', '日志');
    bLogs.type = 'button';
    bLogs.addEventListener('click', function () { openLogs(j.id); });
    ops.appendChild(bLogs);

    var bDel = mk('button', 'jb-op danger', '删除');
    bDel.type = 'button';
    bDel.addEventListener('click', function () { confirmDelete(j.id); });
    ops.appendChild(bDel);

    tdOps.appendChild(ops);
    tr.appendChild(tdOps);
    return tr;
  }

  function renderList() {
    var list = state.jobs || [];
    els.list.textContent = '';
    list.forEach(function (j) { els.list.appendChild(renderRow(j)); });
    els.empty.hidden = list.length !== 0;
    var enabled = 0, running = 0;
    var nextJob = null;
    list.forEach(function (j) {
      if (j.enabled) enabled++;
      if (j.running) running++;
      if (j.enabled && !j.running && j.nextRunAt) {
        var t = parseDate(j.nextRunAt);
        if (t && (!nextJob || t.getTime() < nextJob.t.getTime())) nextJob = { job: j, t: t };
      }
    });
    els.sum.textContent = list.length ? ('共 ' + list.length + ' 个任务，' + enabled + ' 个启用') : '';
    var stat = '共 ' + list.length + ' 个任务 · ' + enabled + ' 个启用';
    if (running) stat += ' · ' + running + ' 个运行中';
    els.stat.textContent = stat;
    if (nextJob) {
      els.nextinfo.textContent = '下一个：' + nextJob.job.name + ' · ' + fmtDateTime(nextJob.job.nextRunAt) + '（' + relText(nextJob.job.nextRunAt, new Date(), true) + '）';
    } else {
      els.nextinfo.textContent = list.length ? '暂无待运行任务' : '';
    }
    syncHeight();
  }

  function findJob(id) {
    var arr = state.jobs || [];
    for (var i = 0; i < arr.length; i++) {
      if (arr[i].id === id) return arr[i];
    }
    return null;
  }

  // ---------- 加载与轮询 ----------

  function loadMeta() {
    return api('meta').then(function (meta) {
      state.meta = meta;
      renderMeta();
    });
  }

  function loadJobs() {
    return api('jobs').then(function (data) {
      var raw = JSON.stringify(data.jobs || []);
      state.jobs = data.jobs || [];
      if (raw !== state.jobsRaw) {
        // 仅在任务数据变化时重绘，避免轮询导致 DOM 抖动（如弹窗打开时行节点被替换）
        state.jobsRaw = raw;
        renderList();
      }
    });
  }

  function anyDialogOpen() {
    return !els.dialog.hidden || !els.logs.hidden || !!document.querySelector('.jb-confirm');
  }

  function checkPending() {
    Object.keys(state.pendingRuns).forEach(function (id) {
      var info = state.pendingRuns[id];
      var j = findJob(id);
      if (!j) {
        delete state.pendingRuns[id];
        return;
      }
      if (j.running) return;
      delete state.pendingRuns[id];
      var tone = j.lastOk ? 'green' : 'red';
      banner('运行完成「' + info.name + '」：' + (j.lastOk ? '成功' : '失败') + ' · ' + (j.lastMessage || ''), tone);
      toast('运行' + (j.lastOk ? '成功' : '失败') + '：' + info.name, j.lastOk ? 'ok' : 'error');
      if (state.logsJob && state.logsJob.id === id) loadLogs(id);
    });
  }

  function pollLoop() {
    var pending = Object.keys(state.pendingRuns).length > 0;
    var delay = pending ? 700 : 5000;
    pollTimer = setTimeout(function () {
      if (!pending && anyDialogOpen()) {
        pollLoop();
        return;
      }
      var p = loadJobs().then(checkPending).catch(function () { /* 忽略轮询错误 */ });
      p.then(pollLoop);
    }, delay);
  }

  function refreshAll(silent) {
    return loadMeta().then(loadJobs).then(function () {
      checkPending();
      if (state.logsJob) loadLogs(state.logsJob.id);
      if (!silent) syncHeight();
    });
  }

  // ---------- 新建 / 编辑 ----------

  function showErr(msg) {
    els.err.textContent = msg;
    els.err.hidden = false;
  }

  function clearErr() {
    els.err.textContent = '';
    els.err.hidden = true;
  }

  function toggleSections() {
    var st = els.stype.value;
    Array.prototype.forEach.call(document.querySelectorAll('.jb-sched'), function (el) {
      el.hidden = el.getAttribute('data-sched') !== st;
    });
    var at = els.atype.value;
    Array.prototype.forEach.call(document.querySelectorAll('.jb-act'), function (el) {
      el.hidden = el.getAttribute('data-act') !== at;
    });
  }

  function weekdayBoxes() {
    return Array.prototype.slice.call(document.querySelectorAll('#jb-weekdays input[data-wd]'));
  }

  function resetForm() {
    els.name.value = '';
    els.enabled.checked = true;
    els.stype.value = 'interval';
    els.intMin.value = '60';
    els.dailyTime.value = '03:00';
    els.weeklyTime.value = '03:00';
    weekdayBoxes().forEach(function (cb) { cb.checked = false; });
    els.monthlyDay.value = '1';
    els.monthlyTime.value = '03:00';
    els.bootDelay.value = '30';
    els.cron.value = '';
    els.atype.value = 'cmd';
    els.cmd.value = '';
    els.timeout.value = '';
    els.src.value = '';
    els.dest.value = '';
    els.prefix.value = '';
    els.keep.value = '0';
    els.dir.value = '';
    els.pattern.value = '';
    els.older.value = '7';
    els.recursive.checked = false;
    els.dryrun.checked = false;
    clearErr();
    toggleSections();
  }

  function fillForm(j) {
    els.name.value = j.name || '';
    els.enabled.checked = !!j.enabled;
    var sc = j.schedule || {};
    els.stype.value = sc.type || 'interval';
    if (sc.type === 'interval') els.intMin.value = String(sc.minutes || 60);
    if (sc.type === 'daily') els.dailyTime.value = sc.time || '03:00';
    if (sc.type === 'weekly') {
      els.weeklyTime.value = sc.time || '03:00';
      var wd = sc.weekdays || [];
      weekdayBoxes().forEach(function (cb) { cb.checked = wd.indexOf(Number(cb.getAttribute('data-wd'))) >= 0; });
    }
    if (sc.type === 'monthly') {
      els.monthlyTime.value = sc.time || '03:00';
      els.monthlyDay.value = String((sc.days && sc.days[0]) || 1);
    }
    if (sc.type === 'boot') els.bootDelay.value = String(sc.delayS === undefined ? 30 : sc.delayS);
    if (sc.type === 'cron') els.cron.value = sc.cron || '';
    var a = j.action || {};
    els.atype.value = a.type || 'cmd';
    if (a.type === 'cmd') {
      els.cmd.value = a.command || '';
      els.timeout.value = a.timeoutS ? String(a.timeoutS) : '';
    } else if (a.type === 'backup') {
      els.src.value = a.source || '';
      els.dest.value = a.dest || '';
      els.prefix.value = a.prefix || '';
      els.keep.value = String(a.keep || 0);
    } else if (a.type === 'cleanup') {
      els.dir.value = a.dir || '';
      els.pattern.value = a.pattern || '';
      els.older.value = String(a.olderDays || 7);
      els.recursive.checked = !!a.recursive;
      els.dryrun.checked = !!a.dryRun;
    }
    clearErr();
    toggleSections();
  }

  function openJobDialog(job) {
    state.editingId = job ? job.id : null;
    els.dialogTitle.textContent = job ? '编辑任务' : '新建任务';
    els.dialogSub.textContent = job ? ('ID ' + job.id + (job.createdAt ? ' · 创建于 ' + fmtDateTime(job.createdAt) : '')) : '按计划自动执行命令、备份或清理';
    if (job) fillForm(job); else resetForm();
    els.dialog.hidden = false;
    setTimeout(function () { try { els.name.focus(); } catch (_) { /* ignore */ } }, 30);
  }

  function closeJobDialog() {
    els.dialog.hidden = true;
    state.editingId = null;
  }

  function intVal(id, label, min, max, allowEmpty) {
    var raw = String($(id).value).trim();
    if (raw === '') {
      if (allowEmpty) return 0;
      throw new Error(label + '不能为空');
    }
    if (!/^\d+$/.test(raw)) throw new Error(label + '必须是整数');
    var n = parseInt(raw, 10);
    if (n < min || n > max) throw new Error(label + '必须在 ' + min + '–' + max + ' 之间');
    return n;
  }

  function collectSchedule() {
    var type = els.stype.value;
    if (type === 'interval') {
      return { type: 'interval', minutes: intVal('jb-int-min', '间隔分钟数', 1, 10080, false) };
    }
    if (type === 'daily') {
      if (!els.dailyTime.value) throw new Error('请选择每天的执行时间');
      return { type: 'daily', time: els.dailyTime.value };
    }
    if (type === 'weekly') {
      var wd = [];
      weekdayBoxes().forEach(function (cb) { if (cb.checked) wd.push(Number(cb.getAttribute('data-wd'))); });
      if (!wd.length) throw new Error('每周调度至少选择一天');
      if (!els.weeklyTime.value) throw new Error('请选择执行时间');
      return { type: 'weekly', time: els.weeklyTime.value, weekdays: wd };
    }
    if (type === 'monthly') {
      if (!els.monthlyTime.value) throw new Error('请选择执行时间');
      return { type: 'monthly', time: els.monthlyTime.value, days: [intVal('jb-monthly-day', '每月日期', 1, 31, false)] };
    }
    if (type === 'boot') {
      return { type: 'boot', delayS: intVal('jb-boot-delay', '启动后延迟秒数', 0, 3600, false) };
    }
    if (type === 'cron') {
      var c = els.cron.value.trim();
      if (!c) throw new Error('Cron 表达式不能为空');
      return { type: 'cron', cron: c };
    }
    throw new Error('不支持的调度类型');
  }

  function collectAction() {
    var type = els.atype.value;
    if (type === 'cmd') {
      var c = els.cmd.value.trim();
      if (!c) throw new Error('命令内容不能为空');
      if (c.length > 4096) throw new Error('命令内容过长（最多 4096 字节）');
      return { type: 'cmd', command: c, timeoutS: intVal('jb-timeout', '命令超时', 5, 600, true) };
    }
    if (type === 'backup') {
      var src = els.src.value.trim();
      if (!src) throw new Error('备份源路径不能为空');
      if (!isAbsPath(src)) throw new Error('备份源路径必须是绝对路径');
      var dest = els.dest.value.trim();
      if (dest && !isAbsPath(dest)) throw new Error('备份目标目录必须是绝对路径');
      var prefix = els.prefix.value.trim();
      return { type: 'backup', source: src, dest: dest, prefix: prefix, keep: intVal('jb-keep', '保留份数', 0, 100, false) };
    }
    if (type === 'cleanup') {
      var dir = els.dir.value.trim();
      if (!dir) throw new Error('清理目录不能为空');
      if (!isAbsPath(dir)) throw new Error('清理目录必须是绝对路径');
      var pattern = els.pattern.value.trim();
      return {
        type: 'cleanup', dir: dir, pattern: pattern,
        olderDays: intVal('jb-older', '早于多少天', 1, 3650, false),
        recursive: els.recursive.checked, dryRun: els.dryrun.checked
      };
    }
    throw new Error('不支持的动作类型');
  }

  function saveJob() {
    var name = els.name.value.trim();
    if (!name) { showErr('任务名称不能为空'); return; }
    var payload;
    try {
      payload = {
        name: name,
        enabled: els.enabled.checked,
        schedule: collectSchedule(),
        action: collectAction()
      };
    } catch (e) {
      showErr(e.message || String(e));
      return;
    }
    clearErr();
    els.save.disabled = true;
    var editing = state.editingId;
    var req = editing
      ? sendJSON('PUT', 'jobs/' + encodeURIComponent(editing), null, payload)
      : sendJSON('POST', 'jobs', null, payload);
    req.then(function (data) {
      els.save.disabled = false;
      closeJobDialog();
      var j = data.job || {};
      banner((editing ? '已更新任务「' : '已创建任务「') + (j.name || name) + '」' + (j.scheduleText ? ' · ' + j.scheduleText : ''), 'green');
      toast(editing ? '任务已更新' : '任务已创建', 'ok');
      refreshAll();
    }).catch(function (err) {
      els.save.disabled = false;
      showErr(err.message || '保存失败');
    });
  }

  // ---------- 操作 ----------

  function runNow(id) {
    var j = findJob(id);
    if (!j) return;
    api('jobs/' + encodeURIComponent(id) + '/run', null, { method: 'POST' }).then(function () {
      state.pendingRuns[id] = { name: j.name };
      j.running = true;
      banner('已开始运行「' + j.name + '」…', '');
      renderList();
    }).catch(function (err) {
      if (err.code === 'running') {
        banner('「' + j.name + '」正在运行中，请稍候', 'red');
      } else {
        banner('启动失败：' + (err.message || err), 'red');
      }
    });
  }

  function confirmDelete(id) {
    var j = findJob(id);
    if (!j) return;
    var mask = mk('div', 'jb-mask jb-confirm');
    var dlg = mk('div', 'jb-dialog jb-confirm-dialog');
    var head = mk('div', 'jb-dialog-head');
    var titles = mk('div', 'jb-dialog-titles');
    titles.appendChild(mk('h2', '', '删除任务'));
    head.appendChild(titles);
    dlg.appendChild(head);
    dlg.appendChild(mk('p', 'jb-dialog-text', '确定删除任务「' + j.name + '」及其全部运行记录？此操作不可撤销。'));
    var foot = mk('div', 'jb-dialog-foot');
    foot.appendChild(mk('span', 'jb-grow'));
    var bCancel = mk('button', 'btn', '取消');
    bCancel.type = 'button';
    var bOK = mk('button', 'btn danger', '删除');
    bOK.type = 'button';
    foot.appendChild(bCancel);
    foot.appendChild(bOK);
    dlg.appendChild(foot);
    mask.appendChild(dlg);
    document.body.appendChild(mask);

    function close() {
      if (mask.parentNode) mask.parentNode.removeChild(mask);
      document.removeEventListener('keydown', onKey);
    }
    function onKey(ev) {
      if (ev.key === 'Escape') { ev.preventDefault(); close(); }
    }
    document.addEventListener('keydown', onKey);
    bCancel.addEventListener('click', close);
    mask.addEventListener('mousedown', function (ev) { if (ev.target === mask) close(); });
    bOK.addEventListener('click', function () {
      bOK.disabled = true;
      api('jobs/' + encodeURIComponent(id), null, { method: 'DELETE' }).then(function () {
        close();
        delete state.pendingRuns[id];
        if (state.logsJob && state.logsJob.id === id) closeLogs();
        banner('已删除任务「' + j.name + '」', 'green');
        toast('任务已删除', 'ok');
        refreshAll();
      }).catch(function (err) {
        bOK.disabled = false;
        close();
        banner('删除失败：' + (err.message || err), 'red');
      });
    });
    setTimeout(function () { try { bCancel.focus(); } catch (_) { /* ignore */ } }, 20);
  }

  // ---------- 运行记录 ----------

  function openLogs(id) {
    var j = findJob(id);
    if (!j) return;
    state.logsJob = { id: id, name: j.name };
    els.logsTitle.textContent = '运行记录 · ' + j.name;
    els.logsSub.textContent = (j.scheduleText || '') + ' · ' + (j.actionText || '');
    els.logsInfo.textContent = '';
    els.logsBody.textContent = '';
    els.logs.hidden = false;
    loadLogs(id);
    syncHeight();
  }

  function closeLogs() {
    els.logs.hidden = true;
    state.logsJob = null;
  }

  function loadLogs(id) {
    return api('runs', { job: id, limit: 20 }).then(function (data) {
      if (!state.logsJob || state.logsJob.id !== id) return;
      renderLogs(data.runs || []);
      els.logsInfo.textContent = '最近 ' + (data.runs || []).length + ' 条 · 刷新于 ' + fmtFull(new Date().toISOString()).slice(11);
    }).catch(function (err) {
      if (!state.logsJob || state.logsJob.id !== id) return;
      els.logsBody.textContent = '';
      els.logsBody.appendChild(mk('div', 'jb-logs-empty', '加载运行记录失败：' + (err.message || err)));
    });
  }

  function renderLogs(runs) {
    els.logsBody.textContent = '';
    if (!runs.length) {
      els.logsBody.appendChild(mk('div', 'jb-logs-empty', '暂无运行记录，点击列表中的「立即运行」可手动执行一次'));
      return;
    }
    runs.forEach(function (r) {
      var item = mk('div', 'jb-run ' + (r.ok ? 'ok' : 'fail'));
      var head = mk('div', 'jb-run-head');
      head.appendChild(badge(r.ok ? '成功' : '失败', r.ok ? 'jb-badge-ok' : 'jb-badge-fail'));
      head.appendChild(mk('span', 'jb-run-time', fmtFull(r.startedAt)));
      var meta = (r.trigger === 'manual' ? '手动' : '定时') + ' · ' + fmtDur(r.durationMs);
      if (r.exitCode !== undefined && r.exitCode !== null) meta += ' · 退出码 ' + r.exitCode;
      head.appendChild(mk('span', 'jb-run-meta', meta));
      item.appendChild(head);
      item.appendChild(mk('div', 'jb-run-msg', r.message || ''));
      if (r.output) item.appendChild(mk('pre', 'jb-run-out', r.output));
      els.logsBody.appendChild(item);
    });
  }

  // ---------- 事件与初始化 ----------

  function bindEvents() {
    els.newBtn.addEventListener('click', function () { openJobDialog(null); });
    els.refresh.addEventListener('click', function () {
      refreshAll().then(function () {
        var jobs = state.jobs || [];
        var bad = jobs.filter(function (j) { return j.lastRunAt && j.lastOk === false; }).length;
        banner('已刷新 · 共 ' + jobs.length + ' 个任务' + (bad ? '（' + bad + ' 个上次运行失败）' : ''), 'green');
      }).catch(function (err) { banner('刷新失败：' + (err.message || err), 'red'); });
    });
    els.x.addEventListener('click', closeJobDialog);
    els.cancel.addEventListener('click', closeJobDialog);
    els.save.addEventListener('click', saveJob);
    els.dialog.addEventListener('mousedown', function (ev) { if (ev.target === els.dialog) closeJobDialog(); });
    els.stype.addEventListener('change', toggleSections);
    els.atype.addEventListener('change', toggleSections);

    els.logsX.addEventListener('click', closeLogs);
    els.logsClose.addEventListener('click', closeLogs);
    els.logsRefresh.addEventListener('click', function () {
      if (state.logsJob) loadLogs(state.logsJob.id);
    });
    els.logs.addEventListener('mousedown', function (ev) { if (ev.target === els.logs) closeLogs(); });

    document.addEventListener('keydown', function (ev) {
      if (document.querySelector('.jb-confirm')) return;
      if (!els.logs.hidden) {
        if (ev.key === 'Escape') { ev.preventDefault(); closeLogs(); }
        return;
      }
      if (els.dialog.hidden) return;
      if (ev.key === 'Escape') { ev.preventDefault(); closeJobDialog(); }
    });
  }

  function init() {
    els = {
      sub: $('jb-sub'), sched: $('jb-sched'), now: $('jb-now'),
      sum: $('jb-sum'), refresh: $('jb-refresh'), newBtn: $('jb-new'), msg: $('jb-msg'),
      list: $('jb-list'), empty: $('jb-empty'), stat: $('jb-stat'), nextinfo: $('jb-nextinfo'),
      dialog: $('jb-dialog'), dialogTitle: $('jb-dialog-title'), dialogSub: $('jb-dialog-sub'), x: $('jb-x'),
      name: $('jb-name'), enabled: $('jb-enabled'), stype: $('jb-stype'), atype: $('jb-atype'),
      intMin: $('jb-int-min'), dailyTime: $('jb-daily-time'), weeklyTime: $('jb-weekly-time'),
      monthlyDay: $('jb-monthly-day'), monthlyTime: $('jb-monthly-time'), bootDelay: $('jb-boot-delay'), cron: $('jb-cron'),
      cmd: $('jb-cmd'), timeout: $('jb-timeout'), timeoutDef: $('jb-timeout-def'),
      src: $('jb-src'), dest: $('jb-dest'), prefix: $('jb-prefix'), keep: $('jb-keep'),
      dir: $('jb-dir'), pattern: $('jb-pattern'), older: $('jb-older'), recursive: $('jb-recursive'), dryrun: $('jb-dryrun'),
      err: $('jb-err'), cancel: $('jb-cancel'), save: $('jb-save'),
      logs: $('jb-logs'), logsTitle: $('jb-logs-title'), logsSub: $('jb-logs-sub'), logsBody: $('jb-logs-body'),
      logsInfo: $('jb-logs-info'), logsX: $('jb-logs-x'), logsClose: $('jb-logs-close'), logsRefresh: $('jb-logs-refresh')
    };
    bindEvents();
    setInterval(updateClock, 1000);
    loadMeta().then(loadJobs).then(function () {
      pollLoop();
    }).catch(function (err) {
      els.sub.textContent = '初始化失败';
      banner('初始化失败：' + (err.message || err), 'red');
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
