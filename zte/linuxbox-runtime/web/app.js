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
    noticeTimer: 0,
    focus: ''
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
      line += '　·　与所选版本不同，点「安装所选」会替换';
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
    if (comp === 'busybox') return x.ver + (x.v === '138' ? '（最新）' : x.v === '136' ? '（稳定分支）' : '');
    return x.ver + tail;
  }

  // 详情面板里的版本按钮文字（短标签 + 角标），参考子系统的版本胶囊按钮。
  function verBtnLabel(comp, x, def) {
    if (comp === 'java') return { text: 'JDK ' + x.v, flag: x.v === def ? '最新' : '' };
    if (comp === 'nodejs') return { text: x.ver, flag: x.v === def ? '最新' : '' };
    if (comp === 'deno') return { text: x.ver, flag: x.v === def ? '最新' : '' };
    if (comp === 'bun') return { text: x.ver, flag: x.v === def ? '最新' : '' };
    if (comp === 'luajit') return { text: 'v' + x.ver, flag: '' };
    if (comp === 'php') return { text: x.v.charAt(0) + '.' + x.v.charAt(1), flag: x.v === def ? '默认' : '' };
    if (comp === 'busybox') {
      return { text: x.ver, flag: x.v === '138' ? '最新' : x.v === '136' ? '稳定分支' : '' };
    }
    return { text: x.ver, flag: x.v === def ? '默认' : '' };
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
    document.querySelectorAll('#rt-rows .rt-comp.rt-on').forEach(function (c) {
      out.push(c.getAttribute('data-comp'));
    });
    return out;
  }

  function cardOf(name) {
    return document.querySelector('#rt-rows .rt-comp[data-comp="' + name + '"]');
  }

  // 品牌图标：web/logos/<组件名>.svg，加载失败时退化为品牌色圆点字母。
  function compLogoSrc(name) {
    return BASE + 'logos/' + encodeURIComponent(name || '') + '.svg';
  }

  function compDot(name) {
    var dot = mk('span', 'rt-logo-dot', String(name || '?').charAt(0).toUpperCase());
    dot.setAttribute('aria-hidden', 'true');
    return dot;
  }

  function compLogo(name) {
    var img = mk('img', 'rt-logo-img');
    img.alt = '';
    img.setAttribute('aria-hidden', 'true');
    img.decoding = 'async';
    img.src = compLogoSrc(name);
    img.addEventListener('error', function () {
      if (img.parentNode) img.parentNode.replaceChild(compDot(name), img);
    });
    return img;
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
        var linkWarn = (links.writable === false) ? '（/usr/bin 不可写，命令软链会跳过）' : '';
        setText(hint, '命令软链将建立到 /usr/bin' + linkWarn + '；/etc/profile.d 不可写，环境变量将回退写入 ' +
          envShFallback + '。本插件「终端」会自动加载它；SSH 中可执行 . ' + envShFallback + ' 生效。');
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
      var card = mk('div', 'rt-comp');
      card.setAttribute('data-comp', name);
      card.setAttribute('role', 'checkbox');
      card.setAttribute('aria-checked', 'false');
      card.setAttribute('tabindex', '0');
      card.setAttribute('aria-label', '选择 ' + st.title + (st.display ? ' ' + st.display : ''));

      var top = mk('div', 'rt-comp-top');
      top.appendChild(compLogo(name));
      top.appendChild(mk('span', 'rt-comp-name', st.title));
      top.appendChild(mk('span', 'rt-comp-tick'));
      card.appendChild(top);

      var tag = mk('div', 'rt-comp-tag', st.base_desc || st.desc || '');
      tag.id = 'rt-tag-' + name;
      card.appendChild(tag);

      var badges = mk('div', 'rt-comp-badges');
      var stateBadge = mk('span', 'rt-badge rt-badge-mini rt-comp-state');
      stateBadge.id = 'rt-state-' + name;
      badges.appendChild(stateBadge);
      var verBadge = mk('span', 'rt-badge rt-badge-mini rt-comp-vers');
      verBadge.id = 'rt-vers-' + name;
      verBadge.hidden = true;
      badges.appendChild(verBadge);
      card.appendChild(badges);

      var prog = mk('div', 'rt-prog');
      prog.id = 'rt-prog-' + name;
      prog.hidden = true;
      var pbar = mk('div', 'rt-pbar');
      pbar.id = 'rt-pb-' + name;
      var pfill = mk('i');
      pfill.id = 'rt-pi-' + name;
      pbar.appendChild(pfill);
      prog.appendChild(pbar);
      var pdesc = mk('div', 'rt-pdesc');
      pdesc.id = 'rt-pd-' + name;
      prog.appendChild(pdesc);
      card.appendChild(prog);

      rows.appendChild(card);
    });
    updateRows(state.status);
  }

  function setCardOn(card, on) {
    if (!card) return;
    card.classList.toggle('rt-on', !!on);
    card.setAttribute('aria-checked', on ? 'true' : 'false');
  }

  // 点击卡片：勾选/取消（可多选），并把该组件显示在下方的详情面板里。
  function toggleCard(name) {
    var card = cardOf(name);
    if (!card) return;
    setCardOn(card, !card.classList.contains('rt-on'));
    state.focus = name;
    updateDetail(state.status);
    updateActionButtons();
    syncHeight();
  }

  function toggleAll(on) {
    document.querySelectorAll('#rt-rows .rt-comp').forEach(function (c) {
      setCardOn(c, on);
    });
    if (on && !state.focus) {
      var first = document.querySelector('#rt-rows .rt-comp');
      if (first) state.focus = first.getAttribute('data-comp');
    }
    updateDetail(state.status);
    updateActionButtons();
    setMsg(on ? '已勾选全部运行时' : '已取消全部勾选');
    syncHeight();
  }

  function updateRows(st) {
    if (!st) return;
    (st.comps || []).forEach(function (c) {
      var tag = $('rt-tag-' + c.name);
      setText(tag, c.base_desc || c.desc || '');
      var stateBadge = $('rt-state-' + c.name);
      if (stateBadge) {
        stateBadge.className = 'rt-badge rt-badge-mini rt-comp-state' + (c.installed ? ' rt-badge-ok' : '');
        stateBadge.textContent = c.installed ? ('已安装 ' + (c.version || '')) : '未安装';
      }
      var verBadge = $('rt-vers-' + c.name);
      if (verBadge) {
        var opts = (c.sel && selInfo(st, c.sel).opts) || [];
        if (opts.length > 1) {
          verBadge.hidden = false;
          verBadge.textContent = opts.length + ' 个版本';
        } else {
          verBadge.hidden = true;
        }
      }
    });
    updateDetail(st);
  }

  function renderVers(c, info, versEl) {
    clearNode(versEl);
    (info.opts || []).forEach(function (x) {
      var lb = verBtnLabel(c.sel, x, info.def);
      var b = mk('button', 'rt-ver' + (x.v === info.key ? ' rt-on' : ''));
      b.id = 'rt-sel-' + c.name + '-' + x.v;
      b.type = 'button';
      b.setAttribute('role', 'radio');
      b.setAttribute('aria-checked', x.v === info.key ? 'true' : 'false');
      b.appendChild(document.createTextNode(lb.text));
      if (lb.flag) b.appendChild(mk('span', 'rt-ver-flag', lb.flag));
      b.title = selOptionLabel(c.sel, x, info.def);
      b.addEventListener('click', function () {
        if (x.v === info.key) return;
        saveVer(c.sel, x.v);
      });
      versEl.appendChild(b);
    });
  }

  function updateDetail(st) {
    var box = $('rt-detail');
    if (!box) return;
    var c = (state.focus && st) ? findComp(state.focus) : null;
    if (!c) {
      box.hidden = true;
      return;
    }
    box.hidden = false;
    var info = c.sel ? selInfo(st, c.sel) : null;

    var logo = $('rt-d-logo');
    if (logo) {
      clearNode(logo);
      logo.appendChild(compLogo(c.name));
    }
    setText($('rt-d-name'), c.title);

    var tags = $('rt-d-tags');
    if (tags) {
      clearNode(tags);
      var sb = mk('span', 'rt-badge rt-badge-mini' + (c.installed ? ' rt-badge-ok' : ''), c.installed ? ('已安装 ' + (c.version || '')) : '未安装');
      tags.appendChild(sb);
      if (info && (info.opts || []).length > 1) tags.appendChild(mk('span', 'rt-badge rt-badge-mini', info.opts.length + ' 个版本可选'));
    }

    setText($('rt-d-desc'), c.sel ? selDesc(c.sel, info, c) : (c.base_desc || c.desc || ''));

    var vers = $('rt-d-vers');
    if (vers) {
      if (c.sel && info && (info.opts || []).length > 1) {
        vers.hidden = false;
        vers.setAttribute('aria-label', c.title + ' 版本');
        renderVers(c, info, vers);
      } else {
        vers.hidden = true;
        clearNode(vers);
      }
    }

    var meta = c.sel ? selSizeLine(c.sel, info, c) : nonSelSizeLine(c);
    if (c.dir) meta += '　·　安装目录 ' + c.dir;
    setText($('rt-d-meta'), meta);

    var du = $('rt-d-uninstall');
    if (du) du.disabled = state.running || state.busy || !c.installed;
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
      ib.disabled = lock || n === 0;
      ib.textContent = n ? ('安装所选（' + n + ' 个）') : '安装所选';
    }
    var du = $('rt-d-uninstall');
    if (du) {
      var fc = state.focus ? findComp(state.focus) : null;
      du.disabled = lock || !(fc && fc.installed);
    }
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
          setMsg('已选择 ' + title + '，点「安装所选」会替换当前已装的 ' + cur.version);
        } else {
          setMsg('已选择 ' + title);
        }
      }
      syncHeight();
    }).catch(function (e) {
      if (state.status) updateRows(state.status);
      setMsg('版本保存失败：' + e.message, true);
    });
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

  function doStop() {
    if (!window.confirm('确定停止当前安装任务？已装完的组件保留，未完成的重新勾选后点「安装所选」即可续装。')) return;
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
      var prog = $('rt-prog-' + c.name);
      if (!bar || !fill || !desc) return;

      var isFail = failList.indexOf(c.name) >= 0;
      var isDone = doneList.indexOf(c.name) >= 0;
      var isCur = active && p.comp === c.name;
      var isStopped = !active && p && p.stage === 'stop' && p.comp === c.name;
      var inRun = !runList.length || runList.indexOf(c.name) >= 0;

      var cls = 'rt-pbar';
      var width = '0%';
      var txt = '';
      var op = '';

      if (isCur) {
        var pct = parseInt(p.pct, 10) || 0;
        var indet = (p.stage === 'download' || p.stage === 'extract' || p.stage === 'toolchain') &&
          !(parseInt(p.bytes, 10) > 0);
        cls = 'rt-pbar' + (indet ? ' rt-indet' : '');
        width = pct + '%';
        var lab = STAGE_LABEL[p.stage] ? STAGE_LABEL[p.stage] : '进行中';
        var det = p.detail || '';
        txt = (det.indexOf(lab) === 0) ? det : (lab + '：' + det);
        op = '.85';
      } else if (isStopped) {
        txt = '已停止（未装完）';
        op = '.7';
      } else if (!inRun) {
        // 不在本次安装列表中：保持空白
      } else if (isFail) {
        cls = 'rt-pbar rt-err';
        width = '100%';
        txt = '安装失败，再点「安装所选」会重试';
        op = '.8';
      } else if (isDone) {
        cls = 'rt-pbar rt-ok';
        width = '100%';
        txt = '已完成';
        op = '.6';
      } else if (active) {
        txt = '等待中';
        op = '.5';
      }
      bar.className = cls;
      fill.style.width = width;
      desc.textContent = txt;
      desc.style.opacity = op;
      if (prog) prog.hidden = !txt;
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
        ovTxt.textContent = '已手动停止：已装完的组件保留，未完成的再点「安装所选」续装';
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
          setMsg('安装已手动停止，未完成的组件可重新勾选后点「安装所选」续装');
        } else if (m && m[1] !== '0') {
          setMsg('安装结束，但存在错误，请查看日志', true);
        } else {
          setMsg('安装完成，本插件「终端」会自动加载环境；SSH 中可执行 . ' + profileHint() + ' 生效');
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
      updateDetail(state.status);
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
      var card = t.closest ? t.closest('.rt-comp') : null;
      if (!card) return;
      toggleCard(card.getAttribute('data-comp'));
    });
    rows.addEventListener('keydown', function (ev) {
      if (ev.key !== 'Enter' && ev.key !== ' ') return;
      var t = ev.target;
      var card = t && t.closest ? t.closest('.rt-comp') : null;
      if (!card) return;
      ev.preventDefault();
      toggleCard(card.getAttribute('data-comp'));
    });

    var du = $('rt-d-uninstall');
    if (du) {
      du.addEventListener('click', function () {
        if (state.focus) doUninstall(state.focus);
      });
    }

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
