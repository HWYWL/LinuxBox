'use strict';
'require view';
'require fs';

/* LinuxBox LuCI 页面：系统安装 / 切换 / 重装、仪表盘图表、独立 IP、root 密码 */

var SVGNS = 'http://www.w3.org/2000/svg';
var RING_C = 301.59;
var SRC_URL = 'https://github.com/HWYWL/LinuxBox';

function fmtKB(kb) {
	kb = Number(kb) || 0;
	if (kb >= 1048576) return (kb / 1048576).toFixed(1) + ' GB';
	if (kb >= 1024) return Math.round(kb / 1024) + ' MB';
	return kb + ' KB';
}

function fmtDur(sec) {
	sec = Number(sec) || 0;
	if (sec < 60) return sec + ' 秒';
	var m = Math.floor(sec / 60), h = Math.floor(m / 60), d = Math.floor(h / 24);
	if (d > 0) return d + ' 天 ' + (h % 24) + ' 小时';
	if (h > 0) return h + ' 小时 ' + (m % 60) + ' 分';
	return m + ' 分 ' + (sec % 60) + ' 秒';
}

function clampNum(v, a, b) { v = Number(v); if (isNaN(v)) v = a; return Math.max(a, Math.min(b, v)); }

function escHtml(s) {
	return String(s == null ? '' : s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

function osLogoSVG(id, size) {
	var s = size || 54;
	if (id === 'debian') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#A80030"/>' +
			'<circle cx="32" cy="32" r="19" fill="none" stroke="#ffffff" stroke-width="4.6" stroke-linecap="round" stroke-dasharray="94 28" transform="rotate(-42 32 32)"/>' +
			'<circle cx="45" cy="21" r="4" fill="#ffffff"/>' +
			'<circle cx="25" cy="45" r="2.6" fill="#D70A53"/></svg>';
	}
	if (id === 'fedora') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#294172"/>' +
			'<path d="M41 15c-7-2-13 2-13 9v17c0 4-3 6-7 6" fill="none" stroke="#ffffff" stroke-width="5.4" stroke-linecap="round"/>' +
			'<path d="M26 31h15" fill="none" stroke="#ffffff" stroke-width="5.4" stroke-linecap="round"/>' +
			'<circle cx="44" cy="48" r="3.4" fill="#3C6EB4"/>' +
			'<circle cx="24" cy="48" r="3.4" fill="#3C6EB4"/></svg>';
	}
	if (id === 'rocky') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#10B981"/>' +
			'<path d="M8 49 L22 23 L32 39 L40 28 L56 49 Z" fill="#ffffff"/>' +
			'<path d="M22 23 L27 33 L23 34 L19 30 Z" fill="#D1FAE5"/>' +
			'<path d="M40 28 L45 36 L41 35 L37 37 Z" fill="#D1FAE5"/></svg>';
	}
	if (id === 'openeuler') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#0047AB"/>' +
			'<path d="M32 10 L50 21 V42 L32 52 L14 42 V21 Z" fill="none" stroke="#ffffff" stroke-width="3.2" stroke-linejoin="round"/>' +
			'<path d="M25 25 L31 33 L38 23 M31 33 L42 36 M31 33 L24 40" fill="none" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round"/>' +
			'<circle cx="25" cy="25" r="3.6" fill="#ffffff"/>' +
			'<circle cx="38" cy="23" r="2.8" fill="#ffffff"/>' +
			'<circle cx="31" cy="33" r="3.8" fill="#ffffff"/>' +
			'<circle cx="42" cy="36" r="3" fill="#2E7CF6"/>' +
			'<circle cx="24" cy="40" r="2.8" fill="#2E7CF6"/></svg>';
	}
	if (id === 'anolis') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#7CC142"/>' +
			'<circle cx="32" cy="32" r="21" fill="#ffffff"/>' +
			'<path d="M19 38c4-10 12-15 21-14 5 .6 8 3 8 6 0 2-2 3.4-4.4 3.4 2.2 1.2 3.2 3.2 2.2 5.2-2 3.4-7.4 4.6-12.4 4.6-5.6 0-11.2-1.2-14.4-5.2z" fill="#7CC142"/>' +
			'<circle cx="37" cy="28" r="2.4" fill="#ffffff"/>' +
			'<path d="M23 41c4 3 10 4 16 3" fill="none" stroke="#ffffff" stroke-width="2" stroke-linecap="round"/></svg>';
	}
	if (id === 'opensuse') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#73BA25"/>' +
			'<ellipse cx="28" cy="32" rx="16" ry="11" fill="#ffffff"/>' +
			'<circle cx="42" cy="23.5" r="9" fill="#ffffff"/>' +
			'<circle cx="45" cy="21.5" r="2.7" fill="#73BA25"/>' +
			'<path d="M13 35c-4 4-5 9-1 13 4 4 11 2 12-3 1-3-1-6-4-6" fill="none" stroke="#ffffff" stroke-width="4.2" stroke-linecap="round"/></svg>';
	}
	if (id === 'arch') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#1793D1"/>' +
			'<path d="M32 9 L55 54 H43.6 L39.3 44.5 H24.7 L20.4 54 H9 Z" fill="#ffffff"/>' +
			'<path d="M32 25.5 L27.4 36 H36.6 Z" fill="#1793D1"/></svg>';
	}
	if (id === 'alpine') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#0D597F"/>' +
			'<path d="M8 50 L25 18 L37 38 L44 27 L57 50 Z" fill="#ffffff"/>' +
			'<path d="M25 18 L31 29 L26 30 L22 27 Z" fill="#BFEFFF"/>' +
			'<path d="M44 27 L48 34 L44 33 L41 35 Z" fill="#BFEFFF"/></svg>';
	}
	if (id === 'fnos') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#2B6BFF"/>' +
			'<path d="M17 24c5 1 9 4 10 8M47 24c-5 1-9 4-10 8" fill="none" stroke="#ffffff" stroke-width="3.4" stroke-linecap="round"/>' +
			'<path d="M21 30c0-4 5-7 11-7s11 3 11 7v11c0 6-4 10-11 10s-11-4-11-10z" fill="#ffffff"/>' +
			'<circle cx="27" cy="36" r="2.5" fill="#2B6BFF"/>' +
			'<circle cx="37" cy="36" r="2.5" fill="#2B6BFF"/>' +
			'<path d="M27.5 43.5c2.5 2 6.5 2 9 0" fill="none" stroke="#2B6BFF" stroke-width="2.2" stroke-linecap="round"/></svg>';
	}
	/* ubuntu */
	return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo">' +
		'<circle cx="32" cy="32" r="30" fill="#E95420"/>' +
		'<circle cx="32" cy="32" r="15.5" fill="none" stroke="#ffffff" stroke-width="4.2" opacity="0.96"/>' +
		'<circle cx="46.5" cy="14.5" r="5.4" fill="#ffffff"/>' +
		'<circle cx="46.5" cy="49.5" r="5.4" fill="#ffffff"/>' +
		'<circle cx="11.5" cy="32" r="5.4" fill="#ffffff"/>' +
		'<circle cx="49.5" cy="32" r="3.1" fill="#E95420"/>' +
		'<circle cx="43" cy="18.5" r="2.9" fill="#E95420"/>' +
		'<circle cx="43" cy="45.5" r="2.9" fill="#E95420"/>' +
		'<circle cx="14" cy="32" r="2.9" fill="#E95420"/></svg>';
}

function brandLogoSVG(size) {
	var s = size || 46;
	return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-brand-svg">' +
		'<rect x="3" y="3" width="58" height="58" rx="17" fill="#18A3BA"/>' +
		'<rect x="3" y="3" width="58" height="58" rx="17" fill="none" stroke="rgba(255,255,255,.35)" stroke-width="1.5"/>' +
		'<path d="M17 22 L27 32 L17 42" fill="none" stroke="#ffffff" stroke-width="4.2" stroke-linecap="round" stroke-linejoin="round"/>' +
		'<path d="M33 42 L47 42" fill="none" stroke="#ffffff" stroke-width="4.2" stroke-linecap="round"/></svg>';
}

function iconSVG(name) {
	var p = {
		disk: '<ellipse cx="12" cy="6.5" rx="7.5" ry="3.2"/><path d="M4.5 6.5v5c0 1.8 3.4 3.2 7.5 3.2s7.5-1.4 7.5-3.2v-5"/><path d="M4.5 11.5v5c0 1.8 3.4 3.2 7.5 3.2s7.5-1.4 7.5-3.2v-5"/>',
		mem: '<rect x="6" y="6" width="12" height="12" rx="2.2"/><path d="M9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/>',
		cpu: '<path d="M4 15l4-6 3.5 4L15 6l5 9"/><path d="M3 19h18"/>',
		box: '<path d="M12 3l8 4.5v9L12 21l-8-4.5v-9z"/><path d="M4 7.5l8 4.5 8-4.5"/><path d="M12 12v9"/>'
	}[name] || '';
	return '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">' + p + '</svg>';
}

function ringSVG(id, c1, c2) {
	return '<svg class="lbx-ring" viewBox="0 0 120 120" aria-hidden="true">' +
		'<circle class="lbx-ring-bg" cx="60" cy="60" r="48"/>' +
		'<circle class="lbx-ring-fg" id="lbx-ring-' + id + '" cx="60" cy="60" r="48" stroke="' + c1 + '" transform="rotate(-90 60 60)"/>' +
		'</svg>';
}

return view.extend({

	/* 本页没有 uci 表单，隐藏 LuCI 底部「保存并应用 / 保存 / 重置」操作栏 */
	handleSave: null,
	handleSaveApply: null,
	handleReset: null,

	state: null,
	el: null,
	timer: null,

	execJSON: function(args) {
		return fs.exec('/usr/sbin/linuxbox', args || []).then(function(res) {
			var out = (res && res.stdout) ? res.stdout.trim() : '';
			try {
				return JSON.parse(out);
			} catch (e) {
				return { ok: false, error: '返回内容不是有效 JSON', raw: out.slice(0, 300) };
			}
		}).catch(function(e) {
			return { ok: false, error: String(e && e.message ? e.message : e) };
		});
	},

	load: function() {
		return Promise.all([
			this.execJSON(['catalog']),
			this.execJSON(['info'])
		]);
	},

	render: function(data) {
		var cat = data[0] || {}, info = data[1] || {};
		if (!cat.ok || !info.ok) {
			var msg = (info.error || cat.error || '无法读取 LinuxBox 状态');
			var root0 = E('div', { 'class': 'lbx-root', id: 'lbx-root' }, [
				E('style', {}, this.css()),
				E('div', { 'class': 'lbx-card', style: 'padding:28px' }, [
					E('div', { 'class': 'lbx-h2' }, 'LinuxBox 状态读取失败'),
					E('div', { 'class': 'lbx-muted', style: 'margin-top:8px' }, String(msg)),
					E('div', { 'class': 'lbx-muted', style: 'margin-top:8px' },
						'请确认已通过安装包安装 LinuxBox（linuxbox info 是否可用），或查看 /tmp/run/linuxbox/job.log。')
				])
			]);
			return root0;
		}

		this.state = {
			catalog: cat,
			info: info,
			sel: { os: '', ver: '', disk: '', diskDir: '' },
			disksSig: '',
			prevCpu: null,
			cpuHist: [],
			cpuNow: null,
			jobPrevRunning: false,
			jobLogText: '',
			uiKey: '',
			modal: null,
			toastTimer: null,
			pollCount: 0
		};

		/* 默认选中：已安装系统（若目录内有），否则目录默认 */
		var installed = info.installed;
		var isys = installed ? this.findSystem(info.os.id) : null;
		var iver = isys ? this.findVersion(isys, info.os.ver) : null;
		if (isys && iver) {
			this.state.sel.os = info.os.id;
			this.state.sel.ver = info.os.ver;
		} else if (isys) {
			this.state.sel.os = info.os.id;
			this.state.sel.ver = this.defVer(isys).ver;
		} else {
			this.state.sel.os = cat.default.os;
			this.state.sel.ver = cat.default.ver;
		}

		var self = this;
		var el = {};
		this.el = el;

		/* ---------- Hero ---------- */
		el.badgeState = E('span', { 'class': 'lbx-badge', id: 'lbx-badge-state' }, '…');
		el.badgeOs = E('span', { 'class': 'lbx-badge lbx-badge-plain', id: 'lbx-badge-os' }, '');
		el.heroIp = E('div', { 'class': 'lbx-ip' }, '—');
		el.heroSub = E('div', { 'class': 'lbx-ip-sub' }, '');
		el.copySsh = E('button', { 'class': 'lbx-copy', type: 'button', id: 'lbx-copy-ssh' }, [
			E('span', { 'class': 'lbx-copy-ico' }, ''),
			E('span', { id: 'lbx-copy-ssh-txt' }, '复制 SSH 命令')
		]);
		el.heroInstalled = E('div', { 'class': 'lbx-hero-installed' }, [
			E('div', { 'class': 'lbx-hero-ip-label' }, [
				E('span', { 'class': 'lbx-pulse-dot' }),
				' 子系统独立 IP'
			]),
			el.heroIp,
			el.heroSub,
			E('div', { 'class': 'lbx-hero-actions' }, [ el.copySsh ])
		]);
		el.heroEmpty = E('div', { 'class': 'lbx-hero-empty' }, [
			E('div', { 'class': 'lbx-hero-empty-title' }, '还没有安装系统'),
			E('div', { 'class': 'lbx-hero-empty-sub' }, '在下方选择一个 Linux 发行版，点击安装即可获得带独立 IP、可 SSH 登录的完整子系统。'),
			E('div', { 'class': 'lbx-hero-chips' }, [
				E('span', {}, '独立网络命名空间'), E('span', {}, '不占用 OpenWrt 端口'),
				E('span', {}, 'apt / apk 生态'), E('span', {}, '约 30 秒～1 分钟装完')
			])
		]);
		el.stripOs = E('b', {}, '—');
		el.stripUp = E('b', {}, '—');
		el.stripSize = E('b', {}, '—');
		el.stripSsh = E('b', {}, '—');

		var hero = E('div', { 'class': 'lbx-hero' }, [
			E('div', { 'class': 'lbx-hero-head' }, [
				E('div', { 'class': 'lbx-brand' }, [
					E('div', { 'class': 'lbx-brand-icon' }),
					E('div', {}, [
						E('div', { 'class': 'lbx-brand-name' }, [ 'LinuxBox ', E('span', { 'class': 'lbx-brand-ver' }, 'v' + (info.version || '')) ]),
						E('div', { 'class': 'lbx-brand-sub' }, 'OpenWrt 上的完整 Linux 子系统')
					])
				]),
				E('div', { 'class': 'lbx-hero-badges' }, [
					el.badgeState, el.badgeOs,
					E('a', { 'class': 'lbx-badge lbx-badge-src', href: SRC_URL, target: '_blank', rel: 'noopener noreferrer', title: SRC_URL }, '开源地址 ↗')
				])
			]),
			el.heroInstalled,
			el.heroEmpty,
			E('div', { 'class': 'lbx-hero-strip' }, [
				E('div', { 'class': 'lbx-strip-cell' }, [ E('span', {}, '当前系统'), el.stripOs ]),
				E('div', { 'class': 'lbx-strip-cell' }, [ E('span', {}, '运行时长'), el.stripUp ]),
				E('div', { 'class': 'lbx-strip-cell' }, [ E('span', {}, 'rootfs 占用'), el.stripSize ]),
				E('div', { 'class': 'lbx-strip-cell' }, [ E('span', {}, 'SSH 服务'), el.stripSsh ])
			])
		]);

		/* ---------- 图表卡片 ---------- */
		function makeTile(id, title, ico, bodyHTML, footerHTML) {
			var head = E('div', { 'class': 'lbx-tile-head' });
			var icoEl = E('span', { 'class': 'lbx-tile-ico' });
			icoEl.innerHTML = iconSVG(ico);
			head.appendChild(icoEl);
			head.appendChild(E('span', { 'class': 'lbx-tile-title' }, title));
			var body = E('div', { 'class': 'lbx-tile-body' });
			body.innerHTML = bodyHTML;
			var foot = E('div', { 'class': 'lbx-tile-foot' });
			foot.innerHTML = footerHTML || '';
			return E('div', { 'class': 'lbx-tile', id: 'lbx-tile-' + id }, [ head, body, foot ]);
		}

		var diskBody =
			'<div class="lbx-ringbox">' +
				'<div class="lbx-ringwrap">' + ringSVG('disk', '#3ccae0', '#18a3ba') + '</div>' +
				'<div class="lbx-ringcenter"><b id="lbx-v-disk">--</b><small>已用</small></div>' +
			'</div>' +
			'<div class="lbx-tile-info">' +
				'<div class="lbx-tile-big" id="lbx-disk-free">--</div>' +
				'<div class="lbx-tile-cap">可用空间</div>' +
				'<div class="lbx-minibar"><i id="lbx-disk-bar"></i></div>' +
			'</div>';

		var memBody =
			'<div class="lbx-ringbox">' +
				'<div class="lbx-ringwrap">' + ringSVG('mem', '#5a6570', '#2c2f34') + '</div>' +
				'<div class="lbx-ringcenter"><b id="lbx-v-mem">--</b><small>占用</small></div>' +
			'</div>' +
			'<div class="lbx-tile-info">' +
				'<div class="lbx-tile-big" id="lbx-mem-avail">--</div>' +
				'<div class="lbx-tile-cap">可用内存</div>' +
				'<div class="lbx-minibar lbx-mem"><i id="lbx-mem-bar"></i></div>' +
			'</div>';

		var cpuBody =
			'<div class="lbx-cpu-wrap">' +
				'<div class="lbx-cpu-num"><b id="lbx-v-cpu">--</b><small>%</small></div>' +
				'<div class="lbx-spark" id="lbx-spark">' +
					'<svg viewBox="0 0 260 78" preserveAspectRatio="none">' +
						'<path d="M0 20 H260 M0 40 H260 M0 60 H260" stroke="currentColor" stroke-opacity="0.08" stroke-width="1"/>' +
						'<path id="lbx-spark-area" fill="#18a3ba" fill-opacity="0.12" d=""/>' +
						'<path id="lbx-spark-line" fill="none" stroke="#18a3ba" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" d=""/>' +
					'</svg>' +
				'</div>' +
			'</div>';

		var rootBody =
			'<div class="lbx-ringbox">' +
				'<div class="lbx-ringwrap">' + ringSVG('root', '#e67e22', '#b07400') + '</div>' +
				'<div class="lbx-ringcenter"><b id="lbx-v-root">--</b><small id="lbx-v-root-unit">MB</small></div>' +
			'</div>' +
			'<div class="lbx-tile-info">' +
				'<div class="lbx-tile-big lbx-small" id="lbx-root-os">—</div>' +
				'<div class="lbx-tile-cap" id="lbx-root-cap">系统根文件系统</div>' +
				'<div class="lbx-minibar lbx-root"><i id="lbx-root-bar"></i></div>' +
			'</div>';

		var tiles = E('div', { 'class': 'lbx-tiles' }, [
			makeTile('disk', '磁盘空间', 'disk', diskBody, '<span id="lbx-disk-sub">—</span>'),
			makeTile('mem', '内存', 'mem', memBody, '<span id="lbx-mem-sub">—</span>'),
			makeTile('cpu', 'CPU 实时', 'cpu', cpuBody, '<span id="lbx-cpu-sub">—</span>'),
			makeTile('root', '子系统 rootfs', 'box', rootBody, '<span id="lbx-root-sub">—</span>')
		]);

		/* ---------- 安装 / 切换系统 ---------- */
		el.osGrid = E('div', { 'class': 'lbx-os-grid', id: 'lbx-os-grid' });
		el.archNote = E('div', { 'class': 'lbx-hint', id: 'lbx-arch-note', style: 'display:none;margin-top:8px' });
		el.verRow = E('div', { 'class': 'lbx-ver-row', id: 'lbx-ver-row' });
		el.summary = E('div', { 'class': 'lbx-sel-summary', id: 'lbx-sel-summary' });
		el.note = E('div', { 'class': 'lbx-install-note', id: 'lbx-install-note' });
		el.pwOpt = E('input', {
			'class': 'lbx-input', id: 'lbx-pw-opt', type: 'password',
			placeholder: '可选：留空则默认与 OpenWrt root 密码相同', autocomplete: 'new-password', maxlength: '64'
		});
		el.pwOptEye = E('button', { 'class': 'lbx-eye', type: 'button', title: '显示 / 隐藏' }, '👁');
		/* 安装硬盘（自动识别已存在硬盘，可下拉选择） */
		el.diskSelect = E('select', { 'class': 'lbx-select', id: 'lbx-disk-select', 'aria-label': '安装硬盘' });
		el.diskInfo = E('div', { 'class': 'lbx-disk-info', id: 'lbx-disk-info' });
		el.diskBox = E('div', { 'class': 'lbx-disk-box', id: 'lbx-disk-box' }, [
			E('div', { 'class': 'lbx-label' }, '安装硬盘（自动识别已存在硬盘）'),
			E('div', { 'class': 'lbx-select-wrap' }, [ el.diskSelect, E('span', { 'class': 'lbx-select-arrow' }, '▾') ]),
			el.diskInfo
		]);
		el.btnInstall = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-lg', type: 'button', id: 'lbx-btn-install' }, '开始安装');
		el.btnCancel = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-lg', type: 'button', id: 'lbx-btn-cancel', style: 'display:none' }, '取消任务');
		el.installCard = E('div', { 'class': 'lbx-card lbx-install-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-h2' }, [
						E('span', { 'class': 'lbx-h2-bar' }),
						' 安装 / 切换系统'
					]),
					E('div', { 'class': 'lbx-muted' }, '任选发行版与版本：未安装时全新部署；已安装时切换系统或重装会清空并替换当前 rootfs，独立 IP 保持不变。')
				])
			]),
			E('div', { 'class': 'lbx-label' }, '选择发行版'),
			el.osGrid,
			el.archNote,
			E('div', { 'class': 'lbx-label', style: 'margin-top:16px' }, '选择版本'),
			el.verRow,
			el.diskBox,
			el.summary,
			el.note,
			E('div', { 'class': 'lbx-install-row' }, [
				E('div', { 'class': 'lbx-field lbx-field-pw' }, [
					E('div', { 'class': 'lbx-label' }, 'root 密码（可选）'),
					E('div', { 'class': 'lbx-pw-wrap' }, [ el.pwOpt, el.pwOptEye ]),
					E('div', { 'class': 'lbx-hint' }, '安装时设置自定义密码；留空则同步 OpenWrt root 密码，安装后也可在下方修改。')
				]),
				E('div', { 'class': 'lbx-install-btns' }, [ el.btnInstall, el.btnCancel ])
			])
		]);

		/* ---------- 任务进度面板 ---------- */
		el.jobPanel = E('div', { 'class': 'lbx-job', id: 'lbx-job', style: 'display:none' }, [
			E('div', { 'class': 'lbx-job-head' }, [
				E('div', { 'class': 'lbx-job-titlewrap' }, [
					E('span', { 'class': 'lbx-spinner', id: 'lbx-job-spin' }),
					E('div', {}, [
						E('div', { 'class': 'lbx-job-title', id: 'lbx-job-title' }, '安装任务'),
						E('div', { 'class': 'lbx-job-msg', id: 'lbx-job-msg' }, '')
					])
				]),
				E('div', { 'class': 'lbx-job-pct' }, [ E('b', { id: 'lbx-job-pct' }, '0'), E('small', {}, '%') ])
			]),
			E('div', { 'class': 'lbx-job-bar' }, [ E('i', { id: 'lbx-job-fill' }) ]),
			E('div', { 'class': 'lbx-steps', id: 'lbx-job-steps' }, [
				E('div', { 'class': 'lbx-step', 'data-min': '0', 'data-max': '60' }, [ E('i'), '准备与下载' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '60', 'data-max': '68' }, [ E('i'), '解压 rootfs' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '68', 'data-max': '90' }, [ E('i'), '网络与组件' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '90', 'data-max': '99' }, [ E('i'), 'SSH 与密码' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '100', 'data-max': '100' }, [ E('i'), '完成' ])
			]),
			E('div', { 'class': 'lbx-term' }, [
				E('div', { 'class': 'lbx-term-bar' }, [
					E('i', { 'class': 'r' }), E('i', { 'class': 'y' }), E('i', { 'class': 'g' }),
					E('span', {}, '/tmp/run/linuxbox/job.log')
				]),
				E('pre', { 'class': 'lbx-term-log', id: 'lbx-job-log' }, '')
			]),
			E('div', { 'class': 'lbx-job-actions' }, [
				E('button', { 'class': 'lbx-btn lbx-btn-danger-ghost', type: 'button', id: 'lbx-job-cancel' }, '取消安装'),
				E('span', { 'class': 'lbx-hint', id: 'lbx-job-hint' }, '')
			])
		]);

		/* ---------- root 密码卡 ---------- */
		el.pwInput = E('input', {
			'class': 'lbx-input', id: 'lbx-pw-new', type: 'password',
			placeholder: '输入新的 root 密码（4–64 位）', autocomplete: 'new-password', maxlength: '64'
		});
		el.pwEye = E('button', { 'class': 'lbx-eye', type: 'button', title: '显示 / 隐藏' }, '👁');
		el.pwStrength = E('div', { 'class': 'lbx-strength', id: 'lbx-strength' }, [
			E('i'), E('i'), E('i'), E('i')
		]);
		el.pwStrengthTxt = E('span', { 'class': 'lbx-hint', id: 'lbx-strength-txt' }, '');
		el.btnPasswd = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-btn-passwd' }, '修改 root 密码');
		el.pwBadge = E('span', { 'class': 'lbx-pill', id: 'lbx-pw-badge' }, '…');

		var pwCard = E('div', { 'class': 'lbx-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar' }), ' root 密码' ]),
				el.pwBadge
			]),
			E('div', { 'class': 'lbx-pw-wrap' }, [ el.pwInput, el.pwEye ]),
			E('div', { 'class': 'lbx-strength-row' }, [ el.pwStrength, el.pwStrengthTxt ]),
			E('div', { 'class': 'lbx-row-btns' }, [ el.btnPasswd ]),
			E('div', { 'class': 'lbx-hint' }, '修改后立即生效，无需重启；SSH 命令：ssh root@<IP>')
		]);

		/* ---------- 控制卡 ---------- */
		el.btnStart = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button' }, '启动');
		el.btnStop = E('button', { 'class': 'lbx-btn', type: 'button' }, '停止');
		el.btnRestart = E('button', { 'class': 'lbx-btn', type: 'button' }, '重启');
		el.btnRefresh = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button' }, '刷新');
		el.btnUninstall = E('button', { 'class': 'lbx-btn lbx-btn-danger-ghost', type: 'button' }, '卸载 LinuxBox');
		el.cmdIp = E('b', {}, '—');
		el.cmdIp2 = E('b', {}, '—');

		var ctlCard = E('div', { 'class': 'lbx-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar' }), ' 电源与网络' ])
			]),
			E('div', { 'class': 'lbx-ctl-btns' }, [ el.btnStart, el.btnStop, el.btnRestart, el.btnRefresh ]),
			E('div', { 'class': 'lbx-kv' }, [
				E('div', {}, [ E('span', {}, '子系统 IP'), E('code', { 'class': 'lbx-code' }, [ el.cmdIp ]) ]),
				E('div', {}, [ E('span', {}, 'SSH 命令'), E('code', { 'class': 'lbx-code' }, [ 'ssh root@', el.cmdIp2 ]) ]),
				E('div', {}, [ E('span', {}, '终端入口'), E('code', { 'class': 'lbx-code' }, 'linuxbox shell') ])
			]),
			E('div', { 'class': 'lbx-danger-zone' }, [
				E('div', { 'class': 'lbx-hint' }, '卸载会删除 rootfs、数据目录、独立网络与 LuCI 页面。'),
				el.btnUninstall
			])
		]);

		el.toast = E('div', { 'class': 'lbx-toast', id: 'lbx-toast' }, '');
		el.modal = E('div', { 'class': 'lbx-modal', id: 'lbx-modal', style: 'display:none' });

		var root = E('div', { 'class': 'lbx-root', id: 'lbx-root' }, [
			E('style', {}, this.css()),
			hero,
			E('div', { 'class': 'lbx-section-title' }, [ '实时仪表盘 ', E('small', {}, 'HOST & SUBSYSTEM TELEMETRY') ]),
			tiles,
			el.installCard,
			el.jobPanel,
			E('div', { 'class': 'lbx-bottom-grid' }, [ pwCard, ctlCard ]),
			E('div', { 'class': 'lbx-foot' }, [
				E('span', {}, 'LinuxBox v' + (info.version || '') + ((info.arch_label || (info.host && info.host.arch_label)) ? ' · ' + (info.arch_label || info.host.arch_label) : '') + ' · 数据目录 ' + ((info.host && info.host.data_dir) || '/opt/linuxbox')),
				E('span', {}, [
					'独立 netns + veth，端口与 OpenWrt 完全隔离 · ',
					E('a', { 'class': 'lbx-src-link', href: SRC_URL, target: '_blank', rel: 'noopener noreferrer' }, '开源地址')
				])
			]),
			el.toast,
			el.modal
		]);

		el.root = root;

		/* 图标（用 innerHTML 注入 SVG） */
		root.querySelector('.lbx-brand-icon').innerHTML = brandLogoSVG(46);

		/* 绑定事件 */
		this.bind(root);

		/* 首次渲染 */
		this.renderCatalog(root);
		this.updateStrength('');
		this.applyInfo(info);
		this.startPoll();

		return root;
	},

	findSystem: function(id) {
		var cat = this.state.catalog;
		for (var i = 0; i < cat.systems.length; i++)
			if (cat.systems[i].id === id) return cat.systems[i];
		return null;
	},

	findVersion: function(sys, ver) {
		if (!sys) return null;
		for (var i = 0; i < sys.versions.length; i++)
			if (sys.versions[i].ver === ver) return sys.versions[i];
		return null;
	},

	defVer: function(sys) {
		for (var i = 0; i < sys.versions.length; i++)
			if (sys.versions[i].recommended) return sys.versions[i];
		return sys.versions[0];
	},

	selSys: function() { return this.findSystem(this.state.sel.os) || this.state.catalog.systems[0]; },
	selVer: function() {
		var s = this.selSys();
		return this.findVersion(s, this.state.sel.ver) || this.defVer(s);
	},

	bind: function(root) {
		var self = this;
		var q = function(sel) { return root.querySelector(sel); };

		/* OS / 版本选择（事件委托） */
		this.el.osGrid.addEventListener('click', function(ev) {
			var btn = ev.target.closest ? ev.target.closest('.lbx-os[data-os]') : null;
			if (!btn || self.isJobRunning()) return;
			var id = btn.getAttribute('data-os');
			var sys = self.findSystem(id);
			if (!sys) return;
			if (self.state.sel.os === id) return;
			self.state.sel.os = id;
			var info = self.state.info;
			var cur = self.findVersion(sys, info.os.ver);
			if (info.installed && info.os.id === id && cur) self.state.sel.ver = cur.ver;
			else self.state.sel.ver = self.defVer(sys).ver;
			self.renderCatalog(root);
			self.updateInstallUI();
		});
		this.el.verRow.addEventListener('click', function(ev) {
			var btn = ev.target.closest ? ev.target.closest('.lbx-ver[data-ver]') : null;
			if (!btn || self.isJobRunning()) return;
			self.state.sel.ver = btn.getAttribute('data-ver');
			self.updateInstallUI();
			/* 仅切换选中样式，不重建节点以避免闪动 */
			self.el.verRow.querySelectorAll('.lbx-ver').forEach(function(b) {
				b.classList.toggle('lbx-active', b.getAttribute('data-ver') === self.state.sel.ver);
			});
		});

		/* 硬盘下拉选择 */
		this.el.diskSelect.addEventListener('change', function() {
			if (self.isJobRunning()) return;
			var d = self.findDisk(self.el.diskSelect.value);
			self.state.sel.disk = self.el.diskSelect.value;
			self.state.sel.diskDir = d ? d.data_dir : '';
			self.updateInstallUI();
		});

		/* 复制 SSH 命令 */
		this.el.copySsh.addEventListener('click', function() {
			var info = self.state.info;
			if (!info.running || !info.ip) { self.toast('系统未运行，暂无 IP'); return; }
			var txt = 'ssh root@' + info.ip;
			self.copyText(txt).then(function(ok) {
				self.toast(ok ? '已复制：' + txt : '复制失败，请手动复制', ok ? 'ok' : 'warn');
			});
		});

		/* 可选密码显示切换 */
		this.el.pwOptEye.addEventListener('click', function() {
			var inp = self.el.pwOpt;
			inp.type = inp.type === 'password' ? 'text' : 'password';
		});
		this.el.pwOpt.addEventListener('keydown', function(ev) {
			if (ev.key === 'Enter') self.confirmInstall();
		});

		/* 安装 / 取消 */
		this.el.btnInstall.addEventListener('click', function() { self.confirmInstall(); });
		this.el.btnCancel.addEventListener('click', function() { self.cancelJob(); });
		var jobCancelBtn = root.querySelector('#lbx-job-cancel');
		jobCancelBtn.addEventListener('click', function() { self.cancelJob(); });

		/* root 密码 */
		this.el.pwEye.addEventListener('click', function() {
			var inp = self.el.pwInput;
			inp.type = inp.type === 'password' ? 'text' : 'password';
		});
		this.el.pwInput.addEventListener('input', function() { self.updateStrength(self.el.pwInput.value); });
		this.el.pwInput.addEventListener('keydown', function(ev) {
			if (ev.key === 'Enter') self.setPassword();
		});
		this.el.btnPasswd.addEventListener('click', function() { self.setPassword(); });

		/* 控制按钮 */
		this.el.btnStart.addEventListener('click', function() { self.ctl('start', '正在启动…'); });
		this.el.btnStop.addEventListener('click', function() {
			if (!self.state.info.running) return;
			self.modalConfirm('停止子系统', '停止后将清理虚拟网卡与挂载点，rootfs 会保留，可随时重新启动。', '停止', 'warn', function() {
				self.ctl('stop', '正在停止…');
			});
		});
		this.el.btnRestart.addEventListener('click', function() { self.ctl('restart', '正在重启…'); });
		this.el.btnRefresh.addEventListener('click', function() { self.refresh(true); });
		this.el.modal.addEventListener('click', function(ev) {
			if (ev.target === self.el.modal && self.state && self.state.modal) self.state.modal.close();
		});
		this.el.btnUninstall.addEventListener('click', function() {
			self.modalConfirm('卸载 LinuxBox', '将删除子系统 rootfs、数据目录、独立网络与 LuCI 页面，此操作不可恢复。', '确认卸载', 'danger', function() {
				self.uninstall();
			});
		});
	},

	isJobRunning: function() {
		var info = this.state && this.state.info;
		return !!(info && info.job && info.job.running);
	},

	findDisk: function(id) {
		var disks = (this.state.info && this.state.info.disks) || [];
		for (var i = 0; i < disks.length; i++)
			if (disks[i].id === id) return disks[i];
		return null;
	},

	diskName: function(d) {
		if (!d) return '';
		if (d.kind === 'internal') return '内置存储（OpenWrt 系统盘）';
		if (d.kind === 'custom') return '当前数据目录';
		var base = d.kind === 'unmounted' ? '外置硬盘' : '外置存储';
		if (d.model) base += ' · ' + d.model;
		return base;
	},

	diskNeedKB: function() {
		var ver = this.selVer();
		var sys = this.selSys();
		/* fnOS 安装时需同时保留 3+ GB 的 ISO 临时文件，空间校验要算上镜像本身 */
		var extra = (sys && sys.id === 'fnos') ? (Number(ver.size_mb) || 0) : 0;
		return (Number(ver.installed_mb) + extra + 100) * 1024;
	},

	diskUsable: function(d) {
		if (!d || !d.selectable) return { ok: false, why: (d && d.reason) || '不可用' };
		var need = this.diskNeedKB();
		var free = Number(d.free_kb);
		if (free >= 0) {
			if (free < need) return { ok: false, why: '空间不足（需约 ' + Math.ceil(need / 1024) + ' MB）' };
		} else if (Number(d.size_kb) > 0 && Number(d.size_kb) < need) {
			return { ok: false, why: '容量不足（需约 ' + Math.ceil(need / 1024) + ' MB）' };
		}
		return { ok: true, why: '' };
	},

	diskLabel: function(d) {
		var t = this.diskName(d);
		if (d.dev && d.kind !== 'internal') t += ' · ' + d.dev;
		else if (d.dev) t += ' · ' + d.dev;
		if (d.fs) t += ' · ' + d.fs;
		if (Number(d.free_kb) >= 0) t += ' · 可用 ' + fmtKB(d.free_kb) + ' / ' + fmtKB(d.size_kb);
		else t += ' · 未挂载 · 容量 ' + fmtKB(d.size_kb);
		if (d.current) t += ' [当前]';
		var u = this.diskUsable(d);
		if (!u.ok) t += '（' + u.why + '）';
		return t;
	},

	renderDisks: function() {
		var self = this;
		var el = this.el, info = this.state.info;
		if (!el || !el.diskSelect) return;
		var disks = (info && info.disks) || [];
		if (!disks.length) {
			disks = [{
				id: 'internal', kind: 'internal', dev: '', fs: '', model: '',
				data_dir: (info.host && info.host.data_dir) || '/opt/linuxbox',
				size_kb: 0, free_kb: Number(info.host && info.host.disk_free_kb) || 0,
				selectable: true, current: true, internal: true
			}];
		}
		var curCfg = null;
		disks.forEach(function(d) { if (d.current) curCfg = d; });
		var sel = this.state.sel.disk;
		var cur = this.findDisk(sel);
		if (!cur && this.state.sel.diskDir) {
			/* 盘符型 id 会随挂载状态变化（dev:/dev/sdb -> mnt:/mnt/lbx-sdb），按安装目录保持选中 */
			disks.forEach(function(d) {
				if (!cur && d.data_dir === self.state.sel.diskDir) { cur = d; sel = d.id; }
			});
		}
		if (!cur) {
			if (curCfg && this.diskUsable(curCfg).ok) sel = curCfg.id;
			else {
				sel = '';
				for (var i = 0; i < disks.length; i++) {
					if (this.diskUsable(disks[i]).ok) { sel = disks[i].id; break; }
				}
				if (!sel) sel = (curCfg && curCfg.id) || disks[0].id;
			}
		} else if (!this.diskUsable(cur).ok) {
			var alt = '';
			for (var j = 0; j < disks.length; j++) {
				if (this.diskUsable(disks[j]).ok) { alt = disks[j].id; break; }
			}
			if (alt) sel = alt;
		}
		this.state.sel.disk = sel;
		var selD = this.findDisk(sel) || disks[0];
		this.state.sel.diskDir = selD ? selD.data_dir : '';

		var html = '';
		disks.forEach(function(d) {
			var u = self.diskUsable(d);
			html += '<option value="' + escHtml(d.id) + '"' + (d.id === sel ? ' selected' : '') + (u.ok ? '' : ' disabled') + '>' +
				escHtml(self.diskLabel(d)) + '</option>';
		});
		if (html !== this.state.disksSig) {
			this.state.disksSig = html;
			el.diskSelect.innerHTML = html;
		}
		el.diskSelect.value = sel;
		el.diskSelect.disabled = this.isJobRunning();

		var d = this.findDisk(sel) || disks[0];
		var box = '';
		if (d) {
			var u = this.diskUsable(d);
			box += '<span>安装位置</span><b class="lbx-disk-path">' + escHtml((d.data_dir || '') + '/rootfs') + '</b>';
			if (Number(d.free_kb) >= 0) {
				box += '<span>可用 <b>' + escHtml(fmtKB(d.free_kb)) + '</b> / ' + escHtml(fmtKB(d.size_kb)) + '</span>';
			} else {
				box += '<span>未挂载，选中后自动挂载到 <b>' + escHtml(d.mount || '') + '</b></span>';
			}
			if (u.ok && d.kind === 'unmounted') box += '<span>容量 <b>' + escHtml(fmtKB(d.size_kb)) + '</b></span>';
			if (!u.ok) box += '<span class="lbx-disk-warn">' + escHtml(u.why) + '</span>';
			var curDir = (info.host && info.host.data_dir) || '';
			if (info.installed && d.data_dir && d.data_dir !== curDir) {
				box += '<span class="lbx-disk-warn">切换硬盘：成功后清理原位置 ' + escHtml(curDir) + '</span>';
			}
		}
		el.diskInfo.innerHTML = box;
	},

	renderCatalog: function(root) {
		var self = this;
		var cat = this.state.catalog;
		var sel = this.state.sel;
		var info = this.state.info;
		var html = '';
		cat.systems.forEach(function(s) {
			var active = s.id === sel.os;
			var curVer = (info.installed && info.os.id === s.id) ? info.os.ver : '';
			html += '<button type="button" class="lbx-os' + (active ? ' lbx-active' : '') + '" data-os="' + s.id + '">' +
				'<span class="lbx-os-top">' +
					'<span class="lbx-os-icon">' + osLogoSVG(s.id, 58) + '</span>' +
					'<span class="lbx-os-name"><b>' + s.name + '</b><small>' + s.tagline + '</small></span>' +
					'<span class="lbx-os-check">' + (active ? '✓' : '') + '</span>' +
				'</span>' +
				'<span class="lbx-os-desc">' + s.desc + '</span>' +
				'<span class="lbx-os-tags">' + s.tags.map(function(t) { return '<i>' + t + '</i>'; }).join('') + '</span>' +
				'<span class="lbx-os-foot">' +
					'<span>' + s.versions.length + ' 个版本可选' + (curVer ? ' · 已安装 ' + curVer : '') + '</span>' +
					'<span class="lbx-os-arrow">' + (active ? '已选择' : '点击选择 →') + '</span>' +
				'</span>' +
			'</button>';
		});
		this.el.osGrid.innerHTML = html;
		if (this.el.archNote) {
			var onlyAlpine = cat.systems.length === 1 && cat.systems[0].id === 'alpine';
			if (onlyAlpine) {
				this.el.archNote.textContent = '当前宿主架构为 ' + (cat.arch_label || cat.arch) + '：该架构仅提供 Alpine Linux 镜像（Ubuntu / Debian / 飞牛 fnOS / Fedora / Rocky / openEuler / Anolis / openSUSE / Arch 官方未提供该架构），因此仅可选 Alpine（3.22 / 3.20 均可用）。';
				this.el.archNote.style.display = '';
			} else {
				this.el.archNote.style.display = 'none';
			}
		}
		this.updateInstallUI();
	},

	updateInstallUI: function() {
		var self = this;
		var info = this.state.info;
		var sys = this.selSys();
		var ver = this.selVer();
		if (this.state.sel.ver !== ver.ver) this.state.sel.ver = ver.ver;

		this.renderDisks();
		var disk = this.findDisk(this.state.sel.disk);
		var curDataDir = (info.host && info.host.data_dir) || '';
		var diskDir = disk ? disk.data_dir : curDataDir;
		var diskChanged = !!(info.installed && disk && diskDir && diskDir !== curDataDir);

		var running = !!(info.job && info.job.running);
		var sameOS = info.installed && info.os.id === sys.id && info.os.ver === ver.ver;
		var same = sameOS && !diskChanged;
		var key = [sys.id, ver.ver, info.installed ? info.os.id + '@' + info.os.ver : 'none', running ? 'run' : 'idle', this.state.sel.os, this.state.sel.ver].join('|');

		/* 版本 pills：仅在选中系统/版本/安装状态变化时重建 */
		if (this._verKey !== key) {
			/* 但选中版本变化本身也要更新版本 pill 高亮：拆分为两个 key 更简单，这里统一重建后恢复 */
			var vKey = [sys.id, this.state.sel.ver, info.installed ? info.os.id + '@' + info.os.ver : 'none', running ? 'r' : 'i'].join('|');
			if (this._verKey !== vKey) {
				this._verKey = vKey;
				var html = '';
				sys.versions.forEach(function(v) {
					var isCur = info.installed && info.os.id === sys.id && info.os.ver === v.ver;
					var active = v.ver === self.state.sel.ver;
					html += '<button type="button" class="lbx-ver' + (active ? ' lbx-active' : '') + (isCur ? ' lbx-cur' : '') + '" data-ver="' + v.ver + '">' +
						'<span class="lbx-ver-main"><b>' + v.label + '</b><small>' + v.ver + (v.codename ? ' · ' + v.codename : '') + '</small></span>' +
						'<span class="lbx-ver-meta">' +
							(v.note ? '<i>' + v.note + '</i>' : '') +
							(isCur ? '<em>当前系统</em>' : '') +
							'<span>↓ ' + v.size_mb + ' MB · 占用约 ' + v.installed_mb + ' MB</span>' +
						'</span>' +
					'</button>';
				});
				this.el.verRow.innerHTML = html;
				/* 更新 OS 卡片的已安装标记与选中态 */
				this.el.osGrid.querySelectorAll('.lbx-os').forEach(function(b) {
					if (!b.getAttribute('data-os')) return;
					b.classList.toggle('lbx-active', b.getAttribute('data-os') === sys.id);
					var ck = b.querySelector('.lbx-os-check');
					if (ck) ck.textContent = (b.getAttribute('data-os') === sys.id) ? '✓' : '';
				});
			}
		}

		this.el.summary.innerHTML = '<span class="lbx-sum-sys">' + sys.name + ' ' + ver.label + '</span>' +
			'<span>版本 ' + ver.ver + '</span><span>下载 ' + ver.size_mb + ' MB</span><span>预计占用 ' + ver.installed_mb + ' MB</span>';
		if (ver.codename) this.el.summary.innerHTML += '<span>' + ver.codename + '</span>';

		var noteCls = 'lbx-install-note', noteTxt = '', noteIco = 'ℹ';
		if (running) {
			noteTxt = '正在执行安装任务，完成后系统将自动切换为新系统并显示新的 IP。';
		} else if (!info.installed) {
			noteTxt = '当前未安装系统。确认后开始下载并部署 ' + sys.name + ' ' + ver.label + '，安装位置 ' + (diskDir || '/opt/linuxbox') + '，全过程自动完成。';
		} else if (diskChanged) {
			noteCls += ' lbx-warn'; noteIco = '⚠';
			noteTxt = '将把 ' + sys.name + ' ' + ver.label + ' 全新安装到所选硬盘（' + diskDir + '/rootfs）；安装成功后原位置 ' + curDataDir + ' 的 LinuxBox 系统与数据会被清理，独立 IP 与 MAC 保持不变。';
		} else if (same) {
			noteCls += ' lbx-warn'; noteIco = '⚠';
			noteTxt = '将重新安装当前系统：现有 rootfs 会被清空并重新下载解压，系统内的软件与数据会丢失；独立 IP 与网络配置保持不变。';
		} else {
			noteCls += ' lbx-warn'; noteIco = '⚠';
			noteTxt = '将替换当前系统 ' + (info.os.name || info.os.id + ' ' + info.os.ver) + '：rootfs 目录会被清空并重新安装为 ' +
				sys.name + ' ' + ver.label + '；独立 IP 与 MAC 保持不变' + (info.custom_password ? '，新系统的 root 密码将重置为 OpenWrt root 密码或你在此填写的新密码。' : '。');
		}
		this.el.note.className = noteCls;
		this.el.note.innerHTML = '<span class="lbx-note-ico">' + noteIco + '</span><span>' + noteTxt + '</span>';

		var btnTxt = running ? '安装进行中…' : (!info.installed ? '确认安装 · 开始部署' : (diskChanged ? '确认切换硬盘并安装' : (same ? '确认重新安装' : '确认切换并安装')));
		this.el.btnInstall.textContent = btnTxt;
		this.el.btnInstall.disabled = running;
		this.el.installCard.classList.toggle('lbx-busy', running);
		this.el.btnCancel.style.display = running ? 'none' : 'none'; /* 取消按钮放在进度面板内 */
		this.el.osGrid.querySelectorAll('.lbx-os[data-os]').forEach(function(b) { b.disabled = running; });
		this.el.verRow.querySelectorAll('.lbx-ver').forEach(function(b) { b.disabled = running; });
		if (this.el.diskSelect) this.el.diskSelect.disabled = running;
	},

	applyInfo: function(info) {
		this.state.info = info;
		var el = this.el;
		var host = info.host || {};
		var job = info.job || {};

		/* 任务完成检测 */
		var wasRunning = this.state.jobPrevRunning;
		this.state.jobPrevRunning = !!job.running;
		if (wasRunning && !job.running) {
			if (job.ok) {
				if (job.os && job.ver) {
					var sys = this.findSystem(job.os);
					if (sys) { this.state.sel.os = job.os; this.state.sel.ver = job.ver; this._verKey = ''; }
				}
				this.toast('系统安装完成' + (info.ip ? ' · IP ' + info.ip : ''), 'ok', 5000);
				this.renderCatalog(el.root || document.getElementById('lbx-root'));
			} else if (job.phase === 'cancelled') {
				this.toast('已取消安装任务', 'warn', 3500);
			} else {
				this.toast('安装未完成：' + (job.message || '未知错误'), 'err', 6000);
			}
		}

		/* ---------- Hero ---------- */
		var stateTxt, stateCls;
		if (!info.installed) { stateTxt = '未安装'; stateCls = 'lbx-badge lbx-off'; }
		else if (info.running) { stateTxt = '● 运行中'; stateCls = 'lbx-badge lbx-ok'; }
		else { stateTxt = '○ 已停止'; stateCls = 'lbx-badge lbx-warnbadge'; }
		el.badgeState.className = stateCls;
		el.badgeState.textContent = stateTxt;
		el.badgeOs.textContent = info.installed ? (info.os.name || (info.os.id + ' ' + info.os.ver)) : '等待部署';

		el.heroInstalled.style.display = info.installed ? '' : 'none';
		el.heroEmpty.style.display = info.installed ? 'none' : '';
		if (info.installed) {
			el.heroIp.textContent = info.running && info.ip ? info.ip : '—';
			if (info.running) {
				var gw = info.gateway ? ('网关 ' + info.gateway) : '';
				el.heroSub.innerHTML = '<b>ssh root@' + (info.ip || '') + '</b>' +
					(info.sshd ? '<span class="lbx-ssh-ok">SSH 已就绪</span>' : '<span class="lbx-ssh-bad">SSH 未就绪</span>') +
					(gw ? '<span>' + gw + '</span>' : '') +
					'<span>' + (info.os.name || '') + '</span>';
			} else {
				el.heroSub.innerHTML = '<span>系统已停止，点击下方「启动」恢复网络与 SSH</span>';
			}
			el.copySsh.style.display = (info.running && info.ip) ? '' : 'none';
			el.copySsh.querySelector('#lbx-copy-ssh-txt').textContent = info.sudo ? '复制 SSH 命令' : '复制 SSH 命令';
		}

		el.stripOs.textContent = info.installed ? (info.os.name || (info.os.id + ' ' + info.os.ver)) : '未安装';
		el.stripUp.textContent = info.installed ? (info.running ? fmtDur(info.uptime) : '已停止') : '—';
		el.stripSize.textContent = info.installed ? fmtKB(info.rootfs_kb) : '—';
		el.stripSsh.textContent = info.installed ? (info.sshd ? '运行中' : '未运行') : '—';

		/* ---------- 图表 ---------- */
		var total = Number(host.disk_total_kb) || 0, free = Number(host.disk_free_kb) || 0;
		var used = Math.max(0, total - free);
		var usedPct = total > 0 ? clampNum(used / total * 100, 0, 100) : 0;
		this.setRing('disk', usedPct);
		var vDisk = this.rootQ('#lbx-v-disk'); if (vDisk) vDisk.textContent = Math.round(usedPct) + '%';
		var dFree = this.rootQ('#lbx-disk-free'); if (dFree) dFree.textContent = fmtKB(free);
		var dBar = this.rootQ('#lbx-disk-bar'); if (dBar) dBar.style.width = usedPct.toFixed(1) + '%';
		var dSub = this.rootQ('#lbx-disk-sub');
		if (dSub) dSub.textContent = '已用 ' + fmtKB(used) + ' / 共 ' + fmtKB(total) + ' · ' + ((host.data_dir) || '/opt/linuxbox');

		var memT = Number(host.mem_total_kb) || 0, memA = Number(host.mem_avail_kb) || 0;
		var memU = Math.max(0, memT - memA);
		var memPct = memT > 0 ? clampNum(memU / memT * 100, 0, 100) : 0;
		this.setRing('mem', memPct);
		var vMem = this.rootQ('#lbx-v-mem'); if (vMem) vMem.textContent = Math.round(memPct) + '%';
		var mAvail = this.rootQ('#lbx-mem-avail'); if (mAvail) mAvail.textContent = fmtKB(memA);
		var mBar = this.rootQ('#lbx-mem-bar'); if (mBar) mBar.style.width = memPct.toFixed(1) + '%';
		var mSub = this.rootQ('#lbx-mem-sub');
		if (mSub) mSub.textContent = '已用 ' + fmtKB(memU) + ' / 共 ' + fmtKB(memT) + ' · 与 OpenWrt 共享';

		/* CPU 使用率：两次采样差值 */
		if (host.cpu_total) {
			if (this.state.prevCpu && Number(host.cpu_total) > this.state.prevCpu.total) {
				var dt = Number(host.cpu_total) - this.state.prevCpu.total;
				var di = Number(host.cpu_idle) - this.state.prevCpu.idle;
				if (dt > 0) {
					var pct = clampNum((1 - di / dt) * 100, 0, 100);
					this.state.cpuHist.push(pct);
					if (this.state.cpuHist.length > 36) this.state.cpuHist.shift();
					this.state.cpuNow = pct;
				}
			} else if (this.state.cpuHist.length === 0) {
				var cores0 = Math.max(1, Number(host.cores) || 1);
				var approx = clampNum((Number(host.load1) || 0) / cores0 * 100, 0, 100);
				this.state.cpuHist.push(approx);
				this.state.cpuNow = approx;
			}
			this.state.prevCpu = { total: Number(host.cpu_total), idle: Number(host.cpu_idle) };
		}
		var cpuNow = this.state.cpuNow == null ? 0 : this.state.cpuNow;
		var vCpu = this.rootQ('#lbx-v-cpu'); if (vCpu) vCpu.textContent = Math.round(cpuNow);
		this.drawSpark();
		var cSub = this.rootQ('#lbx-cpu-sub');
		if (cSub) cSub.textContent = (host.cores || 0) + ' 核 · 负载 ' + (host.load1 != null ? host.load1 : '—') + ' · ' + (host.kernel || 'Linux');

		/* rootfs 占用 */
		var rkb = Number(info.rootfs_kb) || 0;
		var rPct = (rkb > 0 && free > 0) ? clampNum(rkb / (rkb + free) * 100, 0, 100) : 0;
		this.setRing('root', rPct);
		var vRoot = this.rootQ('#lbx-v-root');
		if (vRoot) {
			if (rkb >= 1024) { vRoot.textContent = (rkb / 1024).toFixed(0); var ru = this.rootQ('#lbx-v-root-unit'); if (ru) ru.textContent = 'MB'; }
			else { vRoot.textContent = rkb; var ru2 = this.rootQ('#lbx-v-root-unit'); if (ru2) ru2.textContent = 'MB'; }
		}
		var rOs = this.rootQ('#lbx-root-os'); if (rOs) rOs.textContent = info.installed ? (info.os.name || '已安装') : '未安装';
		var rCap = this.rootQ('#lbx-root-cap'); if (rCap) rCap.textContent = info.installed ? ('rootfs 占用 · ' + (info.os.ver || '')) : '等待安装系统';
		var rBar = this.rootQ('#lbx-root-bar'); if (rBar) rBar.style.width = Math.max(rPct, info.installed ? 4 : 0).toFixed(1) + '%';
		var rSub = this.rootQ('#lbx-root-sub');
		if (rSub) rSub.textContent = info.installed ? ('系统盘剩余 ' + fmtKB(free) + ' · 占比 ' + rPct.toFixed(1) + '%') : '尚未部署根文件系统';

		/* ---------- 安装说明 / 按钮 ---------- */
		this.updateInstallUI();

		/* ---------- 任务进度面板 ---------- */
		this.updateJobPanel(job);

		/* ---------- root 密码 ---------- */
		var pwBadge = el.pwBadge;
		if (!info.installed) { pwBadge.textContent = '未安装'; pwBadge.className = 'lbx-pill lbx-pill-off'; }
		else if (info.custom_password) { pwBadge.textContent = '已自定义密码'; pwBadge.className = 'lbx-pill lbx-pill-ok'; }
		else { pwBadge.textContent = '默认：同 OpenWrt root'; pwBadge.className = 'lbx-pill'; }
		el.pwInput.disabled = !info.installed;
		el.pwEye.disabled = !info.installed;
		el.btnPasswd.disabled = !info.installed || !!job.running;
		el.pwOpt.disabled = !!job.running;

		/* ---------- 控制 ---------- */
		el.btnStart.disabled = !info.installed || info.running || !!job.running;
		el.btnStop.disabled = !info.running || !!job.running;
		el.btnRestart.disabled = !info.installed || !info.running || !!job.running;
		el.btnRefresh.disabled = false;
		el.btnUninstall.disabled = !info.installed || !!job.running;
		var ipTxt = info.running && info.ip ? info.ip : '—';
		el.cmdIp.textContent = ipTxt;
		el.cmdIp2.textContent = info.running && info.ip ? info.ip : '—';
	},

	rootQ: function(sel) {
		var r = (this.el && this.el.root) || document.getElementById('lbx-root');
		return r ? r.querySelector(sel) : null;
	},

	setRing: function(id, pct) {
		var r = this.rootQ('#lbx-ring-' + id);
		if (!r) return;
		pct = clampNum(pct, 0, 100);
		r.style.strokeDashoffset = String(RING_C * (1 - pct / 100));
	},

	drawSpark: function() {
		var hist = this.state.cpuHist.slice();
		if (!hist.length) hist = [0];
		if (hist.length === 1) hist = [hist[0], hist[0]];
		var W = 260, H = 78, step = W / 35;
		var n = hist.length;
		var pts = [];
		for (var i = 0; i < n; i++) {
			var x = W - (n - 1 - i) * step;
			var v = clampNum(hist[i], 0, 100);
			var y = (H - 10) - (v / 100) * (H - 20);
			pts.push([x, y]);
		}
		var line = 'M' + pts[0][0].toFixed(1) + ' ' + pts[0][1].toFixed(1);
		for (var k = 1; k < pts.length; k++)
			line += ' L' + pts[k][0].toFixed(1) + ' ' + pts[k][1].toFixed(1);
		var area = line + ' L' + pts[pts.length - 1][0].toFixed(1) + ' ' + (H - 2) + ' L' + pts[0][0].toFixed(1) + ' ' + (H - 2) + ' Z';
		var ln = this.rootQ('#lbx-spark-line');
		var ar = this.rootQ('#lbx-spark-area');
		if (ln) ln.setAttribute('d', line);
		if (ar) ar.setAttribute('d', area);
	},

	updateJobPanel: function(job) {
		var el = this.el;
		if (!job || !job.present) {
			el.jobPanel.style.display = 'none';
			return;
		}
		var nowSrv = Number(this.state.info && this.state.info.now) || 0;
		if (!job.running && job.done && nowSrv > 0 && job.updated_at > 0 && (nowSrv - job.updated_at) > 900) {
			el.jobPanel.style.display = 'none';
			return;
		}
		el.jobPanel.style.display = '';
		var running = !!job.running, done = !!job.done, ok = !!job.ok;
		var pct = clampNum(job.percent || 0, 0, 100);

		var pctEl = this.rootQ('#lbx-job-pct');
		if (pctEl) pctEl.textContent = String(Math.round(pct));
		var fill = this.rootQ('#lbx-job-fill');
		if (fill) {
			fill.style.width = pct + '%';
			fill.className = ok && done ? 'lbx-fill-ok' : (done && !ok ? 'lbx-fill-fail' : '');
		}

		var title = this.rootQ('#lbx-job-title');
		var msg = this.rootQ('#lbx-job-msg');
		var spin = this.rootQ('#lbx-job-spin');
		var cancelBtn = this.rootQ('#lbx-job-cancel');
		var hint = this.rootQ('#lbx-job-hint');
		el.jobPanel.classList.toggle('lbx-job-running', running);
		el.jobPanel.classList.toggle('lbx-job-ok', done && ok);
		el.jobPanel.classList.toggle('lbx-job-fail', done && !ok);

		var sysName = '';
		var jSys = job.os ? this.findSystem(job.os) : null;
		if (jSys) {
			var jv = this.findVersion(jSys, job.ver);
			sysName = jSys.name + ' ' + (jv ? jv.label : job.ver);
		} else if (job.os) sysName = job.os + ' ' + job.ver;

		if (running) {
			if (title) title.textContent = '正在安装 ' + sysName;
			if (spin) spin.style.display = '';
			if (cancelBtn) cancelBtn.style.display = '';
			if (hint) hint.textContent = '页面会自动刷新进度，安装过程中请勿断电或刷新 OpenWrt。';
		} else if (done && ok) {
			if (title) title.textContent = '安装完成 · ' + sysName;
			if (spin) spin.style.display = 'none';
			if (cancelBtn) cancelBtn.style.display = 'none';
			if (hint) hint.textContent = '已自动切换为新系统，可 SSH 登录或继续在页面管理。';
		} else if (job.phase === 'cancelled') {
			if (title) title.textContent = '安装已取消';
			if (spin) spin.style.display = 'none';
			if (cancelBtn) cancelBtn.style.display = 'none';
			if (hint) hint.textContent = '可重新选择系统/版本后再次点击安装。';
		} else {
			if (title) title.textContent = '安装失败';
			if (spin) spin.style.display = 'none';
			if (cancelBtn) cancelBtn.style.display = 'none';
			if (hint) hint.textContent = '请查看下方日志排查（常见原因：网络源不可达、磁盘空间不足）。';
		}
		if (msg) msg.textContent = job.message || '';

		/* 步骤状态：data-min / data-max 区间 */
		var steps = this.rootQ('#lbx-job-steps');
		if (steps) {
			steps.querySelectorAll('.lbx-step').forEach(function(st) {
				var mn = Number(st.getAttribute('data-min')), mx = Number(st.getAttribute('data-max'));
				st.classList.remove('lbx-step-active', 'lbx-step-done');
				if (done && !ok) {
					/* 失败/取消：停在当前进度对应的步骤 */
					if (pct > mn && pct < mx) st.classList.add('lbx-step-active');
				} else if (pct >= mx && (mx < 100 || (done && ok))) {
					st.classList.add('lbx-step-done');
				} else if (pct >= mn && pct < mx) {
					st.classList.add('lbx-step-active');
				}
			});
		}

		/* 日志 */
		var logEl = this.rootQ('#lbx-job-log');
		if (logEl) {
			var txt = job.log || '';
			if (txt !== this.state.jobLogText) {
				var stick = (logEl.scrollHeight - logEl.scrollTop - logEl.clientHeight) < 60 || logEl.textContent === '';
				logEl.textContent = txt || '（暂无日志）';
				this.state.jobLogText = txt;
				if (stick) logEl.scrollTop = logEl.scrollHeight;
			}
		}
	},

	startPoll: function() {
		var self = this;
		if (this.timer) clearTimeout(this.timer);
		var delay = this.isJobRunning() ? 900 : 2000;
		this.timer = setTimeout(function() { self.refresh(); }, delay);
	},

	refresh: function(manual) {
		var self = this;
		if (!document.getElementById('lbx-root')) { if (this.timer) clearTimeout(this.timer); return; }
		fs.exec('/usr/sbin/linuxbox', ['info']).then(function(res) {
			var out = (res && res.stdout) ? res.stdout.trim() : '';
			var info = null;
			try { info = JSON.parse(out); } catch (e) { info = null; }
			if (info && info.ok) {
				self.applyInfo(info);
			} else if (manual) {
				self.toast('读取状态失败', 'err');
			}
		}).catch(function() {
			/* 静默重试 */
		}).then(function() {
			self.startPoll();
		});
	},

	/* ---------- 操作 ---------- */
	ctl: function(cmd, msg) {
		var self = this;
		this.toast(msg || '执行中…', 'info', 2000);
		fs.exec('/usr/sbin/linuxbox', [cmd]).then(function(res) {
			if (res && res.code === 0) {
				self.toast((cmd === 'start' ? '已启动' : cmd === 'stop' ? '已停止' : '已重启') + (res.stdout ? '' : ''), 'ok');
			} else {
				var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
				self.toast('操作失败：' + (e || '未知错误'), 'err', 5000);
			}
			self.refresh();
		}).catch(function(e) {
			self.toast('操作失败：' + String(e && e.message ? e.message : e), 'err');
			self.refresh();
		});
	},

	uninstall: function() {
		var self = this;
		fs.exec('/usr/sbin/linuxbox', ['uninstall']).then(function(res) {
			if (res && res.code === 0) {
				document.getElementById('lbx-root').innerHTML =
					'<div class="lbx-card" style="padding:34px;text-align:center">' +
					'<div style="font-size:44px">👋</div>' +
					'<div class="lbx-h2" style="justify-content:center;margin-top:12px">LinuxBox 已卸载</div>' +
					'<div class="lbx-muted" style="margin-top:10px">rootfs、数据目录、虚拟网络与页面文件均已清理。可重新运行安装包再次安装。</div></div>';
			} else {
				var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
				self.toast('卸载失败：' + (e || '未知错误'), 'err', 5000);
			}
		}).catch(function(e) {
			self.toast('卸载失败：' + String(e && e.message ? e.message : e), 'err');
		});
	},

	confirmInstall: function() {
		var self = this;
		if (this.isJobRunning()) { this.toast('已有安装任务正在进行', 'warn'); return; }
		var info = this.state.info;
		var sys = this.selSys(), ver = this.selVer();
		var disk = this.findDisk(this.state.sel.disk) || (info.disks && info.disks[0]);
		if (!disk) { this.toast('未检测到可用硬盘，请检查硬盘挂载', 'warn', 4000); return; }
		var du = this.diskUsable(disk);
		if (!du.ok) { this.toast('所选硬盘不可用：' + du.why, 'warn', 4000); return; }
		var curDataDir = (info.host && info.host.data_dir) || '';
		var diskChanged = !!(info.installed && disk.data_dir !== curDataDir);
		var sameOS = info.installed && info.os.id === sys.id && info.os.ver === ver.ver;
		var same = sameOS && !diskChanged;
		var replacing = info.installed && !same;
		var pw = this.el.pwOpt.value || '';
		if (pw && (pw.length < 4 || pw.length > 64 || pw.indexOf(':') >= 0)) {
			this.toast('root 密码需为 4–64 位且不能包含冒号', 'warn', 4000);
			return;
		}

		var rows = [
			['目标系统', sys.name + ' ' + ver.label + '（' + ver.ver + '）'],
			['系统特性', (ver.codename || '') + (ver.lts ? ' · LTS' : '')],
			['下载大小', ver.size_mb + ' MB'],
			['预计占用', ver.installed_mb + ' MB'],
			['安装硬盘', this.diskName(disk) + (disk.dev ? '（' + disk.dev + '）' : '') + ' → ' + disk.data_dir],
			['网络方式', '独立 netns + veth，DHCP 自动获取同网段 IP'],
			['root 密码', pw ? '使用本次填写的新密码（' + pw.length + ' 位）' : '同步 OpenWrt root 密码'],
			['当前状态', !info.installed ? '全新安装' : (same ? '重新安装当前系统' : '替换现有 ' + (info.os.name || info.os.ver))]
		];

		var body = [];
		rows.forEach(function(r) {
			body.push(E('div', { 'class': 'lbx-mrow' }, [
				E('span', {}, r[0]),
				E('b', {}, r[1])
			]));
		});
		if (diskChanged) {
			body.push(E('div', { 'class': 'lbx-mwarn' },
				'⚠ 新系统将安装到所选硬盘 ' + disk.data_dir + '；安装成功后原位置 ' + curDataDir + ' 上的 LinuxBox 系统与数据会被删除，该硬盘上的其他文件不受影响。'));
		} else if (replacing || same) {
			body.push(E('div', { 'class': 'lbx-mwarn' },
				replacing
					? '⚠ 将清空现有 rootfs 并安装新系统，系统内已有软件与数据会丢失；独立 IP / MAC 保持不变。'
					: '⚠ 将清空当前 rootfs 并重新下载解压，系统内已有软件与数据会丢失。'));
		}
		if (disk.kind === 'unmounted') {
			body.push(E('div', { 'class': 'lbx-mhint' },
				'所选硬盘尚未挂载：安装时会自动挂载到 ' + (disk.mount || '') + ' 并配置开机自动挂载。'));
		}
		body.push(E('div', { 'class': 'lbx-mhint' },
			'安装期间请不要断电或关闭页面；约需 30 秒（Alpine）到 1–2 分钟（Ubuntu）。'));

		var title = diskChanged ? '确认切换硬盘并安装' : (!info.installed ? '确认安装系统' : (same ? '确认重新安装' : '确认切换系统'));
		var okText = diskChanged ? '确认切换硬盘并安装' : (same ? '确认重新安装' : (replacing ? '确认替换并安装' : '确认安装'));
		this.openModal({
			title: title,
			tone: (replacing || same || diskChanged) ? 'warn' : 'primary',
			body: body,
			okText: okText,
			onOk: function() {
				self.startInstall(sys, ver, pw, disk.id);
			}
		});
	},

	startInstall: function(sys, ver, pw, diskId) {
		var self = this;
		this.toast('正在启动安装任务…', 'info', 2000);
		fs.exec('/usr/sbin/linuxbox', ['install', sys.id, ver.ver, pw || '', '1', diskId || '']).then(function(res) {
			var out = ((res && res.stdout) || '').trim();
			if (res && res.code === 0) {
				self.state.jobPrevRunning = true;
				self.toast('安装任务已启动', 'ok');
				self.refresh();
			} else {
				var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
				self.toast('启动安装失败：' + (e || out || '未知错误'), 'err', 6000);
				self.refresh();
			}
		}).catch(function(e) {
			self.toast('启动安装失败：' + String(e && e.message ? e.message : e), 'err', 6000);
		});
	},

	cancelJob: function() {
		var self = this;
		this.modalConfirm('取消安装任务', '已下载/解压的文件会被清理，系统停留在当前状态，可稍后重新安装。', '取消任务', 'warn', function() {
			fs.exec('/usr/sbin/linuxbox', ['install-stop']).then(function() {
				self.toast('已取消安装', 'warn');
				self.refresh();
			}).catch(function(e) {
				self.toast('取消失败：' + String(e && e.message ? e.message : e), 'err');
			});
		}, '继续安装');
	},

	setPassword: function() {
		var self = this;
		var info = this.state.info;
		if (!info.installed) { this.toast('请先安装系统', 'warn'); return; }
		var pw = this.el.pwInput.value || '';
		if (pw.length < 4 || pw.length > 64) { this.toast('密码长度需为 4–64 位', 'warn'); return; }
		if (pw.indexOf(':') >= 0) { this.toast('密码不能包含冒号', 'warn'); return; }
		this.el.btnPasswd.disabled = true;
		fs.exec('/usr/sbin/linuxbox', ['passwd', pw]).then(function(res) {
			if (res && res.code === 0) {
				self.el.pwInput.value = '';
				self.updateStrength('');
				self.toast('root 密码已更新' + (info.ip ? '，可用 ssh root@' + info.ip + ' 登录' : ''), 'ok', 4500);
			} else {
				var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
				self.toast('修改失败：' + (e || '未知错误'), 'err', 5000);
			}
			self.el.btnPasswd.disabled = false;
			self.refresh();
		}).catch(function(e) {
			self.el.btnPasswd.disabled = false;
			self.toast('修改失败：' + String(e && e.message ? e.message : e), 'err', 5000);
		});
	},

	updateStrength: function(pw) {
		var score = 0;
		if (pw.length >= 4) score = 1;
		if (pw.length >= 8) score = 2;
		if (pw.length >= 10 && /[A-Za-z]/.test(pw) && /\d/.test(pw)) score = 3;
		if (pw.length >= 12 && /[A-Z]/.test(pw) && /[a-z]/.test(pw) && /\d/.test(pw) && /[^A-Za-z0-9]/.test(pw)) score = 4;
		if (!pw) score = 0;
		var segs = this.el.pwStrength.querySelectorAll('i');
		for (var i = 0; i < segs.length; i++) {
			segs[i].className = '';
			if (i < score) segs[i].className = 'on s' + score;
		}
		var txt = ['', '弱', '一般', '较强', '很强'][score];
		this.el.pwStrengthTxt.textContent = pw ? ('强度：' + txt) : '4–64 位，建议字母 + 数字 + 符号组合';
	},

	/* ---------- 剪贴板 / 提示 / 弹窗 ---------- */
	copyText: function(text) {
		if (navigator.clipboard && window.isSecureContext) {
			return navigator.clipboard.writeText(text).then(function() { return true; }).catch(function() { return false; });
		}
		try {
			var ta = document.createElement('textarea');
			ta.value = text;
			ta.style.position = 'fixed';
			ta.style.left = '-9999px';
			document.body.appendChild(ta);
			ta.select();
			var ok = document.execCommand('copy');
			document.body.removeChild(ta);
			return Promise.resolve(!!ok);
		} catch (e) {
			return Promise.resolve(false);
		}
	},

	toast: function(text, type, ms) {
		var el = this.el && this.el.toast;
		if (!el) return;
		el.textContent = text;
		el.className = 'lbx-toast lbx-show ' + (type ? 'lbx-toast-' + type : '');
		var self = this;
		if (this.state.toastTimer) clearTimeout(this.state.toastTimer);
		this.state.toastTimer = setTimeout(function() {
			if (el) el.className = 'lbx-toast';
		}, ms || 3000);
	},

	openModal: function(opt) {
		var self = this;
		var modal = this.el.modal;
		if (!modal) return;
		while (modal.firstChild) modal.removeChild(modal.firstChild);
		var okBtn = E('button', { 'class': 'lbx-btn ' + (opt.tone === 'danger' ? 'lbx-btn-danger' : 'lbx-btn-primary'), type: 'button' }, opt.okText || '确认');
		var cancelBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button' }, opt.cancelText || '取消');
		var close = function() {
			modal.classList.remove('lbx-modal-show');
			setTimeout(function() { if (modal) modal.style.display = 'none'; }, 180);
			self.state.modal = null;
		};
		cancelBtn.addEventListener('click', close);
		okBtn.addEventListener('click', function() {
			close();
			if (opt.onOk) setTimeout(opt.onOk, 60);
		});
		var card = E('div', { 'class': 'lbx-modal-card lbx-tone-' + (opt.tone || 'primary') }, [
			E('div', { 'class': 'lbx-modal-head' }, [
				E('div', { 'class': 'lbx-modal-title' }, opt.title || '确认操作'),
				E('button', { 'class': 'lbx-modal-x', type: 'button', title: '关闭' }, '×')
			]),
			E('div', { 'class': 'lbx-modal-body' }, opt.body || []),
			E('div', { 'class': 'lbx-modal-foot' }, [ cancelBtn, okBtn ])
		]);
		card.querySelector('.lbx-modal-x').addEventListener('click', close);
		modal.appendChild(card);
		modal.style.display = 'flex';
		requestAnimationFrame(function() { modal.classList.add('lbx-modal-show'); });
		this.state.modal = { close: close };
	},

	modalConfirm: function(title, text, okText, tone, onOk, cancelText) {
		var body = [
			E('div', { 'class': 'lbx-mtext' }, text),
			E('div', { 'class': 'lbx-mhint' }, '点击确认后立即执行。')
		];
		this.openModal({ title: title, tone: tone, body: body, okText: okText, cancelText: cancelText, onOk: onOk });
	},

	/* ---------- 样式 ---------- */
	css: function() {
		return `
#lbx-root {
	--lbx-card: var(--mf-card, var(--background-color-high, #ffffff));
	--lbx-subtle: var(--mf-card-subtle, var(--background-color-medium, #f6f8fa));
	--lbx-ink: var(--mf-ink, var(--text-color-high, #1f2328));
	--lbx-muted: var(--mf-muted, var(--text-color-medium, #6e7781));
	--lbx-border: var(--mf-border, var(--border-color-medium, #e6eaf0));
	--lbx-accent: var(--mf-accent, #18a3ba);
	--lbx-ok: var(--mf-ok-fg, #1d8f4c);
	--lbx-ok-bg: var(--mf-ok-bg, #e7f8ee);
	--lbx-warn: var(--mf-warn-fg, #9a6700);
	--lbx-warn-bg: var(--mf-warn-bg, #fff5d6);
	--lbx-danger: var(--mf-danger-fg, #cf222e);
	--lbx-danger-bg: var(--mf-danger-bg, #ffebec);
	--lbx-shadow: var(--mf-shadow, 0 10px 30px rgba(15, 23, 42, 0.06));
	display: flex;
	flex-direction: column;
	gap: 16px;
	max-width: 1240px;
	margin: 0 auto;
	padding: 6px 2px 34px;
	color: var(--lbx-ink);
	font-family: inherit;
	-webkit-font-smoothing: antialiased;
}
#lbx-root, #lbx-root * { box-sizing: border-box; }
#lbx-root button { font-family: inherit; cursor: pointer; }
#lbx-root button:disabled { cursor: not-allowed; }
#lbx-root .lbx-muted { color: var(--lbx-muted); font-size: 13px; line-height: 1.6; }
#lbx-root .lbx-hint { color: var(--lbx-muted); font-size: 12px; line-height: 1.55; }
#lbx-root .lbx-h2 { display: flex; align-items: center; font-size: 17px; font-weight: 800; letter-spacing: .2px; }
#lbx-root .lbx-h2-bar { display: inline-block; width: 4px; height: 16px; border-radius: 4px; background: var(--lbx-accent); margin-right: 9px; }

/* ---------- Hero ---------- */
#lbx-root .lbx-hero {
	position: relative; overflow: hidden; border-radius: 24px;
	padding: 25px 27px 21px;
	background: var(--lbx-card);
	color: var(--lbx-ink);
	border: 1px solid rgba(24, 163, 186, .2);
	box-shadow: 0 18px 44px -26px rgba(24, 163, 186, .45), var(--lbx-shadow);
	isolation: isolate;
}
#lbx-root .lbx-hero-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
#lbx-root .lbx-brand { display: flex; align-items: center; gap: 13px; }
#lbx-root .lbx-brand-icon { width: 46px; height: 46px; border-radius: 14px; box-shadow: 0 8px 20px rgba(24, 163, 186, .28); flex: 0 0 auto; }
#lbx-root .lbx-brand-icon svg { display: block; }
#lbx-root .lbx-brand-name { font-size: 22px; font-weight: 800; letter-spacing: .4px; display: flex; align-items: center; gap: 8px; }
#lbx-root .lbx-brand-ver { font-size: 11px; font-weight: 700; padding: 2px 8px; border-radius: 999px; background: rgba(24, 163, 186, .1); border: 1px solid rgba(24, 163, 186, .25); color: #117a8c; letter-spacing: .5px; }
#lbx-root .lbx-brand-sub { font-size: 12.5px; color: var(--lbx-muted); margin-top: 3px; letter-spacing: .3px; }
#lbx-root .lbx-hero-badges { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
#lbx-root .lbx-badge { display: inline-flex; align-items: center; gap: 6px; padding: 6px 13px; border-radius: 999px; font-size: 12.5px; font-weight: 700; background: rgba(255, 255, 255, .75); border: 1px solid rgba(24, 163, 186, .22); color: var(--lbx-ink); backdrop-filter: blur(6px); white-space: nowrap; }
#lbx-root .lbx-badge.lbx-ok { background: var(--lbx-ok-bg); border-color: rgba(29, 143, 76, .3); color: var(--lbx-ok); animation: lbxPulseSoft 2.4s ease-in-out infinite; }
#lbx-root .lbx-badge.lbx-warnbadge { background: var(--lbx-warn-bg); border-color: rgba(180, 116, 0, .28); color: var(--lbx-warn); }
#lbx-root .lbx-badge.lbx-off { background: var(--lbx-subtle); border-color: var(--lbx-border); color: var(--lbx-muted); }
#lbx-root .lbx-badge-plain { font-weight: 600; color: var(--lbx-muted); }
#lbx-root .lbx-badge-src { text-decoration: none; color: var(--lbx-accent); border-color: rgba(24, 163, 186, .35); cursor: pointer; transition: background .18s, border-color .18s; }
#lbx-root .lbx-badge-src:hover { background: rgba(24, 163, 186, .12); border-color: rgba(24, 163, 186, .55); }
#lbx-root .lbx-src-link { color: var(--lbx-accent); text-decoration: none; font-weight: 600; }
#lbx-root .lbx-src-link:hover { text-decoration: underline; }
@keyframes lbxPulseSoft { 0%,100% { box-shadow: 0 0 0 0 rgba(82,220,139,.0); } 50% { box-shadow: 0 0 0 5px rgba(82,220,139,.08); } }

#lbx-root .lbx-hero-installed { padding-top: 20px; }
#lbx-root .lbx-hero-ip-label { font-size: 12px; letter-spacing: 1.6px; color: #117a8c; text-transform: uppercase; display: flex; align-items: center; gap: 7px; }
#lbx-root .lbx-pulse-dot { width: 8px; height: 8px; border-radius: 50%; background: #1d8f4c; box-shadow: 0 0 0 0 rgba(29,143,76,.55); animation: lbxPing 1.8s ease-out infinite; display: inline-block; }
@keyframes lbxPing { 0% { box-shadow: 0 0 0 0 rgba(29,143,76,.55); } 100% { box-shadow: 0 0 0 12px rgba(29,143,76,0); } }
#lbx-root .lbx-ip {
	font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace;
	font-size: clamp(34px, 5vw, 56px); font-weight: 800; line-height: 1.15; letter-spacing: 1.5px;
	margin: 6px 0 4px;
	color: var(--lbx-ink);
	word-break: break-all;
}
#lbx-root .lbx-ip-sub { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; font-size: 13.5px; color: var(--lbx-muted); }
#lbx-root .lbx-ip-sub b { font-family: ui-monospace, Menlo, Consolas, monospace; color: var(--lbx-ink); font-weight: 600; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); padding: 2px 9px; border-radius: 8px; }
#lbx-root .lbx-ip-sub span { display: inline-flex; align-items: center; gap: 5px; }
#lbx-root .lbx-ssh-ok { color: var(--lbx-ok); }
#lbx-root .lbx-ssh-bad { color: var(--lbx-danger); }
#lbx-root .lbx-hero-actions { margin-top: 14px; display: flex; gap: 10px; flex-wrap: wrap; }
#lbx-root .lbx-copy { display: inline-flex; align-items: center; gap: 8px; padding: 8px 15px; border-radius: 11px; border: 1px solid rgba(24, 163, 186, .3); background: rgba(255, 255, 255, .78); color: var(--lbx-ink); font-size: 13px; font-weight: 600; transition: all .2s; backdrop-filter: blur(6px); }
#lbx-root .lbx-copy:hover { background: #ffffff; transform: translateY(-1px); }
#lbx-root .lbx-copy-ico { width: 13px; height: 13px; display: inline-block; border: 1.5px solid #117a8c; border-radius: 3px; position: relative; }
#lbx-root .lbx-copy-ico::after { content: ''; position: absolute; left: 2px; top: -4px; width: 11px; height: 13px; border: 1.5px solid rgba(17, 122, 140, .4); border-radius: 3px; z-index: -1; }

#lbx-root .lbx-hero-empty { padding-top: 18px; max-width: 700px; }
#lbx-root .lbx-hero-empty-title { font-size: 30px; font-weight: 800; letter-spacing: .5px; }
#lbx-root .lbx-hero-empty-sub { margin-top: 6px; font-size: 14px; color: var(--lbx-muted); line-height: 1.7; }
#lbx-root .lbx-hero-chips { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 14px; }
#lbx-root .lbx-hero-chips span { font-size: 12px; padding: 5px 11px; border-radius: 999px; background: rgba(255, 255, 255, .72); border: 1px solid var(--lbx-border); color: var(--lbx-muted); }

#lbx-root .lbx-hero-strip { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--lbx-border); }
#lbx-root .lbx-strip-cell { display: flex; flex-direction: column; gap: 3px; min-width: 0; }
#lbx-root .lbx-strip-cell span { font-size: 11.5px; color: var(--lbx-muted); letter-spacing: .5px; }
#lbx-root .lbx-strip-cell b { font-size: 14px; color: var(--lbx-ink); font-weight: 700; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }

/* ---------- 章节标题 / 卡片 ---------- */
#lbx-root .lbx-section-title { display: flex; align-items: baseline; gap: 10px; margin: 0 4px; font-size: 15px; font-weight: 800; letter-spacing: .3px; }
#lbx-root .lbx-section-title small { font-size: 10.5px; font-weight: 600; letter-spacing: 1.3px; color: var(--lbx-muted); opacity: .8; }
#lbx-root .lbx-card { background: var(--lbx-card); border: 1px solid var(--lbx-border); border-radius: 20px; padding: 20px 22px; box-shadow: var(--lbx-shadow); transition: transform .25s ease, box-shadow .25s ease; }
#lbx-root .lbx-card:hover { box-shadow: 0 16px 40px rgba(15, 23, 42, .1); }
#lbx-root .lbx-sec-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; margin-bottom: 14px; flex-wrap: wrap; }
#lbx-root .lbx-label { font-size: 12px; font-weight: 700; color: var(--lbx-muted); letter-spacing: .6px; margin-bottom: 8px; }

/* ---------- 仪表盘 ---------- */
#lbx-root .lbx-tiles { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
#lbx-root .lbx-tile { background: var(--lbx-card); border: 1px solid var(--lbx-border); border-radius: 18px; padding: 15px 16px 12px; box-shadow: var(--lbx-shadow); position: relative; overflow: hidden; transition: transform .25s ease, box-shadow .25s ease; }
#lbx-root .lbx-tile::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 3px; background: var(--lbx-accent); opacity: .85; }
#lbx-root .lbx-tile:hover { transform: translateY(-3px); box-shadow: 0 18px 36px rgba(15, 23, 42, .11); }
#lbx-root .lbx-tile-head { display: flex; align-items: center; gap: 8px; margin-bottom: 10px; }
#lbx-root .lbx-tile-ico { width: 28px; height: 28px; border-radius: 9px; background: var(--lbx-accent); color: #fff; display: inline-flex; align-items: center; justify-content: center; box-shadow: 0 6px 14px rgba(24, 163, 186, .28); }
#lbx-root .lbx-tile-ico svg { width: 16px; height: 16px; }
#lbx-root .lbx-tile-title { font-size: 13px; font-weight: 700; color: var(--lbx-ink); letter-spacing: .3px; }
#lbx-root .lbx-tile-body { display: flex; align-items: center; gap: 14px; min-height: 106px; }
#lbx-root .lbx-tile-foot { margin-top: 9px; padding-top: 8px; border-top: 1px dashed var(--lbx-border); font-size: 11.5px; color: var(--lbx-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-ringbox { position: relative; width: 106px; height: 106px; flex: 0 0 auto; }
#lbx-root .lbx-ringwrap { width: 106px; height: 106px; }
#lbx-root .lbx-ring { width: 100%; height: 100%; display: block; overflow: visible; }
#lbx-root .lbx-ring-bg { fill: none; stroke: currentColor; stroke-opacity: .1; stroke-width: 11; }
#lbx-root .lbx-ring-fg { fill: none; stroke-width: 11; stroke-linecap: round; stroke-dasharray: 301.59; stroke-dashoffset: 301.59; transition: stroke-dashoffset 1s cubic-bezier(.22, 1, .36, 1); }
#lbx-root .lbx-ringcenter { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; pointer-events: none; }
#lbx-root .lbx-ringcenter b { font-size: 22px; font-weight: 800; line-height: 1; color: var(--lbx-ink); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-ringcenter small { font-size: 10.5px; color: var(--lbx-muted); margin-top: 4px; letter-spacing: .5px; }
#lbx-root .lbx-tile-info { min-width: 0; flex: 1 1 auto; }
#lbx-root .lbx-tile-big { font-size: 21px; font-weight: 800; color: var(--lbx-ink); line-height: 1.2; font-variant-numeric: tabular-nums; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-tile-big.lbx-small { font-size: 14.5px; white-space: normal; line-height: 1.35;
	display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
#lbx-root .lbx-tile-cap { font-size: 11.5px; color: var(--lbx-muted); margin-top: 3px; }
#lbx-root .lbx-minibar { margin-top: 9px; height: 6px; border-radius: 999px; background: rgba(127, 127, 127, .14); overflow: hidden; }
#lbx-root .lbx-minibar i { display: block; height: 100%; width: 0; border-radius: 999px; background: var(--lbx-accent); transition: width .9s cubic-bezier(.22, 1, .36, 1); }
#lbx-root .lbx-minibar.lbx-mem i { background: #5a6570; }
#lbx-root .lbx-minibar.lbx-root i { background: #e67e22; }
#lbx-root .lbx-cpu-wrap { width: 100%; display: flex; flex-direction: column; gap: 4px; }
#lbx-root .lbx-cpu-num { display: flex; align-items: baseline; gap: 2px; }
#lbx-root .lbx-cpu-num b { font-size: 27px; font-weight: 800; color: var(--lbx-ink); line-height: 1; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-cpu-num small { font-size: 12px; color: var(--lbx-muted); font-weight: 700; }
#lbx-root .lbx-spark { width: 100%; height: 64px; }
#lbx-root .lbx-spark svg { width: 100%; height: 100%; display: block; color: var(--lbx-ink); }

/* ---------- 安装/切换 ---------- */
#lbx-root .lbx-os-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 16px; }
#lbx-root .lbx-os {
	position: relative; overflow: hidden; text-align: left; display: flex; flex-direction: column; gap: 9px;
	padding: 15px 15px 12px; border-radius: 16px; border: 2px solid var(--lbx-border); background: var(--lbx-card);
	color: var(--lbx-ink); transition: all .22s ease; isolation: isolate;
}
#lbx-root .lbx-os:not(.lbx-os-more):hover { transform: translateY(-3px); border-color: rgba(24, 163, 186, .55); box-shadow: 0 14px 28px rgba(24, 163, 186, .16); }
#lbx-root .lbx-os.lbx-active { border-color: var(--lbx-accent); background: var(--lbx-card); box-shadow: 0 12px 28px rgba(24, 163, 186, .22); }
#lbx-root .lbx-os:disabled { opacity: .62; transform: none; }
#lbx-root .lbx-os-top { display: flex; align-items: center; gap: 11px; }
#lbx-root .lbx-os-icon { width: 54px; height: 54px; flex: 0 0 auto; display: inline-flex; align-items: center; justify-content: center; filter: drop-shadow(0 8px 14px rgba(0,0,0,.18)); }
#lbx-root .lbx-os-icon svg { display: block; border-radius: 15px; }
#lbx-root .lbx-os-icon.lbx-soon { border-radius: 15px; border: 2px dashed var(--lbx-border); color: var(--lbx-muted); font-size: 26px; font-weight: 300; }
#lbx-root .lbx-os-name { display: flex; flex-direction: column; min-width: 0; flex: 1 1 auto; }
#lbx-root .lbx-os-name b { font-size: 18px; font-weight: 800; line-height: 1.25; }
#lbx-root .lbx-os-name small { font-size: 11.5px; color: var(--lbx-muted); margin-top: 2px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-os-check { width: 24px; height: 24px; border-radius: 50%; border: 2px solid var(--lbx-border); display: inline-flex; align-items: center; justify-content: center; font-size: 13px; font-weight: 800; color: #fff; flex: 0 0 auto; transition: all .2s; }
#lbx-root .lbx-os.lbx-active .lbx-os-check { background: var(--lbx-accent); border-color: transparent; }
#lbx-root .lbx-os-desc { font-size: 12.3px; color: var(--lbx-muted); line-height: 1.6; min-height: 40px; }
#lbx-root .lbx-os-tags { display: flex; flex-wrap: wrap; gap: 5px; }
#lbx-root .lbx-os-tags i { font-style: normal; font-size: 10.5px; font-weight: 700; letter-spacing: .3px; padding: 2px 8px; border-radius: 999px; background: var(--lbx-subtle); color: var(--lbx-muted); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-os-foot { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: auto; padding-top: 8px; border-top: 1px dashed var(--lbx-border); font-size: 11.5px; color: var(--lbx-muted); }
#lbx-root .lbx-os-arrow { font-weight: 700; color: var(--lbx-accent); white-space: nowrap; }
#lbx-root .lbx-os-more { border-style: dashed; background: transparent; box-shadow: none; opacity: .78; cursor: default; }
#lbx-root .lbx-os-more .lbx-os-desc { min-height: 40px; }

#lbx-root .lbx-ver-row { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
#lbx-root .lbx-ver {
	display: flex; align-items: center; justify-content: space-between; gap: 10px; text-align: left;
	padding: 11px 14px; border-radius: 13px; border: 2px solid var(--lbx-border); background: var(--lbx-card); color: var(--lbx-ink);
	transition: all .2s ease; flex-wrap: wrap;
}
#lbx-root .lbx-ver:hover { border-color: rgba(24, 163, 186, .5); }
#lbx-root .lbx-ver.lbx-active { border-color: var(--lbx-accent); background: var(--lbx-card); box-shadow: 0 8px 20px rgba(24, 163, 186, .18); }
#lbx-root .lbx-ver:disabled { opacity: .6; }
#lbx-root .lbx-ver-main { display: flex; flex-direction: column; min-width: 0; }
#lbx-root .lbx-ver-main b { font-size: 14.5px; font-weight: 800; }
#lbx-root .lbx-ver-main small { font-size: 11.5px; color: var(--lbx-muted); margin-top: 2px; }
#lbx-root .lbx-ver-meta { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; justify-content: flex-end; font-size: 11px; color: var(--lbx-muted); }
#lbx-root .lbx-ver-meta i { font-style: normal; font-weight: 700; padding: 2px 7px; border-radius: 999px; background: rgba(24, 163, 186, .12); color: var(--lbx-accent); }
#lbx-root .lbx-ver-meta em { font-style: normal; font-weight: 700; padding: 2px 7px; border-radius: 999px; background: var(--lbx-ok-bg); color: var(--lbx-ok); }
#lbx-root .lbx-ver-meta span { white-space: nowrap; }

#lbx-root .lbx-sel-summary { display: flex; flex-wrap: wrap; align-items: center; gap: 7px 14px; margin-top: 13px; padding: 10px 13px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12.5px; color: var(--lbx-muted); }
#lbx-root .lbx-sel-summary .lbx-sum-sys { font-weight: 800; color: var(--lbx-ink); font-size: 13.5px; }
#lbx-root .lbx-install-note { display: flex; gap: 8px; align-items: flex-start; margin-top: 10px; padding: 10px 12px; border-radius: 12px; font-size: 12.5px; line-height: 1.6; background: rgba(24, 163, 186, .08); color: var(--lbx-ink); border: 1px solid rgba(24, 163, 186, .18); }
#lbx-root .lbx-install-note.lbx-warn { background: var(--lbx-warn-bg); border-color: rgba(180, 116, 0, .25); color: var(--lbx-warn); }
#lbx-root .lbx-note-ico { flex: 0 0 auto; font-weight: 800; }

#lbx-root .lbx-install-row { display: flex; align-items: flex-end; gap: 15px; margin-top: 15px; flex-wrap: wrap; }
#lbx-root .lbx-field { display: flex; flex-direction: column; min-width: 0; }
#lbx-root .lbx-field-pw { flex: 1 1 300px; }
#lbx-root .lbx-install-btns { display: flex; gap: 10px; align-items: center; flex: 0 0 auto; padding-bottom: 0; }

/* ---------- 安装硬盘下拉 ---------- */
#lbx-root .lbx-disk-box { margin-top: 16px; }
#lbx-root .lbx-select-wrap { position: relative; display: flex; align-items: center; }
#lbx-root .lbx-select {
	width: 100%; height: auto; min-height: 44px; padding: 11px 40px 11px 13px; border-radius: 13px; border: 1.5px solid var(--lbx-border);
	background: var(--lbx-subtle); color: var(--lbx-ink); font-size: 13.5px; font-weight: 600; line-height: 1.4;
	outline: none; appearance: none; -webkit-appearance: none; -moz-appearance: none; cursor: pointer;
	transition: border-color .2s, box-shadow .2s, background .2s; text-overflow: ellipsis; font-family: inherit;
}
#lbx-root .lbx-select:hover:not(:disabled) { border-color: rgba(24, 163, 186, .5); }
#lbx-root .lbx-select:focus { border-color: var(--lbx-accent); box-shadow: 0 0 0 3px rgba(24, 163, 186, .16); background: var(--lbx-card); }
#lbx-root .lbx-select:disabled { opacity: .55; cursor: not-allowed; }
#lbx-root .lbx-select option { background: var(--lbx-card); color: var(--lbx-ink); }
#lbx-root .lbx-select-arrow { position: absolute; right: 14px; top: 50%; transform: translateY(-50%); pointer-events: none; color: var(--lbx-muted); font-size: 12px; line-height: 1; }
#lbx-root .lbx-disk-info { display: flex; flex-wrap: wrap; align-items: center; gap: 5px 14px; margin-top: 8px; padding: 9px 12px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12px; line-height: 1.5; color: var(--lbx-muted); }
#lbx-root .lbx-disk-info b { color: var(--lbx-ink); font-weight: 700; }
#lbx-root .lbx-disk-info .lbx-disk-path { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; word-break: break-all; }
#lbx-root .lbx-disk-info .lbx-disk-warn { color: var(--lbx-warn); font-weight: 700; }

#lbx-root .lbx-input { width: 100%; height: auto; min-height: 42px; padding: 10px 12px; border-radius: 12px; border: 1.5px solid var(--lbx-border); background: var(--lbx-subtle); color: var(--lbx-ink); font-size: 13.5px; line-height: 1.4; outline: none; transition: border-color .2s, box-shadow .2s; }
#lbx-root .lbx-input::placeholder { color: var(--lbx-muted); opacity: .75; }
#lbx-root .lbx-input:focus { border-color: var(--lbx-accent); box-shadow: 0 0 0 3px rgba(24, 163, 186, .16); background: var(--lbx-card); }
#lbx-root .lbx-input:disabled { opacity: .55; }
#lbx-root .lbx-pw-wrap { position: relative; display: flex; align-items: center; }
#lbx-root .lbx-pw-wrap .lbx-input { padding-right: 42px; }
#lbx-root .lbx-eye { position: absolute; right: 6px; top: 50%; transform: translateY(-50%); width: 32px; height: 32px; border: 0; border-radius: 9px; background: transparent; font-size: 15px; line-height: 1; opacity: .72; transition: background .2s, opacity .2s; }
#lbx-root .lbx-eye:hover { background: rgba(127, 127, 127, .12); opacity: 1; }
#lbx-root .lbx-eye:disabled { opacity: .3; }

#lbx-root .lbx-btn { display: inline-flex; align-items: center; justify-content: center; gap: 7px; padding: 9px 15px; border-radius: 11px; border: 1.5px solid var(--lbx-border); background: var(--lbx-card); color: var(--lbx-ink); font-size: 13px; font-weight: 700; transition: all .2s ease; white-space: nowrap; }
#lbx-root .lbx-btn:hover:not(:disabled) { border-color: rgba(24, 163, 186, .55); transform: translateY(-1px); box-shadow: 0 8px 18px rgba(15, 23, 42, .08); }
#lbx-root .lbx-btn:active:not(:disabled) { transform: translateY(0); }
#lbx-root .lbx-btn:disabled { opacity: .48; box-shadow: none; transform: none; }
#lbx-root .lbx-btn-primary { border-color: transparent; color: #fff; background: var(--lbx-accent); box-shadow: 0 10px 24px rgba(24, 163, 186, .3); }
#lbx-root .lbx-btn-primary:hover:not(:disabled) { filter: brightness(1.06) saturate(1.05); box-shadow: 0 14px 30px rgba(24, 163, 186, .42); border-color: transparent; }
#lbx-root .lbx-btn-lg { padding: 13px 24px; border-radius: 14px; font-size: 14.5px; letter-spacing: .3px; }
#lbx-root .lbx-btn-ghost { background: transparent; }
#lbx-root .lbx-btn-danger { border-color: transparent; color: #fff; background: #d93036; box-shadow: 0 10px 24px rgba(217, 48, 54, .28); }
#lbx-root .lbx-btn-danger-ghost { color: var(--lbx-danger); border-color: rgba(217, 48, 54, .35); background: var(--lbx-danger-bg); }
#lbx-root .lbx-btn-danger-ghost:hover:not(:disabled) { border-color: var(--lbx-danger); box-shadow: 0 8px 18px rgba(217, 48, 54, .16); }

/* ---------- 任务进度 ---------- */
#lbx-root .lbx-job { border-radius: 18px; padding: 16px 18px 14px; background: var(--lbx-card); color: var(--lbx-ink); border: 1px solid var(--lbx-border); box-shadow: var(--lbx-shadow); position: relative; overflow: hidden; }
#lbx-root .lbx-job::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 2px; background: var(--lbx-accent); }
#lbx-root .lbx-job-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; }
#lbx-root .lbx-job-titlewrap { display: flex; align-items: center; gap: 11px; min-width: 0; }
#lbx-root .lbx-job-title { font-size: 15.5px; font-weight: 800; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-job-msg { font-size: 12px; color: var(--lbx-muted); margin-top: 3px; word-break: break-word; }
#lbx-root .lbx-job-pct { display: flex; align-items: baseline; gap: 2px; flex: 0 0 auto; }
#lbx-root .lbx-job-pct b { font-size: 30px; font-weight: 800; line-height: 1; color: var(--lbx-accent); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-job-pct small { font-size: 12px; color: var(--lbx-muted); font-weight: 700; }
#lbx-root .lbx-spinner { width: 20px; height: 20px; border-radius: 50%; border: 2.5px solid rgba(24, 163, 186, .2); border-top-color: #18a3ba; animation: lbxSpin .85s linear infinite; flex: 0 0 auto; }
@keyframes lbxSpin { to { transform: rotate(360deg); } }
#lbx-root .lbx-job-ok .lbx-job-title { color: var(--lbx-ok); }
#lbx-root .lbx-job-fail .lbx-job-title { color: var(--lbx-danger); }
#lbx-root .lbx-job-bar { height: 9px; border-radius: 999px; background: rgba(110, 119, 129, .16); overflow: hidden; margin: 13px 0 12px; }
#lbx-root .lbx-job-bar i { display: block; height: 100%; width: 0; border-radius: 999px; background: var(--lbx-accent); transition: width .7s cubic-bezier(.22, 1, .36, 1); }
#lbx-root .lbx-job-bar i.lbx-fill-ok { background: var(--lbx-ok); animation: none; }
#lbx-root .lbx-job-bar i.lbx-fill-fail { background: #d93036; animation: none; }
#lbx-root .lbx-steps { display: flex; flex-wrap: wrap; gap: 6px 8px; margin-bottom: 12px; }
#lbx-root .lbx-step { display: inline-flex; align-items: center; gap: 6px; font-size: 11.5px; padding: 4px 10px; border-radius: 999px; background: var(--lbx-subtle); color: var(--lbx-muted); border: 1px solid var(--lbx-border); transition: all .3s; }
#lbx-root .lbx-step i { width: 6px; height: 6px; border-radius: 50%; background: #b8c2cc; display: inline-block; transition: all .3s; }
#lbx-root .lbx-step.lbx-step-active { color: #117a8c; background: rgba(24, 163, 186, .12); border-color: rgba(24, 163, 186, .45); }
#lbx-root .lbx-step.lbx-step-active i { background: #18a3ba; box-shadow: 0 0 0 3px rgba(24, 163, 186, .2); animation: lbxPingSm 1.4s infinite; }
#lbx-root .lbx-step.lbx-step-done { color: var(--lbx-ok); background: rgba(29, 143, 76, .08); border-color: rgba(29, 143, 76, .25); }
#lbx-root .lbx-step.lbx-step-done i { background: var(--lbx-ok); }
@keyframes lbxPingSm { 0% { box-shadow: 0 0 0 0 rgba(24,163,186,.35); } 100% { box-shadow: 0 0 0 6px rgba(24,163,186,0); } }
#lbx-root .lbx-term { border-radius: 12px; overflow: hidden; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-term-bar { display: flex; align-items: center; gap: 5px; padding: 7px 10px; background: #eef2f5; border-bottom: 1px solid var(--lbx-border); font-size: 10.5px; color: var(--lbx-muted); font-family: ui-monospace, Menlo, Consolas, monospace; }
#lbx-root .lbx-term-bar i { width: 9px; height: 9px; border-radius: 50%; display: inline-block; }
#lbx-root .lbx-term-bar i.r { background: #e06066; } #lbx-root .lbx-term-bar i.y { background: #dba21f; } #lbx-root .lbx-term-bar i.g { background: #1d8f4c; }
#lbx-root .lbx-term-bar span { margin-left: 6px; }
#lbx-root .lbx-term-log { margin: 0; padding: 10px 12px; max-height: 190px; overflow: auto; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; line-height: 1.65; color: #2f3f45; white-space: pre-wrap; word-break: break-word; }
#lbx-root .lbx-term-log::-webkit-scrollbar { width: 8px; }
#lbx-root .lbx-term-log::-webkit-scrollbar-thumb { background: #c9d2da; border-radius: 8px; }
#lbx-root .lbx-job-actions { display: flex; align-items: center; gap: 12px; margin-top: 11px; flex-wrap: wrap; }
#lbx-root .lbx-job-actions .lbx-hint { color: var(--lbx-muted); }
#lbx-root .lbx-job-actions .lbx-btn-danger-ghost { background: var(--lbx-danger-bg); border-color: rgba(217, 48, 54, .3); color: var(--lbx-danger); }
#lbx-root .lbx-job-ok .lbx-job-actions .lbx-btn-danger-ghost, #lbx-root .lbx-job-fail .lbx-job-actions .lbx-btn-danger-ghost { display: none; }

/* ---------- 底部两栏 ---------- */
#lbx-root .lbx-bottom-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; align-items: start; }
#lbx-root .lbx-bottom-grid .lbx-card { height: 100%; }
#lbx-root .lbx-pill { display: inline-flex; align-items: center; font-size: 11.5px; font-weight: 700; padding: 4px 10px; border-radius: 999px; background: var(--lbx-subtle); color: var(--lbx-muted); border: 1px solid var(--lbx-border); white-space: nowrap; }
#lbx-root .lbx-pill-ok { background: var(--lbx-ok-bg); color: var(--lbx-ok); border-color: transparent; }
#lbx-root .lbx-pill-off { opacity: .7; }
#lbx-root .lbx-strength-row { display: flex; align-items: center; gap: 10px; margin-top: 8px; }
#lbx-root .lbx-strength { display: flex; gap: 4px; flex: 0 0 auto; }
#lbx-root .lbx-strength i { width: 34px; height: 4px; border-radius: 4px; background: rgba(127, 127, 127, .18); display: block; transition: background .25s; }
#lbx-root .lbx-strength i.on.s1 { background: #d93036; }
#lbx-root .lbx-strength i.on.s2 { background: #e67e22; }
#lbx-root .lbx-strength i.on.s3 { background: #18a3ba; }
#lbx-root .lbx-strength i.on.s4 { background: #1d8f4c; }
#lbx-root .lbx-row-btns { display: flex; gap: 10px; margin-top: 11px; }
#lbx-root .lbx-ctl-btns { display: flex; flex-wrap: wrap; gap: 8px; }
#lbx-root .lbx-kv { display: flex; flex-direction: column; gap: 8px; margin-top: 14px; }
#lbx-root .lbx-kv > div { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 8px 11px; border-radius: 10px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12.5px; }
#lbx-root .lbx-kv span { color: var(--lbx-muted); flex: 0 0 auto; }
#lbx-root .lbx-code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; color: var(--lbx-ink); font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-danger-zone { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-top: 14px; padding-top: 13px; border-top: 1px dashed var(--lbx-border); flex-wrap: wrap; }
#lbx-root .lbx-foot { display: flex; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 0 4px; font-size: 11.5px; color: var(--lbx-muted); }

/* ---------- Toast / Modal ---------- */
#lbx-root .lbx-toast { position: fixed; right: 22px; bottom: 22px; z-index: 9999; max-width: min(460px, calc(100vw - 44px)); padding: 11px 16px; border-radius: 12px; background: #2c2f34; color: #f4f6f9; font-size: 13px; font-weight: 600; line-height: 1.5; box-shadow: 0 16px 40px rgba(20, 22, 25, .4); border: 1px solid rgba(255, 255, 255, .14); opacity: 0; transform: translateY(12px) scale(.97); pointer-events: none; transition: all .25s cubic-bezier(.22, 1, .36, 1); word-break: break-word; }
#lbx-root .lbx-toast.lbx-show { opacity: 1; transform: translateY(0) scale(1); }
#lbx-root .lbx-toast-ok { border-color: rgba(82, 220, 139, .55); }
#lbx-root .lbx-toast-err { border-color: rgba(255, 107, 114, .65); }
#lbx-root .lbx-toast-warn { border-color: rgba(245, 205, 100, .55); }
#lbx-root .lbx-modal { position: fixed; inset: 0; z-index: 9998; display: none; align-items: center; justify-content: center; padding: 20px; background: rgba(20, 22, 25, .55); backdrop-filter: blur(5px); opacity: 0; transition: opacity .2s; }
#lbx-root .lbx-modal.lbx-modal-show { opacity: 1; }
#lbx-root .lbx-modal-card { width: min(470px, 100%); max-height: 86vh; overflow: auto; background: var(--lbx-card); color: var(--lbx-ink); border: 1px solid var(--lbx-border); border-radius: 20px; padding: 20px 22px 18px; box-shadow: 0 30px 70px rgba(20, 22, 25, .35); transform: translateY(12px) scale(.97); transition: transform .25s cubic-bezier(.22, 1, .36, 1); position: relative; }
#lbx-root .lbx-modal-show .lbx-modal-card { transform: translateY(0) scale(1); }
#lbx-root .lbx-modal-card::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 3px; border-radius: 20px 20px 0 0; background: var(--lbx-accent); }
#lbx-root .lbx-tone-warn::before { background: #e67e22; }
#lbx-root .lbx-tone-danger::before { background: #d93036; }
#lbx-root .lbx-modal-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; margin-bottom: 13px; }
#lbx-root .lbx-modal-title { font-size: 17px; font-weight: 800; }
#lbx-root .lbx-modal-x { width: 30px; height: 30px; border: 0; border-radius: 9px; background: var(--lbx-subtle); color: var(--lbx-muted); font-size: 19px; line-height: 1; }
#lbx-root .lbx-mrow { display: flex; justify-content: space-between; gap: 14px; padding: 8px 0; border-bottom: 1px dashed var(--lbx-border); font-size: 13px; }
#lbx-root .lbx-mrow span { color: var(--lbx-muted); flex: 0 0 auto; }
#lbx-root .lbx-mrow b { text-align: right; word-break: break-word; }
#lbx-root .lbx-mwarn { margin-top: 11px; padding: 10px 12px; border-radius: 11px; background: var(--lbx-warn-bg); color: var(--lbx-warn); font-size: 12.5px; line-height: 1.6; font-weight: 600; }
#lbx-root .lbx-mhint { margin-top: 10px; font-size: 12px; color: var(--lbx-muted); line-height: 1.6; }
#lbx-root .lbx-mtext { font-size: 13.5px; line-height: 1.75; }
#lbx-root .lbx-modal-foot { display: flex; justify-content: flex-end; gap: 9px; margin-top: 16px; }

/* ---------- 深色模式（跟随 Maofan 主题 html[data-darkmode="true"]） ---------- */
html[data-darkmode="true"] #lbx-root .lbx-hero {
	background: #141619;
	color: #fff;
	border-color: rgba(60, 202, 224, .18);
	box-shadow: 0 24px 60px -20px rgba(13, 30, 36, .55);
}
html[data-darkmode="true"] #lbx-root .lbx-brand-icon { box-shadow: 0 8px 22px rgba(60, 202, 224, .32); }
html[data-darkmode="true"] #lbx-root .lbx-brand-ver { background: rgba(255,255,255,.14); border-color: rgba(255,255,255,.22); color: #d4f2f7; }
html[data-darkmode="true"] #lbx-root .lbx-brand-sub { color: rgba(224, 240, 244, .74); }
html[data-darkmode="true"] #lbx-root .lbx-badge { background: rgba(255,255,255,.12); border-color: rgba(255,255,255,.2); color: #fff; }
html[data-darkmode="true"] #lbx-root .lbx-badge.lbx-ok { background: rgba(82, 220, 139, .16); border-color: rgba(82, 220, 139, .45); color: #9ae8bb; }
html[data-darkmode="true"] #lbx-root .lbx-badge.lbx-warnbadge { background: rgba(245, 205, 100, .16); border-color: rgba(245, 205, 100, .45); color: #f5d98a; }
html[data-darkmode="true"] #lbx-root .lbx-badge.lbx-off { background: rgba(152, 162, 179, .16); border-color: rgba(152, 162, 179, .4); color: #c5ced4; }
html[data-darkmode="true"] #lbx-root .lbx-badge-plain { color: #d6edf2; }
html[data-darkmode="true"] #lbx-root .lbx-badge-src { color: #7fe0f0; border-color: rgba(127, 224, 240, .4); }
html[data-darkmode="true"] #lbx-root .lbx-badge-src:hover { background: rgba(127, 224, 240, .14); }
html[data-darkmode="true"] #lbx-root .lbx-src-link { color: #7fe0f0; }
html[data-darkmode="true"] #lbx-root .lbx-hero-ip-label { color: rgba(212, 242, 247, .82); }
html[data-darkmode="true"] #lbx-root .lbx-pulse-dot { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-ip { color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-ip-sub { color: rgba(224, 240, 244, .84); }
html[data-darkmode="true"] #lbx-root .lbx-ip-sub b { color: #fff; background: rgba(255,255,255,.1); border-color: rgba(255,255,255,.14); }
html[data-darkmode="true"] #lbx-root .lbx-ssh-ok { color: #8ce6b0; }
html[data-darkmode="true"] #lbx-root .lbx-ssh-bad { color: #ff9a9e; }
html[data-darkmode="true"] #lbx-root .lbx-copy { border-color: rgba(255,255,255,.22); background: rgba(255,255,255,.1); color: #fff; }
html[data-darkmode="true"] #lbx-root .lbx-copy:hover { background: rgba(255,255,255,.2); }
html[data-darkmode="true"] #lbx-root .lbx-copy-ico { border-color: #d4f2f7; }
html[data-darkmode="true"] #lbx-root .lbx-copy-ico::after { border-color: rgba(255,255,255,.55); }
html[data-darkmode="true"] #lbx-root .lbx-hero-empty-sub { color: rgba(224, 240, 244, .82); }
html[data-darkmode="true"] #lbx-root .lbx-hero-chips span { background: rgba(255,255,255,.09); border-color: rgba(255,255,255,.16); color: #d6edf2; }
html[data-darkmode="true"] #lbx-root .lbx-hero-strip { border-top-color: rgba(255,255,255,.13); }
html[data-darkmode="true"] #lbx-root .lbx-strip-cell span { color: rgba(203, 224, 230, .72); }
html[data-darkmode="true"] #lbx-root .lbx-strip-cell b { color: #fff; }
html[data-darkmode="true"] #lbx-root .lbx-select { background: #181b1f; color: #eef1f5; border-color: #2c313b; }
html[data-darkmode="true"] #lbx-root .lbx-select:focus { background: #1d2126; border-color: #3ccae0; box-shadow: 0 0 0 3px rgba(60, 202, 224, .18); }
html[data-darkmode="true"] #lbx-root .lbx-select option { background: #181b1f; color: #eef1f5; }
html[data-darkmode="true"] #lbx-root .lbx-disk-info { background: #181b1f; border-color: #2c313b; color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-disk-info b { color: #fff; }
html[data-darkmode="true"] #lbx-root .lbx-disk-info .lbx-disk-warn { color: #f5cd64; }

html[data-darkmode="true"] #lbx-root .lbx-job { background: #141619; color: #eef1f5; border-color: #2c313b; box-shadow: 0 18px 44px rgba(20, 22, 25, .3); }
html[data-darkmode="true"] #lbx-root .lbx-job-title { color: #fff; }
html[data-darkmode="true"] #lbx-root .lbx-job-msg { color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-job-pct b { color: #3ccae0; }
html[data-darkmode="true"] #lbx-root .lbx-job-pct small { color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-spinner { border-color: rgba(60, 202, 224, .22); border-top-color: #3ccae0; }
html[data-darkmode="true"] #lbx-root .lbx-job-ok .lbx-job-title { color: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-job-fail .lbx-job-title { color: #ff858b; }
html[data-darkmode="true"] #lbx-root .lbx-job-bar { background: rgba(152, 162, 179, .16); }
html[data-darkmode="true"] #lbx-root .lbx-job-bar i.lbx-fill-ok { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-job-bar i.lbx-fill-fail { background: #ff858b; }
html[data-darkmode="true"] #lbx-root .lbx-step { background: rgba(152, 162, 179, .1); color: #98a2b3; border-color: rgba(152, 162, 179, .16); }
html[data-darkmode="true"] #lbx-root .lbx-step i { background: #4a535c; }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-active { color: #fff; background: rgba(24, 163, 186, .24); border-color: rgba(60, 202, 224, .55); }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-active i { background: #3ccae0; box-shadow: 0 0 0 3px rgba(60, 202, 224, .22); }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-done { color: #8ce6b0; background: rgba(82, 220, 139, .1); border-color: rgba(82, 220, 139, .26); }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-done i { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-term { background: #0f1215; border-color: #2c313b; }
html[data-darkmode="true"] #lbx-root .lbx-term-bar { background: #1d2025; border-bottom-color: #2c313b; color: #8b949e; }
html[data-darkmode="true"] #lbx-root .lbx-term-bar i.r { background: #ff858b; } html[data-darkmode="true"] #lbx-root .lbx-term-bar i.y { background: #f5cd64; } html[data-darkmode="true"] #lbx-root .lbx-term-bar i.g { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-term-log { color: #bfe0e6; }
html[data-darkmode="true"] #lbx-root .lbx-term-log::-webkit-scrollbar-thumb { background: #343b44; }
html[data-darkmode="true"] #lbx-root .lbx-job-actions .lbx-hint { color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-job-actions .lbx-btn-danger-ghost { background: rgba(255, 107, 114, .14); border-color: rgba(255, 107, 114, .38); color: #ff9aa0; }

/* ---------- 响应式 ---------- */
@media (max-width: 1080px) {
	#lbx-root .lbx-tiles { grid-template-columns: repeat(2, minmax(0, 1fr)); }
	#lbx-root .lbx-os-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
	#lbx-root .lbx-os-more { display: none; }
}
@media (max-width: 720px) {
	#lbx-root .lbx-hero { padding: 20px 18px 18px; border-radius: 20px; }
	#lbx-root .lbx-hero-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
	#lbx-root .lbx-os-grid, #lbx-root .lbx-ver-row, #lbx-root .lbx-bottom-grid { grid-template-columns: 1fr; }
	#lbx-root .lbx-tiles { grid-template-columns: 1fr; }
	#lbx-root .lbx-card { padding: 17px 16px; }
	#lbx-root .lbx-install-btns { width: 100%; }
	#lbx-root .lbx-install-btns .lbx-btn { flex: 1 1 auto; }
}
@media (prefers-reduced-motion: reduce) {
	#lbx-root * { animation: none !important; transition: none !important; }
}
`;
	}
});
