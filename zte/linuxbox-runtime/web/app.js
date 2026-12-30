(function () {
  'use strict';

  // 反代前缀推导：/api/v1/rpkg-ui/linuxbox-runtime/ 或独立运行时的 /
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  var $ = function (id) { return document.getElementById(id); };

  var STAGE_LABEL = {
    prep: '准备', download: '下载', verify: '校验', extract: '解压',
    toolchain: '安装工具链', config: '配置', link: '建立软链',
    done: '完成', skip: '跳过', fail: '失败', stop: '已停止'
  };

  var state = {
    detect: null,
    status: null,
    disks: [],
    path: '',
    running: false,
    busy: false,
    mirrorSaved: '',
    pollTimer: 0,
    polling: false,
    log: null,
    bound: false,
    noticeTimer: 0
  };

  // ---------------- 基础工具 ----------------

  function mk(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = String(text);
    return e;
  }

  function clearNode(el) {
    if (!el) return;
    while (el.firstChild) el.removeChild(el.firstChild);
  }

  function setText(el, txt) {
    if (el) el.textContent = (txt === undefined || txt === null) ? '' : String(txt);
  }

  function syncHeight() {
    var sdk = window.ZTEPlusSDK;
    if (sdk && typeof sdk.syncHeight === 'function') {
      try { sdk.syncHeight(); } catch (_) { /* ignore */ }
    }
  }

  function toast(msg, tone) {
    var sdk = window.ZTEPlusSDK;
    if (sdk && typeof sdk.toast === 'function') {
      try { sdk.toast(msg, tone || 'ok'); return; } catch (_) { /* ignore */ }
    }
    setMsg(msg, tone === 'error');
  }

  function setMsg(txt, bad) {
    var el = $('rt-msg');
    if (!el) return;
    var s = txt || '';
    var changed = el.textContent !== s;
    el.textContent = s;
    el.classList.toggle('rt-bad', !!bad);
    if (changed && s) {
      el.classList.remove('rt-pop');
      void el.offsetWidth;
      el.classList.add('rt-pop');
    }
  }

  function showNotice(msg) {
    var box = $('rt-notice');
    if (!box) return;
    setText($('rt-notice-text'), msg);
    box.hidden = false;
    if (state.noticeTimer) clearTimeout(state.noticeTimer);
    state.noticeTimer = 0;
  }

  function hideNotice() {
    var box = $('rt-notice');
    if (box) box.hidden = true;
    if (state.noticeTimer) { clearTimeout(state.noticeTimer); state.noticeTimer = 0; }
  }

  // ---------------- HTTP ----------------

  function api(path, opts) {
    opts = opts || {};
    var init = {
      method: opts.method || 'GET',
      credentials: 'same-origin',
      cache: 'no-store',
      headers: {}
    };
    if (opts.body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(opts.body);
    }
    return fetch(BASE + path, init).then(function (res) {
      return res.text().then(function (txt) {
        var data = null;
        try { data = JSON.parse(txt); } catch (e) { /* 非 JSON */ }
        if (!res.ok) {
          var msg = (data && (data.message || data.error)) || ('HTTP ' + res.status);
          var err = new Error(msg);
          err.status = res.status;
          err.data = data;
          throw err;
        }
        if (!data || typeof data !== 'object') throw new Error('响应格式异常');
        return data;
      });
    });
  }

  function postJSON(path, body) {
    return api(path, { method: 'POST', body: body });
  }

  // ---------------- 纯数据辅助 ----------------

  function fmtGB(mb) {
    mb = Number(mb) || 0;
    if (!mb) return '0';
    if (mb >= 1024) return (mb / 1024).toFixed(1) + ' GB';
    return mb + ' MB';
  }

  function comps() { return (state.status && state.status.comps) || []; }

  function findComp(name) {
    var list = comps();
    for (var i = 0; i < list.length; i++) {
      if (list[i].name === name) return list[i];
    }
    return null;
  }

  function findDisk(path) {
    for (var i = 0; i < state.disks.length; i++) {
      if (state.disks[i].path === path) return state.disks[i];
    }
    return null;
  }

  function diskTarget(path) {
    if (!path) return '';
    var d = findDisk(path);
    return (d && d.target) ? d.target : (path + '/dev-env');
  }

  function selInfo(st, comp) {
    var s = (st && st.sel && st.sel[comp]) || {};
    var key = s.sel || s.def || '';
    var opts = s.opts || [];
    var m = null;
    for (var i = 0; i < opts.length; i++) {
      if (opts[i].v === key) { m = opts[i]; break; }
    }
    m = m || {};
    return {
      key: key, ver: m.ver || '', size: m.size || 0, vnd: m.vnd || '',
      def: s.def || '', opts: opts
    };
  }

  function selTitle(comp, info) {
    if (comp === 'java') return 'JDK ' + info.key + ' LTS';
    if (comp === 'luajit') return 'v' + (info.ver || '');
    return info.ver || '';
  }

  function selDesc(comp, info, st) {
    if (comp === 'java') {
      return (info.vnd || 'OpenJDK') + ' musl 构建（JDK ' + info.key + ' LTS）';
    }
    // 8.6 上游还没有静态构建，用的是 Alpine musl 构建 + 随包依赖库
    if (comp === 'php' && info.key === '86') {
      return 'Alpine musl 构建 + 随包依赖库（上游暂无静态版）';
    }
    return (st && (st.base_desc || st.desc)) || '';
  }

  function selSizeLine(comp, info, st) {
    var line = (comp === 'java' ? '下载约' : '占用约') + ' ' + ((info && info.size) || 0) + ' MB';
    if (st && st.installed && st.size && st.size !== '0') {
      line += '　·　当前 ' + st.size;
    }
    if (st && st.installed && info && info.ver && st.version && st.version !== info.ver) {
      line += '　·　与所选版本不同，点「开始安装」会替换';
    }
    return line;
  }

  function nonSelSizeLine(st) {
    var line = '占用约 ' + (st.size_mb || 0) + ' MB';
    if (st.installed && st.size && st.size !== '0') line += '　·　当前 ' + st.size;
    return line;
  }

  function selOptionLabel(comp, x, def) {
    var tail = (x.v === def) ? '（默认）' : '';
    if (comp === 'java') return 'JDK ' + x.v + (x.v === def ? '（最新）' : '');
    if (comp === 'nodejs') return x.v + '（' + x.ver + '）' + tail;
    if (comp === 'deno') return x.ver + tail;
    if (comp === 'bun') return (parseInt(x.v, 10) / 10).toFixed(1) + '.x（' + x.ver + '）' + tail;
    if (comp === 'luajit') return 'v' + x.ver + tail;
    if (comp === 'php') return (x.v.charAt(0) + '.' + x.v.charAt(1)) + '（' + x.ver + '）' + tail;
    return x.ver + tail;
  }

  function modeValue() {
    var el = document.querySelector('input[name=rt-mode]:checked');
    return el ? el.value : 'skip';
  }

  function modeTipText(m) {
    return (m === 'overwrite')
      ? '当前策略：覆盖重装（删除旧目录后重新下载）'
      : '当前策略：跳过已安装（只补缺失的组件）';
  }

  function profileHint() {
    var links = (state.status && state.status.links) || {};
    if (links.enabled === false) {
      return state.path ? (state.path + '/env.sh') : (links.env_sh || '<安装目录>/env.sh');
    }
    return links.profile || '/etc/profile.d/runtime-installer.sh';
  }

  function selected() {
    var out = [];
    document.querySelectorAll('#rt-rows input[type=checkbox][data-comp]').forEach(function (c) {
      if (c.checked) out.push(c.getAttribute('data-comp'));
    });
    return out;
  }

  // ---------------- 渲染 ----------------

  function renderDisks(det, preferred) {
    var selEl = $('rt-disk');
    var disks = (det && det.disks) || [];
    state.disks = disks;
    var def = (det && (det.current || det.default)) || (disks.length ? disks[0].path : '');
    var want = '';
    if (disks.length) {
      var hasPref = false;
      if (preferred) {
        for (var i = 0; i < disks.length; i++) {
          if (disks[i].path === preferred) { hasPref = true; break; }
        }
      }
      want = hasPref ? preferred : def;
      clearNode(selEl);
      disks.forEach(function (d) {
        var name = d.rootfs ? ('系统分区 ' + d.path) : d.path;
        var label = name + '  ·  可用 ' + fmtGB(d.avail_mb) + ' / ' + fmtGB(d.total_mb) +
          ' (' + d.fstype + ')' + (d.recommended ? '  ← 剩余最多' : '') +
          (d.exec === false ? '  · 不支持执行程序' : '');
        var o = mk('option', null, label);
        o.value = d.path;
        if (d.path === want) o.selected = true;
        selEl.appendChild(o);
      });
      if (want) selEl.value = want;
      selEl.disabled = false;
      state.path = diskTarget(want);
    } else {
      clearNode(selEl);
      var o2 = mk('option', null, '未检测到可用磁盘（存储空间需大于 1G，可插入 U 盘等存储介质扩容）');
      o2.value = '';
      selEl.appendChild(o2);
      selEl.disabled = true;
      state.path = '';
    }
    updateTargetHint();
    updateLinksHint();
  }

  function updateTargetHint() {
    var el = $('rt-target');
    if (!el) return;
    if (!state.path) {
      el.textContent = '未检测到可用磁盘（存储空间需大于 1G，可插入 U 盘等存储介质扩容）';
      return;
    }
    var warn = '';
    var selEl = $('rt-disk');
    var cur = selEl ? selEl.value : '';
    (state.disks || []).forEach(function (d) {
      if (d.path === cur && d.exec === false) {
        warn = ' · 警告：该磁盘不支持执行程序（noexec 或未保留执行权限），安装后的运行时无法运行，请改用可执行的数据盘、调整挂载选项，或到「概览 → 存储挂载」将该 U 盘格式化为 ext4';
      }
    });
    el.textContent = '将安装到 ' + state.path + warn;
  }

  function updateLinksHint() {
    var hint = $('rt-links');
    var foot = $('rt-foot-left');
    var links = (state.status && state.status.links) || {};
    var profile = links.profile || '/etc/profile.d/runtime-installer.sh';
    if (links.enabled === false) {
      var binDir = state.path ? (state.path + '/bin') : '<安装目录>/bin';
      var envSh = state.path ? (state.path + '/env.sh') : (links.env_sh || '<安装目录>/env.sh');
      setText(hint, '已关闭系统接入（插件配置 system_links）：命令软链放在 ' + binDir +
        '，环境变量写入 ' + envSh + '，不修改 /usr/bin 与系统软件包。');
      setText(foot, '命令软链：' + binDir + '　·　环境文件：' + envSh);
    } else {
      var envShFallback = state.path ? (state.path + '/env.sh') : '<安装目录>/env.sh';
      if (links.profile_writable === false) {
        var linkWarn = (links.writable === false) ? '（当前 /usr/bin 不可写，软链会跳过）' : '';
        setText(hint, '命令软链将建立到 /usr/bin' + linkWarn + '；/etc/profile.d 不可写，环境变量将回退写入 ' +
          envShFallback + '，安装后执行 . ' + envShFallback + ' 即可生效。');
        setText(foot, '命令软链：/usr/bin　·　环境文件：' + envShFallback);
      } else {
        var warn = (links.writable === false) ? '（当前 /usr/bin 不可写，软链可能失败）' : '';
        setText(hint, '命令软链将建立到 /usr/bin，环境变量写入 ' + profile + '；安装后重新登录 SSH 或执行 . ' +
          profile + ' 即可生效。' + warn);
        setText(foot, '命令软链：/usr/bin　·　环境文件：' + profile);
      }
    }
  }

  function buildRows() {
    var rows = $('rt-rows');
    if (!rows || !state.status) return;
    clearNode(rows);
    comps().forEach(function (st) {
      var name = st.name;
      var row = mk('label', 'rt-row');
      row.setAttribute('data-comp', name);

      var cb = mk('input');
      cb.type = 'checkbox';
      cb.setAttribute('data-comp', name);
      cb.setAttribute('aria-label', '选择 ' + st.title + (st.display ? ' ' + st.display : ''));
      row.appendChild(cb);

      var main = mk('div', 'rt-row-main');
      var title = mk('div', 'rt-row-title');
      title.appendChild(mk('b', null, st.title));
      var ver = mk('span', 'rt-ver', st.display || '');
      ver.id = 'rt-ver-' + name;
      title.appendChild(ver);
      var badge = mk('span', 'rt-badge rt-row-badge');
      title.appendChild(badge);
      main.appendChild(title);

      var descLine = mk('div', 'rt-desc-line');
      var desc = mk('div', 'rt-desc', st.base_desc || st.desc || '');
      desc.id = 'rt-desc-' + name;
      descLine.appendChild(desc);
      if (st.sel) {
        var info = selInfo(state.status, name);
        var sel = mk('select', 'rt-select rt-sel');
        sel.id = 'rt-sel-' + name;
        sel.setAttribute('data-comp', st.sel);
        sel.title = '选择要安装的版本（aarch64 / x86_64 均有 musl 原生构建）';
        sel.setAttribute('aria-label', st.title + ' 版本');
        (info.opts || []).forEach(function (x) {
          var o = mk('option', null, selOptionLabel(st.sel, x, info.def));
          o.value = x.v;
          if (x.v === info.key) o.selected = true;
          sel.appendChild(o);
        });
        descLine.appendChild(sel);
      }
      main.appendChild(descLine);

      var size = mk('div', 'rt-size');
      size.id = 'rt-size-' + name;
      main.appendChild(size);
      row.appendChild(main);

      var prog = mk('div', 'rt-prog');
      prog.setAttribute('data-comp', name);
      var pbar = mk('div', 'rt-pbar');
      pbar.id = 'rt-pb-' + name;
      var pfill = mk('i');
      pfill.id = 'rt-pi-' + name;
      pbar.appendChild(pfill);
      prog.appendChild(pbar);
      var pdesc = mk('div', 'rt-pdesc');
      pdesc.id = 'rt-pd-' + name;
      prog.appendChild(pdesc);
      row.appendChild(prog);

      var btns = mk('div', 'rt-row-btns');
      var ib = mk('button', 'rt-btn rt-btn-primary rt-btn-sm rt-btn-inst', '安装');
      ib.type = 'button';
      ib.setAttribute('data-install', name);
      btns.appendChild(ib);
      var ub = mk('button', 'rt-btn rt-btn-danger rt-btn-sm rt-uninst', '卸载');
      ub.type = 'button';
      ub.setAttribute('data-comp', name);
      btns.appendChild(ub);
      row.appendChild(btns);

      rows.appendChild(row);
    });
    updateRows(state.status);
  }

  function updateRows(st) {
    if (!st) return;
    var lock = state.running || state.busy;
    (st.comps || []).forEach(function (c) {
      var row = document.querySelector('#rt-rows .rt-row[data-comp="' + c.name + '"]');
      if (!row) return;
      var info = c.sel ? selInfo(st, c.sel) : null;
      var badge = row.querySelector('.rt-badge');
      if (badge) {
        badge.className = 'rt-badge rt-row-badge' + (c.installed ? ' rt-badge-ok' : '');
        badge.textContent = c.installed ? ('已安装 ' + (c.version || '')) : '未安装';
      }
      setText($('rt-ver-' + c.name), c.sel ? selTitle(c.sel, info) : (c.display || c.ver || ''));
      setText($('rt-desc-' + c.name), c.sel ? selDesc(c.sel, info, c) : (c.base_desc || c.desc || ''));
      setText($('rt-size-' + c.name), c.sel ? selSizeLine(c.sel, info, c) : nonSelSizeLine(c));
      var sel = $('rt-sel-' + c.name);
      if (sel && info && document.activeElement !== sel && sel.value !== info.key) sel.value = info.key;
      var ib = row.querySelector('.rt-btn-inst');
      if (ib) {
        ib.textContent = c.installed ? '重装' : '安装';
        ib.title = c.installed ? '已安装：点此可重装 / 切换版本' : '只安装此运行时';
        ib.disabled = lock;
      }
      var ub = row.querySelector('.rt-uninst');
      if (ub) ub.disabled = lock || !c.installed;
    });
  }

  function updateActionButtons() {
    var lock = state.running || state.busy;
    var stEl = $('rt-state');
    if (stEl) {
      stEl.className = 'rt-badge ' + (state.running ? 'rt-badge-run' : 'rt-badge-idle');
      stEl.textContent = state.running ? '安装中' : (state.busy ? '启动中' : '空闲');
    }
    var stop = $('rt-stop');
    if (stop) stop.disabled = !state.running || state.busy;
    var rf = $('rt-refresh');
    if (rf) rf.disabled = state.busy;
    var n = selected().length;
    var ib = $('rt-install');
    if (ib) {
      ib.hidden = n === 0;
      ib.disabled = lock;
      ib.textContent = '开始安装' + (n ? '（' + n + ' 个）' : '');
    }
    document.querySelectorAll('#rt-rows .rt-btn-inst').forEach(function (b) { b.disabled = lock; });
    document.querySelectorAll('#rt-rows .rt-uninst').forEach(function (b) {
      var c = findComp(b.getAttribute('data-comp'));
      b.disabled = lock || !(c && c.installed);
    });
  }

  function updateModeTip() {
    setText($('rt-mode-tip'), modeTipText(modeValue()));
  }

  // ---------------- 操作 ----------------

  function saveMirror() {
    var el = $('rt-mirror');
    if (!el) return;
    var v = (el.value || '').trim();
    if (v === state.mirrorSaved) return;
    postJSON('api/mirror', { mirror: v }).then(function (r) {
      state.mirrorSaved = r.mirror || '';
      el.value = state.mirrorSaved;
      if (state.status) state.status.mirror = state.mirrorSaved;
      setMsg(r.message || (v ? ('下载源已设为 ' + r.mirror) : '已恢复默认下载源（自动择优）'));
    }).catch(function (e) {
      setMsg('下载源保存失败：' + e.message, true);
    });
  }

  function saveVer(comp, v) {
    var st = state.status;
    var prev = ((st && st.sel && st.sel[comp]) || {}).sel || '';
    postJSON('api/version', { comp: comp, key: v }).then(function (r) {
      var s = st && st.sel && st.sel[comp];
      if (s) s.sel = r.v || v;
      var info = selInfo(st, comp);
      var cur = findComp(comp);
      if (cur) {
        var title = selTitle(comp, info);
        var desc = selDesc(comp, info, cur);
        cur.display = title;
        cur.desc = desc;
        cur.latest = r.ver || '';
        cur.size_mb = r.size || 0;
        cur.match = !!(cur.installed && (!r.ver || cur.version === r.ver));
        updateRows(st);
        if (cur.installed && cur.version && r.ver && cur.version !== r.ver) {
          setMsg('已选择 ' + title + '，点「开始安装」会替换当前已装的 ' + cur.version);
        } else {
          setMsg('已选择 ' + title);
        }
      }
      syncHeight();
    }).catch(function (e) {
      var sel = $('rt-sel-' + comp);
      if (sel && prev) sel.value = prev;
      setMsg('版本保存失败：' + e.message, true);
    });
  }

  function toggleAll(on) {
    document.querySelectorAll('#rt-rows input[type=checkbox][data-comp]').forEach(function (c) {
      c.checked = on;
    });
    updateActionButtons();
    setMsg(on ? '已勾选全部运行时' : '已取消全部勾选');
  }

  function confirmSwitch(list, single) {
    var sw = list.filter(function (x) { return x.installed && x.match === false; });
    if (!sw.length) return true;
    var head = single
      ? '该组件已装其他版本，继续会删除旧版本目录后重新下载：'
      : '以下组件已装其他版本，继续会删除旧版本目录后重新下载：';
    return window.confirm(head + sw.map(function (x) { return x.title + ' ' + x.version; }).join('、') + '。确定继续？');
  }

  function confirmOverwrite(list, single) {
    if (modeValue() !== 'overwrite') return true;
    if (!list.some(function (x) { return x.installed; })) return true;
    var msg = single
      ? '覆盖重装会先删除该组件的目录（含缓存与 pip 包），然后重新下载安装。确定继续？'
      : '覆盖重装会先删除所选已安装组件的目录（含缓存与 pip 包），然后重新下载安装。确定继续？';
    return window.confirm(msg);
  }

  function startInstall(compNames) {
    var disk = $('rt-disk') ? $('rt-disk').value : '';
    if (!disk) { setMsg('请先选择安装磁盘', true); return; }
    if (!compNames.length) { setMsg('请至少选择一个运行时', true); return; }
    var target = diskTarget(disk);
    var single = compNames.length === 1;
    var picked = comps().filter(function (x) { return compNames.indexOf(x.name) >= 0; });
    if (!confirmSwitch(picked, single)) return;
    if (!confirmOverwrite(picked, single)) return;

    state.busy = true;
    updateActionButtons();
    setMsg('正在启动安装任务…');
    showLog(true);
    resetProgress(compNames.length);

    postJSON('api/install', { target: target, comps: compNames, mode: modeValue() }).then(function (r) {
      state.busy = false;
      state.running = true;
      updateActionButtons();
      setMsg('安装中，请勿关闭页面…');
      syncHeight();
      startPoll();
      pollOnce();
    }).catch(function (e) {
      state.busy = false;
      if (e.status === 409) {
        // 已有任务在运行：直接接管进度
        state.running = true;
        updateActionButtons();
        setMsg(e.message || '已有安装任务正在运行');
        startPoll();
        pollOnce();
        return;
      }
      updateActionButtons();
      setMsg('启动失败：' + e.message, true);
    });
  }

  function doInstall() {
    startInstall(selected());
  }

  function doInstallOne(name) {
    if (!name) return;
    startInstall([name]);
  }

  function doStop() {
    if (!window.confirm('确定停止当前安装任务？已装完的组件保留，未完成的重新点对应行的「安装」即可续装。')) return;
    var b = $('rt-stop');
    if (b) b.disabled = true;
    setMsg('正在停止…');
    postJSON('api/stop', {}).then(function (r) {
      setMsg(r.message || '已停止安装任务');
      state.running = false;
      updateActionButtons();
      pollOnce();
      refresh();
    }).catch(function (e) {
      setMsg('停止失败：' + e.message, true);
      state.running = state.running && e.status !== 409;
      updateActionButtons();
    });
  }

  function doUninstall(comp) {
    var c = findComp(comp);
    var title = c ? c.title : comp;
    if (!window.confirm('确定卸载 ' + title + ' 吗？该目录下的文件会被删除。')) return;
    setMsg('正在卸载…');
    postJSON('api/uninstall', { comp: comp }).then(function (r) {
      var msg = r.message || ('已卸载 ' + title);
      setMsg(msg);
      toast(msg, 'ok');
      refresh();
    }).catch(function (e) {
      setMsg('卸载失败：' + e.message, true);
    });
  }

  function refresh() {
    return Promise.all([api('api/detect'), api('api/status')]).then(function (d) {
      var det = d[0], st = d[1];
      state.detect = det;
      state.status = st;
      var curSel = $('rt-disk') ? $('rt-disk').value : '';
      renderDisks(det, curSel);
      updateRows(st);
      updateLinksHint();
      updateModeTip();
      updateActionButtons();
      syncHeight();
      return st;
    }).catch(function () { /* 忽略瞬时错误 */ });
  }

  // ---------------- 日志与进度 ----------------

  function showLog(show) {
    var box = $('rt-logbox');
    if (!box) return;
    if (show) {
      if (box.hidden) {
        box.hidden = false;
        box.classList.remove('rt-in');
        void box.offsetWidth;
        box.classList.add('rt-in');
      }
    } else {
      box.classList.remove('rt-in');
      box.hidden = true;
    }
    syncHeight();
  }

  function applyProgress(r) {
    var p = (r && r.progress) ? r.progress : null;
    var active = !!(r && r.running && !r.done && p);
    var doneList = (p && p.done) ? String(p.done).split(',') : [];
    var failList = (p && p.failed) ? String(p.failed).split(',') : [];
    var runList = (p && p.list) ? String(p.list).split(' ') : [];

    comps().forEach(function (c) {
      var bar = $('rt-pb-' + c.name);
      var fill = $('rt-pi-' + c.name);
      var desc = $('rt-pd-' + c.name);
      if (!bar || !fill || !desc) return;

      var isFail = failList.indexOf(c.name) >= 0;
      var isDone = doneList.indexOf(c.name) >= 0;
      var isCur = active && p.comp === c.name;
      var isStopped = !active && p && p.stage === 'stop' && p.comp === c.name;
      var inRun = !runList.length || runList.indexOf(c.name) >= 0;

      if (isCur) {
        var pct = parseInt(p.pct, 10) || 0;
        var indet = (p.stage === 'download' || p.stage === 'extract' || p.stage === 'toolchain') &&
          !(parseInt(p.bytes, 10) > 0);
        bar.className = 'rt-pbar' + (indet ? ' rt-indet' : '');
        fill.style.width = pct + '%';
        var lab = STAGE_LABEL[p.stage] ? STAGE_LABEL[p.stage] : '进行中';
        var det = p.detail || '';
        desc.textContent = (det.indexOf(lab) === 0) ? det : (lab + '：' + det);
        desc.style.opacity = '.85';
      } else if (isStopped) {
        bar.className = 'rt-pbar';
        fill.style.width = '0%';
        desc.textContent = '已停止（未装完）';
        desc.style.opacity = '.7';
      } else if (!inRun) {
        bar.className = 'rt-pbar';
        fill.style.width = '0%';
        desc.textContent = '';
      } else if (isFail) {
        bar.className = 'rt-pbar rt-err';
        fill.style.width = '100%';
        desc.textContent = '安装失败，再点「开始安装」会重试';
        desc.style.opacity = '.8';
      } else if (isDone) {
        bar.className = 'rt-pbar rt-ok';
        fill.style.width = '100%';
        desc.textContent = '已完成';
        desc.style.opacity = '.6';
      } else if (active) {
        bar.className = 'rt-pbar';
        fill.style.width = '0%';
        desc.textContent = '等待中';
        desc.style.opacity = '.5';
      } else {
        bar.className = 'rt-pbar';
        fill.style.width = '0%';
        desc.textContent = '';
      }
    });

    var ovBar = $('rt-ov-bar');
    var ovPct = $('rt-ov-pct');
    var ovTxt = $('rt-ov-text');
    var ovWrap = $('rt-ov-wrap');
    if (!ovBar || !ovPct || !ovTxt || !ovWrap) return;

    if (active) {
      var op = parseInt(p.overall, 10) || 0;
      ovWrap.className = 'rt-pbar rt-pbar-lg';
      ovBar.style.width = op + '%';
      var pre = (parseInt(p.total, 10) > 0)
        ? ('第 ' + p.idx + ' / ' + p.total + ' 个　') : '';
      ovPct.textContent = pre + op + '%';
      var olab = STAGE_LABEL[p.stage] ? STAGE_LABEL[p.stage] : '';
      var odet = p.detail || '';
      ovTxt.textContent = (!olab || odet.indexOf(olab) === 0) ? odet : (olab + '：' + odet);
    } else if (r && r.done) {
      var m = /__RTENV_DONE__ rc=(\d+)/.exec(r.text || '');
      var rc = m ? m[1] : '';
      // rc=130 是「手动停止」，用灰条表示，不算失败也不算完成
      var stopped = (rc === '130');
      var bad = !stopped && ((m && rc !== '0') || !!(p && p.failed));
      ovWrap.className = 'rt-pbar rt-pbar-lg' + (stopped ? ' rt-stop' : (bad ? ' rt-err' : ' rt-ok'));
      ovBar.style.width = stopped ? ((parseInt(p && p.overall, 10) || 0) + '%') : '100%';
      ovPct.textContent = stopped ? '已手动停止' : (bad ? '有组件未完成' : '已完成 100%');
      if (stopped) {
        ovTxt.textContent = '已手动停止：已装完的组件保留，未完成的再点「开始安装」续装';
      } else if (p && p.detail) {
        ovTxt.textContent = p.detail;
      }
    } else if (p) {
      // 任务结束后再刷新日志时（无 running/done 标记的旧 progress）保留简要说明
      ovWrap.className = 'rt-pbar rt-pbar-lg';
    }
  }

  function resetProgress(total) {
    showLog(true);
    applyProgress({
      ok: true, running: true, done: false, text: '',
      progress: {
        comp: '', stage: 'prep', pct: 0, bytes: 0,
        detail: '正在启动安装任务…', idx: 0, total: total || 0,
        overall: 0, done: '', failed: '', list: ''
      }
    });
  }

  function startPoll() {
    if (state.pollTimer) return;
    state.pollTimer = window.setInterval(pollOnce, 1500);
  }

  function stopPoll() {
    if (state.pollTimer) {
      window.clearInterval(state.pollTimer);
      state.pollTimer = 0;
    }
  }

  function pollOnce() {
    if (state.polling) return;
    state.polling = true;
    api('api/log').then(function (r) {
      state.log = r;
      applyProgress(r);
      var log = $('rt-log');
      if (log) {
        log.textContent = r.text || '';
        log.scrollTop = log.scrollHeight;
      }
      if (r.done) {
        stopPoll();
        state.running = false;
        state.busy = false;
        updateActionButtons();
        var m = /__RTENV_DONE__ rc=(\d+)/.exec(r.text || '');
        if (m && m[1] === '130') {
          setMsg('安装已手动停止，未完成的组件可再点对应行的「安装」续装');
        } else if (m && m[1] !== '0') {
          setMsg('安装结束，但存在错误，请查看日志', true);
        } else {
          setMsg('安装完成，重新登录 SSH 或执行 . ' + profileHint() + ' 生效');
        }
        refresh();
      } else if (!r.running) {
        stopPoll();
        state.running = false;
        state.busy = false;
        updateActionButtons();
      }
    }).catch(function () { /* 忽略瞬时错误 */ }).then(function () {
      state.polling = false;
    });
  }

  // ---------------- 事件绑定 ----------------

  function bindEvents() {
    if (state.bound) return;
    state.bound = true;

    $('rt-disk').addEventListener('change', function () {
      var p = $('rt-disk').value;
      state.path = diskTarget(p);
      updateTargetHint();
      updateLinksHint();
      syncHeight();
    });

    $('rt-check-all').addEventListener('click', function (ev) {
      ev.preventDefault();
      toggleAll(true);
    });
    $('rt-check-none').addEventListener('click', function (ev) {
      ev.preventDefault();
      toggleAll(false);
    });

    $('rt-install').addEventListener('click', function () { doInstall(); });
    $('rt-stop').addEventListener('click', function () { doStop(); });
    $('rt-refresh').addEventListener('click', function () {
      refresh().then(function () { setMsg('已刷新状态'); });
    });

    document.querySelectorAll('input[name=rt-mode]').forEach(function (r) {
      r.addEventListener('change', updateModeTip);
    });

    var mi = $('rt-mirror');
    mi.addEventListener('change', saveMirror);
    mi.addEventListener('blur', saveMirror);

    var nx = $('rt-notice-x');
    if (nx) nx.addEventListener('click', hideNotice);

    var rows = $('rt-rows');
    rows.addEventListener('click', function (ev) {
      var t = ev.target;
      var inst = t.closest ? t.closest('.rt-btn-inst') : null;
      if (inst) {
        ev.preventDefault();
        ev.stopPropagation();
        doInstallOne(inst.getAttribute('data-install'));
        return;
      }
      var un = t.closest ? t.closest('.rt-uninst') : null;
      if (un) {
        ev.preventDefault();
        ev.stopPropagation();
        doUninstall(un.getAttribute('data-comp'));
        return;
      }
      // 行外层是 <label>，点下拉框不能再触发行勾选
      if (t.closest && t.closest('.rt-sel')) ev.stopPropagation();
    });
    var stopIfSelect = function (ev) {
      if (ev.target && ev.target.closest && ev.target.closest('.rt-sel')) ev.stopPropagation();
    };
    rows.addEventListener('mousedown', stopIfSelect);
    rows.addEventListener('mouseup', stopIfSelect);

    rows.addEventListener('change', function (ev) {
      var t = ev.target;
      if (!t || !t.matches) return;
      if (t.matches('input[type=checkbox][data-comp]')) {
        updateActionButtons();
        return;
      }
      if (t.matches('select.rt-sel')) {
        saveVer(t.getAttribute('data-comp'), t.value);
      }
    });

    window.addEventListener('resize', function () { syncHeight(); });
  }

  // ---------------- 启动 ----------------

  function init() {
    bindEvents();
    updateModeTip();
    Promise.all([api('api/detect'), api('api/status'), api('api/log')]).then(function (res) {
      var det = res[0], st = res[1], log = res[2];
      state.detect = det;
      state.status = st;
      state.log = log;
      state.mirrorSaved = st.mirror || '';
      var mi = $('rt-mirror');
      if (mi) mi.value = state.mirrorSaved;
      setText($('rt-arch'), st.arch ? (st.arch + ' · ' + st.mode) : '');
      renderDisks(det, null);
      buildRows();
      updateRows(st);
      updateLinksHint();
      updateActionButtons();
      window.setTimeout(function () {
        if (log.running || log.text) {
          showLog(true);
          applyProgress(log);
          var lg = $('rt-log');
          if (lg) { lg.textContent = log.text || ''; lg.scrollTop = lg.scrollHeight; }
        }
        if (log.running) {
          state.running = true;
          updateActionButtons();
          setMsg('安装中，请勿关闭页面…');
          startPoll();
        } else if (log.done && log.text) {
          applyProgress(log);
        }
        syncHeight();
      }, 0);
      syncHeight();
    }).catch(function (e) {
      showNotice('加载状态失败：' + e.message + '（请确认插件已启动，或点击刷新重试）');
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
