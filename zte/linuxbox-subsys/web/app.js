(function () {
  'use strict';

  // 反代前缀推导：/api/v1/rpkg-ui/linuxbox-subsys/ 或独立运行时的 /
  var BASE = (function () {
    var p = location.pathname || '/';
    if (/\/[^\/]*\.[A-Za-z0-9]+$/.test(p)) p = p.replace(/[^\/]*$/, '');
    if (p.charAt(p.length - 1) !== '/') p += '/';
    return p;
  })();

  var $ = function (id) { return document.getElementById(id); };

  var PHASE_LABEL = {
    prepare: '准备', deps: '检查依赖', disk: '检查磁盘', download: '下载镜像',
    verify: '校验镜像', extract: '解压镜像', switch: '切换 rootfs', net: '配置网络',
    packages: '安装软件包', config: '配置系统', password: '设置密码', start: '启动服务',
    done: '完成', fail: '失败', cancelled: '已取消'
  };

  var state = {
    meta: null,
    catalog: null,
    status: null,
    disksData: null,
    disks: [],
    infos: {},
    backups: {},
    logSources: {},
    selOS: '',
    selVer: '',
    selSub: 'linuxbox',
    diskId: '',
    subOptsSig: '',
    diskSig: '',
    sig: '',
    open: {},
    job: null,
    jobTimer: 0,
    hostFixTimer: 0,
    polling: false,
    busy: false,
    noticeClosed: '',
    noticeSig: ''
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

  function setFlash(txt, bad) {
    var el = $('sb-msg');
    if (!el) return;
    var s = txt || '';
    var changed = el.textContent !== s;
    el.textContent = s;
    el.className = 'sb-msg' + (bad ? ' sb-bad' : '') + ((changed && s) ? ' sb-pop' : '');
    if (changed && s) {
      el.classList.remove('sb-pop');
      void el.offsetWidth;
      el.classList.add('sb-pop');
    }
  }

  function showNotice(msg) {
    var box = $('sb-notice');
    if (!box) return;
    if (state.noticeClosed === msg) return;
    setText($('sb-notice-text'), msg);
    box.hidden = false;
  }

  function hideNotice() {
    var box = $('sb-notice');
    if (box) box.hidden = true;
  }

  function copyText(t) {
    function done() { setFlash('已复制：' + t); }
    function fallback() {
      try {
        var ta = document.createElement('textarea');
        ta.value = t;
        ta.className = 'sb-copyhide';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
        done();
      } catch (e) {
        setFlash('复制失败，请手动选择复制', true);
      }
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(t).then(done).catch(fallback);
    } else {
      fallback();
    }
  }

  // ---------------- 格式化 ----------------

  function fmtSizeKB(kb) {
    if (kb === undefined || kb === null || kb < 0) return '未知';
    if (kb >= 1048576) return (kb / 1048576).toFixed(1) + ' GB';
    if (kb >= 1024) return Math.round(kb / 1024) + ' MB';
    return Math.round(kb) + ' KB';
  }

  function fmtKB(kb) {
    if (!kb || kb <= 0) return '0 MB';
    if (kb >= 1048576) return (kb / 1048576).toFixed(2) + ' GB';
    return (kb / 1024).toFixed(1) + ' MB';
  }

  function fmtBytes(n) {
    if (!n || n <= 0) return '0 B';
    if (n >= 1073741824) return (n / 1073741824).toFixed(2) + ' GB';
    if (n >= 1048576) return (n / 1048576).toFixed(1) + ' MB';
    if (n >= 1024) return (n / 1024).toFixed(1) + ' KB';
    return n + ' B';
  }

  function fmtUptime(s) {
    s = Math.floor(s || 0);
    if (s <= 0) return '—';
    var d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60;
    if (d > 0) return d + ' 天 ' + h + ' 小时';
    if (h > 0) return h + ' 小时 ' + m + ' 分';
    if (m > 0) return m + ' 分 ' + sec + ' 秒';
    return sec + ' 秒';
  }

  function netModeText(n) {
    n = n || {};
    if (n.mode === 'static') return '静态 IP' + (n.static_ip ? '（' + n.static_ip + '）' : '');
    if (n.mode === 'gateway') return '仅作网关' + (n.static_gw ? '（网关 ' + n.static_gw + '）' : '');
    return 'DHCP 自动';
  }

  function limitsText(l) {
    l = l || {};
    var parts = [];
    if (l.mem_mb > 0) parts.push('内存 ' + l.mem_mb + ' MB');
    if (l.cpu_pct > 0) parts.push('CPU ' + l.cpu_pct + '%');
    return parts.length ? parts.join(' / ') : '不限';
  }

  function statusText(v) {
    if (!v.installed) return '未安装';
    return v.running ? '运行中' : '已停止';
  }

  function statusClass(v) {
    if (!v.installed) return 'sb-badge sb-badge-warn';
    return v.running ? 'sb-badge sb-badge-ok' : 'sb-badge sb-badge-idle';
  }

  // ---------------- HTTP ----------------

  // 拼接反代前缀与接口路径：去掉 path 前导斜杠，避免生成 //api/... 触发宿主路径清洗丢前缀。
  function apiURL(path) {
    path = String(path || '');
    while (path.charAt(0) === '/') path = path.slice(1);
    return BASE + path;
  }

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
    return fetch(apiURL(path), init).then(function (res) {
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
        return data;
      });
    });
  }

  // post 提交操作并在完成后刷新状态；成功/失败都会在顶部消息条提示。
  function post(path, body, okMsg) {
    state.busy = true;
    return api(path, { method: 'POST', body: body || {} }).then(function (d) {
      setFlash((d && d.message) || okMsg || '操作成功');
      return reloadAll(true);
    }).catch(function (err) {
      setFlash((err && err.message) || '操作失败', true);
      return reloadAll(false);
    }).then(function () {
      state.busy = false;
    });
  }

  function scheduleCardReload() {
    setTimeout(function () { loadStatus(true); }, 900);
  }

  // ---------------- 数据加载 ----------------

  function loadMeta() {
    return api('/api/meta').then(function (d) {
      state.meta = d;
    }).catch(function () { /* 忽略 */ });
  }

  function loadCatalog() {
    return api('/api/catalog').then(function (c) {
      state.catalog = c;
      var sys = c.systems || [];
      var def = c['default'] || {};
      state.selOS = def.os || (sys[0] ? sys[0].id : '');
      var d = findDistro(state.selOS);
      state.selVer = pickDefaultVer(d, def.ver);
      renderOSGrid();
      renderOSDetail();
    }).catch(function (e) {
      setFlash('读取发行版目录失败：' + ((e && e.message) || '未知错误'), true);
    });
  }

  function findDistro(id) {
    var sys = (state.catalog && state.catalog.systems) || [];
    for (var i = 0; i < sys.length; i++) if (sys[i].id === id) return sys[i];
    return null;
  }

  function pickDefaultVer(d, hint) {
    if (!d || !d.versions || !d.versions.length) return '';
    if (hint) {
      for (var i = 0; i < d.versions.length; i++) if (d.versions[i].ver === hint) return hint;
    }
    for (var j = 0; j < d.versions.length; j++) if (d.versions[j].recommended) return d.versions[j].ver;
    return d.versions[0].ver;
  }

  function loadDisks() {
    return api('/api/disks').then(function (d) {
      state.disksData = d;
      state.disks = d.disks || [];
      renderDiskSelect();
    }).catch(function () { /* 忽略 */ });
  }

  function loadStatus(force) {
    return api('/api/status').then(function (st) {
      state.status = st;
      if (st.hostfix && st.hostfix.running) startHostFixPoll();
      var subs = st.subsystems || [];
      var jobs = subs.map(function (v) {
        var id = v.id;
        var p = api('/api/info?sub=' + encodeURIComponent(id)).then(function (d) { state.infos[id] = d; }).catch(function () {});
        var q = api('/api/backups?sub=' + encodeURIComponent(id)).then(function (d) { state.backups[id] = (d && d.backups) || []; }).catch(function () {});
        var r = api('/api/logs?sub=' + encodeURIComponent(id)).then(function (d) { state.logSources[id] = (d && d.sources) || []; }).catch(function () {});
        return Promise.all([p, q, r]);
      });
      return Promise.all(jobs).then(function () {
        renderHeader(st);
        var sig = computeSig(st);
        if (force || sig !== state.sig) {
          state.sig = sig;
          renderSubs(st);
          syncSelSubOptions(st);
          syncHeight();
        }
        if (st.job && st.job.running) startJobPoll();
        return st;
      });
    }).catch(function (err) {
      if (!state.status) setFlash('刷新状态失败：' + ((err && err.message) || '网络错误'), true);
      return null;
    });
  }

  function loadJob(force) {
    return api('/api/job?lines=200').then(function (d) {
      var prev = state.job;
      state.job = d.job || null;
      renderJob(d);
      if (d.job && d.job.running) startJobPoll();
      if (prev && prev.running && d.job && !d.job.running) {
        if (d.job.ok) {
          setFlash(d.job.message || '安装完成');
        } else if (d.job.phase === 'cancelled') {
          setFlash(d.job.message || '已取消安装', true);
        } else {
          setFlash('安装失败：' + (d.job.message || '未知错误'), true);
        }
        return reloadAll(true);
      }
      if (force) renderJob(d);
      return d;
    }).catch(function () { return null; });
  }

  function startJobPoll() {
    if (state.jobTimer) return;
    state.jobTimer = setInterval(function () {
      loadJob(false).then(function (d) {
        var running = !!(d && d.job && d.job.running);
        if (!running) {
          clearInterval(state.jobTimer);
          state.jobTimer = 0;
        }
      });
    }, 1200);
  }

  function reloadAll(force) {
    return Promise.all([loadStatus(force), loadDisks()]).then(function () {
      return loadJob(true);
    });
  }

  // ---------------- 宿主环境一键修复 ----------------

  function startHostFixPoll() {
    if (state.hostFixTimer) return;
    state.hostFixTimer = setInterval(function () {
      api('/api/hostfix').then(function (d) {
        var hf = (d && d.hostfix) || {};
        if (state.status) {
          state.status.hostfix = hf;
          renderHeader(state.status);
          syncHeight();
        }
        if (!hf.running) {
          clearInterval(state.hostFixTimer);
          state.hostFixTimer = 0;
          var res = hf.result || {};
          if (hf.error) setFlash('宿主环境修复失败：' + hf.error, true);
          else if (res.message) setFlash(res.message, !res.ok);
          else setFlash('宿主环境修复结束');
          reloadAll(true);
        }
      }).catch(function () { /* 下一轮重试 */ });
    }, 600);
  }

  function doHostFix() {
    var btn = $('sb-hostfix-btn');
    if (btn) btn.disabled = true;
    api('/api/hostfix', { method: 'POST', body: {} }).then(function (d) {
      setFlash((d && d.message) || '已开始修复宿主环境…');
      if (state.status && d && d.hostfix) {
        state.status.hostfix = d.hostfix;
        renderHeader(state.status);
        syncHeight();
      }
      startHostFixPoll();
    }).catch(function (err) {
      setFlash('无法开始修复：' + ((err && err.message) || '未知错误'), true);
      loadStatus(true);
    });
  }

  function computeSig(st) {
    var arr = (st.subsystems || []).map(function (v) {
      var info = state.infos[v.id] || {};
      var log = (state.logSources[v.id] || []).map(function (s) { return s.id; }).join(',');
      var bks = (state.backups[v.id] || []).map(function (b) { return b.name + ':' + b.size; }).join(',');
      return [
        v.id, v.name, v.os, v.ver, v.os_name, v.installed, v.running, v.ip, v.prefix, v.gateway, v.dns,
        v.sshd, v.hostname, v.autostart_count, v.autostart_state, v.custom_password, v.disk_dev, v.disk_mnt, v.mac,
        v.data_dir, v.namespace, v.enabled, JSON.stringify(v.network || {}), JSON.stringify(v.limits || {}),
        JSON.stringify(info.autostart || []), JSON.stringify(info.autostart_cfg || {}),
        log, bks, (info.autostart_log || '').length > 0
      ].join('|');
    });
    arr.push('n=' + (st.subsystems || []).length);
    arr.push('caps=' + JSON.stringify(st.capabilities || {}));
    arr.push('host=' + JSON.stringify(st.host || {}));
    arr.push('mirror=' + (st.mirror || '') + '|root=' + (st.data_root || ''));
    return arr.join('\n');
  }

  // ---------------- 顶部与宿主信息 ----------------

  function updateStateBadge() {
    var el = $('sb-state');
    if (!el) return;
    var job = state.job;
    if (job && job.running) {
      el.className = 'sb-badge sb-badge-run';
      setText(el, '安装中 ' + (job.percent || 0) + '%');
      return;
    }
    var st = state.status;
    var running = 0, total = 0;
    if (st && st.subsystems) {
      st.subsystems.forEach(function (v) { total++; if (v.running) running++; });
    }
    if (running > 0) {
      el.className = 'sb-badge sb-badge-ok';
      setText(el, '运行中 ' + running + '/' + total);
    } else {
      el.className = 'sb-badge sb-badge-idle';
      setText(el, '空闲');
    }
  }

  function chip(box, k, v, cls) {
    var c = mk('span', 'sb-chip' + (cls ? ' ' + cls : ''));
    c.appendChild(mk('b', '', k));
    c.appendChild(document.createTextNode(' ' + v));
    box.appendChild(c);
  }

  function capChip(box, label, ok) {
    if (ok === undefined || ok === null) return;
    var c = mk('span', 'sb-chip ' + (ok ? 'sb-chip-ok' : 'sb-chip-bad'), label + (ok ? ' ✓' : ' 缺失'));
    box.appendChild(c);
  }

  function renderHeader(st) {
    var host = st.host || {};
    var arch = st.arch || '';
    var lbl = st.arch_label || '';
    setText($('sb-arch'), arch + (lbl && lbl !== arch ? ' · ' + lbl : ''));
    var installed = 0, running = 0;
    (st.subsystems || []).forEach(function (v) { if (v.installed) installed++; if (v.running) running++; });
    setText($('sb-sub'), 'LinuxBox 子系统 · 已安装 ' + installed + ' 个 · 运行 ' + running + ' 个');

    var box = $('sb-host');
    if (box) {
      clearNode(box);
      chip(box, '宿主', host.name || '—');
      chip(box, '内核', host.kernel || '—');
      if (host.mem_total_kb) {
        chip(box, '内存', fmtSizeKB(host.mem_avail_kb) + ' 可用 / ' + fmtSizeKB(host.mem_total_kb));
      }
      chip(box, '接入网桥', st.lan_if + (state.meta && state.meta.lanIP ? '（' + state.meta.lanIP + '）' : ''));
      chip(box, '镜像源', st.mirror || '内置（自动择优）');
      chip(box, '状态目录', st.state_dir || '—');
      if (st.data_root) chip(box, '数据根目录', st.data_root);
      var caps = st.capabilities || {};
      capChip(box, 'root', caps.root);
      capChip(box, 'ip-full', caps.ip_full);
      capChip(box, 'veth', caps.veth);
      capChip(box, 'udhcpc', caps.udhcpc);
      capChip(box, 'xz', caps.xz);
      capChip(box, 'cgroup2', caps.cgroup2);
    }
    renderHostFix(st);

    var missing = [];
    var caps2 = st.capabilities || {};
    if (caps2.root === false) missing.push('未以 root 运行，无法挂载 rootfs、创建网络命名空间与修改权限');
    if (caps2.ip_full === false) missing.push('当前 ip 命令不支持网络命名空间，请安装 ip-full / iproute2');
    if (caps2.veth === false) missing.push('内核未加载 veth 模块，请安装 kmod-veth');
    if (caps2.udhcpc === false) missing.push('缺少 udhcpc，无法为子系统自动获取 IP');
    if (caps2.xz === false) missing.push('缺少 xz 命令（安装任务会尝试自动安装，失败时将无法解压 xz 镜像）');
    if (caps2.cgroup2 === false) missing.push('cgroup v2 不可用，资源限制无法生效');
    if (missing.length) {
      var msg = '检测到宿主能力缺失：' + missing.join('；') + '。';
      if (caps2.root !== false) msg += '可点击「修复宿主环境」一键安装所需组件，无需退出重登。';
      state.noticeSig = msg;
      showNotice(msg);
    } else {
      state.noticeSig = '';
      hideNotice();
    }

    setText($('sb-foot-left'), '状态目录：' + (st.state_dir || '—') + (st.data_root ? '　·　数据根目录：' + st.data_root : ''));
    updateStateBadge();
  }

  function hostFixMissing(caps) {
    caps = caps || {};
    var out = [];
    if (caps.ip_full === false) out.push('ip-full');
    if (caps.udhcpc === false) out.push('udhcpc');
    if (caps.cgroup2 === false) out.push('cgroup2');
    if (caps.veth === false) out.push('veth');
    return out;
  }

  function renderHostFix(st) {
    var caps = (st && st.capabilities) || {};
    var hf = (st && st.hostfix) || {};
    var btn = $('sb-hostfix-btn');
    var prog = $('sb-hostfix-prog'), bar = $('sb-hostfix-bar'), txt = $('sb-hostfix-text');
    var missing = hostFixMissing(caps);
    var running = !!hf.running;
    var can = hf.can_fix !== false && caps.root !== false;
    if (btn) {
      btn.disabled = running || missing.length === 0 || !can;
      if (running) btn.textContent = '修复中 ' + (hf.pct || 0) + '%';
      else if (missing.length === 0) btn.textContent = '宿主环境已就绪';
      else btn.textContent = '修复宿主环境';
      if (running) btn.title = hf.message || '正在修复宿主环境…';
      else if (missing.length === 0) btn.title = '宿主依赖均已满足';
      else if (caps.root === false) btn.title = '需要 root 权限才能修复宿主环境';
      else if (hf.can_fix === false) btn.title = '当前有安装任务进行中，请稍后再修复';
      else btn.title = '一键下载并安装 ip-full / udhcpc / cgroup2 等宿主依赖（无需重启）';
    }
    if (prog && bar) {
      prog.hidden = !running;
      bar.style.width = running ? Math.max(2, Math.min(100, hf.pct || 0)) + '%' : '0%';
    }
    if (txt) {
      var text = '', cls = 'sb-hostfix-text';
      if (running) {
        text = hf.message || '正在修复宿主环境…';
      } else if (hf.error) {
        text = '修复失败：' + hf.error;
        cls += ' sb-bad';
      } else if (hf.result && hf.result.message) {
        text = hf.result.message;
        cls += hf.result.ok ? ' sb-ok' : ' sb-bad';
      } else if (hf.installed) {
        text = '已安装宿主修复组件（' + (hf.dir || '') + '）';
        cls += ' sb-ok';
      }
      txt.className = cls;
      txt.hidden = !text;
      setText(txt, text);
    }
  }

  // ---------------- 磁盘选择 ----------------

  function renderDiskSelect() {
    var sel = $('sb-inst-disk');
    if (!sel) return;
    var d = state.disksData || {};
    var disks = state.disks || [];
    var sig = JSON.stringify(disks.map(function (x) {
      return [x.id, x.selectable, x.free_kb, x.reason, x.data_dir].join(':');
    })) + '|' + (d.default || '') + '|' + (d.data_root || '');
    if (sig !== state.diskSig) {
      state.diskSig = sig;
      clearNode(sel);
      var found = false;
      disks.forEach(function (x) {
        var label = (x.id || '') + ' · ' + (x.dev || '—');
        if (x.fs) label += ' · ' + x.fs;
        if (x.free_kb >= 0) label += ' · 可用 ' + fmtSizeKB(x.free_kb);
        else label += ' · 未挂载';
        if (x.size_kb > 0) label += ' / 共 ' + fmtSizeKB(x.size_kb);
        if (!x.selectable) label += '（不可用：' + (x.reason || '原因未知') + '）';
        var o = mk('option', '', label);
        o.value = x.id;
        if (!x.selectable) o.disabled = true;
        if (x.id === state.diskId) { o.selected = true; found = true; }
        sel.appendChild(o);
      });
      if (!found) {
        var want = d.default || '';
        if (!want) {
          for (var i = 0; i < disks.length; i++) if (disks[i].selectable) { want = disks[i].id; break; }
        }
        state.diskId = want;
        for (var j = 0; j < sel.options.length; j++) {
          if (sel.options[j].value === want) sel.options[j].selected = true;
        }
      }
    }
    var locked = !!(d.data_root);
    sel.disabled = locked;
    var hint = $('sb-disk-hint');
    if (hint) {
      if (locked) {
        setText(hint, '已配置固定数据根目录 data_root = ' + d.data_root + '，所有子系统将安装在该目录下，不再选择磁盘。');
      } else {
        var cur = null;
        for (var k = 0; k < disks.length; k++) if (disks[k].id === sel.value) cur = disks[k];
        if (cur) {
          var txt = '安装目录：' + (cur.data_dir || '—');
          if (!cur.selectable) txt += '（不可用：' + (cur.reason || '原因未知') + '）';
          if (cur.size_kb > 0) txt += '　剩余 ' + fmtSizeKB(cur.free_kb) + ' / 共 ' + fmtSizeKB(cur.size_kb);
          setText(hint, txt);
        } else {
          setText(hint, '未检测到可用磁盘，请插入 U 盘 / 移动硬盘或检查数据盘挂载。');
        }
      }
    }
  }

  // ---------------- 发行版选择 ----------------

  // 发行版 logo：优先使用内置矢量图标（web/logos/<id>.svg），加载失败回退到品牌色圆点
  function osLogoSrc(d) {
    return BASE + 'logos/' + encodeURIComponent((d && d.id) ? d.id : '') + '.svg';
  }

  function osDot(d) {
    var dot = mk('span', 'sb-os-dot');
    if (d && d.color) dot.style.background = d.color;
    dot.setAttribute('aria-hidden', 'true');
    return dot;
  }

  function osLogo(d, cls) {
    var img = mk('img', 'sb-os-logo' + (cls ? ' ' + cls : ''));
    img.alt = '';
    img.setAttribute('aria-hidden', 'true');
    img.decoding = 'async';
    img.src = osLogoSrc(d);
    img.addEventListener('error', function () {
      if (img.parentNode) img.parentNode.replaceChild(osDot(d), img);
    });
    return img;
  }

  function renderOSGrid() {
    var box = $('sb-os-grid');
    if (!box) return;
    var c = state.catalog;
    clearNode(box);
    if (!c) return;
    var systems = c.systems || [];
    systems.forEach(function (d) {
      var b = mk('button', 'sb-os' + (d.id === state.selOS ? ' sb-on' : ''));
      b.type = 'button';
      b.setAttribute('role', 'option');
      b.setAttribute('aria-selected', d.id === state.selOS ? 'true' : 'false');
      var top = mk('span', 'sb-os-top');
      top.appendChild(osLogo(d));
      top.appendChild(mk('span', 'sb-os-name', d.name || d.id));
      b.appendChild(top);
      b.appendChild(mk('span', 'sb-os-tag', d.tagline || ''));
      var badges = mk('span', 'sb-os-badges');
      var hasRec = false, hasLts = false;
      (d.versions || []).forEach(function (vv) { if (vv.recommended) hasRec = true; if (vv.lts) hasLts = true; });
      if (hasRec) badges.appendChild(mk('span', 'sb-badge sb-badge-ok sb-badge-mini', '推荐'));
      if (hasLts) badges.appendChild(mk('span', 'sb-badge sb-badge-mini', 'LTS'));
      if ((d.versions || []).length > 1) badges.appendChild(mk('span', 'sb-badge sb-badge-mini', (d.versions || []).length + ' 个版本'));
      b.appendChild(badges);
      b.addEventListener('click', function () {
        if (state.selOS === d.id) return;
        state.selOS = d.id;
        var defVer = (c['default'] && c['default'].os === d.id) ? c['default'].ver : '';
        state.selVer = pickDefaultVer(d, defVer);
        renderOSGrid();
        renderOSDetail();
      });
      box.appendChild(b);
    });
  }

  function renderOSDetail() {
    var d = findDistro(state.selOS);
    var nameEl = $('sb-os-name');
    var tagsEl = $('sb-os-tags');
    var descEl = $('sb-os-desc');
    var versEl = $('sb-vers');
    var metaEl = $('sb-os-meta');
    var logoEl = $('sb-os-logo');
    if (!d) {
      if (logoEl) logoEl.hidden = true;
      setText(nameEl, '—');
      clearNode(tagsEl); clearNode(versEl); setText(descEl, ''); setText(metaEl, '');
      return;
    }
    if (logoEl) {
      var wantLogo = osLogoSrc(d);
      if (logoEl.getAttribute('src') !== wantLogo) logoEl.setAttribute('src', wantLogo);
      logoEl.hidden = false;
      logoEl.onerror = function () { logoEl.hidden = true; };
    }
    setText(nameEl, d.name || d.id);
    clearNode(tagsEl);
    (d.tags || []).forEach(function (t) {
      var cls = 'sb-badge sb-badge-mini';
      if (t === 'glibc') cls += ' sb-badge-ok';
      if (t === 'musl') cls += ' sb-badge-warn';
      tagsEl.appendChild(mk('span', cls, t));
    });
    setText(descEl, d.desc || d.tagline || '');
    clearNode(versEl);
    var cur = null;
    (d.versions || []).forEach(function (vv) {
      var b = mk('button', 'sb-ver' + (vv.ver === state.selVer ? ' sb-on' : ''));
      b.type = 'button';
      b.setAttribute('role', 'radio');
      b.setAttribute('aria-checked', vv.ver === state.selVer ? 'true' : 'false');
      b.appendChild(document.createTextNode(vv.label || vv.ver));
      if (vv.recommended) b.appendChild(mk('span', 'sb-ver-flag', '推荐'));
      else if (vv.lts) b.appendChild(mk('span', 'sb-ver-flag', 'LTS'));
      b.title = vv.ver;
      b.addEventListener('click', function () {
        state.selVer = vv.ver;
        renderOSDetail();
      });
      versEl.appendChild(b);
      if (vv.ver === state.selVer) cur = vv;
    });
    if (cur) {
      var parts = [];
      parts.push('文件 ' + cur.ver);
      if (cur.codename) parts.push(cur.codename);
      if (cur.size_mb) parts.push('下载约 ' + cur.size_mb + ' MB');
      if (cur.installed_mb) parts.push('安装后约 ' + cur.installed_mb + ' MB');
      if (cur.note) parts.push(cur.note);
      setText(metaEl, parts.join(' · '));
    } else {
      setText(metaEl, '');
    }
  }

  function syncSelSubOptions(st) {
    var sel = $('sb-inst-sub');
    if (!sel) return;
    var subs = st.subsystems || [];
    var sig = subs.map(function (v) { return v.id + ':' + v.name; }).join(',');
    if (sig !== state.subOptsSig) {
      state.subOptsSig = sig;
      clearNode(sel);
      subs.forEach(function (v) {
        var o = mk('option', '', v.name + '（' + v.id + '）' + (v.current ? ' · 默认' : ''));
        o.value = v.id;
        sel.appendChild(o);
      });
    }
    var exists = false;
    for (var i = 0; i < sel.options.length; i++) {
      if (sel.options[i].value === state.selSub) exists = true;
    }
    if (!exists) state.selSub = st.current || (subs[0] ? subs[0].id : 'linuxbox');
    sel.value = state.selSub;
  }

  // ---------------- 子系统卡片 ----------------

  function kv(k, v) {
    var d = mk('div', 'sb-kv');
    d.appendChild(mk('span', 'sb-k', k));
    d.appendChild(mk('span', 'sb-v', (v === undefined || v === null || v === '') ? '—' : v));
    return d;
  }

  function btn(label, cls, fn) {
    var b = mk('button', cls, label);
    b.type = 'button';
    b.addEventListener('click', function () { fn(b); });
    return b;
  }

  function detail(v, key, title, build) {
    var det = mk('details', 'sb-details');
    var k = v.id + ':' + key;
    var sm = mk('summary', '', title);
    det.appendChild(sm);
    var body = mk('div', 'sb-details-body');
    build(body);
    det.appendChild(body);
    if (state.open[k]) det.open = true;
    det.addEventListener('toggle', function () {
      if (det.open) state.open[k] = true;
      else delete state.open[k];
      if (det.open) {
        var pre = body.querySelector('pre.sb-log');
        if (pre) pre.scrollTop = pre.scrollHeight;
      }
    });
    return det;
  }

  function hint(text) {
    return mk('div', 'sb-hint', text);
  }

  function renderSubs(st) {
    var box = $('sb-subs');
    if (!box) return;
    clearNode(box);
    var subs = st.subsystems || [];
    if (!subs.length) {
      var c = mk('section', 'sb-card');
      c.appendChild(mk('div', 'sb-empty', '尚未配置子系统'));
      box.appendChild(c);
      return;
    }
    subs.forEach(function (v) { box.appendChild(renderSubCard(v, st)); });
  }

  function renderSubCard(v, st) {
    var info = state.infos[v.id] || {};
    var card = mk('article', 'sb-card sb-sub');
    card.setAttribute('data-sub', v.id);

    // 标题行
    var head = mk('div', 'sb-sub-head');
    var title = mk('div', 'sb-sub-title');
    title.appendChild(mk('span', 'sb-sub-name', v.name));
    if (v.current) title.appendChild(mk('span', 'sb-badge sb-badge-idle', '默认'));
    title.appendChild(mk('span', statusClass(v), statusText(v)));
    var osLabel = v.installed ? (v.os_name || ((v.os || '') + ' ' + (v.ver || ''))) : '未安装系统';
    title.appendChild(mk('span', 'sb-sub-os', osLabel));
    head.appendChild(title);
    if (v.running && v.ip) {
      var ssh = mk('div', 'sb-sub-ssh');
      var cmd = 'ssh root@' + v.ip;
      ssh.appendChild(mk('code', 'sb-sshcmd', cmd));
      ssh.appendChild(btn('复制', 'sb-btn sb-btn-mini', function () { copyText(cmd); }));
      head.appendChild(ssh);
    }
    card.appendChild(head);

    // 概要信息
    var meta = mk('div', 'sb-meta');
    meta.appendChild(kv('子系统 ID / 命名空间', v.id + ' / ' + v.namespace));
    meta.appendChild(kv('主机名', v.hostname));
    meta.appendChild(kv('运行状态', v.running ? ('运行中 · ' + fmtUptime(v.uptime_s)) : (v.installed ? '已停止' : '未安装')));
    meta.appendChild(kv('IP 地址', v.ip ? (v.ip + '/' + (v.prefix || 24)) : '—'));
    meta.appendChild(kv('网关 / DNS', v.running ? ((v.gateway || '—') + ' / ' + (v.dns || '—')) : '—'));
    meta.appendChild(kv('SSH 服务', v.running ? (v.sshd ? '运行中（22 端口）' : '未运行') : '—'));
    meta.appendChild(kv('网络模式', netModeText(v.network)));
    meta.appendChild(kv('资源限制', limitsText(v.limits)));
    meta.appendChild(kv('rootfs 占用', v.installed ? fmtKB(v.rootfs_kb) : '—'));
    meta.appendChild(kv('开机自启', v.autostart_count ? (v.autostart_count + ' 项' + (v.autostart_state ? ' · ' + v.autostart_state : '')) : '未配置'));
    meta.appendChild(kv('数据目录', v.data_dir));
    if (v.disk_dev) meta.appendChild(kv('所在磁盘', v.disk_dev + (v.disk_mnt && v.disk_mnt !== v.data_dir ? ' → ' + v.disk_mnt : '')));
    if (v.mac) meta.appendChild(kv('MAC 地址', v.mac));
    meta.appendChild(kv('root 密码', v.custom_password ? '已设置独立密码' : '使用路由器管理员密码'));
    card.appendChild(meta);

    // 主操作按钮
    var btns = mk('div', 'sb-btns');
    var startBtn = btn('启动', 'sb-btn sb-btn-sm sb-btn-ok', function () {
      post('/api/start', { sub: v.id }, '已启动「' + v.name + '」');
    });
    if (v.running || !v.installed) { startBtn.disabled = true; }
    if (!v.installed) startBtn.title = '请先安装系统';
    btns.appendChild(startBtn);
    var stopBtn = btn('停止', 'sb-btn sb-btn-sm', function () {
      post('/api/stop-sub', { sub: v.id }, '已停止「' + v.name + '」');
    });
    if (!v.running) stopBtn.disabled = true;
    btns.appendChild(stopBtn);
    var restartBtn = btn('重启', 'sb-btn sb-btn-sm', function () {
      post('/api/restart', { sub: v.id }, '已重启「' + v.name + '」');
    });
    if (!v.running) restartBtn.disabled = true;
    btns.appendChild(restartBtn);
    card.appendChild(btns);

    // 1. 重装 / 切换系统
    card.appendChild(detail(v, 'reinstall', '重装 / 切换系统', function (body) {
      var cats = (state.catalog && state.catalog.systems) || [];
      if (!cats.length) { body.appendChild(mk('div', 'sb-empty', '镜像目录不可用，无法重装')); return; }
      var row1 = mk('div', 'sb-row');
      var selOS = mk('select', 'sb-select sb-mini sb-sm');
      selOS.setAttribute('aria-label', '发行版');
      cats.forEach(function (c) {
        var o = mk('option', '', c.name + (c.family ? '（' + c.family + '）' : ''));
        o.value = c.id;
        if (c.id === v.os) o.selected = true;
        selOS.appendChild(o);
      });
      var curDistro = findDistro(v.os);
      if (!curDistro) selOS.selectedIndex = 0;
      var selVer = mk('select', 'sb-select sb-mini sb-sm');
      selVer.setAttribute('aria-label', '版本');
      function fillVers() {
        clearNode(selVer);
        var d = findDistro(selOS.value);
        if (!d) return;
        (d.versions || []).forEach(function (vv) {
          var o = mk('option', '', (vv.label || vv.ver) + (vv.note ? ' · ' + vv.note : ''));
          o.value = vv.ver;
          selVer.appendChild(o);
        });
        if (v.os === selOS.value && v.ver) {
          for (var i = 0; i < selVer.options.length; i++) if (selVer.options[i].value === v.ver) selVer.selectedIndex = i;
        }
      }
      selOS.addEventListener('change', fillVers);
      fillVers();
      row1.appendChild(selOS);
      row1.appendChild(selVer);
      body.appendChild(row1);

      var row2 = mk('div', 'sb-row');
      var pw = mk('input', 'sb-input sb-mini sb-sm');
      pw.type = 'password';
      pw.maxLength = 64;
      pw.autocomplete = 'new-password';
      pw.placeholder = 'root 密码（不设置则使用路由器管理员密码）';
      pw.setAttribute('aria-label', 'root 密码');
      row2.appendChild(pw);
      body.appendChild(row2);

      var row3 = mk('div', 'sb-row');
      var chkWrap = mk('label', 'sb-check');
      var chk = document.createElement('input');
      chk.type = 'checkbox';
      chk.checked = true;
      chkWrap.appendChild(chk);
      chkWrap.appendChild(mk('span', '', '覆盖重装（清空现有 rootfs）'));
      row3.appendChild(chkWrap);
      row3.appendChild(btn(v.installed ? '开始重装' : '安装到此子系统', 'sb-btn sb-btn-sm sb-btn-primary', function () {
        var diskEl = $('sb-inst-disk');
        var dval = '';
        if (diskEl && !diskEl.disabled) dval = diskEl.value || '';
        post('/api/install', {
          sub: v.id, os: selOS.value, ver: selVer.value,
          reinstall: chk.checked, password: pw.value || '', disk: dval
        }, '安装任务已启动');
      }));
      body.appendChild(row3);
      body.appendChild(hint('安装会替换该子系统现有 rootfs（先在临时目录解压并校验，成功后再切换）；期间子系统会停止，完成后自动启动、配置 SSH 与自启项。'));
    }));

    // 2. root 密码与主机名
    card.appendChild(detail(v, 'auth', 'root 密码与主机名', function (body) {
      var r1 = mk('div', 'sb-row');
      var pw = mk('input', 'sb-input sb-mini sb-sm');
      pw.type = 'password';
      pw.maxLength = 64;
      pw.autocomplete = 'new-password';
      pw.placeholder = '新 root 密码（4–64 位）';
      pw.setAttribute('aria-label', '新 root 密码');
      r1.appendChild(pw);
      r1.appendChild(btn('修改密码', 'sb-btn sb-btn-sm', function () {
        if (!pw.value) { setFlash('请输入新的 root 密码', true); return; }
        post('/api/passwd', { sub: v.id, password: pw.value }, 'root 密码已修改').then(function () { pw.value = ''; });
      }));
      body.appendChild(r1);
      body.appendChild(hint(v.custom_password
        ? '当前使用独立 root 密码（保存在子系统 /etc/shadow，不随路由器密码变化）。'
        : '当前未设置独立密码：使用路由器管理员密码登录（安装时同步；之后修改路由器密码不会自动跟随，建议在此设置独立密码）。'));
      var r2 = mk('div', 'sb-row');
      var hi = mk('input', 'sb-input sb-mini sb-sm');
      hi.type = 'text';
      hi.maxLength = 63;
      hi.spellcheck = false;
      hi.value = v.hostname || '';
      hi.setAttribute('aria-label', '主机名');
      r2.appendChild(hi);
      r2.appendChild(btn('保存主机名', 'sb-btn sb-btn-sm', function () {
        post('/api/hostname', { sub: v.id, hostname: hi.value }, '主机名已保存');
      }));
      body.appendChild(r2);
      body.appendChild(hint('主机名会写入子系统 /etc/hostname 与 /etc/hosts，并同步内核 UTS 命名空间；运行中会自动重启 sshd。'));
    }));

    // 3. 网络模式与资源限制
    card.appendChild(detail(v, 'net', '网络模式与资源限制', function (body) {
      var nt = v.network || {};
      var r1 = mk('div', 'sb-row');
      var sm = mk('select', 'sb-select sb-mini sb-sm');
      sm.setAttribute('aria-label', '网络模式');
      [['dhcp', 'DHCP 自动获取'], ['static', '静态 IP'], ['gateway', '仅作网关（由宿主转发）']].forEach(function (p) {
        var o = mk('option', '', p[1]);
        o.value = p[0];
        if ((nt.mode || 'dhcp') === p[0]) o.selected = true;
        sm.appendChild(o);
      });
      var ip = mk('input', 'sb-input sb-mini sb-sm');
      ip.placeholder = '静态 IP，如 192.168.1.50/24';
      ip.value = nt.static_ip || '';
      ip.spellcheck = false;
      var gw = mk('input', 'sb-input sb-mini sb-sm');
      gw.placeholder = '网关，如 192.168.1.1';
      gw.value = nt.static_gw || '';
      gw.spellcheck = false;
      var dns = mk('input', 'sb-input sb-mini sb-sm');
      dns.placeholder = 'DNS（可选，逗号分隔）';
      dns.value = nt.static_dns || '';
      dns.spellcheck = false;
      r1.appendChild(sm);
      r1.appendChild(ip);
      r1.appendChild(gw);
      r1.appendChild(dns);
      body.appendChild(r1);
      var r1b = mk('div', 'sb-row');
      r1b.appendChild(btn('保存网络设置', 'sb-btn sb-btn-sm', function () {
        post('/api/network', { sub: v.id, mode: sm.value, ip: ip.value, gw: gw.value, dns: dns.value }, '网络设置已保存');
      }));
      body.appendChild(r1b);
      body.appendChild(hint('DHCP 由宿主 dnsmasq 分配局域网地址；静态 IP 需与局域网同网段且未被占用；「仅作网关」不分配 IP，由宿主路由转发。保存后运行中的子系统立即生效。'));

      body.appendChild(mk('hr', 'sb-sep'));
      var lim = v.limits || {};
      var r2 = mk('div', 'sb-row');
      var mem = mk('input', 'sb-input sb-mini sb-sm');
      mem.type = 'number';
      mem.min = '0';
      mem.max = '65536';
      mem.placeholder = '内存上限 MB（0 不限）';
      mem.value = lim.mem_mb ? String(lim.mem_mb) : '';
      mem.setAttribute('aria-label', '内存上限 MB');
      var cpu = mk('input', 'sb-input sb-mini sb-sm');
      cpu.type = 'number';
      cpu.min = '0';
      cpu.max = '800';
      cpu.placeholder = 'CPU 上限 %（0 不限）';
      cpu.value = lim.cpu_pct ? String(lim.cpu_pct) : '';
      cpu.setAttribute('aria-label', 'CPU 上限百分比');
      r2.appendChild(mem);
      r2.appendChild(cpu);
      r2.appendChild(btn('保存资源限制', 'sb-btn sb-btn-sm', function () {
        var m = parseInt(mem.value, 10);
        var c = parseInt(cpu.value, 10);
        post('/api/limits', {
          sub: v.id,
          mem_mb: isNaN(m) ? 0 : m,
          cpu_pct: isNaN(c) ? 0 : c
        }, '资源限制已保存');
      }));
      body.appendChild(r2);
      body.appendChild(hint('通过 cgroup v2 生效，0 表示不限（内存 0–65536 MB，CPU 0–800%）。当前生效：内存 '
        + (lim.mem_eff_mb > 0 ? lim.mem_eff_mb + ' MB' : '不限')
        + '，CPU ' + (lim.cpu_eff_pct > 0 ? lim.cpu_eff_pct + '%' : '不限')
        + '，进程 ' + (lim.procs || 0) + ' 个。'));
    }));

    // 4. 开机自启
    card.appendChild(detail(v, 'auto', '开机自启项（' + v.autostart_count + '）', function (body) {
      var items = info.autostart || [];
      if (!items.length) {
        body.appendChild(mk('div', 'sb-empty', '尚未配置自启项。可添加需要在子系统启动后自动执行的命令（支持等待网络 / 端口与常驻守护）。'));
      } else {
        var list = mk('div', 'sb-list');
        items.forEach(function (it) {
          var row = mk('div', 'sb-item');
          var main = mk('div', 'sb-item-main');
          var t = mk('div', 'sb-item-title');
          t.appendChild(mk('b', '', it.name));
          if (it.keepalive) t.appendChild(mk('span', 'sb-badge sb-badge-warn', '常驻'));
          var deps = [];
          if (it.net) deps.push('等待 ' + it.net);
          if (it.port) deps.push('端口 ' + it.port);
          if (deps.length) t.appendChild(mk('span', 'sb-badge sb-badge-idle', deps.join(' · ')));
          main.appendChild(t);
          var sub = mk('div', 'sb-item-sub');
          sub.appendChild(mk('code', '', it.cmd));
          main.appendChild(sub);
          row.appendChild(main);
          var bs = mk('div', 'sb-item-btns');
          bs.appendChild(btn('执行', 'sb-btn sb-btn-mini', function () {
            post('/api/autostart-run', { sub: v.id, name: it.name }, '已触发执行「' + it.name + '」').then(scheduleCardReload);
          }));
          bs.appendChild(btn('删除', 'sb-btn sb-btn-mini sb-btn-danger', function () {
            if (!window.confirm('删除自启项「' + it.name + '」？')) return;
            post('/api/autostart-del', { sub: v.id, name: it.name }, '已删除自启项');
          }));
          row.appendChild(bs);
          list.appendChild(row);
        });
        body.appendChild(list);
      }

      var f1 = mk('div', 'sb-row');
      var nm = mk('input', 'sb-input sb-mini sb-xs');
      nm.placeholder = '名称';
      nm.maxLength = 32;
      nm.setAttribute('aria-label', '自启项名称');
      var cmd = mk('input', 'sb-input sb-mini sb-sm');
      cmd.placeholder = '启动命令，如 /usr/sbin/sshd -D';
      cmd.maxLength = 2048;
      cmd.spellcheck = false;
      cmd.setAttribute('aria-label', '启动命令');
      f1.appendChild(nm);
      f1.appendChild(cmd);
      body.appendChild(f1);
      var f2 = mk('div', 'sb-row');
      var net = mk('input', 'sb-input sb-mini sb-sm');
      net.placeholder = '等待依赖（可选）：lan,gateway,sshd';
      net.maxLength = 64;
      net.spellcheck = false;
      var port = mk('input', 'sb-input sb-mini sb-sm');
      port.placeholder = '等待端口（可选）：22,80';
      port.maxLength = 128;
      port.spellcheck = false;
      f2.appendChild(net);
      f2.appendChild(port);
      body.appendChild(f2);
      var f3 = mk('div', 'sb-row');
      var kpWrap = mk('label', 'sb-check');
      var kp = document.createElement('input');
      kp.type = 'checkbox';
      kpWrap.appendChild(kp);
      kpWrap.appendChild(mk('span', '', '常驻项（退出 3 秒后自动重启，直到子系统停止）'));
      f3.appendChild(kpWrap);
      f3.appendChild(btn('添加自启项', 'sb-btn sb-btn-sm sb-btn-primary', function () {
        post('/api/autostart', {
          sub: v.id, name: nm.value, cmd: cmd.value, net: net.value, port: port.value, keepalive: kp.checked
        }, '已添加自启项');
      }));
      body.appendChild(f3);
      body.appendChild(hint('依赖可填 lan（宿主局域网已就绪）、gateway（默认网关可用）、sshd（22 端口监听）；端口填写后会等待该 TCP 端口处于 LISTEN 状态再执行命令。命令在子系统内以 /bin/sh -c 执行。'));

      body.appendChild(mk('hr', 'sb-sep'));
      var cfg = info.autostart_cfg || {};
      var g1 = mk('div', 'sb-row');
      var to = mk('input', 'sb-input sb-mini sb-xs');
      to.type = 'number'; to.min = '5'; to.max = '1800';
      to.placeholder = '超时(秒)';
      to.value = cfg.timeout_s ? String(cfg.timeout_s) : '60';
      to.setAttribute('aria-label', '等待依赖超时秒数');
      var mr = mk('input', 'sb-input sb-mini sb-xs');
      mr.type = 'number'; mr.min = '0'; mr.max = '100';
      mr.placeholder = '最大重启';
      mr.value = cfg.max_restart ? String(cfg.max_restart) : '0';
      mr.setAttribute('aria-label', '常驻项最大重启次数');
      g1.appendChild(to);
      g1.appendChild(mr);
      g1.appendChild(btn('保存自启设置', 'sb-btn sb-btn-sm', function () {
        var tv = parseInt(to.value, 10);
        var mv = parseInt(mr.value, 10);
        post('/api/autostart-cfg', {
          sub: v.id, timeout_s: isNaN(tv) ? 60 : tv, max_restart: isNaN(mv) ? 0 : mv
        }, '自启设置已保存');
      }));
      body.appendChild(g1);
      body.appendChild(hint('等待依赖超时默认 60 秒（5–1800）；最大重启次数 0 表示不限（0–100）。常驻项适合 sshd、frp、alist 等长驻进程，日志见下方。'));

      var l1 = mk('div', 'sb-row');
      l1.appendChild(btn('立即执行全部', 'sb-btn sb-btn-mini', function () {
        post('/api/autostart-run', { sub: v.id, name: '' }, '已触发执行全部自启项').then(scheduleCardReload);
      }));
      l1.appendChild(btn('清空自启日志', 'sb-btn sb-btn-mini', function () {
        post('/api/autostart-log-clear', { sub: v.id }, '已清空自启日志');
      }));
      body.appendChild(l1);
      body.appendChild(mk('pre', 'sb-log', info.autostart_log || ''));
    }));

    // 5. 快照备份
    card.appendChild(detail(v, 'backup', '快照备份与恢复（' + ((state.backups[v.id] || []).length) + '）', function (body) {
      var r1 = mk('div', 'sb-row');
      var bn = mk('input', 'sb-input sb-mini sb-sm');
      bn.placeholder = '备份名（可选，默认按时间命名）';
      bn.maxLength = 128;
      bn.spellcheck = false;
      bn.setAttribute('aria-label', '备份名');
      r1.appendChild(bn);
      var createBtn = btn('创建备份', 'sb-btn sb-btn-sm sb-btn-primary', function () {
        post('/api/backup', { sub: v.id, name: bn.value }, '正在创建备份…');
      });
      if (!v.running) {
        createBtn.disabled = true;
        createBtn.title = '仅在子系统运行时可以创建备份';
      }
      r1.appendChild(createBtn);
      body.appendChild(r1);
      body.appendChild(hint(v.running
        ? '备份包含整个 rootfs（排除 proc/sys/dev/run/tmp 与包管理器缓存），保存在数据目录的 backups/ 下，默认文件名 backup-YYYYMMDD-HHMMSS.tar.gz。'
        : '子系统未运行：请先启动后再创建备份。'));

      var bks = state.backups[v.id] || [];
      if (!bks.length) {
        body.appendChild(mk('div', 'sb-empty', '暂无备份'));
        return;
      }
      var list = mk('div', 'sb-list');
      bks.forEach(function (b) {
        var row = mk('div', 'sb-item');
        var main = mk('div', 'sb-item-main');
        var t = mk('div', 'sb-item-title');
        t.appendChild(mk('b', '', b.name));
        main.appendChild(t);
        main.appendChild(mk('div', 'sb-item-sub', fmtBytes(b.size) + ' · ' + (b.mtime || '')));
        row.appendChild(main);
        var bs = mk('div', 'sb-item-btns');
        bs.appendChild(btn('恢复', 'sb-btn sb-btn-mini', function () {
          var tip = v.running
            ? '恢复会先停止子系统并覆盖当前 rootfs，完成后重新启动。确定从 ' + b.name + ' 恢复？'
            : '恢复会覆盖当前 rootfs，确定从 ' + b.name + ' 恢复？';
          if (!window.confirm(tip)) return;
          post('/api/backup-restore', { sub: v.id, name: b.name, force: !!v.running }, '正在恢复备份…');
        }));
        bs.appendChild(btn('重命名', 'sb-btn sb-btn-mini', function () {
          var nv = window.prompt('新的备份名（保留 .tar.gz 后缀）', b.name);
          if (!nv || nv === b.name) return;
          post('/api/backup-rename', { sub: v.id, old: b.name, new: nv }, '已重命名备份');
        }));
        bs.appendChild(btn('删除', 'sb-btn sb-btn-mini sb-btn-danger', function () {
          if (!window.confirm('删除备份 ' + b.name + '？此操作不可恢复。')) return;
          post('/api/backup-delete', { sub: v.id, names: [b.name] }, '已删除备份');
        }));
        row.appendChild(bs);
        list.appendChild(row);
      });
      body.appendChild(list);
    }));

    // 6. 子系统日志
    card.appendChild(detail(v, 'logs', '子系统日志', function (body) {
      var srcs = state.logSources[v.id] || [];
      var r1 = mk('div', 'sb-row');
      var ss = mk('select', 'sb-select sb-mini sb-sm');
      ss.setAttribute('aria-label', '日志源');
      srcs.forEach(function (s) {
        var o = mk('option', '', s.name);
        o.value = s.id;
        ss.appendChild(o);
      });
      var ln = mk('input', 'sb-input sb-mini sb-xs');
      ln.type = 'number'; ln.min = '10'; ln.max = '2000'; ln.value = '200';
      ln.setAttribute('aria-label', '读取行数');
      var out = mk('pre', 'sb-log');
      r1.appendChild(ss);
      r1.appendChild(ln);
      r1.appendChild(btn('读取日志', 'sb-btn sb-btn-sm', function () {
        var lines = parseInt(ln.value, 10);
        if (isNaN(lines)) lines = 200;
        api('/api/logfile?sub=' + encodeURIComponent(v.id) + '&src=' + encodeURIComponent(ss.value) + '&lines=' + lines)
          .then(function (d) {
            out.textContent = (d && d.content) || '（无内容）';
            out.scrollTop = out.scrollHeight;
            syncHeight();
          }).catch(function (e) {
            setFlash((e && e.message) || '读取日志失败', true);
          });
      }));
      body.appendChild(r1);
      body.appendChild(out);
      body.appendChild(hint('可查看 LinuxBox 宿主日志（logread）、内核日志（dmesg），以及子系统 /var/log 下的文本日志；默认读取末尾 200 行。'));
    }));

    // 7. 重命名与删除
    card.appendChild(detail(v, 'danger', '重命名与删除', function (body) {
      var r1 = mk('div', 'sb-row');
      var nm = mk('input', 'sb-input sb-mini sb-sm');
      nm.type = 'text';
      nm.maxLength = 32;
      nm.value = v.name || '';
      nm.setAttribute('aria-label', '子系统名称');
      r1.appendChild(nm);
      r1.appendChild(btn('保存名称', 'sb-btn sb-btn-sm', function () {
        post('/api/sub-rename', { sub: v.id, name: nm.value }, '已重命名');
      }));
      body.appendChild(r1);
      body.appendChild(hint('名称最多 16 个字符，不能包含 / \\ \' " $ ` ; | & < > 等特殊字符；ID 与命名空间保持不变。'));

      body.appendChild(mk('hr', 'sb-sep'));
      var r2 = mk('div', 'sb-row');
      var kpWrap = mk('label', 'sb-check');
      var kp = document.createElement('input');
      kp.type = 'checkbox';
      kpWrap.appendChild(kp);
      kpWrap.appendChild(mk('span', '', '仅移除配置，保留数据目录'));
      r2.appendChild(kpWrap);
      var delBtn = btn('删除子系统', 'sb-btn sb-btn-sm sb-btn-danger', function () {
        var msg = kp.checked
          ? '从列表中移除子系统「' + v.name + '」并保留数据目录 ' + v.data_dir + '？'
          : '彻底删除子系统「' + v.name + '」及其数据目录 ' + v.data_dir + '（不可恢复）？';
        if (!window.confirm(msg)) return;
        post('/api/sub-remove', { sub: v.id, keep_data: kp.checked }, '已删除子系统');
      });
      var onlyOne = ((st.subsystems || []).length <= 1);
      if (onlyOne) { delBtn.disabled = true; delBtn.title = '至少保留一个子系统'; }
      else if (v.running) { delBtn.disabled = true; delBtn.title = '请先停止子系统再删除'; }
      r2.appendChild(delBtn);
      body.appendChild(r2);
      body.appendChild(hint('删除运行中的子系统前请先停止；至少保留一个子系统。勾选「保留数据目录」时只移除配置与运行状态，数据目录中的 rootfs 与备份仍保留在磁盘上。'));
    }));

    // 恢复折叠面板开合后日志滚动到底部
    var pres = card.querySelectorAll('details.sb-details');
    for (var i = 0; i < pres.length; i++) {
      (function (det) {
        det.addEventListener('toggle', function () {
          if (!det.open) return;
          var pre = det.querySelector('pre.sb-log');
          if (pre) pre.scrollTop = pre.scrollHeight;
        });
      })(pres[i]);
    }

    return card;
  }

  // ---------------- 安装进度 ----------------

  function renderJob(d) {
    var box = $('sb-prog');
    if (!box) return;
    var job = d && d.job ? d.job : null;
    var log = (d && d.log) || '';
    var instBtn = $('sb-install');
    var stopBtn = $('sb-stop');
    if (!job && !log) {
      box.hidden = true;
      if (stopBtn) stopBtn.disabled = true;
      if (instBtn) instBtn.disabled = false;
      updateStateBadge();
      return;
    }
    box.hidden = false;
    var title = '安装进度';
    if (job) {
      title += ' · ' + (job.os || '') + ' ' + (job.ver || '');
      if (job.name) title += '（' + job.name + '）';
    }
    setText($('sb-prog-title'), title);
    var pct = job ? (job.percent || 0) : 0;
    var pctTxt = '';
    if (job) {
      if (!job.done) pctTxt = pct + '%';
      else if (job.ok) pctTxt = '100%';
      else if (job.phase === 'cancelled') pctTxt = '已取消';
      else pctTxt = '失败';
    }
    setText($('sb-prog-pct'), pctTxt);
    var bar = $('sb-prog-bar');
    if (bar) bar.style.width = Math.max(0, Math.min(100, pct)) + '%';
    var wrap = $('sb-prog-wrap');
    if (wrap) {
      var cls = 'sb-pbar sb-pbar-lg';
      if (job && job.done && !job.ok) cls += (job.phase === 'cancelled' ? ' sb-stop' : ' sb-err');
      wrap.className = cls;
    }
    var line = '';
    if (job) {
      var ph = PHASE_LABEL[job.phase] || job.phase || '';
      line = (ph ? '[' + ph + '] ' : '') + (job.message || '');
    }
    setText($('sb-prog-text'), line);
    var pre = $('sb-prog-log');
    if (pre && pre.textContent !== log) {
      var stick = (pre.scrollHeight - pre.scrollTop - pre.clientHeight) < 40;
      pre.textContent = log;
      if (stick) pre.scrollTop = pre.scrollHeight;
    }
    var running = !!(job && job.running);
    if (stopBtn) stopBtn.disabled = !running;
    if (instBtn) instBtn.disabled = running;
    updateStateBadge();
  }

  // ---------------- 事件绑定 ----------------

  function doInstall() {
    if (!state.selOS || !state.selVer) {
      setFlash('请选择发行版与版本', true);
      return;
    }
    var diskEl = $('sb-inst-disk');
    var disk = '';
    if (diskEl && !diskEl.disabled) disk = diskEl.value || '';
    var body = {
      sub: state.selSub || ($('sb-inst-sub') && $('sb-inst-sub').value) || 'linuxbox',
      os: state.selOS,
      ver: state.selVer,
      reinstall: !!($('sb-inst-reinstall') && $('sb-inst-reinstall').checked),
      password: ($('sb-inst-pw') && $('sb-inst-pw').value) || '',
      disk: disk
    };
    post('/api/install', body, '安装任务已启动').then(function () {
      var pw = $('sb-inst-pw');
      if (pw) pw.value = '';
      startJobPoll();
    });
  }

  function doAddSub() {
    var el = $('sb-new-name');
    var name = el ? el.value : '';
    if (!name || !name.replace(/\s+/g, '')) {
      setFlash('请输入子系统名称', true);
      return;
    }
    post('/api/sub', { name: name }, '已添加子系统').then(function () {
      if (el) el.value = '';
    });
  }

  function bind() {
    var on = function (id, ev, fn) {
      var el = $(id);
      if (el) el.addEventListener(ev, fn);
    };
    on('sb-notice-x', 'click', function () {
      state.noticeClosed = state.noticeSig;
      hideNotice();
    });
    on('sb-refresh', 'click', function () {
      reloadAll(true).then(function () { setFlash('状态已刷新'); });
    });
    on('sb-hostfix-btn', 'click', doHostFix);
    on('sb-install', 'click', doInstall);
    on('sb-stop', 'click', function () {
      post('/api/stop', {}, '正在停止安装任务');
    });
    on('sb-add', 'click', doAddSub);
    on('sb-inst-sub', 'change', function () {
      state.selSub = this.value;
    });
    on('sb-inst-disk', 'change', function () {
      state.diskId = this.value;
      renderDiskSelect();
    });
    on('sb-new-name', 'keydown', function (ev) {
      if (ev.key === 'Enter') { ev.preventDefault(); doAddSub(); }
    });
    window.addEventListener('resize', function () { syncHeight(); });
  }

  function init() {
    bind();
    Promise.all([loadMeta(), loadCatalog(), loadDisks(), loadStatus(true), loadJob(true)]);
    setInterval(function () {
      if (!state.busy) loadStatus(false);
    }, 4000);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
