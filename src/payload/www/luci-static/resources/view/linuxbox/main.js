'use strict';
'require view';
'require fs';

/* 页面脚本版本：与后台 linuxbox version 比对；不一致时提示刷新，避免长开标签页继续跑旧脚本 */
var LBX_UI_VERSION = '0.9.0';
var LBX_VIEW_FILE = 'main_v' + LBX_UI_VERSION.replace(/\./g, '') + '.js';

function createRuntimeInstallerView() {

// 阶段代码 -> 中文（在渲染时再过一遍 _()，模块加载时不调用翻译函数）
var STAGE_LABEL = {
	prep: '准备', download: '下载', verify: '校验', extract: '解压',
	toolchain: '安装工具链', config: '配置', link: '建立软链',
	done: '完成', skip: '跳过', fail: '失败', stop: '已停止'
};

var COMPS = [
	{ name: 'python', title: 'Python',        size: '165 MB', desc: 'CPython 独立构建 + pip，已配阿里源', sel: 'python' },
	{ name: 'nodejs', title: 'Node.js',       size: '232 MB', desc: 'musl 原生构建 + npm，已配 npmmirror', sel: 'nodejs' },
	{ name: 'go',     title: 'Go',            ver: '1.27.4',  size: '277 MB', desc: 'GOPATH 与编译缓存落盘，已配 goproxy.cn' },
	{ name: 'rust',   title: 'Rust',          ver: 'stable',  size: '810 MB', desc: 'rustup + musl 工具链，自包含链接器' },
	{ name: 'zig',    title: 'Zig',           ver: '0.17.1',  size: '475 MB', desc: '自带 C 编译器，可替代 gcc' },
	{ name: 'java',   title: 'Java',          size: '',       desc: '', sel: 'java' },
	{ name: 'deno',   title: 'Deno',           size: '',       sel: 'deno',
		desc: '官方 glibc 构建 + 内置兼容层（musl 系统可直接跑 TS / WebAPI）' },
	{ name: 'bun',    title: 'Bun',            size: '',       sel: 'bun',
		desc: 'musl 原生构建，含 bun / bunx，全局缓存落盘' },
	{ name: 'luajit', title: 'LuaJIT',         size: '',       sel: 'luajit',
		desc: '2.1 分支 JIT（OpenWrt 官方构建），二进制内置，无需下载' },
	{ name: 'php',    title: 'PHP',            size: '',       sel: 'php',
		desc: '静态 CLI 构建，含 openssl / curl / mbstring / PDO 等常用扩展' }
];

return view.extend({

	state: {
		disks: [],
		status: null,
		path: '',
		poll: null
	},

	execJSON: function(cmd, args) {
		return fs.exec(cmd, args || []).then(function(res) {
			var out = (res && res.stdout) ? res.stdout.trim() : '';
			try {
				return JSON.parse(out);
			} catch (e) {
				return { ok: false, raw: out, error: '返回内容不是有效 JSON' };
			}
		}).catch(function(e) {
			return { ok: false, error: String(e && e.message ? e.message : e) };
		});
	},

	load: function() {
		return Promise.all([
			this.execJSON('/usr/libexec/runtime-installer/detect.sh'),
			this.execJSON('/usr/libexec/runtime-installer/status.sh'),
			this.execJSON('/usr/libexec/runtime-installer/log.sh')
		]);
	},

	fmtGB: function(mb) {
		if (!mb) return '0';
		if (mb >= 1024) return (mb / 1024).toFixed(1) + ' GB';
		return mb + ' MB';
	},

	// 所选版本信息：python / nodejs / java
	selInfo: function(status, comp) {
		var s = (status && status.sel && status.sel[comp]) || {};
		var key = s.sel || s.def || '';
		var opts = s.opts || [];
		var m = opts.filter(function(x) { return x.v === key; })[0] || {};
		return {
			key: key, ver: m.ver || '', size: m.size || 0, vnd: m.vnd || '',
			def: s.def || '', opts: opts
		};
	},

	selTitle: function(comp, info) {
		if (comp === 'java') return 'JDK ' + info.key + ' LTS';
		if (comp === 'luajit') return 'v' + (info.ver || '');
		return info.ver || '';
	},

	selDesc: function(comp, info, c) {
		if (comp === 'java')
			return ((info.vnd || 'OpenJDK') + _(' musl 构建') + '（JDK ' + info.key + ' LTS）');
		// 8.6 上游还没有静态构建，用的是 Alpine musl 构建 + 随包依赖库
		if (comp === 'php' && info.key === '86')
			return _('Alpine musl 构建 + 随包依赖库（上游暂无静态版）');
		return c.desc;
	},

	// 行体积：所选版本的下载/占用体积 + 当前占用 + 版本不一致提示
	selSizeLine: function(comp, info, st) {
		var line = (comp === 'java' ? _('下载约') : _('占用约')) + ' ' + ((info && info.size) || 0) + ' MB';
		if (st && st.installed && st.size && st.size !== '0')
			line += '　·　' + _('当前') + ' ' + st.size;
		if (st && st.installed && info && info.ver && st.version && st.version !== info.ver)
			line += '　·　' + _('与所选版本不同，点「开始安装」会替换');
		return line;
	},

	// 下拉框选项文字
	selOptionLabel: function(comp, x, def) {
		var tail = (x.v === def) ? _('（默认）') : '';
		if (comp === 'java') return 'JDK ' + x.v + (x.v === def ? _('（最新）') : '');
		if (comp === 'nodejs') return x.v + '（' + x.ver + '）' + tail;
		if (comp === 'deno') return x.ver + tail;
		if (comp === 'bun') return (parseInt(x.v, 10) / 10).toFixed(1) + '.x（' + x.ver + '）' + tail;
		if (comp === 'luajit') return 'v' + x.ver + tail;
		if (comp === 'php') return (x.v.charAt(0) + '.' + x.v.charAt(1)) + '（' + x.ver + '）' + tail;
		return x.ver + tail;
	},

	render: function(data) {
		var detect = data[0] || {}, status = data[1] || {}, log = data[2] || {};
		var self = this;
		this.state.disks = detect.disks || [];
		this.state.status = status;

		var disks = this.state.disks;
		var def = detect.current || detect.default || (disks.length ? disks[0].path : '');
		this.state.path = (def ? (def + '/dev-env') : '');

		var opts = disks.map(function(d) {
			var name = d.rootfs ? (_('系统分区') + ' ' + d.path) : d.path;
			var label = name + '  ·  可用 ' + self.fmtGB(d.avail_mb) + ' / ' + self.fmtGB(d.total_mb)
				+ ' (' + d.fstype + ')';
			if (d.recommended) label += '  ← 剩余最多';
			return E('option', { value: d.path, selected: (d.path === def) ? 'selected' : null }, label);
		});

		var rows = COMPS.map(function(c) {
			var st = (status.comps || []).find(function(x) { return x.name === c.name; }) || {};
			var si = c.sel ? self.selInfo(status, c.sel) : null;
			var verTxt = c.sel ? self.selTitle(c.sel, si) : c.ver;
			var descTxt = c.sel ? self.selDesc(c.sel, si, c) : c.desc;
			var sizeTxt = c.sel
				? self.selSizeLine(c.sel, si, st)
				: (_('占用约') + ' ' + c.size);
			if (!c.sel && st.installed && st.size && st.size !== '0')
				sizeTxt += '　·　' + _('当前') + ' ' + st.size;

			var tag = st.installed
				? E('span', { 'class': 're-badge re-ok' }, _('已安装') + ' ' + (st.version || ''))
				: E('span', { 'class': 're-badge' }, _('未安装'));

			var descLine = E('div', { 'class': 're-desc-line' }, c.sel ? [
				E('div', { 'class': 're-desc', id: 're-desc-' + c.name }, descTxt),
				E('select', {
					'class': 're-select re-sel',
					id: 're-sel-' + c.name,
					'data-comp': c.sel,
					title: _('选择要安装的版本（aarch64 / x86_64 均有 musl 原生构建）')
				}, si.opts.map(function(x) {
					return E('option', {
						value: x.v,
						selected: (x.v === si.key) ? 'selected' : null
					}, self.selOptionLabel(c.sel, x, si.def));
				}))
			] : [
				E('div', { 'class': 're-desc' }, descTxt)
			]);

			return E('label', { 'class': 're-row', 'data-comp': c.name }, [
				// 默认全部不勾选：运行时动辄上百 MB，由用户按需勾选，避免误点「开始安装」批量下载
				E('input', { type: 'checkbox', 'data-comp': c.name }),
				E('div', { 'class': 're-row-main' }, [
					E('div', { 'class': 're-row-title' }, [
						E('b', {}, c.title),
						E('span', { 'class': 're-ver', id: 're-ver-' + c.name }, verTxt),
						tag
					]),
					descLine,
					E('div', { 'class': 're-size', id: 're-size-' + c.name }, sizeTxt)
				]),
				E('div', { 'class': 're-prog', 'data-comp': c.name }, [
					E('div', { 'class': 're-pbar', id: 're-pb-' + c.name }, [
						E('i', { id: 're-pi-' + c.name, style: 'width:0' })
					]),
					E('div', { 'class': 're-pdesc', id: 're-pd-' + c.name }, '')
				]),
				E('div', { 'class': 're-row-btns' }, [
					E('button', {
						'class': 're-btn re-btn-inst',
						'data-install': c.name,
						title: st.installed ? _('已安装：点此可重装 / 切换版本') : _('只安装此运行时')
					}, st.installed ? _('重装') : _('安装')),
					E('button', {
						'class': 're-btn re-btn-danger re-uninst',
						'data-comp': c.name,
						disabled: st.installed ? null : 'disabled'
					}, _('卸载'))
				])
			]);
		});

		var root = E('div', { 'class': 're-page', id: 're-root' }, [
			E('style', {}, this.css()),
			E('div', { 'class': 're-h1' }, _('运行环境')),
			E('p', { 'class': 're-intro' },
				_('把常用开发运行时安装到指定磁盘，自动完成镜像配置、缓存目录与 PATH 设置。点哪个运行时的「安装」就只下载哪个，不会在打开页面或安装应用时自动下载。')),

			E('div', { 'class': 're-card' }, [
				E('div', { 'class': 're-card-title' }, _('安装位置')),
				E('select', { 'class': 're-select', id: 're-disk' }, opts),
				E('div', { 'class': 're-hint', id: 're-target' },
					this.state.path ? (_('将安装到') + ' ' + this.state.path) : _('未检测到可用磁盘')),
				E('div', { 'class': 're-hint' },
					_('默认选择剩余空间最多的磁盘。每个运行时独占子目录，卸载应用时可保留。')),

				E('div', { 'class': 're-card-title', style: 'margin-top:16px' }, _('下载源（可选）')),
				E('input', {
					'class': 're-input',
					id: 're-mirror',
					value: status.mirror || '',
					placeholder: 'https://gitee.com/用户名/仓库/releases/download/v1'
				}),
				E('div', { 'class': 're-hint' },
					_('留空则使用内置源并自动择优重试。填入镜像根地址（如自建 Gitee / NAS 仓库）后优先从该地址下载，SHA256 仍按内置值校验，校验不过会自动退回官方源。'))
			]),

			E('div', { 'class': 're-card' }, [
				E('div', { 'class': 're-card-head' }, [
					E('div', { 'class': 're-card-title' }, _('选择运行时（点每行的「安装」只装该运行时）')),
					E('div', { 'class': 're-head-btns' }, [
						E('button', { 'class': 're-btn re-btn-mini', id: 're-check-all' }, _('全选')),
						E('button', { 'class': 're-btn re-btn-mini', id: 're-check-none' }, _('全不选'))
					])
				]),
				E('div', { 'class': 're-rows' }, rows)
			]),

			E('div', { 'class': 're-card' }, [
				E('div', { 'class': 're-card-title' }, _('已安装组件处理')),
				E('div', { 'class': 're-mode' }, [
					E('label', { 'class': 're-radio' }, [
						E('input', {
							type: 'radio', name: 're-mode', value: 'skip',
							checked: (status.mode === 'overwrite') ? null : 'checked'
						}),
						E('span', {}, _('跳过已安装（保留现有数据，推荐）'))
					]),
					E('label', { 'class': 're-radio' }, [
						E('input', {
							type: 'radio', name: 're-mode', value: 'overwrite',
							checked: (status.mode === 'overwrite') ? 'checked' : null
						}),
						E('span', {}, _('覆盖重装（删除旧目录后重新安装）'))
					])
				]),
				E('div', { 'class': 're-hint' },
					_('覆盖重装会先删除对应组件目录（Python 的 pip 包、Go 模块缓存、cargo 与 zig 缓存一并清空）再重新下载，仅对该组件生效。Python / Node.js / Java 切换版本时会自动替换旧版本目录。'))
			]),

			E('div', { 'class': 're-actions' }, [
				E('button', { 'class': 're-btn', id: 're-install', style: 'display:none' }, _('开始安装')),
				E('button', {
					'class': 're-btn',
					id: 're-stop',
					disabled: log.running ? null : 'disabled',
					title: _('结束当前安装任务，已装完的组件保留')
				}, _('停止安装')),
				E('button', { 'class': 're-btn', id: 're-refresh' }, _('刷新状态')),
				E('span', { 'class': 're-hint re-mode-tip', id: 're-mode-tip' }, this.modeTip(status.mode)),
				E('span', { 'class': 're-hint', id: 're-msg' }, '')
			]),

			E('div', { 'class': 're-card', id: 're-logbox', style: log.text ? '' : 'display:none' }, [
				E('div', { 'class': 're-card-head' }, [
					E('div', { 'class': 're-card-title' }, _('安装进度')),
					E('div', { 'class': 're-ovpct', id: 're-ov-pct' }, '')
				]),
				E('div', { 'class': 're-pbar re-pbar-lg', id: 're-ov-wrap' }, [
					E('i', { id: 're-ov-bar', style: 'width:0' })
				]),
				E('div', { 'class': 're-ovtext', id: 're-ov-text' }, ''),
				E('pre', { 'class': 're-log', id: 're-log' }, log.text || '')
			]),

			E('div', { 'class': 're-foot', style: 'display:none' }, [
				E('button', { 'class': 're-btn re-btn-danger', id: 're-remove-app' }, _('移除本应用')),
				E('span', { 'class': 're-author' }, [
					E('a', {
						href: 'https://github.com/HWYWL/LinuxBox',
						target: '_blank',
						rel: 'noreferrer'
					}, 'GitHub'),
					'　·　',
					_('作者') + ' 一叶秋枫'
				])
			])
		]);

		window.setTimeout(function() {
			self.bind();
			// 打开页面时先按上次的状态回填一遍进度（安装中会继续轮询刷新）
			if (log.running || log.text) self.applyProgress(log);
			if (log.running) {
				self.showLog(true);
				self.startPoll();
			}
		}, 0);

		return root;
	},

	css: function() {
		return [
			'#re-root{box-sizing:border-box;max-width:1000px;margin:0 0 18px;padding:18px 18px 26px;',
			'background:#f4f6f9;color:#1f2328;font-size:14px;line-height:1.5;',
			'font-family:system-ui,-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;',
			'-webkit-font-smoothing:antialiased;text-rendering:optimizeLegibility}',
			'#re-root *{box-sizing:border-box}'
			,'#re-root{color-scheme:light}',
			'#re-root .re-h1{font-size:20px;font-weight:700;line-height:1.35;margin:0 0 8px;color:#1f2328;letter-spacing:.2px}',
			'#re-root .re-intro{font-size:13px;color:#5b6572;margin:0 0 16px;line-height:1.6}',
			'#re-root .re-card{background:#ffffff;border:1px solid #e6eaf0;border-radius:10px;',
			'padding:14px 16px;margin:0 0 14px;box-shadow:0 1px 2px rgba(15,23,42,.03)}',
			'#re-root .re-card-title{font-size:14px;font-weight:600;color:#1f2328;margin:0 0 10px;line-height:1.5}',
			'#re-root .re-card-head{display:flex;align-items:center;justify-content:space-between;gap:12px;margin:0 0 10px}',
			'#re-root .re-card-head .re-card-title{margin:0}',
			'#re-root .re-head-btns{display:flex;gap:8px;flex-shrink:0}',
			'#re-root .re-btn{display:inline-flex;align-items:center;justify-content:center;gap:6px;transition:background-color .16s ease,border-color .16s ease,box-shadow .16s ease,transform .16s cubic-bezier(.23,1,.32,1),opacity .16s ease;',
			'margin:0;padding:5px 13px;background:#ffffff;border:1px solid #e6eaf0;border-radius:9px;',
			'color:#1f2328;font-family:inherit;font-size:13px;font-weight:550;line-height:1.6;',
			'cursor:pointer;white-space:nowrap;box-shadow:0 1px 2px rgba(15,23,42,.03);',
			'text-decoration:none;text-transform:none;appearance:none;-webkit-appearance:none;min-height:0}',
			'#re-root .re-btn:hover{background:#f7f9fc;border-color:#d8dee8}',
			'#re-root .re-btn:active{background:#eef2f7;transform:scale(.97)}',
			'#re-root .re-btn:focus{outline:none}',
			'#re-root .re-btn:focus-visible{outline:2px solid rgba(31,111,235,.45);outline-offset:1px;border-color:#1f6feb}',
			'#re-root .re-btn:disabled{opacity:.45;cursor:not-allowed;box-shadow:none}',
			'#re-root .re-btn:disabled:hover{background:#ffffff;border-color:#e6eaf0}',
			'#re-root .re-btn-mini{padding:2px 10px;font-size:12px;font-weight:500;border-radius:8px}',
			'#re-root .re-btn-danger{background:#ffebec;border-color:rgba(217,48,54,.24);color:#cf222e}',
			'#re-root .re-btn-danger:hover{background:#ffe0e2;border-color:rgba(217,48,54,.4)}',
			'#re-root .re-btn-danger:disabled:hover{background:#ffebec;border-color:rgba(217,48,54,.24)}',
			'#re-root .re-input,#re-root .re-select{width:100%;max-width:100%;height:34px;',
			'background:#ffffff;border:1px solid #e6eaf0;border-radius:9px;padding:0 10px;',
			'color:#1f2328;font-family:inherit;font-size:13px;line-height:1.5;min-height:0;',
			'box-shadow:0 1px 2px rgba(15,23,42,.03);outline:none;appearance:none;-webkit-appearance:none;transition:border-color .16s ease,box-shadow .16s ease,background-color .16s ease}',
			'#re-root .re-input::placeholder{color:#9aa4b2}',
			'#re-root .re-select{background-image:url("data:image/svg+xml;charset=utf-8,%3Csvg xmlns=%22http://www.w3.org/2000/svg%22 viewBox=%220 0 16 16%22 fill=%22none%22 stroke=%22%236a7482%22 stroke-width=%221.6%22 stroke-linecap=%22round%22%3E%3Cpath d=%22M4.2 6.4L8 10.2L11.8 6.4%22/%3E%3C/svg%3E");',
			'background-repeat:no-repeat;background-position:right 9px center;background-size:14px;',
			'padding-right:30px;cursor:pointer}',
			'#re-root .re-select.re-sel{width:auto;min-width:152px;display:inline-block;height:30px;min-height:0;',
			'font-size:12.5px;padding:0 26px 0 9px;border-radius:8px;background-position:right 8px center;margin:0;min-height:0}',
			'#re-root #re-disk{width:100%;max-width:100%;display:block}',
			'#re-root #re-mirror{width:100%;max-width:100%;display:block}',
			'#re-root .re-input:focus,#re-root .re-select:focus{border-color:#1f6feb;',
			'box-shadow:0 0 0 3px rgba(31,111,235,.12)}',
			'#re-root input[type=checkbox],#re-root input[type=radio]{appearance:none;-webkit-appearance:none;',
			'width:16px;height:16px;margin:2px 0 0;padding:0;border:1.5px solid #aab5c4;border-radius:4px;',
			'background-color:#ffffff;background-repeat:no-repeat;background-position:center;background-size:11px 11px;',
			'box-shadow:none;transform:none;position:relative;vertical-align:middle;flex:0 0 auto;cursor:pointer;',
			'transition:background-color .15s ease,border-color .15s ease}',
			'#re-root input[type=checkbox]:hover,#re-root input[type=radio]:hover{border-color:#9fabbd}',
			'#re-root input[type=checkbox]:checked,#re-root input[type=radio]:checked{background-color:#1f6feb;border-color:#1f6feb}',
			'#re-root input[type=checkbox]:checked{background-image:url("data:image/svg+xml;charset=utf-8,%3Csvg xmlns=%22http://www.w3.org/2000/svg%22 viewBox=%220 0 16 16%22 fill=%22none%22 stroke=%22%23ffffff%22 stroke-width=%222.2%22 stroke-linecap=%22round%22 stroke-linejoin=%22round%22%3E%3Cpath d=%22M3.4 8.5l3.1 3.1 6.1-6.5%22/%3E%3C/svg%3E")}',
			'#re-root input[type=radio]{border-radius:50%}',
			'#re-root input[type=radio]:checked{background-image:radial-gradient(circle at center,#ffffff 0 3.2px,transparent 3.6px)}',
			'#re-root input[type=checkbox]:focus-visible,#re-root input[type=radio]:focus-visible{outline:2px solid rgba(31,111,235,.45);outline-offset:1px}',
			/* 25.x 主题（maofan 等）用 ::before/::after 伪装勾选框，这里彻底屏蔽，改用上面的自绘样式 */
			'#re-root input[type=checkbox]::before,#re-root input[type=checkbox]::after,',
			'#re-root input[type=radio]::before,#re-root input[type=radio]::after{content:none!important;display:none!important;',
			'width:0!important;height:0!important;border:0!important;background:none!important;',
			'box-shadow:none!important;mask:none!important;-webkit-mask:none!important}',
			'#re-root .re-hint{font-size:12.5px;color:#6a7482;margin-top:8px;line-height:1.55}',
			'#re-root .re-row{display:flex;align-items:flex-start;flex-wrap:wrap;gap:12px;',
			'padding:11px 2px;border-top:1px solid #eef1f5;cursor:pointer;font-weight:400}',
			'#re-root .re-row:first-child{border-top:0}',
			'#re-root .re-row{transition:background-color .16s ease}',
			'#re-root .re-row:hover{background:rgba(31,111,235,.035)}',
			'#re-root .re-row-main{flex:1 1 300px;min-width:0}',
			'#re-root .re-row-title{display:flex;align-items:center;gap:8px;flex-wrap:wrap}',
			'#re-root .re-row-title b{font-size:14px;font-weight:600;color:#1f2328}',
			'#re-root .re-ver{font-size:12.5px;color:#6a7482;font-variant-numeric:tabular-nums}',
			'#re-root .re-desc-line{display:flex;align-items:center;gap:10px;flex-wrap:wrap}',
			'#re-root .re-desc{font-size:12.5px;color:#5b6572;margin-top:4px;line-height:1.5}',
			'#re-root .re-size{font-size:12px;color:#8792a2;margin-top:3px;font-variant-numeric:tabular-nums}',
			'#re-root .re-badge{font-size:11px;font-weight:500;padding:1px 7px;border-radius:10px;',
			'background:#eef1f5;color:#6a7482;line-height:1.7;white-space:nowrap}',
			'#re-root .re-badge.re-ok{background:rgba(46,160,67,.14);color:#2ea043}',
			'#re-root .re-row-btns{display:flex;align-items:center;gap:8px;margin-left:auto;align-self:flex-start;flex:0 0 auto}',
			'#re-root .re-btn-inst{background:#1f6feb;border-color:#1f6feb;color:#ffffff}',
			'#re-root .re-btn-inst:hover{background:#1a5fd0;border-color:#1a5fd0}',
			'#re-root .re-btn-inst:active{background:#164fb3}',
			'#re-root .re-btn-inst:disabled{background:#e6eaf0;border-color:#d8dee8;color:#8a9199;opacity:1}',
			'#re-root .re-btn-inst:disabled:hover{background:#e6eaf0;border-color:#d8dee8}',
			'#re-root .re-uninst{margin-left:0}',
			'#re-root .re-prog{flex:1 1 100%;order:5;min-width:150px;max-width:100%;padding-top:0;margin-left:36px;margin-top:-6px}',
			'#re-root .re-pbar{position:relative;height:8px;border-radius:6px;background:#e6eaf0;overflow:hidden}',
			'#re-root .re-pbar>i{display:block;height:100%;width:0;border-radius:6px;background:#2ea05a;transition:width .35s linear}',
			'#re-root .re-pbar.re-ok>i{background:#2ea05a}',
			'#re-root .re-pbar.re-err>i{background:#cf222e}',
			'#re-root .re-pbar.re-stop>i{background:#8a9199}',
			'#re-root .re-pbar.re-indet>i{width:38%!important;animation:re-slide 1.4s ease-in-out infinite}',
			'@keyframes re-slide{0%{margin-left:-38%}100%{margin-left:100%}}',
			'#re-root .re-pbar-lg{height:12px;margin:0}',
			'#re-root .re-pdesc{font-size:11.5px;color:#8792a2;margin-top:6px;line-height:1.45;word-break:break-word}'
			,'#re-root .re-pdesc:empty{display:none}'
			,'#re-root .re-select option{background:#ffffff;color:#1f2328}',
			'#re-root .re-ovpct{font-size:13px;font-weight:600;color:#1f2328;font-variant-numeric:tabular-nums}',
			'#re-root .re-ovtext{font-size:12.5px;color:#5b6572;margin:9px 0 10px;line-height:1.5;word-break:break-word}',
			'#re-root .re-actions{display:flex;align-items:center;gap:10px;margin:2px 0 16px;flex-wrap:wrap}',
			'#re-root .re-mode-tip{color:#6a7482}',
			'#re-root .re-mode{display:flex;gap:22px;flex-wrap:wrap;margin:2px 0 6px}',
			'#re-root .re-radio{display:flex;align-items:center;gap:7px;cursor:pointer;font-size:13.5px;color:#1f2328}',
			'#re-root .re-log{max-height:340px;overflow:auto;margin:0;padding:10px 12px;border-radius:8px;',
			'background:#f6f8fa;border:1px solid #e6eaf0;color:#24292f;font-size:12px;line-height:1.55;',
			'white-space:pre-wrap;word-break:break-all;',
			'font-family:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,"Liberation Mono",monospace}',
			'#re-root .re-foot{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin-top:18px;',
			'padding-top:14px;border-top:1px dashed #dfe4ec}',
			'#re-root .re-author{margin-left:auto;font-size:12.5px;color:#8792a2}',
			'#re-root .re-author a{color:#1f6feb;text-decoration:none}',
			'#re-root .re-author a:hover{text-decoration:underline}',
			'#re-root #re-logbox.re-logbox-in{animation:reLogIn .26s cubic-bezier(.23,1,.32,1)}',
			'@keyframes reLogIn{from{opacity:0;transform:translateY(6px)}to{opacity:1;transform:none}}',
			'#re-root .re-msg-pop{animation:reMsgPop .24s cubic-bezier(.23,1,.32,1)}',
			'@keyframes reMsgPop{0%{opacity:0;transform:translateY(3px)}100%{opacity:1;transform:none}}'
		].join('');
	},
	diskValue: function() {
		var el = document.getElementById('re-disk');
		return el ? el.value : '';
	},

	setMsg: function(txt, bad) {
		var el = document.getElementById('re-msg');
		if (!el) return;
		var changed = el.textContent !== (txt || '');
		el.textContent = txt || '';
		el.style.color = bad ? '#cf222e' : '';
		if (changed && txt) {
			el.classList.remove('re-msg-pop');
			void el.offsetWidth;
			el.classList.add('re-msg-pop');
		}
	},

	showLog: function(show) {
		var box = document.getElementById('re-logbox');
		if (!box) return;
		if (box.__reShowAnim) { clearTimeout(box.__reShowAnim); box.__reShowAnim = null; }
		if (show) {
			if (box.style.display === 'none' || !box.style.display) {
				box.style.display = '';
				box.classList.remove('re-logbox-in');
				void box.offsetWidth;
				box.classList.add('re-logbox-in');
			}
		} else {
			box.classList.remove('re-logbox-in');
			box.style.display = 'none';
		}
	},

	toggleAll: function(on) {
		document.querySelectorAll('input[type=checkbox][data-comp]').forEach(function(c) {
			c.checked = on;
		});
		this.setMsg(on ? _('已勾选全部运行时') : _('已取消全部勾选'));
	},

	bind: function() {
		var self = this;

		var sel = document.getElementById('re-disk');
		if (sel) {
			sel.addEventListener('change', function() {
				var p = self.diskValue();
				self.state.path = p ? p + '/dev-env' : '';
				var t = document.getElementById('re-target');
				if (t) t.textContent = p ? (_('将安装到') + ' ' + self.state.path) : _('未检测到可用磁盘');
			});
		}

		var ca = document.getElementById('re-check-all');
		if (ca) ca.addEventListener('click', function(ev) {
			ev.preventDefault();
			self.toggleAll(true);
		});

		var cn = document.getElementById('re-check-none');
		if (cn) cn.addEventListener('click', function(ev) {
			ev.preventDefault();
			self.toggleAll(false);
		});

		var btn = document.getElementById('re-install');
		if (btn) btn.addEventListener('click', function() { self.doInstall(); });

		// 行内「安装」按钮：只装这一行对应的运行时
		document.querySelectorAll('.re-btn-inst').forEach(function(b) {
			b.addEventListener('click', function(ev) {
				ev.preventDefault();
				ev.stopPropagation();
				self.doInstallOne(b.getAttribute('data-install'));
			});
		});

		var stp = document.getElementById('re-stop');
		if (stp) stp.addEventListener('click', function() { self.doStop(); });

		document.querySelectorAll('input[name=re-mode]').forEach(function(r) {
			r.addEventListener('change', function() { self.updateModeTip(); });
		});

		var rf = document.getElementById('re-refresh');
		if (rf) rf.addEventListener('click', function() { self.refresh(); });

		document.querySelectorAll('.re-uninst').forEach(function(b) {
			b.addEventListener('click', function(ev) {
				ev.preventDefault();
				ev.stopPropagation();
				self.doUninstall(b.getAttribute('data-comp'));
			});
		});

		// 行外层是 <label>，点下拉框不能再触发行勾选
		document.querySelectorAll('.re-sel').forEach(function(selEl) {
			['click', 'mousedown', 'mouseup'].forEach(function(evt) {
				selEl.addEventListener(evt, function(ev) { ev.stopPropagation(); });
			});
			selEl.addEventListener('change', function() {
				self.saveVer(selEl.getAttribute('data-comp'), selEl.value);
			});
		});

		var mi = document.getElementById('re-mirror');
		if (mi) {
			mi.addEventListener('change', function() { self.saveMirror(); });
			mi.addEventListener('blur', function() { self.saveMirror(); });
		}

		var rm = document.getElementById('re-remove-app');
		if (rm) rm.addEventListener('click', function() { self.doRemoveApp(); });
	},

	selected: function() {
		var out = [];
		document.querySelectorAll('input[type=checkbox][data-comp]').forEach(function(c) {
			if (c.checked) out.push(c.getAttribute('data-comp'));
		});
		return out;
	},

	mode: function() {
		var el = document.querySelector('input[name=re-mode]:checked');
		return el ? el.value : 'skip';
	},

	// 「开始安装」旁显示本次会采用的策略，避免误点覆盖
	modeTip: function(m) {
		var mode = m || this.mode();
		return (mode === 'overwrite')
			? _('当前策略：覆盖重装（删除旧目录后重新下载）')
			: _('当前策略：跳过已安装（只补缺失的组件）');
	},

	updateModeTip: function() {
		var el = document.getElementById('re-mode-tip');
		if (el) el.textContent = this.modeTip();
	},

	saveMirror: function() {
		var self = this;
		var el = document.getElementById('re-mirror');
		if (!el) return;
		var v = (el.value || '').trim();
		if (el.getAttribute('data-saved') === v) return;
		fs.exec('/usr/libexec/runtime-installer/setmirror.sh', [v || 'clear']).then(function(res) {
			var r = {};
			try { r = JSON.parse((res.stdout || '').trim()); } catch (e) {}
			if (r.ok === false) {
				self.setMsg(r.msg || _('下载源保存失败'), true);
				return;
			}
			el.setAttribute('data-saved', v);
			self.setMsg(v ? (_('下载源已设为') + ' ' + r.mirror) : _('已恢复默认下载源（自动择优）'));
		}).catch(function(e) {
			self.setMsg(_('下载源保存失败：') + e, true);
		});
	},

	saveVer: function(comp, v) {
		var self = this;
		fs.exec('/usr/libexec/runtime-installer/setver.sh', [comp, v]).then(function(res) {
			var r = {};
			try { r = JSON.parse((res.stdout || '').trim()); } catch (e) {}
			if (r.ok === false) {
				self.setMsg(r.msg || _('版本保存失败'), true);
				return;
			}
			// 同步本地状态，后续渲染与提示用新选择
			var s = ((self.state.status || {}).sel || {})[comp];
			if (s) s.sel = r.v || v;

			var info = self.selInfo(self.state.status, comp);
			var title = self.selTitle(comp, info);
			var rowComp = COMPS.filter(function(c) { return c.sel === comp; })[0] || {};
			self.applySel(comp, title, self.selDesc(comp, info, rowComp));

			var cur = ((self.state.status || {}).comps || []).find(function(x) { return x.name === comp; }) || {};
			if (cur.installed && cur.version && r.ver && cur.version !== r.ver)
				self.setMsg(_('已选择') + ' ' + title + '，点「开始安装」会替换当前已装的 ' + cur.version);
			else
				self.setMsg(_('已选择') + ' ' + title);
		}).catch(function(e) {
			self.setMsg(_('版本保存失败：') + e, true);
		});
	},

	applySel: function(comp, title, desc) {
		var ver = document.getElementById('re-ver-' + comp);
		if (ver) ver.textContent = title;
		var d = document.getElementById('re-desc-' + comp);
		if (d) d.textContent = desc || '';
		var size = document.getElementById('re-size-' + comp);
		if (size) {
			var st = ((this.state.status || {}).comps || []).find(function(x) { return x.name === comp; }) || {};
			size.textContent = this.selSizeLine(comp, this.selInfo(this.state.status, comp), st);
		}
	},

	doInstall: function() {
		var self = this;
		var disk = this.diskValue();
		var comps = this.selected();

		if (!disk) return this.setMsg(_('请先选择安装磁盘'), true);
		if (!comps.length) return this.setMsg(_('请至少选择一个运行时'), true);

		var target = disk + '/dev-env';
		var mode = this.mode();
		var st = (this.state.status && this.state.status.comps) || [];
		var sw = st.filter(function(x) {
			return comps.indexOf(x.name) >= 0 && x.installed && x.match === false;
		});
		if (sw.length && !window.confirm(_('以下组件已装其他版本，继续会删除旧版本目录后重新下载：')
			+ sw.map(function(x) { return x.title + ' ' + x.version; }).join('、') + _('。确定继续？')))
			return;
		if (mode === 'overwrite' && st.some(function(x) { return x.installed; })
			&& !window.confirm(_('覆盖重装会先删除所选已安装组件的目录（含缓存与 pip 包），然后重新下载安装。确定继续？')))
			return;
		var btn = document.getElementById('re-install');
		if (btn) btn.disabled = true;
		this.setMsg(_('正在启动安装任务…'));
		this.showLog(true);
		this.resetProgress(comps.length);

		fs.exec('/usr/libexec/runtime-installer/start.sh', [target, comps.join(','), mode]).then(function(res) {
			var r = {};
			try { r = JSON.parse((res.stdout || '').trim()); } catch (e) {}
			if (r.ok === false) {
				self.setMsg(r.msg || _('启动失败'), true);
				if (btn) btn.disabled = false;
				return;
			}
			var sb = document.getElementById('re-stop');
			if (sb) sb.disabled = false;
			self.setMsg(_('安装中，请勿关闭页面…'));
			self.startPoll();
		}).catch(function(e) {
			self.setMsg(_('启动失败：') + e, true);
			if (btn) btn.disabled = false;
		});
	},

	// 单组件安装：等价于点该行的「安装」按钮，只传一个组件给 start.sh
	doInstallOne: function(name) {
		var self = this;
		var disk = this.diskValue();
		if (!disk) return this.setMsg(_('请先选择安装磁盘'), true);
		if (!name) return;

		var target = disk + '/dev-env';
		var mode = this.mode();
		var st = (this.state.status && this.state.status.comps) || [];
		var sw = st.filter(function(x) {
			return x.name === name && x.installed && x.match === false;
		});
		if (sw.length && !window.confirm(_('该组件已装其他版本，继续会删除旧版本目录后重新下载：')
			+ sw.map(function(x) { return x.title + ' ' + x.version; }).join('、') + _('。确定继续？')))
			return;
		if (mode === 'overwrite' && st.some(function(x) { return x.name === name && x.installed; })
			&& !window.confirm(_('覆盖重装会先删除该组件的目录（含缓存与 pip 包），然后重新下载安装。确定继续？')))
			return;
		var btn = document.getElementById('re-install');
		if (btn) btn.disabled = true;
		this.setMsg(_('正在启动安装任务…'));
		this.showLog(true);
		this.resetProgress(1);

		fs.exec('/usr/libexec/runtime-installer/start.sh', [target, name, mode]).then(function(res) {
			var r = {};
			try { r = JSON.parse((res.stdout || '').trim()); } catch (e) {}
			if (r.ok === false) {
				self.setMsg(r.msg || _('启动失败'), true);
				if (btn) btn.disabled = false;
				return;
			}
			var sb = document.getElementById('re-stop');
			if (sb) sb.disabled = false;
			self.setMsg(_('安装中，请勿关闭页面…'));
			self.startPoll();
		}).catch(function(e) {
			self.setMsg(_('启动失败：') + e, true);
			if (btn) btn.disabled = false;
		});
	},

	doStop: function() {
		var self = this;
		if (!window.confirm(_('确定停止当前安装任务？已装完的组件保留，未完成的重新点对应行的「安装」即可续装。'))) return;
		var b = document.getElementById('re-stop');
		if (b) b.disabled = true;
		this.setMsg(_('正在停止…'));
		fs.exec('/usr/libexec/runtime-installer/stop.sh', []).then(function(res) {
			var r = {};
			try { r = JSON.parse((res.stdout || '').trim()); } catch (e) {}
			if (r.ok === false) {
				self.setMsg(r.msg || _('停止失败'), true);
				if (b) b.disabled = false;
				return;
			}
			self.setMsg(r.msg || _('已停止安装任务'));
			self.pollOnce();
			self.refresh();
		}).catch(function(e) {
			self.setMsg(_('停止失败：') + e, true);
			if (b) b.disabled = false;
		});
	},

	// 用后端 progress.json 刷新每行与整体进度
	applyProgress: function(r) {
		var p = (r && r.progress) ? r.progress : null;
		var active = !!(r && r.running && !r.done && p);
		var doneList = (p && p.done) ? String(p.done).split(',') : [];
		var failList = (p && p.failed) ? String(p.failed).split(',') : [];
		var runList = (p && p.list) ? String(p.list).split(' ') : [];

		COMPS.forEach(function(c) {
			var bar = document.getElementById('re-pb-' + c.name);
			var fill = document.getElementById('re-pi-' + c.name);
			var desc = document.getElementById('re-pd-' + c.name);
			if (!bar || !fill || !desc) return;

			var isFail = failList.indexOf(c.name) >= 0;
			var isDone = doneList.indexOf(c.name) >= 0;
			var isCur = active && p.comp === c.name;
			var isStopped = !active && p && p.stage === 'stop' && p.comp === c.name;
			var inRun = !runList.length || runList.indexOf(c.name) >= 0;

			if (isCur) {
				var pct = parseInt(p.pct, 10) || 0;
				var indet = (p.stage === 'download' || p.stage === 'extract' || p.stage === 'toolchain')
					&& !(parseInt(p.bytes, 10) > 0);
				bar.className = 're-pbar' + (indet ? ' re-indet' : '');
				fill.style.width = pct + '%';
				var lab = STAGE_LABEL[p.stage] ? _(STAGE_LABEL[p.stage]) : _('进行中');
				var det = p.detail || '';
				desc.textContent = (det.indexOf(lab) === 0) ? det : (lab + '：' + det);
				desc.style.opacity = '.85';
			} else if (isStopped) {
				bar.className = 're-pbar';
				fill.style.width = '0%';
				desc.textContent = _('已停止（未装完）');
				desc.style.opacity = '.7';
			} else if (!inRun) {
				bar.className = 're-pbar';
				fill.style.width = '0%';
				desc.textContent = '';
			} else if (isFail) {
				bar.className = 're-pbar re-err';
				fill.style.width = '100%';
				desc.textContent = _('安装失败，再点「开始安装」会重试');
				desc.style.opacity = '.8';
			} else if (isDone) {
				bar.className = 're-pbar re-ok';
				fill.style.width = '100%';
				desc.textContent = _('已完成');
				desc.style.opacity = '.6';
			} else if (active) {
				bar.className = 're-pbar';
				fill.style.width = '0%';
				desc.textContent = _('等待中');
				desc.style.opacity = '.5';
			} else {
				bar.className = 're-pbar';
				fill.style.width = '0%';
				desc.textContent = '';
			}
		});

		var ovBar = document.getElementById('re-ov-bar');
		var ovPct = document.getElementById('re-ov-pct');
		var ovTxt = document.getElementById('re-ov-text');
		var ovWrap = document.getElementById('re-ov-wrap');
		if (!ovBar || !ovPct || !ovTxt || !ovWrap) return;

		if (active) {
			var op = parseInt(p.overall, 10) || 0;
			ovWrap.className = 're-pbar re-pbar-lg';
			ovBar.style.width = op + '%';
			ovPct.textContent = ((parseInt(p.total, 10) > 0)
				? (_('第') + ' ' + p.idx + ' / ' + p.total + ' ' + _('个') + '　') : '') + op + '%';
			var olab = STAGE_LABEL[p.stage] ? _(STAGE_LABEL[p.stage]) : '';
			var odet = p.detail || '';
			ovTxt.textContent = (!olab || odet.indexOf(olab) === 0) ? odet : (olab + '：' + odet);
		} else if (r && r.done) {
			var m = /__RTENV_DONE__ rc=(\d+)/.exec(r.text || '');
			var rc = m ? m[1] : '';
			// rc=130 是「手动停止」，用灰条表示，不算失败也不算完成
			var stopped = (rc === '130');
			// 退出码非 0 或有失败组件都算未完成
			var bad = !stopped && ((m && rc !== '0') || !!(p && p.failed));
			ovWrap.className = 're-pbar re-pbar-lg' + (stopped ? ' re-stop' : (bad ? ' re-err' : ' re-ok'));
			ovBar.style.width = stopped
				? ((parseInt(p && p.overall, 10) || 0) + '%')
				: '100%';
			ovPct.textContent = stopped
				? _('已手动停止')
				: (bad ? _('有组件未完成') : _('已完成 100%'));
			if (stopped) {
				ovTxt.textContent = _('已手动停止：已装完的组件保留，未完成的再点「开始安装」续装');
			} else if (p && p.detail) {
				ovTxt.textContent = p.detail;
			}
		}
	},

	resetProgress: function(total) {
		this.showLog(true);
		this.applyProgress({
			running: true, done: false,
			progress: {
				comp: '', stage: 'prep', pct: 0, bytes: 0,
				detail: _('正在启动安装任务…'), idx: 0, total: total || 0,
				overall: 0, done: '', failed: '', list: ''
			}
		});
	},

	startPoll: function() {
		var self = this;
		if (this.state.poll) return;
		this.state.poll = window.setInterval(function() { self.pollOnce(); }, 1500);
	},

	stopPoll: function() {
		if (this.state.poll) {
			window.clearInterval(this.state.poll);
			this.state.poll = null;
		}
	},

	pollOnce: function() {
		var self = this;
		fs.exec('/usr/libexec/runtime-installer/log.sh', []).then(function(res) {
			var out = (res.stdout || '').trim(), r;
			try { r = JSON.parse(out); } catch (e) { return; }
			self.applyProgress(r);
			var log = document.getElementById('re-log');
			if (log) {
				log.textContent = r.text || '';
				log.scrollTop = log.scrollHeight;
			}
			if (r.done) {
				self.stopPoll();
				var btn = document.getElementById('re-install');
				if (btn) btn.disabled = false;
				var sb = document.getElementById('re-stop');
				if (sb) sb.disabled = true;
				var m = /__RTENV_DONE__ rc=(\d+)/.exec(r.text || '');
				if (m && m[1] === '130')
					self.setMsg(_('安装已手动停止，未完成的组件可再点对应行的「安装」续装'));
				else if (m && m[1] !== '0')
					self.setMsg(_('安装结束，但存在错误，请查看日志'), true);
				else
					self.setMsg(_('安装完成，重新登录 SSH 或执行 . /etc/profile.d/runtime-installer.sh 生效'));
				self.refresh();
			} else if (!r.running) {
				self.stopPoll();
				var b2 = document.getElementById('re-install');
				if (b2) b2.disabled = false;
				var s2 = document.getElementById('re-stop');
				if (s2) s2.disabled = true;
			}
		}).catch(function() { /* 忽略瞬时错误 */ });
	},

	refresh: function() {
		var self = this;
		return Promise.all([
			this.execJSON('/usr/libexec/runtime-installer/detect.sh'),
			this.execJSON('/usr/libexec/runtime-installer/status.sh')
		]).then(function(d) {
			var st = d[1] || {};
			self.state.status = st;
			COMPS.forEach(function(c) {
				var s = (st.comps || []).find(function(x) { return x.name === c.name; }) || {};
				var row = document.querySelector('.re-row[data-comp="' + c.name + '"]');
				if (!row) return;
				var badge = row.querySelector('.re-badge');
				if (badge) {
					badge.className = 're-badge' + (s.installed ? ' re-ok' : '');
					badge.textContent = s.installed ? (_('已安装') + ' ' + (s.version || '')) : _('未安装');
				}
				var btn = row.querySelector('.re-uninst');
				if (btn) btn.disabled = !s.installed;
				var ib = row.querySelector('.re-btn-inst');
				if (ib) {
					ib.textContent = s.installed ? _('重装') : _('安装');
					ib.title = s.installed ? _('已安装：点此可重装 / 切换版本') : _('只安装此运行时');
				}
			});
			// Java 行按最新状态刷新描述与体积
			var jselEl = document.getElementById('re-java-sel');
			var selV = st.java && st.java.sel ? st.java.sel : self.state.javaSel;
			self.state.javaSel = selV;
			if (jselEl && selV) jselEl.value = selV;
			if (st.java) {
				var m = (st.java.lts || []).filter(function(x) { return x.v === selV; })[0] || {};
				self.applyJava({ v: selV, vnd: m.vnd, size: m.size });
			}
		}).catch(function() {});
	},

	doUninstall: function(comp) {
		var self = this;
		if (!window.confirm(_('确定卸载') + ' ' + comp + _(' 吗？该目录下的文件会被删除。'))) return;
		this.setMsg(_('正在卸载…'));
		fs.exec('/usr/libexec/runtime-installer/uninstall.sh', [comp]).then(function() {
			self.setMsg(_('已卸载') + ' ' + comp);
			self.refresh();
		}).catch(function(e) { self.setMsg(_('卸载失败：') + e, true); });
	},

	doRemoveApp: function() {
		if (!window.confirm(_('这会移除应用界面与商店条目，已安装的运行时及其命令保持可用。如需彻底清除，请先逐个卸载运行时。继续？'))) return;
		fs.exec('/usr/libexec/runtime-installer/remove-app.sh', []).then(function() {
			document.body.innerHTML = '<div style="padding:40px;font-size:16px">'
				+ _('应用已移除，请刷新页面。') + '</div>';
		});
	},

	handleSaveApply: null,
	handleSave: null,
	handleReset: null
});

}


/* LinuxBox LuCI 页面：系统安装 / 切换 / 重装、仪表盘图表、独立 IP、root 密码 */

var SVGNS = 'http://www.w3.org/2000/svg';
var RING_C = 301.59;
var SRC_URL = 'https://github.com/HWYWL/LinuxBox';
var DRAFT_KEY = 'lbx:draft:v1';
var SNAP_KEY = 'lbx:snap:v1';
var SUB_KEY = 'lbx.sub:current';   // 当前选中的子系统 ID（默认 linuxbox）
var SUB_QS = 'lbxsub';             // 子系统深链参数：?lbxsub=<id>

function fmtBytes(b) {
	b = Number(b) || 0;
	if (b >= 1073741824) return (b / 1073741824).toFixed(2) + ' GB';
	if (b >= 1048576) return (b / 1048576).toFixed(1) + ' MB';
	if (b >= 1024) return Math.round(b / 1024) + ' KB';
	return b + ' B';
}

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

function setText(node, txt) {
	if (node && node.textContent !== txt) node.textContent = txt;
}

function setHTML(node, html) {
	if (node && node.__lbxHtml !== html) { node.__lbxHtml = html; node.innerHTML = html; }
}

function setWidth(node, pct) {
	if (!node) return;
	var w = clampNum(pct, 0, 100).toFixed(1) + '%';
	if (node.__lbxW !== w) { node.__lbxW = w; node.style.width = w; }
}

function prefersReduced() {
	try { return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches); } catch (e) { return false; }
}

function withTimeout(p, ms) {
	return new Promise(function(resolve, reject) {
		var done = false;
		var t = setTimeout(function() { if (!done) { done = true; reject(new Error('timeout')); } }, ms);
		Promise.resolve(p).then(function(v) {
			if (!done) { done = true; clearTimeout(t); resolve(v); }
		}, function(e) {
			if (!done) { done = true; clearTimeout(t); reject(e); }
		});
	});
}

function osLogoSVG(id, size) {
	var s = size || 54;
	if (id === 'debian') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#A80030"/>' +
			'<circle cx="32" cy="32" r="19" fill="none" stroke="#ffffff" stroke-width="4.6" stroke-linecap="round" stroke-dasharray="94 28" transform="rotate(-42 32 32)"/>' +
			'<circle cx="45" cy="21" r="4" fill="#ffffff"/>' +
			'<circle cx="25" cy="45" r="2.6" fill="#D70A53"/></svg>';
	}
	if (id === 'fedora') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#294172"/>' +
			'<path d="M41 15c-7-2-13 2-13 9v17c0 4-3 6-7 6" fill="none" stroke="#ffffff" stroke-width="5.4" stroke-linecap="round"/>' +
			'<path d="M26 31h15" fill="none" stroke="#ffffff" stroke-width="5.4" stroke-linecap="round"/>' +
			'<circle cx="44" cy="48" r="3.4" fill="#3C6EB4"/>' +
			'<circle cx="24" cy="48" r="3.4" fill="#3C6EB4"/></svg>';
	}
	if (id === 'rocky') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#10B981"/>' +
			'<path d="M8 49 L22 23 L32 39 L40 28 L56 49 Z" fill="#ffffff"/>' +
			'<path d="M22 23 L27 33 L23 34 L19 30 Z" fill="#D1FAE5"/>' +
			'<path d="M40 28 L45 36 L41 35 L37 37 Z" fill="#D1FAE5"/></svg>';
	}
	if (id === 'openeuler') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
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
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#7CC142"/>' +
			'<circle cx="32" cy="32" r="21" fill="#ffffff"/>' +
			'<path d="M19 38c4-10 12-15 21-14 5 .6 8 3 8 6 0 2-2 3.4-4.4 3.4 2.2 1.2 3.2 3.2 2.2 5.2-2 3.4-7.4 4.6-12.4 4.6-5.6 0-11.2-1.2-14.4-5.2z" fill="#7CC142"/>' +
			'<circle cx="37" cy="28" r="2.4" fill="#ffffff"/>' +
			'<path d="M23 41c4 3 10 4 16 3" fill="none" stroke="#ffffff" stroke-width="2" stroke-linecap="round"/></svg>';
	}
	if (id === 'opensuse') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#73BA25"/>' +
			'<ellipse cx="28" cy="32" rx="16" ry="11" fill="#ffffff"/>' +
			'<circle cx="42" cy="23.5" r="9" fill="#ffffff"/>' +
			'<circle cx="45" cy="21.5" r="2.7" fill="#73BA25"/>' +
			'<path d="M13 35c-4 4-5 9-1 13 4 4 11 2 12-3 1-3-1-6-4-6" fill="none" stroke="#ffffff" stroke-width="4.2" stroke-linecap="round"/></svg>';
	}
	if (id === 'arch') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#1793D1"/>' +
			'<path d="M32 9 L55 54 H43.6 L39.3 44.5 H24.7 L20.4 54 H9 Z" fill="#ffffff"/>' +
			'<path d="M32 25.5 L27.4 36 H36.6 Z" fill="#1793D1"/></svg>';
	}
	if (id === 'void') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#478061"/>' +
			'<circle cx="32" cy="32" r="19" fill="none" stroke="#ffffff" stroke-width="4.2"/>' +
			'<path d="M32 13 A19 19 0 0 1 32 51 Z" fill="#ffffff"/>' +
			'<circle cx="32" cy="32" r="6.2" fill="#478061"/></svg>';
	}
	if (id === 'gentoo') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#54487A"/>' +
			'<path d="M32 10 L50 21 V43 L32 54 L14 43 V21 Z" fill="none" stroke="#ffffff" stroke-width="3.4" stroke-linejoin="round"/>' +
			'<path d="M23 38 L32 18 L41 38 L32 33 Z" fill="#ffffff"/>' +
			'<circle cx="32" cy="24" r="3" fill="#8B7BC7"/></svg>';
	}
	if (id === 'alpine') {
		return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
			'<rect x="2" y="2" width="60" height="60" rx="16" fill="#0D597F"/>' +
			'<path d="M8 50 L25 18 L37 38 L44 27 L57 50 Z" fill="#ffffff"/>' +
			'<path d="M25 18 L31 29 L26 30 L22 27 Z" fill="#BFEFFF"/>' +
			'<path d="M44 27 L48 34 L44 33 L41 35 Z" fill="#BFEFFF"/></svg>';
	}
	/* ubuntu */
	return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-os-logo" aria-hidden="true">' +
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

function _themeMoonSVG() {
	return '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.5 14.5A8.5 8.5 0 0 1 9.5 3.5a8.5 8.5 0 1 0 11 11z"/></svg>';
}
function _themeSunSVG() {
	return '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4.2"/><path d="M12 2.5v2.2M12 19.3v2.2M2.5 12h2.2M19.3 12h2.2M5.2 5.2l1.6 1.6M17.2 17.2l1.6 1.6M18.8 5.2l-1.6 1.6M6.8 17.2l-1.6 1.6"/></svg>';
}

function brandLogoSVG(size) {
	var s = size || 46;
	return '<svg width="' + s + '" height="' + s + '" viewBox="0 0 64 64" class="lbx-brand-svg" aria-hidden="true">' +
		'<rect x="3" y="3" width="58" height="58" rx="17" fill="#18A3BA"/>' +
		'<rect x="3" y="3" width="58" height="58" rx="17" fill="none" stroke="rgba(255,255,255,.35)" stroke-width="1.5"/>' +
		'<path d="M17 22 L27 32 L17 42" fill="none" stroke="#ffffff" stroke-width="4.2" stroke-linecap="round" stroke-linejoin="round"/>' +
		'<path d="M33 42 L47 42" fill="none" stroke="#ffffff" stroke-width="4.2" stroke-linecap="round"/></svg>';
}

function sbxHeroSVG() {
	return '<svg viewBox="0 0 48 48" width="44" height="44" role="img" aria-label="沙箱">' +
		'<defs><linearGradient id="lbx-sbx-g" x1="0" y1="0" x2="1" y2="1">' +
		'<stop offset="0" stop-color="#0D9488"/><stop offset="0.55" stop-color="#14B8A6"/><stop offset="1" stop-color="#22C55E"/>' +
		'</linearGradient></defs>' +
		'<rect x="2" y="2" width="44" height="44" rx="13" fill="url(#lbx-sbx-g)"/>' +
		'<rect x="10" y="12" width="28" height="24" rx="6" fill="none" stroke="#ffffff" stroke-width="2.4" opacity="0.95"/>' +
		'<path d="M17 21l5 4-5 4" fill="none" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/>' +
		'<path d="M25.5 29h6.5" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round"/>' +
		'</svg>';
}

function stHeroSVG() {
	return '<svg viewBox="0 0 48 48" width="44" height="44" role="img" aria-label="存储">' +
		'<defs><linearGradient id="lbx-st-g" x1="0" y1="0" x2="1" y2="1">' +
		'<stop offset="0" stop-color="#0D9488"/><stop offset="0.55" stop-color="#14B8A6"/><stop offset="1" stop-color="#22C55E"/>' +
		'</linearGradient></defs>' +
		'<rect x="2" y="2" width="44" height="44" rx="13" fill="url(#lbx-st-g)"/>' +
		'<ellipse cx="24" cy="15" rx="12" ry="4.6" fill="none" stroke="#ffffff" stroke-width="2.3" opacity="0.95"/>' +
		'<path d="M12 15v8c0 2.5 5.4 4.6 12 4.6s12-2.1 12-4.6v-8" fill="none" stroke="#ffffff" stroke-width="2.3" stroke-linecap="round"/>' +
		'<path d="M12 23v8c0 2.5 5.4 4.6 12 4.6s12-2.1 12-4.6v-8" fill="none" stroke="#ffffff" stroke-width="2.3" stroke-linecap="round"/>' +
		'<circle cx="32.5" cy="27.6" r="1.6" fill="#ffffff"/>' +
		'</svg>';
}

function jbHeroSVG() {
	return '<svg viewBox="0 0 48 48" width="44" height="44" role="img" aria-label="定时任务">' +
		'<defs><linearGradient id="lbx-jb-g" x1="0" y1="0" x2="1" y2="1">' +
		'<stop offset="0" stop-color="#0D9488"/><stop offset="0.55" stop-color="#14B8A6"/><stop offset="1" stop-color="#22C55E"/>' +
		'</linearGradient></defs>' +
		'<rect x="2" y="2" width="44" height="44" rx="13" fill="url(#lbx-jb-g)"/>' +
		'<circle cx="24" cy="24" r="12.5" fill="none" stroke="#ffffff" stroke-width="2.3" opacity="0.95"/>' +
		'<path d="M24 16.2V24l5.4 3.3" fill="none" stroke="#ffffff" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/>' +
		'<path d="M24 7.2v2.6M40.8 24h-2.6M24 40.8v-2.6M7.2 24h2.6" stroke="#ffffff" stroke-width="2.1" stroke-linecap="round" opacity="0.9"/>' +
		'</svg>';
}

function hfmHeroSVG() {
	return '<svg viewBox="0 0 48 48" width="44" height="44" role="img" aria-label="文件管理">' +
		'<defs><linearGradient id="lbx-hfm-g" x1="0" y1="0" x2="1" y2="1">' +
		'<stop offset="0" stop-color="#0D9488"/><stop offset="0.55" stop-color="#14B8A6"/><stop offset="1" stop-color="#22C55E"/>' +
		'</linearGradient></defs>' +
		'<rect x="2" y="2" width="44" height="44" rx="13" fill="url(#lbx-hfm-g)"/>' +
		'<path d="M10 16.5c0-1.4 1.1-2.5 2.5-2.5h7.2c.8 0 1.5.35 2 .95l1.6 1.85h9.7c1.4 0 2.5 1.1 2.5 2.5v12.2c0 1.4-1.1 2.5-2.5 2.5h-20.5c-1.4 0-2.5-1.1-2.5-2.5z" fill="none" stroke="#ffffff" stroke-width="2.3" stroke-linejoin="round"/>' +
		'<path d="M10 21.5h28" stroke="#ffffff" stroke-width="2.1" stroke-linecap="round" opacity="0.9"/>' +
		'<path d="M17 28h12M17 32h8" stroke="#ffffff" stroke-width="2.1" stroke-linecap="round" opacity="0.9"/>' +
		'</svg>';
}

function hfmIco(name) {
	var p = {
		home: '<path d="M3.5 11.2 12 4l8.5 7.2"/><path d="M5.5 10v9.5h5V14h3v5.5h5V10"/>',
		download: '<path d="M12 4v11.5"/><path d="m7.5 11 4.5 4.5 4.5-4.5"/><path d="M4.5 19.5h15"/>',
		upload: '<path d="M12 19.5V8"/><path d="m7.5 12.5 4.5-4.5 4.5 4.5"/><path d="M4.5 4.5h15"/>',
		folder: '<path d="M3.5 7.2c0-.9.7-1.7 1.7-1.7h4.6c.5 0 1 .2 1.3.6l1.3 1.4h6.9c.9 0 1.7.7 1.7 1.7v8.6c0 .9-.7 1.7-1.7 1.7H5.2c-.9 0-1.7-.7-1.7-1.7z"/>',
		file: '<path d="M6 3.5h8l4.5 4.5v12.5H6z"/><path d="M14 3.5V8h4.5"/>',
		text: '<path d="M6 3.5h8l4.5 4.5v12.5H6z"/><path d="M14 3.5V8h4.5"/><path d="M9 12.5h6M9 16h6"/>',
		doc: '<path d="M6 3.5h8l4.5 4.5v12.5H6z"/><path d="M14 3.5V8h4.5"/><path d="M9 12.5h6M9 16h6"/>',
		image: '<rect x="3.5" y="5" width="17" height="14" rx="2.2"/><circle cx="8.7" cy="9.8" r="1.4"/><path d="m4.5 17 5-4.5 3.5 3 2.5-2 4 3.5"/>',
		video: '<rect x="3" y="5.5" width="13" height="13" rx="2.2"/><path d="m16 10 4.5-2.5v9L16 14"/>',
		music: '<path d="M9 17.5V6l9-2v11.5"/><circle cx="6.8" cy="17.5" r="2.3"/><circle cx="15.8" cy="15.5" r="2.3"/>',
		archive: '<path d="M4 7.2h16v12H4z"/><path d="M3 4.5h18v2.7H3z"/><path d="M12 9v3M10.5 12h3v2.4h-3z"/>',
		pkg: '<path d="m12 3.5 8 4.3v8.4l-8 4.3-8-4.3V7.8z"/><path d="m4.2 7.9 7.8 4.2 7.8-4.2M12 12.1v8.3"/>',
		link: '<path d="M10 14a4 4 0 0 0 5.6 0l2.9-2.9a4 4 0 0 0-5.6-5.6l-1.4 1.4"/><path d="M14 10a4 4 0 0 0-5.6 0l-2.9 2.9a4 4 0 0 0 5.6 5.6l1.4-1.4"/>',
		root: '<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c2.5 2.2 3.9 5.1 3.9 8.5s-1.4 6.3-3.9 8.5c-2.5-2.2-3.9-5.1-3.9-8.5S9.5 5.7 12 3.5z"/>',
		config: '<path d="M4 7h9M18.5 7H20M4 12h1.5M10.5 12H20M4 17h11M20 17h0"/><circle cx="15.5" cy="7" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="17.5" cy="17" r="2"/>',
		temp: '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>',
		mount: '<path d="M3.5 7.5h17v9h-17z"/><path d="M6.5 16.5v3M17.5 16.5v3"/><circle cx="16.5" cy="12" r="1" fill="currentColor" stroke="none"/>',
		web: '<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c2.5 2.2 3.9 5.1 3.9 8.5s-1.4 6.3-3.9 8.5c-2.5-2.2-3.9-5.1-3.9-8.5S9.5 5.7 12 3.5z"/>',
		back: '<path d="m14.5 5.5-6.5 6.5 6.5 6.5"/>',
		forward: '<path d="m9.5 5.5 6.5 6.5-6.5 6.5"/>',
		up: '<path d="M12 19.5V6"/><path d="m6 11.5 6-6 6 6"/>',
		refresh: '<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4.8h-4.8"/>',
		grid: '<rect x="4" y="4" width="6.5" height="6.5" rx="1.2"/><rect x="13.5" y="4" width="6.5" height="6.5" rx="1.2"/><rect x="4" y="13.5" width="6.5" height="6.5" rx="1.2"/><rect x="13.5" y="13.5" width="6.5" height="6.5" rx="1.2"/>',
		list: '<path d="M8 6h12M8 12h12M8 18h12"/><circle cx="4.2" cy="6" r="0.9" fill="currentColor" stroke="none"/><circle cx="4.2" cy="12" r="0.9" fill="currentColor" stroke="none"/><circle cx="4.2" cy="18" r="0.9" fill="currentColor" stroke="none"/>',
		eye: '<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="2.8"/>',
		folderplus: '<path d="M3.5 7.2c0-.9.7-1.7 1.7-1.7h4.6c.5 0 1 .2 1.3.6l1.3 1.4h6.9c.9 0 1.7.7 1.7 1.7v8.6c0 .9-.7 1.7-1.7 1.7H5.2c-.9 0-1.7-.7-1.7-1.7z"/><path d="M12 11.5v5M9.5 14h5"/>',
		fileplus: '<path d="M6 3.5h8l4.5 4.5v12.5H6z"/><path d="M14 3.5V8h4.5"/><path d="M12 11v6M9 14h6"/>',
		settings: '<circle cx="12" cy="12" r="3"/><path d="M19.4 13.5a1.7 1.7 0 0 0 .3 1.9l.1.1a2 2 0 1 1-2.9 2.9l-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.5V20a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.9.3l-.1.1a2 2 0 1 1-2.9-2.9l.1-.1a1.7 1.7 0 0 0 .3-1.9 1.7 1.7 0 0 0-1.5-1H4a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.9l-.1-.1a2 2 0 1 1 2.9-2.9l.1.1a1.7 1.7 0 0 0 1.9.3h.1a1.7 1.7 0 0 0 1-1.5V4a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.9-.3l.1-.1a2 2 0 1 1 2.9 2.9l-.1.1a1.7 1.7 0 0 0-.3 1.9v.1a1.7 1.7 0 0 0 1.5 1H20a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/>',
		copy: '<rect x="8.5" y="8.5" width="11.5" height="11.5" rx="2"/><path d="M5.5 15.5H5a1.5 1.5 0 0 1-1.5-1.5V5A1.5 1.5 0 0 1 5 3.5h9A1.5 1.5 0 0 1 15.5 5v.5"/>',
		cut: '<circle cx="6" cy="18" r="2.6"/><circle cx="18" cy="18" r="2.6"/><path d="m7.8 16.2 8.7-12.7M16.2 16.2 7.5 3.5"/>',
		paste: '<path d="M8.5 4.5h7v2.7h-7z"/><path d="M8.5 5.8H6.2c-.9 0-1.7.8-1.7 1.7v11c0 .9.8 1.7 1.7 1.7h11.6c.9 0 1.7-.8 1.7-1.7V7.5c0-.9-.8-1.7-1.7-1.7h-2.3"/><path d="M8 12h8M8 15.5h5"/>',
		trash: '<path d="M4.5 6.5h15M9.5 6.5V4.5h5v2M6.5 6.5l1 13h9l1-13M10 10.5v5M14 10.5v5"/>',
		edit: '<path d="M4.5 19.5h4l10-10a2.1 2.1 0 0 0-4-4l-10 10z"/><path d="M13 7l4 4"/>',
		hex: '<rect x="3.5" y="5" width="17" height="14" rx="2"/><path d="M7 9.5h2M7 14.5h2M11 9.5h2M11 14.5h2M15 9.5h2M15 14.5h2"/>',
		info: '<circle cx="12" cy="12" r="8.5"/><path d="M12 11v5.5"/><circle cx="12" cy="7.8" r="0.9" fill="currentColor" stroke="none"/>',
		lock: '<rect x="5" y="10.5" width="14" height="9.5" rx="2"/><path d="M8 10.5V8a4 4 0 0 1 8 0v2.5"/>',
		more: '<circle cx="5.5" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.3" fill="currentColor" stroke="none"/>',
		install: '<path d="M12 4v10"/><path d="m7.5 10 4.5 4 4.5-4"/><path d="M4.5 17.5h15v2h-15z"/>',
		play: '<circle cx="12" cy="12" r="8.5"/><path d="m10 8.5 5.5 3.5-5.5 3.5z" fill="currentColor" stroke="none" opacity="0.9"/>'
	}[name] || '<path d="M6 3.5h8l4.5 4.5v12.5H6z"/><path d="M14 3.5V8h4.5"/>';
	return '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + p + '</svg>';
}

function iconSVG(name) {
	var p = {
		disk: '<ellipse cx="12" cy="6.5" rx="7.5" ry="3.2"/><path d="M4.5 6.5v5c0 1.8 3.4 3.2 7.5 3.2s7.5-1.4 7.5-3.2v-5"/><path d="M4.5 11.5v5c0 1.8 3.4 3.2 7.5 3.2s7.5-1.4 7.5-3.2v-5"/>',
		mem: '<rect x="6" y="6" width="12" height="12" rx="2.2"/><path d="M9 3v3M15 3v3M9 18v3M15 18v3M3 9h3M3 15h3M18 9h3M18 15h3"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/>',
		cpu: '<path d="M4 15l4-6 3.5 4L15 6l5 9"/><path d="M3 19h18"/>',
		box: '<path d="M12 3l8 4.5v9L12 21l-8-4.5v-9z"/><path d="M4 7.5l8 4.5 8-4.5"/><path d="M12 12v9"/>'
	}[name] || '';
	return '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + p + '</svg>';
}

function ringSVG(id, c1) {
	return '<svg class="lbx-ring" viewBox="0 0 120 120" aria-hidden="true">' +
		'<circle class="lbx-ring-bg" cx="60" cy="60" r="48"/>' +
		'<circle class="lbx-ring-fg" id="lbx-ring-' + id + '" cx="60" cy="60" r="48" stroke="' + c1 + '" transform="rotate(-90 60 60)"/>' +
		'</svg>';
}

function eyeSVG(open) {
	if (open) {
		return '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
			'<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="3.2"/></svg>';
	}
	return '<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="3.2"/><path d="M4 4l16 16"/></svg>';
}

function copySVG() {
	return '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<rect x="9" y="9" width="11" height="11" rx="2.4"/><path d="M5 15h-.5A1.5 1.5 0 0 1 3 13.5v-9A1.5 1.5 0 0 1 4.5 3h9A1.5 1.5 0 0 1 15 4.5V5"/></svg>';
}

function closeSVG() {
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>';
}

function maximizeSVG() {
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<rect x="4" y="4" width="16" height="16" rx="2.5"/><path d="M9 4v5M4 9h5M15 20v-5M20 15h-5"/></svg>';
}

function restoreSVG() {
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<rect x="8.5" y="8.5" width="11.5" height="11.5" rx="2.2"/><path d="M5.5 15.5H4.5A2 2 0 0 1 2.5 13.5v-9A2 2 0 0 1 4.5 2.5h9a2 2 0 0 1 2 2v1"/></svg>';
}

function termSVG() {
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<rect x="2.5" y="4" width="19" height="16" rx="3"/><path d="M7 9.5l3 2.5-3 2.5M12.5 14.5h4.5"/></svg>';
}

function slidersSVG() {
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2.2"/><circle cx="9" cy="17" r="2.2"/></svg>';
}

function trashSVG() {
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<path d="M4 7h16M9.5 7V4.8a.8.8 0 0 1 .8-.8h3.4a.8.8 0 0 1 .8.8V7"/><path d="M6.5 7l.9 12.2a1 1 0 0 0 1 .8h7.2a1 1 0 0 0 1-.8L17.5 7"/><path d="M10 11v5M14 11v5"/></svg>';
}

function noteIconSVG(warn) {
	if (warn) {
		return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
			'<path d="M12 3.5L22 20H2z"/><path d="M12 10v4.5"/><circle cx="12" cy="17.2" r=".6" fill="currentColor"/></svg>';
	}
	return '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
		'<circle cx="12" cy="12" r="9.2"/><path d="M12 11v5.5"/><circle cx="12" cy="7.6" r=".7" fill="currentColor"/></svg>';
}

return view.extend({

	/* 顶部切换栏：子系统 / 运行环境安装器 */
	tab: 'linuxbox',
	tabViews: null,
	_tabBound: false,
	/* 多子系统：当前子系统 ID（默认 linuxbox；?lbxsub=<id> 或 localStorage 记忆） */
	subId: '',

	/* 从 URL / localStorage 解析当前子系统 ID（不含校验，未校验的非法值回退 linuxbox） */
	_subResolve: function() {
		var m = /[?&]lbxsub=([A-Za-z0-9_-]+)/.exec((typeof location !== 'undefined' ? (location.search || '') : ''));
		var sid = m ? m[1] : '';
		if (!sid) { try { sid = localStorage.getItem(SUB_KEY) || ''; } catch (e) { sid = ''; } }
		if (!/^[A-Za-z0-9_-]+$/.test(sid)) sid = 'linuxbox';
		/* 渲染阶段就确定 subId，之后 _subArgs/_subPersist 才带上正确的子系统 */
		this.subId = sid;
		return sid;
	},
	/* 把当前子系统写入 URL（replaceState，保留 #tab=runtime）与 localStorage */
	_subPersist: function(sid) {
		if (!/^[A-Za-z0-9_-]+$/.test(sid)) sid = 'linuxbox';
		this.subId = sid;
		try { localStorage.setItem(SUB_KEY, sid); } catch (e) {}
		try {
			if (typeof history !== 'undefined' && history.replaceState) {
				var h = location.hash || '';
				var base = location.href.replace(/#.*$/, '');
				base = base.replace(/([?&])lbxsub=[A-Za-z0-9_-]*/g, '$1').replace(/[?&]$/, '').replace(/\?&/, '?');
				history.replaceState(null, '', base + (sid && sid !== 'linuxbox' ? ((base.indexOf('?') >= 0 ? '&' : '?') + SUB_QS + '=' + encodeURIComponent(sid)) : '') + h);
			}
		} catch (e) {}
	},
	/* 命令参数：子系统非默认时追加 "-n <id>"（-n 可放在命令后） */
	_subArgs: function(args) {
		var a = (args || []).slice();
		if (this.subId && this.subId !== 'linuxbox') a.push('-n', this.subId);
		return a;
	},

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

	/* 子系统列表：list 输出被截断时改用后端写出的 /tmp/run/linuxbox/list.json */
	_listLoad: function() {
		return fs.exec('/usr/sbin/linuxbox', ['list']).then(function(res) {
			var out = (res && res.stdout) ? String(res.stdout).trim() : '';
			try { var j = JSON.parse(out); if (j && j.items) return j.items; } catch (e) { /* fallthrough */ }
			return fs.exec('/usr/sbin/linuxbox', ['list', 'file']).then(function() {
				return fs.read('/tmp/run/linuxbox/list.json');
			}).then(function(txt) {
				try { var j2 = JSON.parse(String(txt || '')); return (j2 && j2.items) ? j2.items : []; } catch (e2) { return []; }
			});
		}).catch(function() { return []; });
	},

	load: function() {
		/* 同标签页刷新时优先用最近 15 秒的快照立即渲染，随后立刻拉取实时状态 */
		var cached = null;
		var want = this._subResolve();
		try {
			cached = JSON.parse(sessionStorage.getItem(SNAP_KEY) || 'null');
			if (cached && cached.info && cached.info.ok && cached.catalog && cached.catalog.ok &&
				typeof cached.t === 'number' && (Date.now() - cached.t) < 15000 &&
				((cached.info.sub_id || 'linuxbox') === want)) {
				this._fromCache = true;
				this._cacheAt = cached.t;
				this.subId = want;
				return Promise.all([
					this._rtLoad(),
					this._listLoad()
				]).then(function(r) { return [cached.catalog, cached.info, r[0], r[1]]; });
			}
		} catch (e) { /* ignore */ }
		this._fromCache = false;
		var self = this;
		return this._listLoad().then(function(list) {
			/* localStorage / URL 里记住的子系统若已被删除，自动回退到默认子系统，避免 info -n 失败触发「状态读取失败」 */
			var ids = [];
			for (var i = 0; i < list.length; i++) if (list[i] && list[i].id) ids.push(list[i].id);
			if (ids.length && ids.indexOf(self.subId) < 0) {
				self.subId = 'linuxbox';
				try { localStorage.setItem(SUB_KEY, 'linuxbox'); } catch (e) {}
				try {
					if (typeof history !== 'undefined' && history.replaceState) {
						var base = location.href.replace(/#.*$/, '').replace(/([?&])lbxsub=[A-Za-z0-9_-]*/g, '$1').replace(/[?&]$/, '').replace(/\?&/, '?');
						history.replaceState(history.state || null, '', base + (location.hash || ''));
					}
				} catch (e2) {}
			}
			var lbxP = Promise.all([
				/* catalog 同样可能被 LuCI json.field 上限截断：带 file 兜底 + 重试 */
				self._fetchCatalogRetry(2),
				/* info 输出较大：带 file 兜底 + 有限重试 */
				self._fetchInfoRetry(3)
			]);
			var rtP = self._rtLoad();
			return Promise.all([lbxP, rtP]).then(function(r) {
				var cat = r[0][0] || {}, info = r[0][1] || {};
				if ((!cat.ok || !info.ok) && cached && cached.catalog && cached.catalog.ok && cached.info && cached.info.ok &&
					((cached.info.sub_id || 'linuxbox') === self.subId)) {
					/* 后端瞬时抖动：先用上一次可用快照渲染，不把整页替换成错误页；render 后立即刷新恢复 */
					self._fromCache = true;
					self._cacheAt = cached.t || Date.now();
					cat = cached.catalog;
					info = cached.info;
				}
				return [cat, info, r[1], list];
			});
		});
	},

	/* ---------- 顶部切换栏 & 运行环境安装器（内嵌） ---------- */
	_rtMake: function() {
		var cls = createRuntimeInstallerView();
		if (typeof cls === 'function' && cls.prototype) {
			try { return new cls(); } catch (e) { return Object.create(cls.prototype); }
		}
		return cls;
	},

	_rtLoad: function() {
		if (!this._rt) this._rt = this._rtMake();
		var v = this._rt;
		try {
			return Promise.resolve(v.load ? v.load() : []).catch(function() { return []; });
		} catch (e) { return Promise.resolve([]); }
	},

	tabInit: function() {
		var h = (typeof location !== 'undefined' && location.hash) ? location.hash : '';
		var q = (typeof location !== 'undefined' && location.search) ? location.search : '';
		var m = /[#&?](?:tab|view)=([a-z-]+)/i.exec(h + '&' + q);
		var t = m ? m[1].toLowerCase() : 'linuxbox';
		if (t !== 'runtime' && t !== 'sandbox' && t !== 'storage' && t !== 'jobs' && t !== 'files') t = 'linuxbox';
		this.tab = t;
		return t;
	},

	tabSet: function(t, opts) {
		t = (t === 'runtime' || t === 'sandbox' || t === 'storage' || t === 'jobs' || t === 'files') ? t : 'linuxbox';
		if (this.tab === t) return;
		this.tab = t;
		try {
			if (typeof history !== 'undefined' && history.replaceState) {
				var base = location.href.replace(/#.*$/, '').replace(/[?&]tab=[a-z-]+/i, '');
				history.replaceState(null, '', base + (t === 'linuxbox' ? '' : '#tab=' + t));
			}
		} catch (e) { /* ignore */ }
		this._tabApply(t, opts || {});
	},

	_tabApply: function(t, opts) {
		var st = this.state;
		var lbxPanel = (this.el && this.el.tabLbx) || document.getElementById('lbx-tab-linuxbox');
		var rtPanel = (this.el && this.el.tabRt) || document.getElementById('lbx-tab-runtime');
		var sbPanel = (this.el && this.el.tabSb) || document.getElementById('lbx-tab-sandbox');
		var stPanel = (this.el && this.el.tabSt) || document.getElementById('lbx-tab-storage');
		var jbPanel = (this.el && this.el.tabJb) || document.getElementById('lbx-tab-jobs');
		var fmPanel = (this.el && this.el.tabFm) || document.getElementById('lbx-tab-files');
		if (!lbxPanel || !rtPanel || !sbPanel || !stPanel || !jbPanel || !fmPanel) return;
		var isRt = (t === 'runtime');
		var isSb = (t === 'sandbox');
		var isSt = (t === 'storage');
		var isJb = (t === 'jobs');
		var isFm = (t === 'files');
		var isLbx = !isRt && !isSb && !isSt && !isJb && !isFm;
		// 面板切换：active 属性 + 交叉淡入
		lbxPanel.hidden = !isLbx;
		rtPanel.hidden = !isRt;
		sbPanel.hidden = !isSb;
		stPanel.hidden = !isSt;
		jbPanel.hidden = !isJb;
		fmPanel.hidden = !isFm;
		if (this.el && this.el.subBar) this.el.subBar.hidden = !isLbx;
		lbxPanel.classList.toggle('lbx-tab-on', isLbx);
		rtPanel.classList.toggle('lbx-tab-on', isRt);
		sbPanel.classList.toggle('lbx-tab-on', isSb);
		stPanel.classList.toggle('lbx-tab-on', isSt);
		jbPanel.classList.toggle('lbx-tab-on', isJb);
		fmPanel.classList.toggle('lbx-tab-on', isFm);
		var tabBtns = (this.el && this.el.root ? this.el.root : document).querySelectorAll('.lbx-tab');
		for (var i = 0; i < tabBtns.length; i++) {
			var b = tabBtns[i];
			var on = (b.getAttribute('data-tab') === t);
			b.classList.toggle('lbx-tab-active', on);
			b.setAttribute('aria-selected', on ? 'true' : 'false');
		}
		// 子系统视图：切到「运行环境安装器 / 沙箱 / 存储」时暂停 LinuxBox 轮询与终端会话，回到子系统时恢复
		if (st) {
			if (!isLbx) {
				if (this.timer) { clearTimeout(this.timer); this.timer = null; }
				if (this._term) { try { this._termClose(this._term); } catch (e) {} }
			} else if (typeof opts.prev === 'undefined' || opts.prev !== 'linuxbox') {
				this.startPoll(true);
			}
		}
		// 运行环境安装器：首次显示时渲染，之后刷新
		if (isRt) this._rtEnsure(opts && opts.rtData, this.el && this.el.tabRt);
		else if (this._rt) { try { this._rt.stopPoll && this._rt.stopPoll(); } catch (e) {} }
		// 沙箱：首次显示时构建，之后轮询列表
		if (isSb) this._sbxEnsure();
		else this._sbxStopPoll();
		// 存储：首次显示时构建并加载容量总览，之后每次进入刷新
		if (isSt) { if (!this._stMounted) this._stEnsure(); else this._stRefresh(); }
		else this._stStopPoll();
		// 定时任务：首次显示时构建并加载，之后每次进入刷新；离开时停止轮询并作废未完成请求
		if (isJb) { if (!this._jbMounted) this._jbEnsure(); else this._jbRefresh(); }
		else if (this._jbStopPoll) this._jbStopPoll();
		// 文件管理：首次显示时构建并加载快速访问与主目录，之后每次进入刷新
		if (isFm) { if (!this._hfmMounted) this._hfmEnsure(); else this._hfmRefresh(); }
		else if (this._hfmStopPoll) this._hfmStopPoll();
	},

	_rtEnsure: function(data, hostOverride) {
		var host = hostOverride || (this.el && this.el.tabRt) || document.getElementById('lbx-tab-runtime');
		if (!host) return;
		if (!this._rt) this._rt = this._rtMake();
		var v = this._rt;
		if (!this._rtMounted) {
			var d = data || v._pendingData;
			if (!d || !d.length) {
				// 深链/首次直接进入：异步补数据再渲染
				var self2 = this;
				if (!this._rtLoading) {
					this._rtLoading = true;
					this._rtLoad().then(function(rd) {
						self2._rtLoading = false;
						self2._rtEnsure(rd, host);
					});
				}
				return;
			}
			var node;
			try { node = v.render ? v.render(d) : null; } catch (e) { node = null; }
			if (!node) return;
			host.innerHTML = '';
			host.appendChild(node);
			this._rtMounted = true;
			// 运行环境里的绑定在 render 的 setTimeout(0) 里执行，确保它在当前渲染后进行
			window.setTimeout(function() {
				try { if (v.bind && node && node.isConnected) { /* 原 render 里已自带 bind() */ } } catch (e) {}
			}, 0);
		} else {
			try { v.refresh && v.refresh(); } catch (e) {}
			try {
				// 切换回 runtime 时若安装仍在运行，恢复轮询
				if (v.state && v.state.poll == null) {
					fs.exec('/usr/libexec/runtime-installer/log.sh', []).then(function(res) {
						try {
							var r = JSON.parse(((res && res.stdout) || '').trim());
							if (r && r.running) { if (v.showLog) v.showLog(true); if (v.startPoll) v.startPoll(); }
						} catch (e2) {}
					}).catch(function() {});
				}
			} catch (e) {}
		}
	},

	/* ---------- 沙箱：一次性隔离运行脚本 / 二进制（lbx-sandbox CGI） ---------- */
	_sbxAjax: function(qs, opt) {
		opt = opt || {};
		var init = { method: opt.method || 'GET', credentials: 'same-origin', cache: 'no-store' };
		if (init.method === 'POST') init.headers = { 'Content-Type': 'application/octet-stream' };
		if (typeof opt.body !== 'undefined' && opt.body !== null) init.body = opt.body;
		return fetch('/cgi-bin/lbx-sandbox?' + qs, init).then(function(res) {
			if (res && res.status === 404) return { ok: false, error: '沙箱接口不可用：未找到 /cgi-bin/lbx-sandbox（请重新安装 LinuxBox 以部署 lbx-sandbox CGI）' };
			return res.text();
		}).then(function(txt) {
			if (txt && typeof txt === 'object') return txt;
			try {
				var j = JSON.parse(txt);
				return (j && typeof j === 'object') ? j : { ok: false, error: '接口返回格式异常' };
			} catch (e) {
				return { ok: false, error: '沙箱接口暂不可用（请确认已重新安装 LinuxBox 以部署 lbx-sandbox CGI）' };
			}
		}).catch(function(e) {
			return { ok: false, error: '请求失败：' + (e && e.message ? e.message : e) };
		});
	},

	_sbxStopPoll: function() {
		if (this._sbxTimer) { clearTimeout(this._sbxTimer); this._sbxTimer = null; }
	},

	_sbxHasRunning: function() {
		var items = (this._sbxData && this._sbxData.items) || [];
		for (var i = 0; i < items.length; i++) if (items[i] && items[i].state !== 'done') return true;
		return false;
	},

	_sbxKick: function() {
		if (this.tab !== 'sandbox') return;
		if (this._sbxReq) { this._sbxKickSoon = true; return; }
		this._sbxPoll();
	},

	_sbxStartPoll: function(delay) {
		var self = this;
		this._sbxStopPoll();
		if (this.tab !== 'sandbox' || document.hidden) return;
		var wait = (typeof delay === 'number') ? delay : (this._sbxHasRunning() ? 1000 : 3500);
		this._sbxTimer = window.setTimeout(function() {
			self._sbxTimer = null;
			self._sbxPoll();
		}, wait);
	},

	_sbxPoll: function() {
		var self = this;
		if (this.tab !== 'sandbox' || this._sbxReq) return;
		this._sbxReq = true;
		this._sbxAjax('action=list').then(function(j) {
			self._sbxReq = false;
			self._sbxData = j || { ok: false, items: [] };
			if (self.tab !== 'sandbox') return;
			self._sbxRenderList();
			var cur = self._sbxSel;
			if (cur && self._sbxFind(cur)) self._sbxFetchLog(cur);
			self._sbxStartPoll(self._sbxKickSoon ? 60 : undefined);
			self._sbxKickSoon = false;
		});
	},

	_sbxFetchLog: function(id) {
		var self = this;
		this._sbxLogReq = this._sbxLogReq || {};
		if (!id || this._sbxLogReq[id]) return;
		this._sbxLogReq[id] = true;
		this._sbxAjax('action=log&id=' + encodeURIComponent(id)).then(function(j) {
			self._sbxLogReq[id] = false;
			if (!j || !j.ok) return;
			var cur = self._sbxLogs[id] || (self._sbxLogs[id] = { log: '', size: 0, truncated: false });
			cur.log = String(j.log || '');
			cur.size = j.size || 0;
			cur.truncated = !!j.truncated;
			if (self._sbxSel === id) self._sbxApplyLog(id);
		});
	},

	_sbxApplyLog: function(id) {
		var el = this._sbxEl;
		if (!el || !el.log) return;
		var cur = this._sbxLogs[id];
		if (!cur) return;
		var pre = el.log;
		var nearBottom = (pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30);
		if (pre.__lbxLog !== cur.log) {
			pre.__lbxLog = cur.log;
			pre.textContent = cur.log;
			if (cur.log) pre.scrollTop = pre.scrollHeight;
			else if (pre.__lbxLogInit) pre.scrollTop = 0;
		} else if (cur.log && nearBottom) {
			pre.scrollTop = pre.scrollHeight;
		}
		pre.__lbxLogInit = true;
		if (el.logEmpty) el.logEmpty.hidden = !!cur.log;
	},

	_sbxElapsed: function(it) {
		if (!it) return 0;
		if (it.duration_ms > 0) return it.duration_ms / 1000;
		if (!it.started_at) return 0;
		return Math.max(0, (Date.now() / 1000) - it.started_at);
	},

	_sbxDur: function(sec) {
		sec = Number(sec) || 0;
		if (sec <= 0) return '—';
		if (sec < 1) return Math.round(sec * 1000) + ' 毫秒';
		if (sec < 60) return (Math.round(sec * 10) / 10).toFixed(1).replace(/\.0$/, '') + ' 秒';
		return fmtDur(Math.round(sec));
	},

	_sbxClock: function(ts) {
		ts = Number(ts) || 0;
		if (!ts) return '';
		var d = new Date(ts * 1000), now = new Date();
		var p = function(n) { return (n < 10 ? '0' : '') + n; };
		var sameDay = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
		return (sameDay ? '' : p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ') + p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
	},

	_sbxFind: function(id) {
		var items = (this._sbxData && this._sbxData.items) || [];
		for (var i = 0; i < items.length; i++) if (items[i] && items[i].id === id) return items[i];
		return null;
	},

	_sbxStatus: function(it) {
		if (!it) return { label: '未知', cls: 'mute' };
		if (it.state !== 'done') {
			if (it.state === 'running') return { label: '运行中', cls: 'run' };
			if (it.state === 'queued' || !it.phase || it.phase === '等待启动') return { label: '排队中', cls: 'info' };
			return { label: '准备中', cls: 'info' };
		}
		if (it.kept_as || it.converted) return { label: '已保留为子系统', cls: 'ok' };
		switch (it.status) {
			case 'ok': return { label: '完成', cls: 'ok' };
			case 'timeout': return { label: '超时终止', cls: 'warn' };
			case 'oom': return { label: '内存超限', cls: 'err' };
			case 'stopped': return { label: '已停止', cls: 'mute' };
			case 'failed': return { label: '启动失败', cls: 'err' };
			default: return { label: '执行失败', cls: 'err' };
		}
	},

	_sbxEnsure: function() {
		var host = (this.el && this.el.tabSb) || document.getElementById('lbx-tab-sandbox');
		if (!host) return;
		if (!this._sbxMounted || !host.firstChild) {
			this._sbxBuild(host);
			this._sbxMounted = true;
		}
		this._sbxStartPoll(0);
	},

	_sbxBuild: function(host) {
		var self = this;
		this._sbxSrc = 'paste';
		this._sbxMode = 'net';
		this._sbxFile = null;
		this._sbxSel = null;
		this._sbxLogs = {};
		this._sbxLogReq = {};
		this._sbxData = this._sbxData || { ok: false, items: [] };

		var el = {};
		this._sbxEl = el;

		var srcBtn = function(src, label) {
			return E('button', { 'class': 'lbx-sbx-src-tab' + (src === 'paste' ? ' lbx-sbx-src-on' : ''), type: 'button', role: 'tab', 'aria-selected': src === 'paste' ? 'true' : 'false', 'data-sbx-src': src }, label);
		};
		var netCard = function(mode, title, desc) {
			var on = (mode === 'net');
			return E('button', { 'class': 'lbx-sbx-net' + (on ? ' lbx-sbx-net-on' : ''), type: 'button', role: 'radio', 'aria-checked': on ? 'true' : 'false', 'data-sbx-net': mode }, [
				E('span', { 'class': 'lbx-sbx-net-head' }, [
					E('span', { 'class': 'lbx-sbx-radio', 'aria-hidden': 'true' }),
					E('b', {}, title)
				]),
				E('span', { 'class': 'lbx-sbx-net-desc' }, desc)
			]);
		};

		/* 1) 介绍条 */
		var hero = E('div', { 'class': 'lbx-sbx-hero' }, [
			E('span', { 'class': 'lbx-sbx-hero-ico', 'aria-hidden': 'true' }),
			E('div', { 'class': 'lbx-sbx-hero-txt' }, [
				E('div', { 'class': 'lbx-sbx-hero-title' }, [ '沙箱 ', E('small', {}, 'ONE-SHOT SANDBOX') ]),
				E('div', { 'class': 'lbx-sbx-hero-sub' }, '一次性隔离运行脚本或二进制：独立 netns + chroot + cgroup v2，可限制内存、CPU 与时长；实时查看输出、网络访问与文件变更。退出即销毁，也可一键保留为子系统。')
			]),
			E('div', { 'class': 'lbx-sbx-hero-chips' }, [
				E('span', {}, 'Alpine 3.22.8'),
				E('span', {}, '独立 netns'),
				E('span', {}, 'chroot'),
				E('span', {}, 'cgroup v2')
			])
		]);

		/* 2) 运行表单 */
		el.code = E('textarea', { 'class': 'lbx-sbx-code', id: 'lbx-sbx-code', rows: '7', spellcheck: 'false', autocomplete: 'off', placeholder: '#!/bin/sh\necho "hello from sandbox"\nuname -a\nip addr' });
		el.fileInput = E('input', { type: 'file', id: 'lbx-sbx-file', 'class': 'lbx-sbx-fileinput' });
		el.fileInfo = E('div', { 'class': 'lbx-sbx-fileinfo', id: 'lbx-sbx-fileinfo', hidden: '' }, [
			E('span', {}, [ '已选择：', E('b', { id: 'lbx-sbx-filename' }, '') ]),
			E('button', { type: 'button', id: 'lbx-sbx-fileclear' }, '清除')
		]);
		el.fileName = el.fileInfo.querySelector('#lbx-sbx-filename');
		el.fileClear = el.fileInfo.querySelector('#lbx-sbx-fileclear');
		el.url = E('input', { 'class': 'lbx-input lbx-sbx-url', id: 'lbx-sbx-url', type: 'text', placeholder: 'https://example.com/script.sh', spellcheck: 'false', autocomplete: 'off' });

		el.mem = E('input', { 'class': 'lbx-input', id: 'lbx-sbx-mem', type: 'number', value: '256', min: '32', max: '4096', inputmode: 'numeric', step: '1' });
		el.cpu = E('input', { 'class': 'lbx-input', id: 'lbx-sbx-cpu', type: 'number', value: '50', min: '1', max: '800', inputmode: 'numeric', step: '1' });
		el.timeout = E('input', { 'class': 'lbx-input', id: 'lbx-sbx-timeout', type: 'number', value: '30', min: '1', max: '3600', inputmode: 'numeric', step: '1' });
		el.name = E('input', { 'class': 'lbx-input', id: 'lbx-sbx-name', type: 'text', placeholder: '可选，如 hello-test', maxlength: '16', spellcheck: 'false', autocomplete: 'off' });
		el.keep = E('input', { type: 'checkbox', id: 'lbx-sbx-keep' });
		el.netNote = E('div', { 'class': 'lbx-sbx-note', id: 'lbx-sbx-netnote' }, '仅出网：可经网关 DNS 解析并访问公网，nft 规则阻断访问局域网、路由器管理页与私网网段。');
		el.dockTitle = E('b', { id: 'lbx-sbx-dock-title' }, '粘贴脚本或命令');
		el.dockSub = E('small', { id: 'lbx-sbx-dock-sub' }, '');
		el.runBtn = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-lg', type: 'button', id: 'lbx-sbx-run' }, '运行沙箱');

		var formCard = E('div', { 'class': 'lbx-card lbx-sbx-form' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-sbx-card-title' }, '新建运行'),
					E('div', { 'class': 'lbx-sbx-card-sub' }, '粘贴脚本、上传文件或填写脚本链接；未勾选「退出后保留环境」时，运行结束立即销毁 rootfs、网络与 cgroup，不残留任何文件。')
				]),
				E('button', { 'class': 'lbx-sbx-linkbtn', type: 'button', id: 'lbx-sbx-sample' }, '填入示例脚本')
			]),
			E('div', { 'class': 'lbx-sbx-src-tabs', role: 'tablist', 'aria-label': '脚本来源' }, [
				srcBtn('paste', '粘贴脚本'),
				srcBtn('file', '上传文件'),
				srcBtn('url', 'URL 链接')
			]),
			E('div', { 'class': 'lbx-sbx-pane', 'data-pane': 'paste' }, [ el.code ]),
			E('div', { 'class': 'lbx-sbx-pane', 'data-pane': 'file', hidden: '' }, [
				E('label', { 'class': 'lbx-sbx-drop', for: 'lbx-sbx-file' }, [
					el.fileInput,
					E('span', { 'class': 'lbx-sbx-drop-ico', 'aria-hidden': 'true' }, '⇪'),
					E('span', { 'class': 'lbx-sbx-drop-txt' }, [
						E('b', {}, '点击选择脚本或二进制文件'),
						E('small', {}, 'shell / Python 等脚本（#!/bin/sh、#!/usr/bin/env python3…）或静态编译 ELF 二进制，最大 12 MB')
					])
				]),
				el.fileInfo
			]),
			E('div', { 'class': 'lbx-sbx-pane', 'data-pane': 'url', hidden: '' }, [
				el.url,
				E('div', { 'class': 'lbx-sbx-hint' }, '由 OpenWrt 宿主下载脚本（最长 30 秒），随后复制进沙箱离线执行；基础系统 Alpine minirootfs 首次运行自动下载并校验。')
			]),
			E('div', { 'class': 'lbx-sbx-label' }, '网络模式'),
			E('div', { 'class': 'lbx-sbx-nets', role: 'radiogroup', 'aria-label': '网络模式' }, [
				netCard('none', '完全断网', '仅有 lo 回环，无网卡、无默认路由，任何网络访问都会失败'),
				netCard('net', '仅出网', '可访问互联网（DNS / HTTP）；nft 规则阻断局域网、路由器管理页与私网网段'),
				netCard('lan', '可访问局域网', '接入 br-lan 通过 DHCP 获取地址，可访问路由器与局域网内设备')
			]),
			el.netNote,
			E('div', { 'class': 'lbx-sbx-grid' }, [
				E('div', { 'class': 'lbx-sbx-field' }, [ E('label', { for: 'lbx-sbx-mem' }, '内存上限（MB）'), el.mem, E('small', {}, '32 – 4096，超出即 OOM 终止') ]),
				E('div', { 'class': 'lbx-sbx-field' }, [ E('label', { for: 'lbx-sbx-cpu' }, 'CPU 上限（%）'), el.cpu, E('small', {}, '相对单核百分比，100 = 1 核') ]),
				E('div', { 'class': 'lbx-sbx-field' }, [ E('label', { for: 'lbx-sbx-timeout' }, '超时（秒）'), el.timeout, E('small', {}, '1 – 3600，到时强制终止') ]),
				E('div', { 'class': 'lbx-sbx-field' }, [ E('label', { for: 'lbx-sbx-name' }, '名称（可选）'), el.name, E('small', {}, '最多 16 个字符，便于在记录中识别') ])
			]),
			E('label', { 'class': 'lbx-sbx-keep', for: 'lbx-sbx-keep' }, [
				el.keep,
				E('span', { 'class': 'lbx-sbx-keep-txt' }, [
					E('b', {}, '退出后保留环境（可保留为子系统）'),
					E('small', {}, '运行结束后暂存 rootfs 以便一键「保留为子系统」（默认关闭开机自启，可在子系统页启动、进入终端或 SSH）；不勾选则退出即销毁，不留痕迹。')
				])
			]),
			E('div', { 'class': 'lbx-sbx-dock' }, [
				E('div', { 'class': 'lbx-sbx-dock-info' }, [ el.dockTitle, el.dockSub ]),
				el.runBtn
			])
		]);

		/* 3) 运行记录 */
		el.count = E('span', { 'class': 'lbx-sbx-count', id: 'lbx-sbx-count' }, '0');
		el.base = E('div', { 'class': 'lbx-sbx-card-sub', id: 'lbx-sbx-base' }, '');
		el.items = E('div', { 'class': 'lbx-sbx-items', id: 'lbx-sbx-items' }, []);
		var listCard = E('div', { 'class': 'lbx-card lbx-sbx-listcard' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-sbx-card-title' }, [ '运行记录 ', el.count ]),
					el.base
				]),
				E('div', { 'class': 'lbx-sbx-listacts' }, [
					E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-sbx-refresh' }, '刷新')
				])
			]),
			el.items
		]);

		/* 4) 详情 */
		el.dTitle = E('b', { 'class': 'lbx-sbx-detail-title', id: 'lbx-sbx-d-title' }, '');
		el.dBadge = E('span', { 'class': 'lbx-sbx-badge lbx-sbx-badge-mute', id: 'lbx-sbx-d-badge' }, '');
		el.dErr = E('div', { 'class': 'lbx-sbx-err', id: 'lbx-sbx-d-err', hidden: '' }, '');
		el.dStats = E('div', { 'class': 'lbx-sbx-stats', id: 'lbx-sbx-d-stats' }, []);
		el.log = E('pre', { 'class': 'lbx-sbx-log', id: 'lbx-sbx-d-log', tabindex: '0' }, '');
		el.logEmpty = E('div', { 'class': 'lbx-sbx-empty lbx-sbx-empty-sm', id: 'lbx-sbx-d-logempty', hidden: '' }, '');
		el.logSub = E('span', { 'class': 'lbx-sbx-blk-sub', id: 'lbx-sbx-logsub' }, '');
		el.conns = E('div', { 'class': 'lbx-sbx-conns', id: 'lbx-sbx-d-conns' }, []);
		el.connSub = E('span', { 'class': 'lbx-sbx-blk-sub', id: 'lbx-sbx-d-connsub' }, '');
		el.files = E('div', { 'class': 'lbx-sbx-files', id: 'lbx-sbx-d-files' }, []);
		el.fileSub = E('span', { 'class': 'lbx-sbx-blk-sub', id: 'lbx-sbx-d-filesub' }, '');
		el.detail = E('div', { 'class': 'lbx-card lbx-sbx-detail', id: 'lbx-sbx-detail', hidden: '' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-sbx-detail-head' }, [ el.dTitle, el.dBadge ]),
				E('div', { 'class': 'lbx-sbx-detail-acts' }, [
					E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-sbx-d-close' }, '收起')
				])
			]),
			el.dErr,
			el.dStats,
			E('div', { 'class': 'lbx-sbx-blk' }, [
				E('div', { 'class': 'lbx-sbx-blk-head' }, [ E('b', {}, '实时输出'), el.logSub ]),
				el.log,
				el.logEmpty
			]),
			E('div', { 'class': 'lbx-sbx-two' }, [
				E('div', { 'class': 'lbx-sbx-blk' }, [
					E('div', { 'class': 'lbx-sbx-blk-head' }, [ E('b', {}, '网络访问记录'), el.connSub ]),
					el.conns
				]),
				E('div', { 'class': 'lbx-sbx-blk' }, [
					E('div', { 'class': 'lbx-sbx-blk-head' }, [ E('b', {}, '文件变更'), el.fileSub ]),
					el.files
				])
			])
		]);

		host.appendChild(hero);
		host.appendChild(formCard);
		host.appendChild(listCard);
		host.appendChild(el.detail);

		try { var ico = hero.querySelector('.lbx-sbx-hero-ico'); if (ico) ico.innerHTML = sbxHeroSVG(); } catch (e) { /* ignore */ }

		/* 事件绑定 */
		var srcTabs = formCard.querySelectorAll('.lbx-sbx-src-tab');
		for (var si = 0; si < srcTabs.length; si++) {
			(srcTabs[si]).addEventListener('click', function() { self._sbxSetSrc(this.getAttribute('data-sbx-src')); });
		}
		var netCards = formCard.querySelectorAll('.lbx-sbx-net');
		for (var ni = 0; ni < netCards.length; ni++) {
			(netCards[ni]).addEventListener('click', function() { self._sbxSetNet(this.getAttribute('data-sbx-net')); });
		}
		formCard.querySelector('#lbx-sbx-sample').addEventListener('click', function() { self._sbxFillSample(); });
		el.code.addEventListener('input', function() { self._sbxUpdateDock(); });
		el.code.addEventListener('keydown', function(ev) {
			if ((ev.ctrlKey || ev.metaKey) && ev.key === 'Enter') { ev.preventDefault(); self._sbxRun(); }
		});
		el.fileInput.addEventListener('change', function() {
			self._sbxFile = (el.fileInput.files && el.fileInput.files[0]) || null;
			self._sbxRenderFileInfo();
		});
		el.fileClear.addEventListener('click', function(ev) { ev.preventDefault(); self._sbxClearFile(); });
		el.url.addEventListener('input', function() { self._sbxUpdateDock(); });
		el.url.addEventListener('keydown', function(ev) {
			if (ev.key === 'Enter') { ev.preventDefault(); self._sbxRun(); }
		});
		[el.mem, el.cpu, el.timeout, el.name].forEach(function(n) { n.addEventListener('input', function() { self._sbxUpdateDock(); }); });
		el.keep.addEventListener('change', function() { self._sbxUpdateDock(); });
		el.runBtn.addEventListener('click', function() { self._sbxRun(); });
		listCard.querySelector('#lbx-sbx-refresh').addEventListener('click', function() {
			self._sbxKickSoon = true;
			self._sbxKick();
		});
		el.items.addEventListener('click', function(ev) {
			var t = ev.target;
			if (!t || !t.closest) return;
			var btn = t.closest('[data-sbx-act]');
			var row = t.closest('[data-sbx-id]');
			var id = (btn && btn.getAttribute('data-sbx-id')) || (row && row.getAttribute('data-sbx-id'));
			if (btn && id) { ev.preventDefault(); ev.stopPropagation(); self._sbxAct(btn.getAttribute('data-sbx-act'), id); return; }
			if (row && id) self._sbxSelect(id);
		});
		el.items.addEventListener('keydown', function(ev) {
			if (ev.key !== 'Enter' && ev.key !== ' ') return;
			var row = ev.target && ev.target.closest ? ev.target.closest('[data-sbx-id]') : null;
			if (!row || (ev.target && ev.target.closest('[data-sbx-act]'))) return;
			ev.preventDefault();
			self._sbxSelect(row.getAttribute('data-sbx-id'));
		});
		el.detail.querySelector('#lbx-sbx-d-close').addEventListener('click', function() { self._sbxSelect(null); });

		this._sbxRenderList();
		this._sbxRenderFileInfo();
		this._sbxUpdateDock();
	},

	_sbxSetSrc: function(src) {
		if (src !== 'paste' && src !== 'file' && src !== 'url') src = 'paste';
		this._sbxSrc = src;
		var el = this._sbxEl;
		if (!el || !el.code) return;
		var host = el.code.closest ? el.code.closest('.lbx-sbx-form') : null;
		if (!host) return;
		var tabs = host.querySelectorAll('.lbx-sbx-src-tab');
		for (var i = 0; i < tabs.length; i++) {
			var on = tabs[i].getAttribute('data-sbx-src') === src;
			tabs[i].classList.toggle('lbx-sbx-src-on', on);
			tabs[i].setAttribute('aria-selected', on ? 'true' : 'false');
		}
		var panes = host.querySelectorAll('.lbx-sbx-pane');
		for (var p = 0; p < panes.length; p++) {
			panes[p].hidden = panes[p].getAttribute('data-pane') !== src;
		}
		this._sbxUpdateDock();
	},

	_sbxSetNet: function(mode) {
		if (mode !== 'none' && mode !== 'net' && mode !== 'lan') mode = 'net';
		this._sbxMode = mode;
		var el = this._sbxEl;
		if (!el || !el.netNote) return;
		var host = el.netNote.closest ? el.netNote.closest('.lbx-sbx-form') : null;
		if (!host) return;
		var cards = host.querySelectorAll('.lbx-sbx-net');
		for (var i = 0; i < cards.length; i++) {
			var on = cards[i].getAttribute('data-sbx-net') === mode;
			cards[i].classList.toggle('lbx-sbx-net-on', on);
			cards[i].setAttribute('aria-checked', on ? 'true' : 'false');
		}
		setText(el.netNote, mode === 'none'
			? '完全断网：沙箱内只有 lo 回环网卡，无默认路由，任何网络访问都会失败。'
			: (mode === 'lan'
				? '可访问局域网：新建 veth 接入 br-lan 并走 DHCP 获取地址，可访问路由器与局域网内设备。'
				: '仅出网：可经网关 DNS 解析并访问公网，nft 规则阻断访问局域网、路由器管理页与私网网段。'));
		this._sbxUpdateDock();
	},

	_sbxNumVal: function(node, min, max, def) {
		var v = parseInt((node && node.value) || '', 10);
		if (isNaN(v)) v = def;
		return Math.max(min, Math.min(max, v));
	},

	_sbxUpdateDock: function() {
		var el = this._sbxEl;
		if (!el || !el.dockSub) return;
		var src = this._sbxSrc || 'paste';
		var ready = false;
		if (src === 'paste') ready = !!(el.code && el.code.value && el.code.value.trim());
		else if (src === 'file') ready = !!this._sbxFile;
		else ready = /^https?:\/\//i.test(((el.url && el.url.value) || '').trim());
		setText(el.dockTitle, ready ? '配置就绪' : (src === 'paste' ? '粘贴脚本或命令' : (src === 'file' ? '选择脚本或二进制文件' : '填写脚本链接')));
		var mem = this._sbxNumVal(el.mem, 32, 4096, 256);
		var cpu = this._sbxNumVal(el.cpu, 1, 800, 50);
		var to = this._sbxNumVal(el.timeout, 1, 3600, 30);
		var mode = this._sbxMode || 'net';
		var netName = mode === 'none' ? '完全断网' : (mode === 'lan' ? '可访问局域网' : '仅出网');
		setText(el.dockSub, '内存 ' + mem + ' MB · CPU ' + cpu + '% · 超时 ' + to + ' 秒 · ' + netName + (el.keep && el.keep.checked ? ' · 退出后保留环境' : ' · 退出即销毁'));
	},

	_sbxFillSample: function() {
		var el = this._sbxEl;
		if (!el || !el.code) return;
		this._sbxSetSrc('paste');
		el.code.value = '#!/bin/sh\n' +
			'echo "hello from LinuxBox sandbox"\n' +
			'echo "uid=$(id -u)  kernel=$(uname -r)"\n' +
			'echo "--- interfaces ---"\n' +
			'ip -o addr 2>/dev/null || ifconfig 2>/dev/null || true\n' +
			'echo "--- outbound test ---"\n' +
			'wget -qO- -T 3 http://mirrors.tuna.tsinghua.edu.cn/ 2>/dev/null | head -c 100; echo\n' +
			'echo "done"\n';
		this._sbxUpdateDock();
		try { el.code.focus(); } catch (e) { /* ignore */ }
	},

	_sbxClearFile: function() {
		this._sbxFile = null;
		var el = this._sbxEl;
		if (el && el.fileInput) { try { el.fileInput.value = ''; } catch (e) { /* ignore */ } }
		this._sbxRenderFileInfo();
	},

	_sbxRenderFileInfo: function() {
		var el = this._sbxEl;
		if (!el || !el.fileInfo) return;
		if (!this._sbxFile) {
			el.fileInfo.hidden = true;
			setText(el.fileName, '');
		} else {
			el.fileInfo.hidden = false;
			setText(el.fileName, this._sbxFile.name + '（' + fmtBytes(this._sbxFile.size) + '）');
		}
		this._sbxUpdateDock();
	},

	_sbxFileBytes: function(f) {
		if (f && typeof f.arrayBuffer === 'function') return f.arrayBuffer();
		return new Promise(function(resolve, reject) {
			var r = new FileReader();
			r.onload = function() { resolve(r.result); };
			r.onerror = function() { reject(r.error || new Error('读取文件失败')); };
			r.readAsArrayBuffer(f);
		});
	},

	_sbxSetRunBtn: function(busy) {
		var btn = this._sbxEl && this._sbxEl.runBtn;
		if (!btn) return;
		btn.disabled = !!busy;
		setText(btn, busy ? '正在启动…' : '运行沙箱');
	},

	_sbxRun: function() {
		if (this._sbxRunBusy) return;
		var self = this;
		var el = this._sbxEl;
		if (!el || !el.runBtn) return;
		var src = this._sbxSrc || 'paste';
		var mode = this._sbxMode || 'net';
		var mem = this._sbxNumVal(el.mem, 32, 4096, 256);
		var cpu = this._sbxNumVal(el.cpu, 1, 800, 50);
		var to = this._sbxNumVal(el.timeout, 1, 3600, 30);
		el.mem.value = String(mem); el.cpu.value = String(cpu); el.timeout.value = String(to);
		var name = ((el.name && el.name.value) || '').trim().slice(0, 16);
		var keep = !!(el.keep && el.keep.checked);
		var qs = 'action=run&net=' + encodeURIComponent(mode) + '&mem=' + mem + '&cpu=' + cpu + '&timeout=' + to + '&keep=' + (keep ? '1' : '0') + (name ? '&name=' + encodeURIComponent(name) : '');
		var bodyP;
		if (src === 'paste') {
			var text = (el.code && el.code.value) || '';
			if (!text.trim()) { this.toast('请粘贴要运行的脚本或命令', 'warn', 3000); return; }
			if (text.length > 12 * 1024 * 1024) { this.toast('脚本内容过大（最大 12 MB）', 'err', 3600); return; }
			qs += '&kind=auto';
			bodyP = Promise.resolve(text);
		} else if (src === 'file') {
			var f = this._sbxFile;
			if (!f) { this.toast('请先选择脚本或二进制文件', 'warn', 3000); return; }
			if (f.size > 12 * 1024 * 1024) { this.toast('文件过大（最大 12 MB）', 'err', 3600); return; }
			bodyP = this._sbxFileBytes(f);
		} else {
			var url = ((el.url && el.url.value) || '').trim();
			if (!/^https?:\/\//i.test(url)) { this.toast('请输入 http:// 或 https:// 开头的链接', 'warn', 3200); return; }
			qs += '&kind=auto&url=' + encodeURIComponent(url);
			bodyP = Promise.resolve(null);
		}
		this._sbxRunBusy = true;
		this._sbxSetRunBtn(true);
		bodyP.then(function(body) {
			return self._sbxAjax(qs, { method: 'POST', body: (body === null || typeof body === 'undefined') ? '' : body });
		}).catch(function(e) {
			return { ok: false, error: '读取内容失败：' + (e && e.message ? e.message : e) };
		}).then(function(j) {
			self._sbxRunBusy = false;
			self._sbxSetRunBtn(false);
			if (!j || !j.ok) {
				self.toast('运行失败：' + ((j && j.error) || '未知错误'), 'err', 6000);
				return;
			}
			self.toast('沙箱已启动：' + (j.name || j.id) + '（' + j.id + '）', 'ok', 3200);
			self._sbxSel = j.id;
			self._sbxLogs[j.id] = { log: '', size: 0, truncated: false };
			if (src === 'paste' && el.code) el.code.value = '';
			if (src === 'file') self._sbxClearFile();
			if (el.log) { el.log.__lbxLog = ''; el.log.__lbxLogInit = false; el.log.textContent = ''; }
			self._sbxRenderDetail();
			self._sbxKickSoon = true;
			self._sbxKick();
			try { el.detail.scrollIntoView({ block: 'nearest', behavior: prefersReduced() ? 'auto' : 'smooth' }); } catch (e) { /* ignore */ }
		});
	},

	_sbxSelect: function(id) {
		this._sbxSel = id || null;
		var el = this._sbxEl;
		if (id) {
			if (!this._sbxLogs[id]) this._sbxLogs[id] = { log: '', size: 0, truncated: false };
			if (el && el.log) { el.log.__lbxLog = ''; el.log.__lbxLogInit = false; el.log.textContent = ''; el.log.scrollTop = 0; }
			this._sbxFetchLog(id);
			var it = this._sbxFind(id);
			if (it && it.state !== 'done') this._sbxStartPoll(700);
		}
		this._sbxRenderList();
		if (id && el && el.detail) {
			try { el.detail.scrollIntoView({ block: 'nearest', behavior: prefersReduced() ? 'auto' : 'smooth' }); } catch (e) { /* ignore */ }
		}
	},

	_sbxAct: function(act, id) {
		if (!act || !id) return;
		if (act === 'detail') { this._sbxSelect(id); return; }
		if (act === 'stop') { this._sbxStop(id); return; }
		if (act === 'rm') { this._sbxRemove(id); return; }
		if (act === 'keep') { this._sbxKeep(id); return; }
		if (act === 'open') {
			var it = this._sbxFind(id);
			if (it && it.kept_as) this._sbxOpenSub(it.kept_as);
			return;
		}
	},

	_sbxStop: function(id) {
		var self = this;
		this._sbxActBusy = this._sbxActBusy || {};
		if (this._sbxActBusy[id]) return;
		this._sbxActBusy[id] = 'stop';
		this.toast('正在停止沙箱 ' + id + '…', '', 2500);
		this._sbxAjax('action=stop&id=' + encodeURIComponent(id), { method: 'POST', body: '' }).then(function(j) {
			self._sbxActBusy[id] = null;
			if (!j || !j.ok) { self.toast('停止失败：' + ((j && j.error) || '未知错误'), 'err', 5000); return; }
			self.toast('已停止沙箱 ' + id, 'ok', 2600);
			self._sbxKickSoon = true;
			self._sbxKick();
		});
	},

	_sbxRemove: function(id) {
		var self = this;
		var it = this._sbxFind(id) || {};
		var extra = (it.state !== 'done') ? '该沙箱正在运行，将先被停止。' : '';
		this.modalConfirm('删除沙箱记录', '确定删除沙箱「' + (it.name || id) + '」（' + id + '）吗？' + extra + '将清理日志与暂存的 rootfs，已保留的子系统不受影响。', '删除', 'danger', function() {
			if (self._sbxActBusy && self._sbxActBusy[id]) return;
			self._sbxActBusy = self._sbxActBusy || {};
			self._sbxActBusy[id] = 'rm';
			self._sbxAjax('action=rm&id=' + encodeURIComponent(id), { method: 'POST', body: '' }).then(function(j) {
				self._sbxActBusy[id] = null;
				if (!j || !j.ok) { self.toast('删除失败：' + ((j && j.error) || '未知错误'), 'err', 5000); return; }
				if (self._sbxSel === id) self._sbxSel = null;
				self.toast('已删除沙箱 ' + id, 'ok', 2400);
				self._sbxKickSoon = true;
				self._sbxKick();
			});
		});
	},

	_sbxKeep: function(id) {
		var self = this;
		var it = this._sbxFind(id) || {};
		if (it.converted || it.kept_as) { this.toast('该沙箱已保留为子系统：' + (it.kept_as || ''), '', 3000); return; }
		var defName = String(it.name || '').replace(/^沙箱$/, '');
		if (!defName) defName = 'sbx' + String(id).replace(/^sb/, '');
		defName = defName.slice(0, 16);
		this.modalPrompt('保留为子系统', '将沙箱当前文件系统保存为一个新的子系统（默认关闭开机自启，可在「子系统」页启动、进入终端或 SSH）。请输入子系统名称（最多 16 个字符）：', defName, '保留', function(v) {
			var nm = String(v || '').trim().slice(0, 16);
			self._sbxKeepDo(id, nm);
		}, '取消');
	},

	_sbxKeepDo: function(id, nm) {
		var self = this;
		if (this._sbxActBusy && this._sbxActBusy[id]) return;
		this._sbxActBusy = this._sbxActBusy || {};
		this._sbxActBusy[id] = 'keep';
		this.toast('正在保留为子系统…', '', 5000);
		var qs = 'action=keep&id=' + encodeURIComponent(id) + (nm ? '&name=' + encodeURIComponent(nm) : '');
		this._sbxAjax(qs, { method: 'POST', body: '' }).then(function(j) {
			self._sbxActBusy[id] = null;
			if (!j || !j.ok) { self.toast('保留失败：' + ((j && j.error) || '未知错误'), 'err', 6500); return; }
			self.toast('已保留为子系统「' + (j.name || id) + '」（' + j.sub_id + '）', 'ok', 4200);
			try { self._reloadSubs(); } catch (e) { /* ignore */ }
			self._sbxKickSoon = true;
			self._sbxKick();
		});
	},

	_sbxOpenSub: function(subId) {
		if (!subId) return;
		var self = this;
		this.tabSet('linuxbox');
		window.setTimeout(function() {
			try { self._reloadSubs(); } catch (e) { /* ignore */ }
			try { self._switchSub(subId, { force: true }); } catch (e) { /* ignore */ }
		}, 160);
	},

	_sbxRenderList: function() {
		var el = this._sbxEl;
		if (!el || !el.items) return;
		var self = this;
		var j = this._sbxData || {};
		var items = (j && j.items) || [];
		setText(el.count, String(items.length));
		if (el.base) {
			if (!j.ok) setText(el.base, (j.error || '沙箱接口不可用'));
			else setText(el.base, (j.base_ready ? '基础环境已缓存（Alpine ' + (j.base_version || '') + '）' : '首次运行自动下载并校验基础环境（Alpine ' + (j.base_version || '') + '）') + ' · 同时最多运行 ' + (j.max_active || 4) + ' 个');
		}
		while (el.items.firstChild) el.items.removeChild(el.items.firstChild);
		if (!j.ok) {
			el.items.appendChild(E('div', { 'class': 'lbx-sbx-empty' }, [
				E('b', {}, '无法获取沙箱列表'),
				E('small', {}, j.error || '请确认已重新安装 LinuxBox 与 lbx-sandbox CGI')
			]));
			this._sbxRenderDetail();
			return;
		}
		if (!items.length) {
			el.items.appendChild(E('div', { 'class': 'lbx-sbx-empty' }, [
				E('b', {}, '还没有运行记录'),
				E('small', {}, '在上方粘贴脚本或上传文件，点击「运行沙箱」即可在隔离环境中执行。')
			]));
		}
		var exists = false;
		for (var i = 0; i < items.length; i++) {
			if (items[i].id === this._sbxSel) exists = true;
			el.items.appendChild(this._sbxRow(items[i]));
		}
		if (!exists) this._sbxSel = null;
		this._sbxRenderDetail();
	},

	_sbxRow: function(it) {
		var self = this;
		var stt = this._sbxStatus(it);
		var running = (it.state !== 'done');
		var on = (it.id === this._sbxSel);
		var netName = it.net_mode === 'none' ? '完全断网' : (it.net_mode === 'lan' ? '可访问局域网' : '仅出网');
		var durSec = running ? this._sbxElapsed(it) : Math.max(0, (it.duration_ms || 0) / 1000);
		var meta = [];
		meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, '网络'), netName ]));
		meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, '内存'), (it.mem_mb || 0) + ' MB' ]));
		meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, 'CPU'), (it.cpu_pct || 0) + '%' ]));
		meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, '超时'), (it.timeout_sec || 0) + ' 秒' ]));
		meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, running ? '已运行' : '耗时'), this._sbxDur(durSec) ]));
		if (!running) meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, '退出码'), String(it.exit_code == null ? '—' : it.exit_code) ]));
		if (it.peak_kb) meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, '峰值内存'), fmtKB(it.peak_kb) ]));
		if (it.ip) meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, 'IP'), it.ip ]));
		if (it.kept_as) meta.push(E('span', { 'class': 'lbx-sbx-mchip' }, [ E('i', {}, '子系统'), it.kept_as ]));

		var acts = [];
		if (running) acts.push(E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-danger-ghost', type: 'button', 'data-sbx-act': 'stop', 'data-sbx-id': it.id }, '停止'));
		if (!running && !(it.kept_as || it.converted) && it.has_rootfs) acts.push(E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-keep', type: 'button', 'data-sbx-act': 'keep', 'data-sbx-id': it.id }, '保留为子系统'));
		if (it.kept_as) acts.push(E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-keep', type: 'button', 'data-sbx-act': 'open', 'data-sbx-id': it.id }, '前往子系统'));
		acts.push(E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-sbx-act': 'detail', 'data-sbx-id': it.id }, '详情'));
		acts.push(E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-danger-ghost', type: 'button', 'data-sbx-act': 'rm', 'data-sbx-id': it.id }, '删除'));

		return E('div', { 'class': 'lbx-sbx-item' + (on ? ' lbx-sbx-item-on' : '') + (running ? ' lbx-sbx-item-run' : ''), 'data-sbx-id': it.id, role: 'button', tabindex: '0', 'aria-label': (it.name || it.id) + ' ' + stt.label + '，点击查看详情' }, [
			E('div', { 'class': 'lbx-sbx-item-main' }, [
				E('div', { 'class': 'lbx-sbx-item-top' }, [
					E('span', { 'class': 'lbx-sbx-badge lbx-sbx-badge-' + stt.cls }, running ? [ E('i', { 'class': 'lbx-sbx-pulse', 'aria-hidden': 'true' }), stt.label ] : stt.label),
					E('b', { 'class': 'lbx-sbx-name' }, it.name || '沙箱'),
					E('code', { 'class': 'lbx-sbx-idtxt' }, it.id),
					E('span', { 'class': 'lbx-sbx-time' }, this._sbxClock(it.created_at))
				]),
				E('div', { 'class': 'lbx-sbx-meta' }, meta)
			]),
			E('div', { 'class': 'lbx-sbx-item-acts' }, acts)
		]);
	},

	_sbxRenderDetail: function() {
		var el = this._sbxEl;
		if (!el || !el.detail) return;
		var it = this._sbxFind(this._sbxSel);
		if (!it) { el.detail.hidden = true; return; }
		el.detail.hidden = false;
		var running = (it.state !== 'done');
		var stt = this._sbxStatus(it);
		setText(el.dTitle, (it.name || '沙箱') + ' · ' + it.id);
		setText(el.dBadge, stt.label);
		el.dBadge.className = 'lbx-sbx-badge lbx-sbx-badge-' + stt.cls;
		if (it.error) { el.dErr.hidden = false; setText(el.dErr, it.error); } else el.dErr.hidden = true;

		/* 统计卡片 */
		var cells = [];
		var addCell = function(label, val) { cells.push(E('div', { 'class': 'lbx-sbx-stat' }, [ E('small', {}, label), E('b', {}, val) ])); };
		addCell('状态 / 阶段', it.phase || stt.label);
		addCell('耗时', this._sbxDur(running ? this._sbxElapsed(it) : Math.max(0, (it.duration_ms || 0) / 1000)));
		addCell('退出码', running ? '—' : (it.exit_code >= 0 ? String(it.exit_code) : (it.signal ? '信号 ' + it.signal : '—')));
		addCell('峰值内存', it.peak_kb ? (fmtKB(it.peak_kb) + ' / ' + (it.mem_mb || 0) + ' MB') : '—');
		addCell('CPU 时间', it.cpu_ms ? ((it.cpu_ms / 1000).toFixed(2) + ' 秒') : '—');
		addCell('网络收发', '↓ ' + fmtBytes(it.net_rx) + '  ↑ ' + fmtBytes(it.net_tx));
		addCell('IP 地址', it.ip || (it.net_mode === 'none' ? '无网络' : '—'));
		addCell('创建时间', this._sbxClock(it.created_at) || '—');
		while (el.dStats.firstChild) el.dStats.removeChild(el.dStats.firstChild);
		for (var c = 0; c < cells.length; c++) el.dStats.appendChild(cells[c]);

		/* 输出日志 */
		setText(el.logSub, running ? '运行中 · 约 1 秒自动刷新（Ctrl+Enter 提交）' : (it.state === 'done' ? '最终输出' : '等待输出'));
		var cur = this._sbxLogs[it.id] || { log: '' };
		if (el.log.__lbxLog !== cur.log) { el.log.__lbxLog = cur.log; el.log.textContent = cur.log; if (cur.log) el.log.scrollTop = el.log.scrollHeight; }
		el.logEmpty.hidden = !!cur.log;
		if (!cur.log) setText(el.logEmpty, running ? '程序尚未输出内容，稍候自动刷新…' : '（无输出）');

		/* 网络访问记录 */
		var conns = it.conns || [];
		while (el.conns.firstChild) el.conns.removeChild(el.conns.firstChild);
		if (!conns.length) {
			el.conns.appendChild(E('div', { 'class': 'lbx-sbx-empty lbx-sbx-empty-sm' }, it.net_mode === 'none' ? '完全断网模式，无网络连接' : (running ? '尚未检测到网络连接' : '未检测到对外连接')));
			setText(el.connSub, '0 条');
		} else {
			for (var k = 0; k < conns.length; k++) el.conns.appendChild(E('span', { 'class': 'lbx-sbx-conn' }, String(conns[k])));
			var ct = it.conns_total || conns.length;
			setText(el.connSub, '共 ' + ct + ' 条' + (ct > conns.length ? '（显示前 ' + conns.length + ' 条）' : ''));
		}

		/* 文件变更 */
		var f = it.files || {};
		var add = f.added || [], mod = f.modified || [], del = f.deleted || [];
		var at = f.added_total || add.length, mt = f.modified_total || mod.length, dt = f.deleted_total || del.length;
		var ft = at + mt + dt;
		while (el.files.firstChild) el.files.removeChild(el.files.firstChild);
		if (!ft) {
			el.files.appendChild(E('div', { 'class': 'lbx-sbx-empty lbx-sbx-empty-sm' }, running ? '运行结束后对比文件系统变更' : '未检测到文件系统变更'));
			setText(el.fileSub, '0 项');
		} else {
			setText(el.fileSub, '新增 ' + at + ' · 修改 ' + mt + ' · 删除 ' + dt);
			var grp = function(label, mark, cls, arr, total) {
				if (!total) return;
				var list = [];
				for (var x = 0; x < arr.length; x++) list.push(E('code', {}, String(arr[x])));
				el.files.appendChild(E('div', { 'class': 'lbx-sbx-fgrp' }, [
					E('div', { 'class': 'lbx-sbx-fhead' }, [
						E('i', { 'class': 'lbx-sbx-fdot' + (cls ? ' ' + cls : '') }, mark),
						label + ' ' + total + (total > arr.length ? '（显示前 ' + arr.length + ' 条）' : '')
					]),
					E('div', { 'class': 'lbx-sbx-flist' }, list)
				]));
			};
			grp('新增文件', '+', '', add, at);
			grp('修改文件', '~', 'lbx-sbx-fdot-mod', mod, mt);
			grp('删除文件', '-', 'lbx-sbx-fdot-del', del, dt);
		}
	},

	/* ---------- 存储：数据卷与容量清理（lbx-storage CGI） ---------- */
	_stAjax: function(qs, opt) {
		opt = opt || {};
		var init = { method: opt.method || 'GET', credentials: 'same-origin', cache: 'no-store' };
		if (init.method === 'POST') init.headers = { 'Content-Type': 'application/octet-stream' };
		if (typeof opt.body !== 'undefined' && opt.body !== null) init.body = opt.body;
		return fetch('/cgi-bin/lbx-storage?' + qs, init).then(function(res) {
			if (res && res.status === 404) return { ok: false, error: '存储接口不可用：未找到 /cgi-bin/lbx-storage（请重新安装 LinuxBox 以部署 lbx-storage CGI）' };
			return res.text();
		}).then(function(txt) {
			if (txt && typeof txt === 'object') return txt;
			try {
				var j = JSON.parse(txt);
				return (j && typeof j === 'object') ? j : { ok: false, error: '接口返回格式异常' };
			} catch (e) {
				return { ok: false, error: '存储接口暂不可用（请确认已重新安装 LinuxBox 以部署 lbx-storage CGI）' };
			}
		}).catch(function(e) {
			return { ok: false, error: '请求失败：' + (e && e.message ? e.message : e) };
		});
	},

	_stStopPoll: function() {
		this._stSeq = (this._stSeq || 0) + 1;
		this._stLoading = false;
		this._stAgain = false;
	},

	_stEnsure: function() {
		var host = (this.el && this.el.tabSt) || document.getElementById('lbx-tab-storage');
		if (!host) return;
		if (!this._stMounted) {
			this._stBuild(host);
			this._stMounted = true;
		}
		if (!this._stData) this._stRefresh();
	},

	_stSetBusy: function(busy) {
		var el = this._stEl;
		if (!el || !el.refreshBtn) return;
		el.refreshBtn.disabled = !!busy;
		setText(el.refreshBtn, busy ? '统计中…' : '刷新');
	},

	_stRefresh: function() {
		var self = this;
		if (this._stLoading) { this._stAgain = true; return; }
		this._stLoading = true;
		var seq = ++this._stSeq;
		this._stSetBusy(true);
		this._stAjax('action=overview').then(function(j) {
			if (seq !== self._stSeq) { self._stLoading = false; self._stAgain = false; return; }
			self._stLoading = false;
			self._stSetBusy(false);
			if (!j || !j.ok) {
				var msg = (j && j.error) || '未知错误';
				if (self.tab === 'storage') self.toast('存储信息加载失败：' + msg, 'err', 5200);
				if (!self._stData) self._stData = { ok: false, error: msg, volumes: [], subsystems: [], backups: [] };
				self._stRender();
				if (self._stAgain) { self._stAgain = false; self._stRefresh(); }
				return;
			}
			self._stData = j;
			self._stRender();
			if (self._stAgain) { self._stAgain = false; self._stRefresh(); }
		});
	},

	_stBuild: function(host) {
		var self = this;
		var el = {};
		this._stEl = el;
		this._stData = null;
		this._stLoading = false;
		this._stAgain = false;
		this._stSeq = 0;

		var hero = E('div', { 'class': 'lbx-st-hero' }, [
			E('span', { 'class': 'lbx-st-hero-ico', 'aria-hidden': 'true' }),
			E('div', { 'class': 'lbx-st-hero-txt' }, [
				E('div', { 'class': 'lbx-st-hero-title' }, [ '存储 ', E('small', {}, 'VOLUMES & CAPACITY') ]),
				E('div', { 'class': 'lbx-st-hero-sub' }, '把数据盘、USB 或 NAS 上的目录作为数据卷挂进子系统（bind mount，支持只读与多子系统共享）；查看数据盘、子系统、备份与缓存占用，一键清理旧备份与包管理器缓存。')
			]),
			E('div', { 'class': 'lbx-st-hero-chips' }, [
				E('span', {}, '数据卷'),
				E('span', {}, 'bind mount'),
				E('span', {}, '读写 / 只读'),
				E('span', {}, '容量清理')
			])
		]);
		try { hero.querySelector('.lbx-st-hero-ico').innerHTML = stHeroSVG(); } catch (e) { /* ignore */ }

		el.refreshBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-st-refresh' }, '刷新');
		el.capBox = E('div', { 'class': 'lbx-st-capbox', id: 'lbx-st-cap' }, [
			E('div', { 'class': 'lbx-st-loading', id: 'lbx-st-loading' }, '正在统计各子系统占用…')
		]);
		var capCard = E('div', { 'class': 'lbx-card lbx-st-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-st-card-title' }, '容量概览'),
					E('div', { 'class': 'lbx-st-card-sub' }, '数据盘剩余空间，以及各子系统 rootfs / 备份 / 包管理器缓存占用')
				]),
				E('div', { 'class': 'lbx-st-acts' }, [ el.refreshBtn ])
			]),
			el.capBox
		]);

		el.volCount = E('span', { 'class': 'lbx-st-count', id: 'lbx-st-volcount' }, '0');
		el.volList = E('div', { 'class': 'lbx-st-vols', id: 'lbx-st-vols' }, []);
		var addBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-primary', type: 'button', id: 'lbx-st-vol-add' }, '新建数据卷');
		var volCard = E('div', { 'class': 'lbx-card lbx-st-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-st-card-title' }, [ '数据卷 ', el.volCount ]),
					E('div', { 'class': 'lbx-st-card-sub' }, '宿主目录 bind mount 进子系统：启动时自动挂载、停止时自动卸载，运行中修改立即生效；文件始终保存在宿主目录，删除数据卷不会删除源文件。')
				]),
				E('div', { 'class': 'lbx-st-acts' }, [ addBtn ])
			]),
			el.volList
		]);

		el.cleanBox = E('div', { 'class': 'lbx-st-clean', id: 'lbx-st-clean' }, [
			E('div', { 'class': 'lbx-st-loading' }, '正在读取占用信息…')
		]);
		var cleanCard = E('div', { 'class': 'lbx-card lbx-st-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-st-card-title' }, '容量清理'),
					E('div', { 'class': 'lbx-st-card-sub' }, '清理前显示预计释放空间并二次确认；仅清理可再生成的备份与缓存，子系统文件、数据卷源目录与已安装的运行环境不受影响。')
				])
			]),
			el.cleanBox
		]);

		host.appendChild(hero);
		host.appendChild(capCard);
		host.appendChild(volCard);
		host.appendChild(cleanCard);

		el.refreshBtn.addEventListener('click', function() { self._stRefresh(); });
		addBtn.addEventListener('click', function() { self._stVolEdit(null); });
		el.volList.addEventListener('click', function(ev) {
			var t = ev.target;
			if (!t || !t.closest) return;
			var btn = t.closest('[data-st-act]');
			if (!btn) return;
			ev.preventDefault();
			self._stVolAct(btn.getAttribute('data-st-act'), btn.getAttribute('data-st-id'));
		});
		el.cleanBox.addEventListener('click', function(ev) {
			var t = ev.target;
			if (!t || !t.closest) return;
			var btn = t.closest('[data-st-clean]');
			if (!btn || btn.disabled) return;
			ev.preventDefault();
			self._stCleanAsk(btn.getAttribute('data-st-clean'), btn.getAttribute('data-st-sub') || '');
		});
	},

	_stRender: function() {
		var ov = this._stData || {};
		var el = this._stEl;
		if (!el) return;
		var vols = ov.volumes || [];
		setText(el.volCount, String(vols.length));
		this._stRenderCap(ov);
		this._stRenderVols(ov);
		this._stRenderClean(ov);
	},

	_stRenderCap: function(ov) {
		var box = this._stEl && this._stEl.capBox;
		if (!box) return;
		box.innerHTML = '';
		var fs = ov.fs;
		if (!fs) {
			box.appendChild(E('div', { 'class': 'lbx-st-empty' }, '无法读取容量信息：' + ((ov && ov.error) || '未知错误')));
			return;
		}
		var total = Number(fs.total_kb) || 0;
		var used = Number(fs.used_kb) || 0;
		var avail = Number(fs.avail_kb) || 0;
		var pct = total > 0 ? Math.max(0, Math.min(100, Math.round(used * 100 / total))) : 0;
		var tone = pct >= 90 ? ' lbx-st-bar-err' : (pct >= 75 ? ' lbx-st-bar-warn' : '');
		var fill = E('span', { 'class': 'lbx-st-bar-fill' + tone });
		fill.style.width = pct + '%';
		var tmp = ov.tmp || {};
		box.appendChild(E('div', { 'class': 'lbx-st-fs' }, [
			E('div', { 'class': 'lbx-st-fs-head' }, [
				E('div', { 'class': 'lbx-st-fs-main' }, [ E('b', {}, fmtBytes(used * 1024)), ' 已用 / 共 ', E('b', {}, fmtBytes(total * 1024)) ]),
				E('div', { 'class': 'lbx-st-fs-pct' }, pct + '%')
			]),
			E('div', { 'class': 'lbx-st-bar', role: 'progressbar', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(pct) }, [ fill ]),
			E('div', { 'class': 'lbx-st-fs-meta' }, [
				E('span', {}, [ '可用 ', E('b', {}, fmtBytes(avail * 1024)) ]),
				E('span', {}, [ '数据目录 ', E('code', {}, String(ov.data_dir || fs.mount || '')) ]),
				E('span', {}, [ '/tmp ', E('b', {}, fmtBytes((Number(tmp.used_kb) || 0) * 1024)), ' / ', fmtBytes((Number(tmp.total_kb) || 0) * 1024), '（沙箱缓存）' ])
			])
		]));

		var subs = ov.subsystems || [];
		if (!subs.length) {
			box.appendChild(E('div', { 'class': 'lbx-st-empty lbx-st-empty-sm' }, '尚未安装任何子系统'));
			return;
		}
		var tbl = E('div', { 'class': 'lbx-st-tbl' }, [
			E('div', { 'class': 'lbx-st-tr lbx-st-th' }, [
				E('span', {}, '子系统'), E('span', {}, '状态'), E('span', {}, 'rootfs'), E('span', {}, '备份'), E('span', {}, '包缓存'), E('span', {}, '已挂载数据卷')
			])
		]);
		subs.forEach(function(s) {
			var volNode;
			if (s.vols && s.vols.length) {
				volNode = s.vols.map(function(d) { return E('code', { 'class': 'lbx-st-mini-code' }, String(d)); });
			} else {
				volNode = [ E('span', { 'class': 'lbx-st-muted' }, '—') ];
			}
			tbl.appendChild(E('div', { 'class': 'lbx-st-tr' }, [
				E('span', { 'class': 'lbx-st-c-name' }, [ E('b', {}, s.name || s.id), E('small', {}, s.id) ]),
				E('span', { 'class': 'lbx-st-c-state' }, [ E('i', { 'class': 'lbx-st-dot' + (s.running ? ' lbx-st-dot-on' : '') }), s.running ? '运行中' : '已停止' ]),
				E('span', { 'class': 'lbx-st-num' }, s.installed ? fmtBytes((Number(s.rootfs_kb) || 0) * 1024) : '—'),
				E('span', { 'class': 'lbx-st-num' }, s.backup_count ? (fmtBytes((Number(s.backup_kb) || 0) * 1024) + ' · ' + s.backup_count + ' 份') : '—'),
				E('span', { 'class': 'lbx-st-num' }, (Number(s.cache_kb) || 0) > 0 ? fmtBytes(s.cache_kb * 1024) : '—'),
				E('span', { 'class': 'lbx-st-c-vols' }, volNode)
			]));
		});
		box.appendChild(tbl);
	},

	_stRenderVols: function(ov) {
		var box = this._stEl && this._stEl.volList;
		if (!box) return;
		box.innerHTML = '';
		var vols = ov.volumes || [];
		var subs = ov.subsystems || [];
		var nameOf = function(id) {
			var n = id;
			subs.forEach(function(s) { if (s.id === id) n = s.name || s.id; });
			return n;
		};
		if (!vols.length) {
			box.appendChild(E('div', { 'class': 'lbx-st-empty' }, [
				E('b', {}, '还没有数据卷'),
				E('span', {}, '点击右上角「新建数据卷」，把数据盘 / USB / NAS 的目录挂进子系统；默认挂载到 /mnt/share/<名称>，支持只读与多子系统共享。')
			]));
			return;
		}
		vols.forEach(function(v) {
			var subTxt;
			if (v.subs === '*') subTxt = '全部子系统（含以后新增）';
			else subTxt = String(v.subs || '').split(',').filter(function(x) { return !!x; }).map(nameOf).join('、') || '—';
			var mountedOn = [];
			subs.forEach(function(s) {
				if (s.vols && s.vols.indexOf(v.dst) >= 0) mountedOn.push(s.name || s.id);
			});
			var badges = [];
			badges.push(E('span', { 'class': 'lbx-st-badge ' + (v.mode === 'ro' ? 'lbx-st-badge-ro' : 'lbx-st-badge-rw') }, v.mode === 'ro' ? '只读' : '读写'));
			if (!v.enabled) badges.push(E('span', { 'class': 'lbx-st-badge lbx-st-badge-off' }, '已停用'));
			if (!v.src_exists) badges.push(E('span', { 'class': 'lbx-st-badge lbx-st-badge-err' }, '源目录不存在'));
			var editBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-act': 'edit', 'data-st-id': v.id }, '编辑');
			var togBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-act': 'toggle', 'data-st-id': v.id }, v.enabled ? '停用' : '启用');
			var rmBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-danger-ghost', type: 'button', 'data-st-act': 'rm', 'data-st-id': v.id }, '删除');
			box.appendChild(E('div', { 'class': 'lbx-st-vol' + (v.enabled ? '' : ' lbx-st-vol-off') }, [
				E('div', { 'class': 'lbx-st-vol-main' }, [
					E('div', { 'class': 'lbx-st-vol-top' }, [ E('b', { 'class': 'lbx-st-vol-name' }, v.name), E('code', { 'class': 'lbx-st-vol-id' }, v.id) ].concat(badges)),
					E('div', { 'class': 'lbx-st-vol-path' }, [
						E('code', { 'class': 'lbx-st-path-src' }, String(v.src || '')),
						E('span', { 'class': 'lbx-st-arrow', 'aria-hidden': 'true' }, '→'),
						E('code', { 'class': 'lbx-st-path-dst' }, String(v.dst || ''))
					]),
					E('div', { 'class': 'lbx-st-vol-meta' }, [
						E('span', {}, [ '目标：', E('b', {}, subTxt) ]),
						E('span', {}, mountedOn.length
							? [ '已挂载于 ', E('b', {}, mountedOn.join('、')) ]
							: (v.enabled ? '当前没有运行中的目标子系统' : '已停用，不自动挂载'))
					])
				]),
				E('div', { 'class': 'lbx-st-vol-acts' }, [ editBtn, togBtn, rmBtn ])
			]));
		});
	},

	_stRenderClean: function(ov) {
		var box = this._stEl && this._stEl.cleanBox;
		if (!box) return;
		box.innerHTML = '';
		var subs = ov.subsystems || [];
		var backups = (ov.backups || []).slice().sort(function(a, b) { return (Number(b.mtime) || 0) - (Number(a.mtime) || 0); });
		var bcnt = backups.length;
		var btotal = Number(ov.backup_total_kb) || 0;

		/* 1) 旧备份清理 */
		var keepSel = E('select', { 'class': 'lbx-select lbx-st-mini', id: 'lbx-st-keep-n', 'aria-label': '每个子系统保留的备份份数' }, [
			E('option', { value: '1' }, '保留最新 1 份'),
			E('option', { value: '2' }, '保留最新 2 份'),
			E('option', { value: '3' }, '保留最新 3 份'),
			E('option', { value: '5' }, '保留最新 5 份'),
			E('option', { value: '10' }, '保留最新 10 份')
		]);
		keepSel.value = '3';
		var daysIn = E('input', { 'class': 'lbx-input lbx-st-mini lbx-st-days', id: 'lbx-st-days', type: 'number', value: '30', min: '1', max: '3650', step: '1', inputmode: 'numeric', 'aria-label': '清理多少天前的备份' });
		var bkKeepBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-clean': 'backups-keep' }, '清理更旧备份');
		var bkOldBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-clean': 'backups-older' }, '清理指定天数前');
		if (!bcnt) { bkKeepBtn.disabled = true; bkOldBtn.disabled = true; }
		var bkList = E('div', { 'class': 'lbx-st-bklist' });
		if (!bcnt) {
			bkList.appendChild(E('div', { 'class': 'lbx-st-empty lbx-st-empty-sm' }, '暂无备份（可在子系统「高级设置 → 快照与备份」中创建）'));
		} else {
			backups.slice(0, 60).forEach(function(b) {
				bkList.appendChild(E('div', { 'class': 'lbx-st-bkrow' }, [
					E('span', { 'class': 'lbx-st-bkname' }, String(b.name || '')),
					E('span', { 'class': 'lbx-st-bkmeta' }, (b.sub_name || b.sub || '') + ' · ' + fmtBytes(Number(b.size) || 0) + (b.time ? ' · ' + b.time : ''))
				]));
			});
			if (bcnt > 60) bkList.appendChild(E('div', { 'class': 'lbx-st-muted lbx-st-bkmore' }, '仅显示最新 60 个，共 ' + bcnt + ' 个备份'));
		}
		var backupBlk = E('div', { 'class': 'lbx-st-blk' }, [
			E('div', { 'class': 'lbx-st-blk-head' }, [
				E('div', {}, [ E('b', {}, '旧备份清理'), E('span', { 'class': 'lbx-st-blk-sub' }, ' 共 ' + bcnt + ' 个备份 · ' + fmtBytes(btotal * 1024)) ])
			]),
			E('div', { 'class': 'lbx-st-clean-ctl' }, [
				keepSel, bkKeepBtn,
				E('span', { 'class': 'lbx-st-ctl-sep' }, '或'),
				E('span', { 'class': 'lbx-st-dayswrap' }, [ '删除', daysIn, '天前的备份' ]), bkOldBtn
			]),
			bkList
		]);

		/* 2) 包管理器缓存 */
		var installeds = subs.filter(function(s) { return s.installed; });
		var cacheTotal = 0;
		installeds.forEach(function(s) { cacheTotal += (Number(s.cache_kb) || 0); });
		var cacheBlkRows = E('div', { 'class': 'lbx-st-cacherows' });
		if (!installeds.length) {
			cacheBlkRows.appendChild(E('div', { 'class': 'lbx-st-empty lbx-st-empty-sm' }, '尚未安装子系统 rootfs'));
		} else {
			installeds.forEach(function(s) {
				var detail = (s.caches || []).map(function(c) { return (c.label || c.path) + ' ' + fmtBytes((Number(c.kb) || 0) * 1024); }).join(' · ');
				var cbtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-clean': 'caches', 'data-st-sub': s.id }, '清理');
				if (!((Number(s.cache_kb) || 0) > 0)) cbtn.disabled = true;
				cacheBlkRows.appendChild(E('div', { 'class': 'lbx-st-clean-row' }, [
					E('div', { 'class': 'lbx-st-clean-info' }, [
						E('b', {}, s.name || s.id),
						E('small', {}, detail || '没有可清理的包管理器缓存')
					]),
					E('span', { 'class': 'lbx-st-clean-size' }, fmtBytes((Number(s.cache_kb) || 0) * 1024)),
					cbtn
				]));
			});
		}
		var allCacheBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-clean': 'caches', 'data-st-sub': '' }, '清理全部缓存');
		if (!(cacheTotal > 0)) allCacheBtn.disabled = true;
		var cacheBlk = E('div', { 'class': 'lbx-st-blk' }, [
			E('div', { 'class': 'lbx-st-blk-head' }, [
				E('div', {}, [ E('b', {}, '包管理器缓存'), E('span', { 'class': 'lbx-st-blk-sub' }, ' 可释放 ' + fmtBytes(cacheTotal * 1024)) ]),
				allCacheBtn
			]),
			E('div', { 'class': 'lbx-st-hint' }, '清理 apt / apk / dnf / pacman / zypper / xbps 的已下载安装包与索引缓存（子系统运行中也可安全清理，下次安装软件时自动重新下载）。'),
			cacheBlkRows
		]);

		/* 3) 沙箱缓存与日志 */
		var sb = ov.sandbox || {};
		var baseKb = Number(sb.base_kb) || 0;
		var logKb = Number(sb.log_kb) || 0;
		var logCnt = Number(sb.log_count) || 0;
		var sbcBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-clean': 'sandbox-cache' }, '清理');
		if (!(baseKb > 0)) sbcBtn.disabled = true;
		var sblBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-st-clean': 'sandbox-logs' }, '清理');
		if (!(logCnt > 0)) sblBtn.disabled = true;
		var sbBlk = E('div', { 'class': 'lbx-st-blk' }, [
			E('div', { 'class': 'lbx-st-blk-head' }, [
				E('div', {}, [ E('b', {}, '沙箱缓存与日志'), E('span', { 'class': 'lbx-st-blk-sub' }, ' 位于 /tmp（内存盘），重启自动清空') ])
			]),
			E('div', { 'class': 'lbx-st-cacherows' }, [
				E('div', { 'class': 'lbx-st-clean-row' }, [
					E('div', { 'class': 'lbx-st-clean-info' }, [ E('b', {}, '基础环境缓存'), E('small', {}, 'Alpine minirootfs；清理后下次运行沙箱需重新下载并校验') ]),
					E('span', { 'class': 'lbx-st-clean-size' }, fmtBytes(baseKb * 1024)),
					sbcBtn
				]),
				E('div', { 'class': 'lbx-st-clean-row' }, [
					E('div', { 'class': 'lbx-st-clean-info' }, [ E('b', {}, '沙箱日志'), E('small', {}, logCnt + ' 个日志文件（仅清理已结束的沙箱，运行中的日志保留）') ]),
					E('span', { 'class': 'lbx-st-clean-size' }, fmtBytes(logKb * 1024)),
					sblBtn
				])
			])
		]);

		box.appendChild(backupBlk);
		box.appendChild(cacheBlk);
		box.appendChild(sbBlk);
	},

	_stVolAct: function(act, id) {
		var self = this;
		var ov = this._stData || {};
		var v = null;
		(ov.volumes || []).forEach(function(x) { if (x.id === id) v = x; });
		if (!v) return;
		if (act === 'edit') { this._stVolEdit(v); return; }
		if (act === 'toggle') {
			var qs = 'action=vol-set&id=' + encodeURIComponent(v.id) +
				'&name=' + encodeURIComponent(v.name) + '&src=' + encodeURIComponent(v.src) + '&dst=' + encodeURIComponent(v.dst) +
				'&mode=' + encodeURIComponent(v.mode) + '&subs=' + encodeURIComponent(v.subs) + '&enabled=' + (v.enabled ? '0' : '1');
			this._stAjax(qs, { method: 'POST', body: '' }).then(function(j) {
				if (!j || !j.ok) { self.toast('操作失败：' + ((j && j.error) || '未知错误'), 'err', 5600); return; }
				self.toast(v.enabled ? ('已停用数据卷「' + v.name + '」（运行中的子系统已卸载）') : ('已启用数据卷「' + v.name + '」'), 'ok', 3800);
				self._stRefresh();
			});
			return;
		}
		if (act === 'rm') {
			this.modalConfirm('删除数据卷', '将删除数据卷「' + v.name + '」（' + v.id + '）：立即从运行中的目标子系统卸载，之后不再自动挂载。源目录 ' + v.src + ' 及其中的文件不会被删除。', '删除', 'danger', function() {
				self._stAjax('action=vol-rm&id=' + encodeURIComponent(v.id), { method: 'POST', body: '' }).then(function(j) {
					if (!j || !j.ok) { self.toast('删除失败：' + ((j && j.error) || '未知错误'), 'err', 5600); return; }
					self.toast('已删除数据卷「' + v.name + '」', 'ok', 3400);
					self._stRefresh();
				});
			});
		}
	},

	_stVolEdit: function(v) {
		var self = this;
		var ov = this._stData || {};
		var subs = ov.subsystems || [];
		var isEdit = !!v;
		var nameIn = E('input', { 'class': 'lbx-input', id: 'lbx-st-f-name', type: 'text', value: v ? v.name : '', placeholder: '例如 share、media、projects', maxlength: '48', spellcheck: 'false', autocomplete: 'off' });
		var srcIn = E('input', { 'class': 'lbx-input lbx-st-mono', id: 'lbx-st-f-src', type: 'text', value: v ? v.src : '', placeholder: '/mnt/mmcblk0p6/share 或 /mnt/sda1/data', spellcheck: 'false', autocomplete: 'off' });
		var dstIn = E('input', { 'class': 'lbx-input lbx-st-mono', id: 'lbx-st-f-dst', type: 'text', value: v ? v.dst : '', placeholder: '留空默认 /mnt/share/<名称>', spellcheck: 'false', autocomplete: 'off' });
		var modeSel = E('select', { 'class': 'lbx-select', id: 'lbx-st-f-mode' }, [
			E('option', { value: 'rw' }, '读写（rw）'),
			E('option', { value: 'ro' }, '只读（ro）')
		]);
		modeSel.value = (v && v.mode === 'ro') ? 'ro' : 'rw';

		var allCb = E('input', { type: 'checkbox', id: 'lbx-st-f-all' });
		var subCbs = [];
		var subWrap = E('div', { 'class': 'lbx-st-subpick' });
		subs.forEach(function(s) {
			var cb = E('input', { type: 'checkbox', 'class': 'lbx-st-f-sub', value: s.id });
			subCbs.push(cb);
			subWrap.appendChild(E('label', { 'class': 'lbx-st-check' }, [ cb, E('span', {}, (s.name || s.id) + (s.running ? '（运行中）' : '')) ]));
		});
		var isAll = !v || v.subs === '*' || !v.subs;
		allCb.checked = isAll;
		if (!isAll && v) {
			var chosen = String(v.subs).split(',');
			subCbs.forEach(function(c) { c.checked = chosen.indexOf(c.value) >= 0; });
		}
		var syncPick = function() {
			var dis = !!allCb.checked;
			subCbs.forEach(function(c) { c.disabled = dis; if (dis) c.checked = false; });
			subWrap.classList.toggle('lbx-st-subpick-off', dis);
		};
		allCb.addEventListener('change', syncPick);
		subCbs.forEach(function(c) {
			c.addEventListener('change', function() {
				if (c.checked) { allCb.checked = false; syncPick(); }
			});
		});
		syncPick();

		var body = [
			E('div', { 'class': 'lbx-st-form' }, [
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { for: 'lbx-st-f-name' }, '名称'), nameIn,
					E('small', {}, '用于列表显示与默认目标路径，例如 share')
				]),
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { for: 'lbx-st-f-src' }, '宿主源目录'), srcIn,
					E('small', {}, '数据盘 / USB / NAS 挂载点下的目录；不存在时自动创建。仅支持 /mnt、/media、/srv、/opt、/usr/local、/data、/share 等数据目录或真实挂载盘')
				]),
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { for: 'lbx-st-f-dst' }, '子系统内目标路径'), dstIn,
					E('small', {}, '默认 /mnt/share/<名称>；仅允许 /mnt、/media、/srv、/data、/home、/share、/workspace、/opt 下的子路径，禁止覆盖 /etc /usr /bin 等系统目录')
				]),
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { for: 'lbx-st-f-mode' }, '访问模式'), modeSel,
					E('small', {}, '只读模式下子系统内无法写入该目录')
				]),
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', {}, '应用到子系统'),
					E('label', { 'class': 'lbx-st-check lbx-st-check-all' }, [ allCb, E('span', {}, '全部子系统（包括以后新增的）') ]),
					subWrap,
					E('small', {}, '同一源目录可同时挂给多个子系统，共享同一份文件')
				])
			])
		];
		this.openModal({
			title: isEdit ? '编辑数据卷' : '新建数据卷',
			tone: 'primary',
			body: body,
			okText: isEdit ? '保存' : '创建',
			focusEl: nameIn,
			onOpen: function(card) {
				var f = card.querySelector('#lbx-st-f-name');
				if (f) { try { f.focus(); f.select(); } catch (e) { /* ignore */ } }
			},
			onOk: function() {
				var name = String(nameIn.value || '').trim();
				var src = String(srcIn.value || '').trim();
				var dst = String(dstIn.value || '').trim();
				var mode = modeSel.value === 'ro' ? 'ro' : 'rw';
				var all = !!allCb.checked;
				var subsArr = [];
				if (!all) subCbs.forEach(function(c) { if (c.checked) subsArr.push(c.value); });
				if (!name) { self.toast('请输入数据卷名称', 'warn', 3200); return; }
				if (!src) { self.toast('请输入宿主源目录（绝对路径）', 'warn', 3200); return; }
				if (!all && !subsArr.length) { self.toast('请至少选择一个目标子系统', 'warn', 3200); return; }
				var qs = 'action=' + (isEdit ? ('vol-set&id=' + encodeURIComponent(v.id)) : 'vol-add') +
					'&name=' + encodeURIComponent(name) + '&src=' + encodeURIComponent(src) + '&dst=' + encodeURIComponent(dst) +
					'&mode=' + encodeURIComponent(mode) + '&subs=' + encodeURIComponent(all ? '*' : subsArr.join(',')) +
					'&enabled=' + (!isEdit || v.enabled ? '1' : '0');
				self._stAjax(qs, { method: 'POST', body: '' }).then(function(j) {
					if (!j || !j.ok) {
						self.toast((isEdit ? '保存失败：' : '创建失败：') + ((j && j.error) || '未知错误'), 'err', 6200);
						return;
					}
					self.toast(isEdit ? '数据卷已更新' : ('已创建数据卷「' + (j.name || name) + '」'), 'ok', 3600);
					self._stRefresh();
				});
			}
		});
	},

	_stCleanAsk: function(kind, sub) {
		var self = this;
		var ov = this._stData || {};
		var subs = ov.subsystems || [];
		var subName = function(id) {
			var n = id;
			subs.forEach(function(s) { if (s.id === id) n = s.name || s.id; });
			return n;
		};
		if (kind === 'backups-keep') {
			var sel = document.getElementById('lbx-st-keep-n');
			var n = parseInt((sel && sel.value) || '3', 10);
			if (isNaN(n) || n < 0) n = 3;
			var cnt = (ov.backups || []).length;
			if (!cnt) { this.toast('没有可清理的备份', 'warn', 2600); return; }
			this.modalConfirm('清理旧备份', '将按每个子系统保留最新 ' + n + ' 份备份，删除其余更旧的备份（当前共 ' + cnt + ' 个，' + fmtBytes((Number(ov.backup_total_kb) || 0) * 1024) + '）。删除后无法恢复。', '清理', 'danger', function() {
				self._stDoClean('backups-keep', { n: n }, '已清理旧备份');
			});
			return;
		}
		if (kind === 'backups-older') {
			var din = document.getElementById('lbx-st-days');
			var days = parseInt((din && din.value) || '30', 10);
			if (isNaN(days) || days < 1) { this.toast('请输入大于 0 的天数', 'warn', 3000); return; }
			if (days > 3650) days = 3650;
			this.modalConfirm('按天数清理备份', '将删除修改时间早于 ' + days + ' 天前的全部备份（当前共 ' + (ov.backups || []).length + ' 个，' + fmtBytes((Number(ov.backup_total_kb) || 0) * 1024) + '）。删除后无法恢复。', '清理', 'danger', function() {
				self._stDoClean('backups-older', { n: days }, '已清理过期备份');
			});
			return;
		}
		if (kind === 'caches') {
			var target = null, total = 0;
			subs.forEach(function(s) {
				if (sub) { if (s.id === sub) target = s; } else total += (Number(s.cache_kb) || 0);
			});
			if (sub) total = target ? (Number(target.cache_kb) || 0) : 0;
			if (!(total > 0)) { this.toast('没有可清理的包管理器缓存', 'warn', 2800); return; }
			var who = sub ? ('子系统「' + subName(sub) + '」的') : '全部子系统的';
			this.modalConfirm('清理包管理器缓存', '将清理' + who + '包管理器缓存（预计释放 ' + fmtBytes(total * 1024) + '）；下次安装软件时会重新下载索引与安装包，已安装的软件不受影响。', '清理', 'warn', function() {
				self._stDoClean('caches', { sub: sub }, '已清理包管理器缓存');
			});
			return;
		}
		if (kind === 'sandbox-cache') {
			var bk = Number((ov.sandbox && ov.sandbox.base_kb) || 0);
			this.modalConfirm('清理沙箱基础环境缓存', '将删除沙箱的 Alpine minirootfs 缓存（约 ' + fmtBytes(bk * 1024) + '）；下次运行沙箱时需重新下载并校验基础系统。', '清理', 'warn', function() {
				self._stDoClean('sandbox-cache', {}, '已清理沙箱基础环境缓存');
			});
			return;
		}
		if (kind === 'sandbox-logs') {
			var lc = Number((ov.sandbox && ov.sandbox.log_count) || 0);
			var lk = Number((ov.sandbox && ov.sandbox.log_kb) || 0);
			this.modalConfirm('清理沙箱日志', '将删除已结束沙箱的运行日志（共 ' + lc + ' 个，约 ' + fmtBytes(lk * 1024) + '），运行中的沙箱日志会保留；历史记录仍在，但无法再查看这些沙箱的输出日志。', '清理', 'warn', function() {
				self._stDoClean('sandbox-logs', {}, '已清理沙箱日志');
			});
			return;
		}
	},

	_stDoClean: function(kind, params, okLabel) {
		var self = this;
		var qs = 'action=clean&target=' + encodeURIComponent(kind);
		if (params && typeof params.n !== 'undefined' && params.n !== null) qs += '&n=' + encodeURIComponent(String(params.n));
		if (params && params.sub) qs += '&sub=' + encodeURIComponent(params.sub);
		this._stAjax(qs, { method: 'POST', body: '' }).then(function(j) {
			if (!j || !j.ok) { self.toast('清理失败：' + ((j && j.error) || '未知错误'), 'err', 5600); return; }
			var parts = [ okLabel ];
			if (typeof j.deleted !== 'undefined') parts.push('删除 ' + j.deleted + ' 项');
			if (typeof j.targets !== 'undefined') parts.push('清理 ' + j.targets + ' 处');
			var freed = Number(j.freed_kb) || 0;
			parts.push(freed > 0 ? ('释放 ' + fmtBytes(freed * 1024)) : '无可释放空间');
			self.toast(parts.join('，'), 'ok', 4200);
			self._stRefresh();
		});
	},

	/* ---------- 定时任务：周期调度子系统启停 / 备份 / 清理 / 自定义命令（lbx-jobs CGI） ---------- */
	_jbAjax: function(qs, opt) {
		opt = opt || {};
		var init = { method: opt.method || 'GET', credentials: 'same-origin', cache: 'no-store' };
		if (init.method === 'POST') init.headers = { 'Content-Type': 'application/octet-stream' };
		if (typeof opt.body !== 'undefined' && opt.body !== null) init.body = opt.body;
		return fetch('/cgi-bin/lbx-jobs?' + qs, init).then(function(res) {
			if (res && res.status === 404) return { ok: false, error: '定时任务接口不可用：未找到 /cgi-bin/lbx-jobs（请重新安装 LinuxBox 以部署 lbx-jobs CGI）' };
			if (res && res.status === 403) return { ok: false, error: '请求被拒绝（跨源校验失败）' };
			return res.text();
		}).then(function(txt) {
			if (txt && typeof txt === 'object') return txt;
			try {
				var j = JSON.parse(txt);
				return (j && typeof j === 'object') ? j : { ok: false, error: '接口返回格式异常' };
			} catch (e) {
				return { ok: false, error: '定时任务接口暂不可用（请确认已重新安装 LinuxBox 以部署 lbx-jobs CGI）' };
			}
		}).catch(function(e) {
			return { ok: false, error: '请求失败：' + (e && e.message ? e.message : e) };
		});
	},

	/* ---------- 文件管理：主机 OpenWrt 文件浏览 / 编辑 / 上传下载 / 压缩解压 / 软件包安装（lbx-fm CGI） ---------- */
	_hfmQuery: function(params) {
		var out = [];
		for (var k in params) {
			if (!Object.prototype.hasOwnProperty.call(params, k)) continue;
			var v = params[k];
			if (v === undefined || v === null) continue;
			out.push(encodeURIComponent(k) + '=' + encodeURIComponent(String(v)));
		}
		return out.join('&');
	},

	_hfmJson: function(txt) {
		try {
			var j = JSON.parse(String(txt == null ? '' : txt));
			return (j && typeof j === 'object') ? j : null;
		} catch (e) { return null; }
	},

	_hfmStopPoll: function() {
		this._hfmSeq = (this._hfmSeq || 0) + 1;
		this._hfmLoadSeq = (this._hfmLoadSeq || 0) + 1;
		this._hfmLoading = false;
		this._hfmTaskSeq = (this._hfmTaskSeq || 0) + 1;
		if (this._hfmTaskTimer) { clearTimeout(this._hfmTaskTimer); this._hfmTaskTimer = null; }
		if (this._hfmCloseMenu) this._hfmCloseMenu();
	},

	/* 访问令牌：由 `linuxbox fm token` 在登录态下生成（默认 12 小时），存内存；过期自动重新获取 */
	_hfmToken: function(force) {
		var self = this;
		var now = Math.floor(Date.now() / 1000);
		if (!force && self._hfmTok && Number(self._hfmTokExp || 0) > now + 30) return Promise.resolve(self._hfmTok);
		if (!force && self._hfmTokP) return self._hfmTokP;
		self._hfmTokP = fs.exec('/usr/sbin/linuxbox', ['fm', 'token']).then(function(res) {
			self._hfmTokP = null;
			var j = self._hfmJson(res && res.stdout);
			if (j && j.token) {
				self._hfmTok = j.token;
				self._hfmTokExp = Number(j.exp) || 0;
				return j.token;
			}
			var detail = (res && res.stderr) ? String(res.stderr).trim() : '';
			throw new Error(detail || '未返回访问令牌');
		}, function(e) {
			self._hfmTokP = null;
			throw new Error(e && e.message ? e.message : '无法执行 linuxbox fm token');
		});
		return self._hfmTokP;
	},

	/* 统一 JSON 请求：带 Authorization: Bearer 令牌（uhttpd 只透传白名单头，自定义 X- 头不生效）；401 时强制换一次令牌重试 */
	_hfmApi: function(qs, opt, retried) {
		var self = this;
		opt = opt || {};
		return self._hfmToken(false).then(function(tok) {
			var method = opt.method || 'GET';
			var init = { method: method, credentials: 'same-origin', cache: 'no-store', headers: { 'Authorization': 'Bearer ' + tok } };
			if (method === 'POST') {
				init.headers['Content-Type'] = 'application/json';
				init.body = JSON.stringify(opt.body === undefined ? {} : opt.body);
			}
			return fetch('/cgi-bin/lbx-fm?' + qs, init);
		}).then(function(res) {
			if (res.status === 401 && !retried) {
				return self._hfmToken(true).then(function() { return self._hfmApi(qs, opt, true); });
			}
			if (res.status === 404) {
				return res.text().then(function(txt) {
					var j0 = self._hfmJson(txt);
					if (j0) { j0.status = 404; return j0; }
					return { ok: false, status: 404, error: '文件管理接口不可用：未找到 /cgi-bin/lbx-fm（请重新安装 LinuxBox 以部署 lbx-fm CGI）' };
				});
			}
			return res.text().then(function(txt) {
				var j = self._hfmJson(txt);
				if (!j) return { ok: false, status: res.status, error: '文件管理接口返回异常（HTTP ' + res.status + '）' };
				j.status = res.status;
				if (!j.ok && !j.error) j.error = '操作失败（HTTP ' + res.status + '）';
				return j;
			});
		}).catch(function(e) {
			return { ok: false, error: '请求失败：' + (e && e.message ? e.message : e) };
		});
	},

	_hfmPost: function(action, body) {
		return this._hfmApi('action=' + encodeURIComponent(action), { method: 'POST', body: body || {} });
	},

	_hfmRawPost: function(action, params, body, tok) {
		var q = { action: action };
		for (var k in (params || {})) {
			if (Object.prototype.hasOwnProperty.call(params, k) && params[k] !== undefined && params[k] !== null) q[k] = params[k];
		}
		return fetch('/cgi-bin/lbx-fm?' + this._hfmQuery(q), {
			method: 'POST', credentials: 'same-origin', cache: 'no-store',
			headers: { 'Authorization': 'Bearer ' + tok, 'Content-Type': 'application/octet-stream' },
			body: body
		}).then(function(res) {
			return res.text().then(function(txt) {
				var j = null;
				try { j = JSON.parse(txt); } catch (e) { j = null; }
				if (!j || typeof j !== 'object') j = { ok: false, error: '接口返回异常（HTTP ' + res.status + '）' };
				j.status = res.status;
				if (!j.ok && !j.error) j.error = '操作失败（HTTP ' + res.status + '）';
				return j;
			});
		}).catch(function(e) { return { ok: false, status: 0, error: '请求失败：' + (e && e.message ? e.message : e) }; });
	},

	_hfmSave: function(path, text) {
		var self = this;
		if (new Blob([text]).size > 512 * 1024) return Promise.resolve({ ok: false, error: '文件内容超过 512KB，无法保存' });
		return self._hfmToken(false).then(function(tok) {
			return self._hfmRawPost('save', { path: path }, text, tok);
		}).then(function(j) {
			if (j && j.status === 401) {
				return self._hfmToken(true).then(function(tok2) { return self._hfmRawPost('save', { path: path }, text, tok2); });
			}
			return j;
		});
	},

	_hfmUrl: function(action, params) {
		var q = { action: action };
		for (var k in (params || {})) {
			if (Object.prototype.hasOwnProperty.call(params, k) && params[k] !== undefined && params[k] !== null) q[k] = params[k];
		}
		if (this._hfmTok) q.token = this._hfmTok;
		return '/cgi-bin/lbx-fm?' + this._hfmQuery(q);
	},

	_hfmNorm: function(p) {
		p = String(p == null ? '' : p).replace(/\\/g, '/').replace(/\/+/g, '/').trim();
		if (!p) return '';
		if (p.charAt(0) !== '/') p = '/' + p;
		var segs = [];
		var parts = p.split('/');
		for (var i = 0; i < parts.length; i++) {
			var s = parts[i];
			if (!s || s === '.') continue;
			if (s === '..') { if (segs.length) segs.pop(); continue; }
			segs.push(s);
		}
		return '/' + segs.join('/');
	},

	_hfmEnsure: function() {
		var host = (this.el && this.el.tabFm) || document.getElementById('lbx-tab-files');
		if (!host) return;
		if (!this._hfmMounted) {
			this._hfmBuild(host);
			this._hfmMounted = true;
		}
		if (!this._hfmNav || !this._hfm) this._hfmLoadNav(false);
		else this._hfmRefresh();
	},

	_hfmRefresh: function() {
		if (!this._hfmMounted || !this._hfm) return;
		this._hfmLoadNav(true);
	},

	_hfmReloadSoon: function() {
		if (!this._hfmMounted || !this._hfm) return;
		this._hfmLoadNav(true);
	},

	_hfmFail: function(msg) {
		var el = this._hfmEl, st = this._hfm;
		if (!el) return;
		if (st) { st.items = []; st.data = null; st.error = msg || '加载失败'; }
		el.hfmList.className = 'lbx-hfm-list';
		while (el.hfmList.firstChild) el.hfmList.removeChild(el.hfmList.firstChild);
		el.hfmList.appendChild(E('div', { 'class': 'lbx-st-empty' }, [
			E('b', {}, '文件管理暂不可用'),
			E('span', {}, String(msg || '请稍后重试')),
			E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-primary', type: 'button', 'data-hfm-retry': '1' }, '重新加载')
		]));
		if (el.hfmSide) {
			while (el.hfmSide.firstChild) el.hfmSide.removeChild(el.hfmSide.firstChild);
		}
		setText(el.hfmInfo, '');
		setText(el.hfmSelInfo, '');
		if (el.hfmSelBar) el.hfmSelBar.hidden = true;
		if (el.hfmInfo) el.hfmInfo.hidden = false;
		if (this.tab === 'files') this.toast(String(msg || '文件管理暂不可用'), 'err', 5200);
	},

	_hfmLoadNav: function(keep) {
		var self = this, st = self._hfm;
		if (!st) return Promise.resolve();
		var startPath = st.path, startHi = st.hi;
		return self._hfmApi('action=nav').then(function(j) {
			if (!j.ok) { self._hfmFail(j.error); return; }
			if (self._hfm !== st) return;
			self._hfmNav = j;
			var p = j.prefs || {};
			st.prefs = p;
			st.allowSys = !!p.allow_system;
			/* 首次加载期间用户可能已经手动跳转（_hfmGo/_hfmBack 会改变 path 或 hist），此时不能再用主目录覆盖当前路径 */
			var userMoved = (st.path !== startPath) || (st.hi !== startHi);
			if (!keep) {
				st.home = j.home || '/';
				if (!userMoved) {
					st.path = st.home;
					st.hist = [st.path];
					st.hi = 0;
					st.sel = {};
					st.lastSel = null;
					st.listPath = null;
					st.data = null;
					st.error = null;
				}
				st.view = (p.view === 'grid') ? 'grid' : 'list';
				st.hidden = !!p.hidden;
			} else {
				if (userMoved) {
					/* 刷新返回时用户已导航：保留用户刚选择的视图/隐藏文件状态，不覆盖路径 */
				} else {
					if (p.view === 'grid' || p.view === 'list') st.view = p.view;
					st.hidden = !!p.hidden;
				}
				if (!st.path) { st.path = j.home || '/'; st.hist = [st.path]; st.hi = 0; }
			}
			self._hfmRenderNav();
			self._hfmSyncCtrl();
			self._hfmLoadList();
		});
	},

	_hfmLoadList: function() {
		var self = this, st = self._hfm, el = self._hfmEl;
		if (!st || !el || !st.path) return Promise.resolve();
		var seq = (self._hfmLoadSeq || 0) + 1;
		self._hfmLoadSeq = seq;
		st.loading = true;
		if (!st.data || st.data.path !== st.path) {
			el.hfmList.className = 'lbx-hfm-list';
			while (el.hfmList.firstChild) el.hfmList.removeChild(el.hfmList.firstChild);
			el.hfmList.appendChild(E('div', { 'class': 'lbx-st-loading' }, '正在读取目录…'));
		}
		setText(el.hfmInfo, '正在读取目录…');
		self._hfmUpdateHistUI();
		return self._hfmApi(self._hfmQuery({ action: 'list', path: st.path, hidden: st.hidden ? '1' : '0' })).then(function(j) {
			if (seq !== self._hfmLoadSeq) return;
			st.loading = false;
			if (!j.ok) {
				st.error = j.error || '读取目录失败';
				st.items = [];
				st.data = null;
				self._hfmRenderList();
				if (self.tab === 'files') self.toast('读取目录失败：' + st.error, 'err', 4600);
				return;
			}
			if (st.listPath !== j.path) { st.sel = {}; st.lastSel = null; }
			st.listPath = j.path;
			st.data = j;
			st.items = j.items || [];
			st.path = j.path;
			if (st.hist[st.hi] !== j.path) {
				st.hist = st.hist.slice(0, st.hi + 1);
				st.hist.push(j.path);
				st.hi = st.hist.length - 1;
			}
			if (j.prefs) st.prefs = j.prefs;
			st.allowSys = !!j.allow_system;
			st.sysPath = !!j.system_path;
			var exist = {};
			for (var i = 0; i < st.items.length; i++) exist[st.items[i].path] = true;
			for (var k in st.sel) {
				if (Object.prototype.hasOwnProperty.call(st.sel, k) && !exist[k]) delete st.sel[k];
			}
			self._hfmSyncCtrl();
			self._hfmRenderCrumbs();
			self._hfmRenderList();
		});
	},

	_hfmUpdateHistUI: function() {
		var st = this._hfm, el = this._hfmEl;
		if (!st || !el) return;
		if (el.hfmPath && document.activeElement !== el.hfmPath) el.hfmPath.value = st.path || '';
		if (el.hfmBack) el.hfmBack.disabled = !(st.hi > 0);
		if (el.hfmFwd) el.hfmFwd.disabled = !(st.hi < (st.hist || []).length - 1);
		if (el.hfmUp) el.hfmUp.disabled = (!st.path || st.path === '/');
		if (el.hfmWarn) el.hfmWarn.hidden = !(st.data && st.sysPath && !st.allowSys);
	},

	_hfmSyncCtrl: function() {
		var st = this._hfm, el = this._hfmEl;
		if (!st || !el) return;
		setText(el.hfmView, st.view === 'grid' ? '列表视图' : '图标视图');
		if (el.hfmHidden) {
			el.hfmHidden.classList.toggle('lbx-hfm-btn-on', !!st.hidden);
			el.hfmHidden.setAttribute('aria-pressed', st.hidden ? 'true' : 'false');
			setText(el.hfmHidden, st.hidden ? '隐藏文件：显示' : '隐藏文件：隐藏');
		}
		var hasClip = !!(this._hfmClip && this._hfmClip.paths && this._hfmClip.paths.length);
		if (el.hfmPaste) el.hfmPaste.disabled = !hasClip;
		if (el.hfmClip) {
			el.hfmClip.hidden = !hasClip;
			if (hasClip) setText(el.hfmClip, (this._hfmClip.mode === 'move' ? '剪切板：' : '复制板：') + this._hfmClip.paths.length + ' 项');
		}
		this._hfmUpdateHistUI();
	},

	_hfmRenderNav: function() {
		var self = this, el = this._hfmEl, nav = this._hfmNav, st = this._hfm;
		if (!el || !el.hfmSide || !nav) return;
		var side = el.hfmSide;
		while (side.firstChild) side.removeChild(side.firstChild);
		var iconMap = { home: 'home', download: 'download', doc: 'doc', image: 'image', video: 'video', music: 'music', root: 'root', config: 'config', temp: 'temp', mount: 'mount', web: 'web' };
		var cur = st ? st.path : '';
		var groups = nav.quick || [];
		for (var g = 0; g < groups.length; g++) {
			var items = groups[g].items || [];
			var box = E('div', { 'class': 'lbx-hfm-sitems' });
			for (var i = 0; i < items.length; i++) {
				var it = items[i];
				if (it.exists === false) continue;
				var ic = E('span', { 'class': 'lbx-hfm-si', 'aria-hidden': 'true' });
				ic.innerHTML = hfmIco(iconMap[it.icon] || 'folder');
				var b = E('button', { 'class': 'lbx-hfm-snav' + (cur === it.path ? ' lbx-hfm-snav-on' : ''), type: 'button', 'data-hfm-path': it.path, title: it.path }, [
					ic, E('span', { 'class': 'lbl' }, it.name)
				]);
				box.appendChild(b);
			}
			side.appendChild(E('div', { 'class': 'lbx-hfm-sgroup' }, [ E('div', { 'class': 'lbx-hfm-stitle' }, groups[g].group || ''), box ]));
		}
		var drives = nav.disks || [];
		var dbox = E('div', { 'class': 'lbx-hfm-sitems' });
		for (var d = 0; d < drives.length; d++) {
			var dv = drives[d];
			var pct = Math.max(0, Math.min(100, Number(dv.percent) || 0));
			var dtop = E('span', { 'class': 'lbx-hfm-disk-top' }, [
				E('span', { 'class': 'lbx-hfm-disk-name' }, [ hfmIco('mount'), dv.name || dv.path ]),
				E('span', { 'class': 'lbx-hfm-disk-pct' }, pct + '%')
			]);
			var dbar = E('div', { 'class': 'lbx-hfm-diskbar' }, [ E('i', { style: 'width:' + pct + '%' }) ]);
			var dmeta = E('div', { 'class': 'lbx-hfm-disk-meta' }, '已用 ' + fmtBytes(dv.used) + ' / 共 ' + fmtBytes(dv.total) + ' · 可用 ' + fmtBytes(dv.avail));
			var db = E('button', { 'class': 'lbx-hfm-disk' + (cur === dv.path || (cur && cur.indexOf(dv.path === '/' ? '/' : dv.path.replace(/\/$/, '') + '/') === 0) ? ' lbx-hfm-disk-on' : ''), type: 'button', 'data-hfm-path': dv.path, title: (dv.device || '') + ' · ' + dv.path }, [ dtop, dbar, dmeta ]);
			dbox.appendChild(db);
		}
		side.appendChild(E('div', { 'class': 'lbx-hfm-sgroup' }, [ E('div', { 'class': 'lbx-hfm-stitle' }, '磁盘空间'), dbox ]));
	},

	_hfmRenderCrumbs: function() {
		var st = this._hfm, el = this._hfmEl;
		if (!st || !el || !el.hfmCrumbs) return;
		var box = el.hfmCrumbs;
		while (box.firstChild) box.removeChild(box.firstChild);
		var path = st.path || '/';
		box.appendChild(E('button', { 'class': 'lbx-hfm-crumb' + (path === '/' ? ' lbx-hfm-crumb-cur' : ''), type: 'button', 'data-hfm-path': '/', title: '/' }, '/'));
		var segs = path.split('/').filter(function(s) { return !!s; });
		var cur = '';
		for (var i = 0; i < segs.length; i++) {
			cur += '/' + segs[i];
			box.appendChild(E('span', { 'class': 'lbx-hfm-csep', 'aria-hidden': 'true' }, '›'));
			box.appendChild(E('button', { 'class': 'lbx-hfm-crumb' + (i === segs.length - 1 ? ' lbx-hfm-crumb-cur' : ''), type: 'button', 'data-hfm-path': cur, title: cur }, segs[i]));
		}
	},

	_hfmKindIco: function(it) {
		if (!it) return 'file';
		if (it.type === 'dir') return 'folder';
		switch (it.kind) {
			case 'image': return 'image';
			case 'video': return 'video';
			case 'audio': return 'music';
			case 'pdf': return 'doc';
			case 'archive': return 'archive';
			case 'pkg': return 'pkg';
			case 'text': return 'text';
			case 'link': return 'link';
		}
		return 'file';
	},

	_hfmTypeLabel: function(it) {
		if (!it) return '';
		if (it.type === 'dir') return '文件夹';
		switch (it.kind) {
			case 'text': return '文本文件';
			case 'image': return '图片';
			case 'video': return '视频';
			case 'audio': return '音频';
			case 'pdf': return 'PDF 文档';
			case 'archive': return '压缩包';
			case 'pkg': return '软件包（.ipk / .apk）';
			case 'link': return '符号链接';
		}
		return '文件';
	},

	_hfmRenderList: function() {
		var self = this, st = this._hfm, el = this._hfmEl;
		if (!st || !el) return;
		var list = el.hfmList;
		while (list.firstChild) list.removeChild(list.firstChild);
		var items = st.items || [];
		if (st.error) {
			list.className = 'lbx-hfm-list';
			list.appendChild(E('div', { 'class': 'lbx-st-empty' }, [
				E('b', {}, '无法打开此目录'),
				E('span', {}, st.error),
				E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-primary', type: 'button', 'data-hfm-retry': '1' }, '重试')
			]));
			setText(el.hfmInfo, '');
			el.hfmCkAll = null;
			self._hfmSyncSelUI();
			return;
		}
		var isGrid = (st.view === 'grid');
		list.className = 'lbx-hfm-list' + (isGrid ? ' lbx-hfm-grid' : '');
		var dirs = 0, files = 0, totalSize = 0;
		for (var i = 0; i < items.length; i++) {
			if (items[i].type === 'dir') dirs++;
			else { files++; totalSize += Number(items[i].size) || 0; }
		}
		var info = '共 ' + items.length + ' 项（' + dirs + ' 个文件夹 · ' + files + ' 个文件' + (totalSize ? ' · ' + fmtBytes(totalSize) : '') + '）';
		if (st.data) info += ' · 可用 ' + fmtBytes(Math.max(0, st.data.avail || 0)) + ' / 共 ' + fmtBytes(st.data.total || 0);
		setText(el.hfmInfo, info);
		if (!items.length) {
			list.appendChild(E('div', { 'class': 'lbx-st-empty' }, [
				E('b', {}, '此目录为空'),
				E('span', {}, st.hidden ? '没有可显示的项。' : '没有可显示的项（隐藏文件已过滤，可点击「隐藏文件：隐藏」切换显示）。')
			]));
			el.hfmCkAll = null;
			self._hfmSyncSelUI();
			return;
		}
		if (isGrid) {
			var grid = E('div', { 'class': 'lbx-hfm-gwrap' });
			for (i = 0; i < items.length; i++) grid.appendChild(self._hfmTile(items[i]));
			list.appendChild(grid);
			el.hfmCkAll = null;
		} else {
			if (st.data && st.data.truncated) list.appendChild(E('div', { 'class': 'lbx-hfm-note' }, '目录项超过 2000 个，仅显示前 2000 项（已按文件夹优先、名称排序）。'));
			var ckAll = E('input', { type: 'checkbox', id: 'lbx-hfm-ckall', 'class': 'lbx-hfm-ck', 'aria-label': '全选当前目录' });
			list.appendChild(E('div', { 'class': 'lbx-hfm-row lbx-hfm-head' }, [
				E('span', { 'class': 'lbx-hfm-cw' }, [ ckAll ]),
				E('span', { 'class': 'lbx-hfm-nh' }, '名称'),
				E('span', { 'class': 'lbx-hfm-size' }, '大小'),
				E('span', { 'class': 'lbx-hfm-time' }, '修改时间'),
				E('span', { 'class': 'lbx-hfm-perm' }, '权限'),
				E('span', { 'class': 'lbx-hfm-mh', 'aria-hidden': 'true' })
			]));
			for (i = 0; i < items.length; i++) list.appendChild(self._hfmRow(items[i]));
			el.hfmCkAll = ckAll;
			ckAll.addEventListener('change', function() { self._hfmSelAll(!!ckAll.checked); });
		}
		self._hfmSyncSelUI();
	},

	_hfmRow: function(it) {
		var st = this._hfm;
		var on = !!(st.sel && st.sel[it.path]);
		var cut = !!(this._hfmClip && this._hfmClip.mode === 'move' && this._hfmClip.paths && this._hfmClip.paths.indexOf(it.path) >= 0);
		var ckAttrs = { type: 'checkbox', 'class': 'lbx-hfm-ck', 'data-hfm-ck': '1', 'aria-label': '选择 ' + it.name };
		if (on) ckAttrs.checked = 'checked';
		var chips = [];
		if (it.kind === 'pkg') chips.push(E('span', { 'class': 'lbx-hfm-tag lbx-hfm-tag-pkg' }, '软件包'));
		else if (it.kind === 'archive') chips.push(E('span', { 'class': 'lbx-hfm-tag' }, '压缩包'));
		if (it.ro) chips.push(E('span', { 'class': 'lbx-hfm-tag lbx-hfm-tag-lock' }, '只读'));
		else if (it.sys) chips.push(E('span', { 'class': 'lbx-hfm-tag lbx-hfm-tag-sys' }, '系统'));
		if (it.link) chips.push(E('span', { 'class': 'lbx-hfm-tag lbx-hfm-tag-link', title: '链接目标：' + (it.target || '') }, '链接'));
		var ico = E('span', { 'class': 'lbx-hfm-fi lbx-hfm-fi-' + it.kind, 'aria-hidden': 'true' });
		ico.innerHTML = hfmIco(this._hfmKindIco(it));
		var nameCell = E('span', { 'class': 'lbx-hfm-namecell' }, [ ico, E('span', { 'class': 'lbx-hfm-name', title: it.name }, it.name) ].concat(chips));
		return E('div', {
			'class': 'lbx-hfm-row' + (on ? ' lbx-hfm-on' : '') + (cut ? ' lbx-hfm-cut' : ''),
			'data-hfm-row': it.path, 'data-hfm-type': it.type, tabindex: '0'
		}, [
			E('span', { 'class': 'lbx-hfm-cw' }, [ E('input', ckAttrs) ]),
			nameCell,
			E('span', { 'class': 'lbx-hfm-size' }, it.type === 'dir' ? '—' : fmtBytes(it.size)),
			E('span', { 'class': 'lbx-hfm-time' }, it.mtime_text || ''),
			E('span', { 'class': 'lbx-hfm-perm' }, (it.perm || '') + (it.owner ? ' · ' + it.owner : '')),
			E('button', { 'class': 'lbx-hfm-more', type: 'button', 'data-hfm-more': it.path, 'aria-label': '更多操作：' + it.name, title: '更多操作' }, hfmIco('more'))
		]);
	},

	_hfmTile: function(it) {
		var st = this._hfm;
		var on = !!(st.sel && st.sel[it.path]);
		var cut = !!(this._hfmClip && this._hfmClip.mode === 'move' && this._hfmClip.paths && this._hfmClip.paths.indexOf(it.path) >= 0);
		var ckAttrs = { type: 'checkbox', 'class': 'lbx-hfm-ck lbx-hfm-tile-ck', 'data-hfm-ck': '1', 'aria-label': '选择 ' + it.name };
		if (on) ckAttrs.checked = 'checked';
		var ico = E('span', { 'class': 'lbx-hfm-tile-ico lbx-hfm-fi-' + it.kind, 'aria-hidden': 'true' });
		ico.innerHTML = hfmIco(this._hfmKindIco(it)).replace('width="16" height="16"', 'width="34" height="34"');
		return E('div', {
			'class': 'lbx-hfm-tile' + (on ? ' lbx-hfm-on' : '') + (cut ? ' lbx-hfm-cut' : ''),
			'data-hfm-row': it.path, 'data-hfm-type': it.type, tabindex: '0', title: it.name
		}, [
			E('input', ckAttrs),
			ico,
			E('div', { 'class': 'lbx-hfm-tile-name' }, it.name),
			E('div', { 'class': 'lbx-hfm-tile-meta' }, (it.type === 'dir' ? '文件夹' : fmtBytes(it.size)) + (it.ro ? ' · 只读' : (it.sys ? ' · 系统' : ''))),
			E('button', { 'class': 'lbx-hfm-more lbx-hfm-tile-more', type: 'button', 'data-hfm-more': it.path, 'aria-label': '更多操作：' + it.name, title: '更多操作' }, hfmIco('more'))
		]);
	},

	_hfmFind: function(path) {
		var st = this._hfm;
		if (!st || !st.items) return null;
		for (var i = 0; i < st.items.length; i++) if (st.items[i].path === path) return st.items[i];
		return null;
	},

	_hfmSelPaths: function() {
		var st = this._hfm;
		if (!st || !st.items) return [];
		var out = [];
		for (var i = 0; i < st.items.length; i++) if (st.sel[st.items[i].path]) out.push(st.items[i].path);
		return out;
	},

	_hfmSelSet: function(path, on) {
		var st = this._hfm;
		if (!st) return;
		if (on) { st.sel[path] = true; st.lastSel = path; }
		else delete st.sel[path];
		this._hfmSyncSelUI();
	},

	_hfmSelAll: function(on) {
		var st = this._hfm;
		if (!st) return;
		st.sel = {};
		if (on) for (var i = 0; i < (st.items || []).length; i++) st.sel[st.items[i].path] = true;
		this._hfmSyncSelUI();
	},

	_hfmSelRange: function(toPath) {
		var st = this._hfm;
		if (!st || !st.items) return;
		var a = -1, b = -1, i;
		for (i = 0; i < st.items.length; i++) {
			if (st.items[i].path === st.lastSel) a = i;
			if (st.items[i].path === toPath) b = i;
		}
		if (a < 0 || b < 0) { st.sel[toPath] = true; st.lastSel = toPath; this._hfmSyncSelUI(); return; }
		if (a > b) { var t = a; a = b; b = t; }
		for (i = a; i <= b; i++) st.sel[st.items[i].path] = true;
		this._hfmSyncSelUI();
	},

	_hfmSyncSelUI: function() {
		var st = this._hfm, el = this._hfmEl;
		if (!st || !el) return;
		var cnt = 0, size = 0, total = (st.items || []).length;
		for (var k in st.sel) if (Object.prototype.hasOwnProperty.call(st.sel, k)) cnt++;
		var list = el.hfmList;
		if (list) {
			var rows = list.querySelectorAll('[data-hfm-row]');
			for (var i = 0; i < rows.length; i++) {
				var p = rows[i].getAttribute('data-hfm-row');
				var on = !!st.sel[p];
				rows[i].classList.toggle('lbx-hfm-on', on);
				var ck = rows[i].querySelector('[data-hfm-ck]');
				if (ck) ck.checked = on;
				if (on) {
					var it = this._hfmFind(p);
					if (it && it.type !== 'dir') size += Number(it.size) || 0;
				}
			}
		}
		if (el.hfmCkAll) {
			el.hfmCkAll.checked = cnt > 0 && cnt === total;
			el.hfmCkAll.indeterminate = cnt > 0 && cnt < total;
		}
		if (el.hfmSelBar) {
			el.hfmSelBar.hidden = cnt === 0;
			if (el.hfmInfo) el.hfmInfo.hidden = cnt > 0;
			setText(el.hfmSelInfo, '已选 ' + cnt + ' 项' + (size ? ' · ' + fmtBytes(size) : ''));
		}
		if (el.hfmDelete) el.hfmDelete.disabled = cnt === 0;
		if (el.hfmCopy) el.hfmCopy.disabled = cnt === 0;
		if (el.hfmCut) el.hfmCut.disabled = cnt === 0;
		if (el.hfmCompress) el.hfmCompress.disabled = cnt === 0;
		if (el.hfmPropsBtn) { el.hfmPropsBtn.hidden = cnt !== 1; el.hfmPropsBtn.disabled = cnt !== 1; }
		if (el.hfmEditBtn) {
			var one = cnt === 1 ? this._hfmFind(this._hfmSelPaths()[0]) : null;
			el.hfmEditBtn.hidden = !(one && one.type !== 'dir');
		}
	},

	_hfmGo: function(path, opts) {
		var st = this._hfm;
		if (!st) return;
		opts = opts || {};
		var p = this._hfmNorm(path);
		if (!p) { this.toast('路径无效', 'err'); return; }
		var el = this._hfmEl;
		if (el && el.hfmPath && document.activeElement === el.hfmPath) { try { el.hfmPath.blur(); } catch (e) { /* ignore */ } }
		if (p === st.path) { this._hfmLoadList(); return; }
		st.hist = st.hist.slice(0, st.hi + 1);
		st.hist.push(p);
		st.hi = st.hist.length - 1;
		st.path = p;
		st.sel = {};
		st.lastSel = null;
		st.error = null;
		this._hfmLoadList();
	},

	_hfmBack: function() {
		var st = this._hfm;
		if (!st || st.hi <= 0) return;
		st.hi--;
		st.path = st.hist[st.hi];
		st.sel = {};
		st.lastSel = null;
		st.error = null;
		this._hfmLoadList();
	},

	_hfmFwd: function() {
		var st = this._hfm;
		if (!st || st.hi >= (st.hist || []).length - 1) return;
		st.hi++;
		st.path = st.hist[st.hi];
		st.sel = {};
		st.lastSel = null;
		st.error = null;
		this._hfmLoadList();
	},

	_hfmUpDir: function() {
		var st = this._hfm;
		if (!st || !st.path || st.path === '/') return;
		var p = st.path.replace(/\/+$/, '');
		var i = p.lastIndexOf('/');
		this._hfmGo(i <= 0 ? '/' : p.slice(0, i));
	},

	_hfmHomeDir: function() {
		var nav = this._hfmNav;
		if (nav && nav.home) this._hfmGo(nav.home);
	},

	_hfmToggleView: function() {
		var st = this._hfm;
		if (!st) return;
		st.view = (st.view === 'grid') ? 'list' : 'grid';
		this._hfmSyncCtrl();
		this._hfmRenderList();
		this._hfmSavePrefsQuiet({ view: st.view });
	},

	_hfmToggleHidden: function() {
		var st = this._hfm;
		if (!st) return;
		st.hidden = !st.hidden;
		this._hfmSyncCtrl();
		this._hfmLoadList();
		this._hfmSavePrefsQuiet({ hidden: st.hidden });
	},

	_hfmSavePrefsQuiet: function(patch) {
		var self = this;
		self._hfmPost('prefs', patch).then(function(j) {
			if (j && j.ok && j.prefs && self._hfm) {
				self._hfm.prefs = j.prefs;
				self._hfm.allowSys = !!j.prefs.allow_system;
			}
		});
	},

	_hfmOpen: function(path) {
		var it = this._hfmFind(path);
		if (!it) return;
		if (it.type === 'dir') { this._hfmGo(it.path); return; }
		if (it.kind === 'text') { this._hfmEdit(it.path); return; }
		if (it.kind === 'image' || it.kind === 'video' || it.kind === 'audio' || it.kind === 'pdf') { this._hfmPreview(it); return; }
		if (it.kind === 'archive') { this._hfmExtract(it); return; }
		if (it.kind === 'pkg') { this._hfmPkg(it); return; }
		if (it.kind === 'link') { this.toast('符号链接' + (it.target ? ' → ' + it.target : '（目标无效）'), '', 4200); return; }
		this._hfmHex(it.path, { size: it.size, name: it.name });
	},

	_hfmNewDir: function() {
		var self = this, st = this._hfm;
		if (!st) return;
		this.modalPrompt('新建文件夹', '在 ' + st.path + ' 下创建新文件夹，请输入名称：', '', '创建', function(v) {
			if (!v) { self.toast('名称不能为空', 'err'); return; }
			self._hfmPost('mkdir', { dir: st.path, name: v }).then(function(j) {
				if (!j.ok) { self.toast('创建失败：' + j.error, 'err', 5200); return; }
				self.toast('已创建文件夹「' + v + '」', 'ok');
				self._hfmReloadSoon();
			});
		});
	},

	_hfmNewFile: function() {
		var self = this, st = this._hfm;
		if (!st) return;
		this.modalPrompt('新建文件', '在 ' + st.path + ' 下创建空白文本文件，请输入文件名：', '', '创建', function(v) {
			if (!v) { self.toast('文件名不能为空', 'err'); return; }
			self._hfmPost('touch', { dir: st.path, name: v }).then(function(j) {
				if (!j.ok) { self.toast('创建失败：' + j.error, 'err', 5200); return; }
				var p = j.path || ((st.path === '/' ? '' : st.path) + '/' + v);
				self.toast('已创建文件「' + v + '」', 'ok');
				self._hfmReloadSoon();
				self._hfmEdit(p);
			});
		});
	},

	_hfmRename: function(item) {
		var self = this;
		if (!item) return;
		this.modalPrompt('重命名', '为「' + item.name + '」输入新名称（仅改名，不移动位置）：', item.name, '重命名', function(v) {
			if (!v || v === item.name) return;
			self._hfmPost('rename', { path: item.path, name: v }).then(function(j) {
				if (!j.ok) { self.toast('重命名失败：' + j.error, 'err', 5200); return; }
				self.toast('已重命名为「' + v + '」', 'ok');
				if (self._hfm && self._hfm.sel && self._hfm.sel[item.path] && j.new_path) {
					delete self._hfm.sel[item.path];
					self._hfm.sel[j.new_path] = true;
				}
				self._hfmReloadSoon();
			});
		});
	},

	_hfmDelete: function(paths) {
		var self = this;
		paths = (paths || []).slice();
		if (!paths.length) return;
		var names = [];
		for (var i = 0; i < paths.length; i++) names.push(paths[i].split('/').pop() || '/');
		var txt = '将永久删除以下 ' + paths.length + ' 项（文件夹会连同其中全部内容一起删除），删除后无法恢复：' + names.slice(0, 8).join('、') + (names.length > 8 ? ' 等 ' + names.length + ' 项' : '');
		this.modalConfirm('删除确认', txt, '永久删除', 'danger', function() {
			self._hfmPost('delete', { paths: paths }).then(function(j) {
				if (!j.ok) { self.toast('删除失败：' + j.error, 'err', 5600); return; }
				self.toast('已删除 ' + (j.deleted || paths.length) + ' 项', 'ok', 3000);
				if (self._hfm) self._hfm.sel = {};
				self._hfmReloadSoon();
			});
		});
	},

	_hfmClipSet: function(mode, paths) {
		paths = (paths || []).slice();
		if (!paths.length) return;
		this._hfmClip = { mode: mode === 'move' ? 'move' : 'copy', paths: paths };
		this._hfmSyncCtrl();
		this._hfmRenderList();
		this.toast((mode === 'move' ? '已剪切 ' : '已复制 ') + paths.length + ' 项，进入目标目录后点「粘贴」', '', 3400);
	},

	_hfmPaste: function() {
		var st = this._hfm, clip = this._hfmClip;
		if (!st || !clip || !clip.paths.length) return;
		this._hfmPasteTo(st.path);
	},

	_hfmPasteTo: function(dir) {
		var self = this, st = this._hfm, clip = this._hfmClip;
		if (!st || !clip || !clip.paths.length) return;
		if (!dir) return;
		var mode = clip.mode;
		this._hfmTransfer(mode, clip.paths.slice(), dir, false, function() {
			if (mode === 'move') { self._hfmClip = null; self._hfmSyncCtrl(); }
		});
	},

	_hfmTransfer: function(mode, paths, target, overwrite, doneCb) {
		var self = this;
		self._hfmPost(mode, { paths: paths, target: target, overwrite: !!overwrite }).then(function(j) {
			if (j.ok) {
				self.toast((mode === 'move' ? '已移动 ' : '已复制 ') + (j.count || paths.length) + ' 项到 ' + target, 'ok', 3600);
				if (doneCb) doneCb();
				self._hfmReloadSoon();
				return;
			}
			if (j.status === 409 && j.conflicts && j.conflicts.length && !overwrite) {
				var names = j.conflicts.slice(0, 6).join('、') + (j.conflicts.length > 6 ? ' 等 ' + j.conflicts.length + ' 项' : '');
				self.modalConfirm('目标已存在同名项', '目标目录 ' + target + ' 中已存在：' + names + '。是否覆盖同名文件？（同名文件夹不会覆盖，需先改名或删除）', '覆盖同名文件', 'warn', function() {
					self._hfmTransfer(mode, paths, target, true, doneCb);
				}, '跳过');
				return;
			}
			self.toast((mode === 'move' ? '移动失败：' : '复制失败：') + (j.error || '未知错误'), 'err', 5600);
		});
	},

	_hfmCompress: function(paths) {
		var self = this, st = this._hfm;
		if (!st || !paths || !paths.length) return;
		paths = paths.slice();
		var first = paths[0].split('/').pop() || 'archive';
		var def = (paths.length === 1 ? first : ('archive-' + paths.length + '项')) + '.tar.gz';
		this.modalPrompt('压缩为 tar.gz', '将选中的 ' + paths.length + ' 项压缩到当前目录 ' + st.path + ' 下（后台执行，可查看任务日志）。压缩包名称：', def, '开始压缩', function(v) {
			v = (v || '').trim() || def;
			self._hfmPost('compress', { paths: paths, name: v }).then(function(j) {
				if (!j.id) { self.toast('压缩失败：' + (j.error || '未知错误'), 'err', 5600); return; }
				self._hfmOpenTask(j);
			});
		});
	},

	_hfmExtract: function(item) {
		var self = this;
		if (!item) return;
		var base = item.name.replace(/\.(tar\.gz|tar\.bz2|tar\.xz|tgz|tbz2|tbz|txz|zip|tar|gz|bz2|xz)$/i, '') || (item.name + '_extracted');
		this.modalConfirm('解压文件', '将「' + item.name + '」解压到当前目录的同名文件夹「' + base + '」（已存在同名文件夹时会失败）。解压在后台执行，可查看任务日志。', '开始解压', 'primary', function() {
			self._hfmPost('extract', { path: item.path }).then(function(j) {
				if (!j.id) { self.toast('解压失败：' + (j.error || '未知错误'), 'err', 5600); return; }
				self._hfmOpenTask(j);
			});
		});
	},

	_hfmPkg: function(item) {
		var self = this;
		if (!item) return;
		var isApk = /\.apk$/i.test(item.name);
		this.modalConfirm('安装软件包', '将使用系统包管理器' + (isApk ? '（apk add --allow-untrusted）' : '（opkg install）') + '安装「' + item.name + '」。请只安装来源可信的软件包；安装日志会在后台任务窗口中显示。', '开始安装', 'warn', function() {
			self._hfmPost('pkg', { path: item.path }).then(function(j) {
				if (!j.id) { self.toast('安装失败：' + (j.error || '未知错误'), 'err', 5600); return; }
				self._hfmOpenTask(j);
			});
		});
	},

	_hfmDownload: function(item) {
		var self = this;
		if (!item) return;
		this._hfmToken(false).then(function() {
			var a = document.createElement('a');
			a.href = self._hfmUrl('download', { path: item.path });
			a.download = item.name || 'download';
			a.style.display = 'none';
			document.body.appendChild(a);
			a.click();
			setTimeout(function() { if (a.parentNode) a.parentNode.removeChild(a); }, 1500);
			self.toast('已开始下载「' + item.name + '」', 'ok', 2400);
		}).catch(function(e) {
			self.toast('下载失败：' + (e && e.message ? e.message : e), 'err', 4200);
		});
	},

	_hfmPreview: function(item) {
		var self = this;
		if (!item) return;
		this._hfmToken(false).then(function() {
			var url = self._hfmUrl('raw', { path: item.path });
			var body = [];
			if (item.kind === 'image') {
				body.push(E('div', { 'class': 'lbx-hfm-prevbox' }, [ E('img', { 'class': 'lbx-hfm-previmg', src: url, alt: item.name }) ]));
			} else if (item.kind === 'video') {
				body.push(E('div', { 'class': 'lbx-hfm-prevbox' }, [ E('video', { 'class': 'lbx-hfm-prevvideo', src: url, controls: 'controls', preload: 'metadata' }) ]));
			} else if (item.kind === 'audio') {
				body.push(E('div', { 'class': 'lbx-hfm-prevbox' }, [ E('audio', { 'class': 'lbx-hfm-prevaudio', src: url, controls: 'controls', preload: 'metadata' }) ]));
			} else {
				body.push(E('div', { 'class': 'lbx-hfm-prevbox lbx-hfm-prevpdf' }, [ E('iframe', { 'class': 'lbx-hfm-prevframe', src: url, title: item.name }) ]));
			}
			body.push(E('div', { 'class': 'lbx-hfm-prevmeta' }, '路径：' + item.path + ' · 大小：' + fmtBytes(item.size) + ' · 修改时间：' + (item.mtime_text || '')));
			var closeBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-prev-close' }, '关闭');
			var dlBtn = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-mini', type: 'button', id: 'lbx-hfm-prev-dl' }, '下载');
			closeBtn.addEventListener('click', function() { self.closeModal(); });
			dlBtn.addEventListener('click', function() { self._hfmDownload(item); });
			body.push(E('div', { 'class': 'lbx-hfm-mfoot' }, [ closeBtn, dlBtn ]));
			self.openModal({ title: '预览 — ' + item.name, tone: 'primary', persistent: true, cardClass: 'lbx-hfm-modal lbx-hfm-modal-wide', body: body, focusEl: closeBtn, closeLabel: '关闭预览' });
		}).catch(function(e) {
			self.toast('预览失败：' + (e && e.message ? e.message : e), 'err', 4400);
		});
	},

	_hfmEdit: function(path) {
		var self = this;
		this._hfmApi(this._hfmQuery({ action: 'read', path: path })).then(function(j) {
			if (!j.ok) { self.toast('打开失败：' + j.error, 'err', 5000); return; }
			var name = j.path.split('/').pop() || j.path;
			if (j.binary) {
				self.toast('二进制文件不能作为文本编辑，已改用十六进制查看', '', 3600);
				self._hfmHex(j.path, { size: j.size, name: name });
				return;
			}
			var ro = !!j.ro || !!j.truncated;
			var ta = E('textarea', { 'class': 'lbx-hfm-editor', id: 'lbx-hfm-editor', spellcheck: 'false', wrap: 'off', 'aria-label': '文件内容' }, j.content || '');
			if (ro) ta.readOnly = true;
			var meta = E('div', { 'class': 'lbx-hfm-editmeta', id: 'lbx-hfm-editmeta' }, '路径：' + j.path + ' · 大小：' + fmtBytes(j.size) + ' · 权限：' + (j.mode || '') + ' · 修改时间：' + (j.mtime_text || ''));
			var note = E('div', { 'class': 'lbx-hfm-editnote', id: 'lbx-hfm-editnote' }, j.ro ? '该文件属于关键系统文件，始终只读（禁止保存）。' : (j.truncated ? '文件超过 512KB，仅显示前 512KB（只读）。' : 'Ctrl + S 保存；保存采用原子写入（先写临时文件再替换），保留原文件权限。'));
			var saveBtn = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-mini', type: 'button', id: 'lbx-hfm-edit-save' }, '保存');
			if (ro) saveBtn.disabled = true;
			var closeBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-edit-close' }, '关闭');
			var hexBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-edit-hex' }, '十六进制查看');
			var dlBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-edit-dl' }, '下载');
			var saving = false;
			var doSave = function() {
				if (ro || saving) return;
				var text = String(ta.value == null ? '' : ta.value);
				saving = true;
				saveBtn.disabled = true;
				setText(saveBtn, '保存中…');
				self._hfmSave(j.path, text).then(function(r) {
					saving = false;
					saveBtn.disabled = false;
					setText(saveBtn, '保存');
					if (!r.ok) {
						self.toast('保存失败：' + r.error, 'err', 5600);
						setText(note, '保存失败：' + r.error);
						return;
					}
					j.size = r.size;
					j.mtime = r.mtime;
					j.mtime_text = r.mtime_text;
					setText(meta, '路径：' + j.path + ' · 大小：' + fmtBytes(r.size) + ' · 权限：' + (r.mode || j.mode || '') + ' · 修改时间：' + (r.mtime_text || ''));
					setText(note, '已保存 ' + (r.mtime_text || '') + '（' + fmtBytes(r.size) + '）。');
					self.toast('已保存「' + name + '」', 'ok', 2800);
					self._hfmReloadSoon();
				});
			};
			saveBtn.addEventListener('click', doSave);
			closeBtn.addEventListener('click', function() { self.closeModal(); });
			hexBtn.addEventListener('click', function() { self._hfmHex(j.path, { size: j.size, name: name }); });
			dlBtn.addEventListener('click', function() { self._hfmDownload({ path: j.path, name: name }); });
			ta.addEventListener('keydown', function(ev) {
				if ((ev.ctrlKey || ev.metaKey) && (ev.key === 's' || ev.key === 'S')) { ev.preventDefault(); doSave(); }
			});
			self.openModal({
				title: '编辑 — ' + name, tone: 'primary', persistent: true, cardClass: 'lbx-hfm-modal',
				body: [ meta, note, ta, E('div', { 'class': 'lbx-hfm-mfoot' }, [ dlBtn, hexBtn, closeBtn, saveBtn ]) ],
				focusEl: ro ? closeBtn : ta
			});
		});
	},

	_hfmHex: function(path, info) {
		var self = this;
		info = info || {};
		var name = info.name || path.split('/').pop() || path;
		var off = 0, page = 16384;
		var meta = E('div', { 'class': 'lbx-hfm-editmeta', id: 'lbx-hfm-hexmeta' }, '正在读取…');
		var pre = E('pre', { 'class': 'lbx-hfm-hexlog', id: 'lbx-hfm-hexlog' });
		var offIn = E('input', { 'class': 'lbx-input lbx-hfm-hexoff', id: 'lbx-hfm-hexoff', type: 'text', value: '0', spellcheck: 'false', autocomplete: 'off', inputmode: 'numeric', 'aria-label': '起始偏移（字节）' });
		var goBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-hexgo' }, '跳转');
		var prevBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-hexprev' }, '上一块');
		var nextBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-hexnext' }, '下一块');
		var dlBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-hexdl' }, '下载');
		var closeBtn = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-mini', type: 'button', id: 'lbx-hfm-hexclose' }, '关闭');
		var size = Number(info.size) || 0;
		var load = function(offset) {
			if (offset < 0) offset = 0;
			setText(meta, '正在读取…');
			self._hfmApi(self._hfmQuery({ action: 'hex', path: path, offset: String(offset), length: String(page) })).then(function(j) {
				if (!j.ok) { setText(meta, '读取失败：' + j.error); pre.textContent = ''; return; }
				size = Number(j.size) || 0;
				off = Number(j.offset) || 0;
				offIn.value = String(off);
				var lines = [];
				for (var i = 0; i < (j.rows || []).length; i++) {
					var r = j.rows[i];
					var hx = String(r.hex || '');
					while (hx.length < 47) hx += ' ';
					lines.push(r.offset + '  ' + hx + '  |' + (r.ascii || '') + '|');
				}
				pre.textContent = lines.length ? lines.join('\n') : '（该偏移处没有数据）';
				pre.scrollTop = 0;
				setText(meta, '路径：' + j.path + ' · 大小：' + fmtBytes(size) + '（' + size + ' 字节） · 当前偏移：' + off + ' · 本块 ' + (j.length || 0) + ' 字节' + (j.truncated ? ' · 后面还有数据' : ' · 已到文件末尾'));
				prevBtn.disabled = off <= 0;
				nextBtn.disabled = !j.truncated;
			});
		};
		var jump = function() {
			var v = String(offIn.value || '').trim();
			var n = /^0x[0-9a-f]+$/i.test(v) ? parseInt(v, 16) : parseInt(v, 10);
			if (isNaN(n) || n < 0) { self.toast('偏移无效：请输入非负整数（支持 0x 开头的十六进制）', 'err'); return; }
			load(Math.max(0, Math.min(n, Math.max(0, size - 1))));
		};
		goBtn.addEventListener('click', jump);
		offIn.addEventListener('keydown', function(ev) { if (ev.key === 'Enter') { ev.preventDefault(); jump(); } });
		prevBtn.addEventListener('click', function() { load(Math.max(0, off - page)); });
		nextBtn.addEventListener('click', function() { load(off + page); });
		dlBtn.addEventListener('click', function() { self._hfmDownload({ path: path, name: name }); });
		closeBtn.addEventListener('click', function() { self.closeModal(); });
		self.openModal({
			title: '十六进制查看 — ' + name, tone: 'primary', persistent: true, cardClass: 'lbx-hfm-modal lbx-hfm-modal-wide',
			body: [
				meta,
				pre,
				E('div', { 'class': 'lbx-hfm-hexbar' }, [ E('span', { 'class': 'lbx-hfm-hexlab' }, '偏移'), offIn, goBtn, prevBtn, nextBtn, E('span', { 'class': 'lbx-hfm-spacer' }), dlBtn, closeBtn ])
			],
			focusEl: closeBtn,
			onOpen: function() { load(0); }
		});
	},

	_hfmProps: function(item) {
		var self = this;
		if (!item) return;
		var rows = [
			['名称', item.name],
			['完整路径', item.path],
			['类型', self._hfmTypeLabel(item)],
			['大小', item.type === 'dir' ? '—（文件夹）' : (fmtBytes(item.size) + '（' + item.size + ' 字节）')],
			['权限', item.perm || ''],
			['属主 / 组', (item.owner || '') + (item.group ? ' / ' + item.group : '')],
			['修改时间', (item.mtime_text || '') + '（' + item.mtime + '）'],
			['链接目标', item.link ? (item.target || '（空）') : '—'],
			['保护状态', item.ro ? '关键系统文件 · 只读' : (item.sys ? '系统目录 · 默认写保护' : '普通')]
		];
		var body = [];
		for (var i = 0; i < rows.length; i++) body.push(E('div', { 'class': 'lbx-hfm-prow' }, [ E('span', {}, rows[i][0]), E('b', {}, String(rows[i][1] == null ? '' : rows[i][1])) ]));
		var modeIn = E('input', { 'class': 'lbx-input lbx-hfm-modein', id: 'lbx-hfm-modein', type: 'text', value: item.perm || '0644', maxlength: '4', spellcheck: 'false', autocomplete: 'off', 'aria-label': '权限（八进制）' });
		var chmodBtn = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-mini', type: 'button', id: 'lbx-hfm-chmod' }, '修改权限');
		var closeBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-props-close' }, '关闭');
		closeBtn.addEventListener('click', function() { self.closeModal(); });
		chmodBtn.addEventListener('click', function() {
			var mode = String(modeIn.value || '').trim();
			if (!/^[0-7]{3,4}$/.test(mode)) { self.toast('权限格式无效：请输入 3-4 位八进制，如 644、755、0644', 'err'); return; }
			chmodBtn.disabled = true;
			self._hfmPost('chmod', { paths: [item.path], mode: mode }).then(function(j) {
				chmodBtn.disabled = false;
				if (!j.ok) { self.toast('修改权限失败：' + j.error, 'err', 5200); return; }
				self.toast('已将「' + item.name + '」权限改为 ' + (j.mode || mode), 'ok', 3000);
				self.closeModal();
				self._hfmReloadSoon();
			});
		});
		body.push(E('div', { 'class': 'lbx-hfm-modrow' }, [ E('span', { 'class': 'lbx-hfm-modlab' }, '八进制权限'), modeIn, chmodBtn ]));
		body.push(E('div', { 'class': 'lbx-hfm-editnote' }, '常见权限：644 普通文件 · 755 可执行文件 / 目录 · 600 仅属主可读写 · 777 全部可读写执行。修改关键系统文件权限可能影响系统运行。'));
		body.push(E('div', { 'class': 'lbx-hfm-mfoot' }, [ closeBtn ]));
		self.openModal({ title: '属性 — ' + item.name, tone: 'primary', persistent: true, cardClass: 'lbx-hfm-modal', body: body, focusEl: closeBtn });
	},

	_hfmSettings: function() {
		var self = this, st = this._hfm;
		var p = (st && st.prefs) || {};
		var homeIn = E('input', { 'class': 'lbx-input', id: 'lbx-hfm-set-home', type: 'text', value: p.home || '/root', spellcheck: 'false', autocomplete: 'off' });
		var viewSel = E('select', { 'class': 'lbx-select', id: 'lbx-hfm-set-view' }, [ E('option', { value: 'list' }, '列表'), E('option', { value: 'grid' }, '图标') ]);
		viewSel.value = (p.view === 'grid') ? 'grid' : 'list';
		var hidIn = E('input', { type: 'checkbox', id: 'lbx-hfm-set-hidden' });
		hidIn.checked = !!p.hidden;
		var sysIn = E('input', { type: 'checkbox', id: 'lbx-hfm-set-allow' });
		sysIn.checked = !!p.allow_system;
		var saveBtn = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-mini', type: 'button', id: 'lbx-hfm-set-save' }, '保存设置');
		var closeBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-set-close' }, '关闭');
		closeBtn.addEventListener('click', function() { self.closeModal(); });
		saveBtn.addEventListener('click', function() {
			var body = { home: String(homeIn.value || '').trim(), view: viewSel.value, hidden: !!hidIn.checked, allow_system: !!sysIn.checked };
			if (!/^\/.+/.test(body.home)) { self.toast('主目录必须是已存在的绝对路径（不能为 /）', 'err', 4200); return; }
			saveBtn.disabled = true;
			self._hfmPost('prefs', body).then(function(j) {
				saveBtn.disabled = false;
				if (!j.ok) { self.toast('保存设置失败：' + j.error, 'err', 5000); return; }
				if (self._hfm) {
					self._hfm.prefs = j.prefs || body;
					self._hfm.hidden = !!body.hidden;
					self._hfm.view = body.view === 'grid' ? 'grid' : 'list';
					self._hfm.allowSys = !!body.allow_system;
				}
				self.closeModal();
				self.toast('设置已保存', 'ok', 2600);
				self._hfmLoadNav(true);
			});
		});
		self.openModal({
			title: '文件管理设置', tone: 'primary', persistent: true, cardClass: 'lbx-hfm-modal',
			body: [
				E('div', { 'class': 'lbx-st-form' }, [
					E('div', { 'class': 'lbx-st-field' }, [
						E('label', { 'for': 'lbx-hfm-set-home' }, '默认主目录'),
						homeIn,
						E('small', {}, '进入文件管理时默认打开的目录（必须是已存在的绝对路径，不能为根目录 /）。留空则保持 /root；若目录不存在会自动回退到 /。')
					]),
					E('div', { 'class': 'lbx-st-field' }, [
						E('label', { 'for': 'lbx-hfm-set-view' }, '默认视图'),
						viewSel
					]),
					E('label', { 'class': 'lbx-st-check', 'for': 'lbx-hfm-set-hidden' }, [ hidIn, ' 显示隐藏文件（以 . 开头的文件）' ]),
					E('label', { 'class': 'lbx-st-check lbx-hfm-set-sys', 'for': 'lbx-hfm-set-allow' }, [ sysIn, ' 允许操作系统目录（/bin /usr /etc 等，高风险）' ]),
					E('div', { 'class': 'lbx-hfm-editnote' }, '默认对 /bin /sbin /usr/bin /usr/lib /lib /proc /sys /dev /overlay /rom 等系统目录的写入、重命名、删除、移动、改权限会被拒绝；即使开启「允许操作系统目录」，仍始终保护根目录、/bin、/etc、/www、/tmp、/root 等关键目录以及 /etc/passwd、/etc/shadow、SSH 主机密钥等敏感文件。')
				]),
				E('div', { 'class': 'lbx-hfm-mfoot' }, [ closeBtn, saveBtn ])
			],
			focusEl: closeBtn
		});
	},

	/* ---------- 文件管理：后台任务（压缩 / 解压 / 安装软件包） ---------- */
	_hfmOpenTask: function(task) {
		var self = this;
		task = task || {};
		var id = task.id;
		if (!id) return;
		if (self._hfmTaskTimer) { clearTimeout(self._hfmTaskTimer); self._hfmTaskTimer = null; }
		var seq = (self._hfmTaskSeq || 0) + 1;
		self._hfmTaskSeq = seq;
		self._hfmTaskId = id;
		var chip = E('span', { 'class': 'lbx-hfm-taskchip lbx-hfm-run', id: 'lbx-hfm-taskchip' }, '准备中…');
		var sub = E('div', { 'class': 'lbx-hfm-tasksub', id: 'lbx-hfm-tasksub' }, (task.message || task.title || ''));
		var log = E('pre', { 'class': 'lbx-jb-log lbx-hfm-tasklog', id: 'lbx-hfm-tasklog' }, (task.log || ''));
		var closeBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-hfm-task-close' }, '关闭');
		closeBtn.addEventListener('click', function() { self.closeModal(); });
		var body = [
			E('div', { 'class': 'lbx-hfm-taskhead' }, [ E('b', {}, task.title || '后台任务'), chip ]),
			sub, log,
			E('div', { 'class': 'lbx-hfm-editnote' }, '任务在后台独立进程执行；关闭此窗口不会中断任务，同一时间只允许一个后台任务。完成后可刷新列表查看结果。'),
			E('div', { 'class': 'lbx-hfm-mfoot' }, [ closeBtn ])
		];
		self._hfmTaskRefs = { chip: chip, sub: sub, log: log, id: id, seq: seq };
		self.openModal({
			title: '后台任务', tone: 'primary', persistent: true, cardClass: 'lbx-hfm-modal lbx-hfm-modal-wide',
			body: body, focusEl: closeBtn,
			onClose: function() {
				self._hfmTaskRefs = null;
				self._hfmTaskSeq = (self._hfmTaskSeq || 0) + 1;
				if (self._hfmTaskTimer) { clearTimeout(self._hfmTaskTimer); self._hfmTaskTimer = null; }
			}
		});
		self._hfmApplyTask(task, seq);
		self._hfmPollTask(id, seq);
	},

	_hfmApplyTask: function(t, seq) {
		if (seq !== this._hfmTaskSeq) return;
		var r = this._hfmTaskRefs;
		if (!r) return;
		if (r.log) { r.log.textContent = t.log || ''; r.log.scrollTop = r.log.scrollHeight; }
		var running = !t.done;
		if (r.chip) {
			r.chip.className = 'lbx-hfm-taskchip ' + (running ? 'lbx-hfm-run' : (t.success ? 'lbx-hfm-ok' : 'lbx-hfm-err'));
			setText(r.chip, running ? (t.state === 'pending' ? '准备中…' : '执行中…') : (t.success ? '已完成' : '执行失败'));
		}
		if (r.sub) {
			var exitTxt = (t.exit_code !== undefined && t.exit_code !== null) ? '（退出码 ' + t.exit_code + '）' : '';
			setText(r.sub, (t.message || '') + exitTxt);
		}
	},

	_hfmPollTask: function(id, seq) {
		var self = this;
		self._hfmTaskTimer = null;
		self._hfmApi('action=task&id=' + encodeURIComponent(id)).then(function(j) {
			if (seq !== self._hfmTaskSeq) return;
			if (!j.ok) {
				if (self._hfmTaskRefs) setText(self._hfmTaskRefs.sub, '读取任务状态失败：' + (j.error || '未知错误'));
				return;
			}
			var t = j.task || {};
			self._hfmApplyTask(t, seq);
			if (t.done) {
				self._hfmTaskId = null;
				if (t.success) self.toast((t.title || '后台任务') + ' 已完成', 'ok', 3200);
				else self.toast((t.title || '后台任务') + '失败：' + (t.message || '请查看任务日志'), 'err', 5600);
				self._hfmReloadSoon();
				return;
			}
			self._hfmTaskTimer = setTimeout(function() { self._hfmPollTask(id, seq); }, 700);
		});
	},

	/* ---------- 文件管理：上传（XHR 带进度；冲突逐个询问是否覆盖） ---------- */
	_hfmUploadFiles: function(files) {
		var st = this._hfm;
		if (!st || !files || !files.length) return;
		files = Array.prototype.slice.call(files);
		var total = 0;
		for (var i = 0; i < files.length; i++) total += Number(files[i].size) || 0;
		var avail = st.data ? Math.max(0, Number(st.data.avail || 0) - Number(st.data.margin || 0)) : 0;
		if (total > avail) {
			this.toast('空间不足：需要 ' + fmtBytes(total) + '，目标目录可用 ' + fmtBytes(avail) + '（已预留 5% 空间余量）', 'err', 6000);
			return;
		}
		this._hfmUploadShow(files[0].name, 0);
		this._hfmUploadNext(files, 0, 0);
	},

	_hfmUploadShow: function(name, frac) {
		var el = this._hfmEl;
		if (!el) return;
		el.hfmUpProg.hidden = false;
		setText(el.hfmUpName, '正在上传：' + name);
		var pct = Math.max(0, Math.min(100, Math.round(frac * 100)));
		setText(el.hfmUpPct, pct + '%');
		if (el.hfmUpBar) el.hfmUpBar.style.width = pct + '%';
	},

	_hfmUploadHide: function() {
		var el = this._hfmEl;
		if (!el) return;
		el.hfmUpProg.hidden = true;
		if (el.hfmUpBar) el.hfmUpBar.style.width = '0%';
	},

	_hfmUploadNext: function(files, idx, okCount) {
		var self = this, st = this._hfm;
		if (!self._hfmMounted || !st || idx >= files.length) {
			self._hfmUploadHide();
			if (okCount > 0) {
				self.toast('已上传 ' + okCount + ' 个文件', 'ok', 3000);
				self._hfmReloadSoon();
			}
			return;
		}
		var f = files[idx];
		self._hfmUploadShow(f.name, 0);
		self._hfmXhrUpload(f, st.path, false, false).then(function(r) {
			if (r.status === 409 && r.json && r.json.exists) {
				var decided = false;
				var finished = false;
				self.openModal({
					title: '覆盖同名文件', tone: 'warn',
					body: [
						E('div', { 'class': 'lbx-mtext' }, '目标目录 ' + st.path + ' 已存在同名文件「' + f.name + '」，是否覆盖？'),
						E('div', { 'class': 'lbx-mhint' }, '覆盖会用新上传的内容替换原文件；选择「跳过」则保留原文件并继续上传其余文件。')
					],
					okText: '覆盖', cancelText: '跳过',
					onOk: function() { decided = true; finished = true; self._hfmUploadOne(files, idx, okCount, true); },
					onClose: function() {
						/* openModal 先 onClose 再 onOk：延迟一拍，确认是「跳过」才继续下一个文件 */
						window.setTimeout(function() {
							if (decided || finished) return;
							if (!self._hfmMounted || self._hfm !== st) return;
							self._hfmUploadNext(files, idx + 1, okCount);
						}, 0);
					}
				});
				return;
			}
			if (r.status === 200 && r.json && r.json.ok) { self._hfmUploadNext(files, idx + 1, okCount + 1); return; }
			self._hfmUploadHide();
			self.toast('上传「' + f.name + '」失败：' + ((r.json && r.json.error) || ('HTTP ' + r.status)), 'err', 6000);
		});
	},

	_hfmUploadOne: function(files, idx, okCount, overwrite) {
		var self = this, st = this._hfm, f = files[idx];
		if (!st) return;
		self._hfmUploadShow(f.name, 0);
		self._hfmXhrUpload(f, st.path, overwrite, false).then(function(r) {
			if (r.status === 200 && r.json && r.json.ok) { self._hfmUploadNext(files, idx + 1, okCount + 1); return; }
			self._hfmUploadHide();
			self.toast('上传「' + f.name + '」失败：' + ((r.json && r.json.error) || ('HTTP ' + r.status)), 'err', 5600);
		});
	},

	_hfmXhrUpload: function(file, dir, overwrite, retried) {
		var self = this;
		return self._hfmToken(false).then(function(tok) {
			return new Promise(function(resolve) {
				var xhr = new XMLHttpRequest();
				var qs = self._hfmQuery({ action: 'upload', path: dir, name: file.name, overwrite: overwrite ? '1' : '0' });
				xhr.open('POST', '/cgi-bin/lbx-fm?' + qs, true);
				xhr.setRequestHeader('Authorization', 'Bearer ' + tok);
				xhr.setRequestHeader('Content-Type', 'application/octet-stream');
				xhr.upload.onprogress = function(ev) {
					if (ev.lengthComputable && ev.total > 0) self._hfmUploadShow(file.name, ev.loaded / ev.total);
				};
				xhr.onload = function() {
					if (xhr.status === 401 && !retried) {
						self._hfmToken(true).then(function() { return self._hfmXhrUpload(file, dir, overwrite, true); }).then(resolve, function(e) {
							resolve({ status: 0, json: { ok: false, error: e && e.message ? e.message : '上传失败' } });
						});
						return;
					}
					var j = null;
					try { j = JSON.parse(xhr.responseText); } catch (e) { j = null; }
					resolve({ status: xhr.status, json: j || { ok: false, error: '上传接口返回异常（HTTP ' + xhr.status + '）' } });
				};
				xhr.onerror = function() { resolve({ status: 0, json: { ok: false, error: '网络错误，上传中断' } }); };
				xhr.onabort = function() { resolve({ status: 0, json: { ok: false, error: '上传已取消' } }); };
				xhr.send(file);
			});
		});
	},

	/* ---------- 文件管理：右键 / ⋯ 菜单 ---------- */
	_hfmMenuDefs: function(item) {
		var sel = this._hfmSelPaths();
		var clip = this._hfmClip;
		var hasClip = !!(clip && clip.paths && clip.paths.length);
		var defs = [];
		var add = function(label, ico, act, danger, hide) {
			if (!hide) defs.push({ label: label, ico: ico, act: act, danger: !!danger });
		};
		if (item.type === 'dir') {
			add('打开', 'folder', 'open');
			add('粘贴到此处', 'paste', 'paste-here', false, !hasClip);
		} else if (item.kind === 'text') {
			add('编辑', 'edit', 'edit');
			add('十六进制查看', 'hex', 'hex');
		} else if (item.kind === 'image' || item.kind === 'video' || item.kind === 'audio' || item.kind === 'pdf') {
			add('预览', 'eye', 'preview');
			add('十六进制查看', 'hex', 'hex');
		} else if (item.kind === 'archive') {
			add('解压到同名文件夹', 'archive', 'extract');
			add('十六进制查看', 'hex', 'hex');
		} else if (item.kind === 'pkg') {
			add('安装软件包', 'install', 'pkg');
			add('十六进制查看', 'hex', 'hex');
		} else {
			add('十六进制查看', 'hex', 'hex');
		}
		if (item.type !== 'dir') add('下载', 'download', 'download');
		add('复制', 'copy', 'copy');
		add('剪切', 'cut', 'cut');
		add('压缩为 tar.gz', 'archive', 'compress');
		add('重命名', 'edit', 'rename');
		add('删除', 'trash', 'delete', true);
		add('属性', 'info', 'props');
		return defs;
	},

	_hfmOpenMenu: function(path, anchor, ev) {
		var self = this, st = this._hfm;
		var item = this._hfmFind(path);
		if (!item || !st || !this.el || !this.el.root) return;
		this._hfmCloseMenu();
		if (!st.sel[path]) {
			st.sel = {};
			st.sel[path] = true;
			st.lastSel = path;
			this._hfmSyncSelUI();
		}
		var defs = this._hfmMenuDefs(item);
		var menu = E('div', { 'class': 'lbx-hfm-menu', id: 'lbx-hfm-menu', role: 'menu' });
		for (var i = 0; i < defs.length; i++) {
			(function(d) {
				var ico = E('span', { 'class': 'lbx-hfm-mico', 'aria-hidden': 'true' });
				ico.innerHTML = hfmIco(d.ico);
				var b = E('button', { 'class': 'lbx-hfm-mi' + (d.danger ? ' lbx-hfm-mi-danger' : ''), type: 'button', role: 'menuitem', 'data-hfm-act': d.act }, [ ico, E('span', {}, d.label) ]);
				b.addEventListener('click', function() {
					self._hfmCloseMenu();
					self._hfmMenuAct(d.act, item);
				});
				menu.appendChild(b);
			})(defs[i]);
		}
		this.el.root.appendChild(menu);
		this._hfmMenuEl = menu;
		var x, y;
		if (ev && typeof ev.clientX === 'number' && (ev.clientX || ev.clientY)) { x = ev.clientX; y = ev.clientY; }
		else if (anchor && anchor.getBoundingClientRect) {
			var r = anchor.getBoundingClientRect();
			x = r.left;
			y = r.bottom + 4;
		} else { x = 40; y = 80; }
		var mw = menu.offsetWidth || 180;
		var mh = menu.offsetHeight || 280;
		var maxX = Math.max(8, (window.innerWidth || 360) - mw - 8);
		var maxY = Math.max(8, (window.innerHeight || 640) - mh - 8);
		menu.style.left = Math.max(8, Math.min(x, maxX)) + 'px';
		menu.style.top = Math.max(8, Math.min(y, maxY)) + 'px';
		var off = function(e) {
			if (self._hfmMenuEl && self._hfmMenuEl.contains(e.target)) return;
			self._hfmCloseMenu();
		};
		var offKey = function(e) {
			if (e.key === 'Escape' || e.key === 'Esc') {
				e.preventDefault();
				e.stopPropagation();
				self._hfmCloseMenu();
			}
		};
		this._hfmMenuOff = off;
		this._hfmMenuOffKey = offKey;
		window.setTimeout(function() {
			if (!self._hfmMenuEl) return;
			document.addEventListener('mousedown', off, true);
			document.addEventListener('keydown', offKey, true);
			window.addEventListener('resize', off);
			window.addEventListener('scroll', off, true);
		}, 0);
	},

	_hfmCloseMenu: function() {
		if (this._hfmMenuEl && this._hfmMenuEl.parentNode) this._hfmMenuEl.parentNode.removeChild(this._hfmMenuEl);
		this._hfmMenuEl = null;
		if (this._hfmMenuOff) {
			document.removeEventListener('mousedown', this._hfmMenuOff, true);
			window.removeEventListener('resize', this._hfmMenuOff);
			window.removeEventListener('scroll', this._hfmMenuOff, true);
		}
		if (this._hfmMenuOffKey) document.removeEventListener('keydown', this._hfmMenuOffKey, true);
		this._hfmMenuOff = null;
		this._hfmMenuOffKey = null;
	},

	_hfmMenuAct: function(act, item) {
		var st = this._hfm;
		if (!st || !item) return;
		var sel = this._hfmSelPaths();
		var paths = (sel.indexOf(item.path) >= 0 && sel.length) ? sel : [item.path];
		switch (act) {
			case 'open': this._hfmOpen(item.path); break;
			case 'edit': this._hfmEdit(item.path); break;
			case 'hex': this._hfmHex(item.path, { size: item.size, name: item.name }); break;
			case 'preview': this._hfmPreview(item); break;
			case 'download': this._hfmDownload(item); break;
			case 'extract': this._hfmExtract(item); break;
			case 'pkg': this._hfmPkg(item); break;
			case 'paste-here': this._hfmPasteTo(item.path); break;
			case 'copy': this._hfmClipSet('copy', paths); break;
			case 'cut': this._hfmClipSet('move', paths); break;
			case 'compress': this._hfmCompress(paths); break;
			case 'rename': this._hfmRename(item); break;
			case 'delete': this._hfmDelete(paths); break;
			case 'props': this._hfmProps(item); break;
		}
	},

	/* ---------- 文件管理：视图骨架与事件绑定 ---------- */
	_hfmBuild: function(host) {
		var self = this;
		var el = {};
		this._hfmEl = el;
		this._hfm = { path: null, hist: [], hi: -1, sel: {}, items: [], view: 'list', hidden: false, loading: false, error: null, data: null, listPath: null, lastSel: null, allowSys: false, prefs: null, home: '/', sysPath: false };
		this._hfmClip = null;
		this._hfmNav = null;
		this._hfmTokExp = 0;
		this._hfmTaskId = null;
		this._hfmTaskRefs = null;

		var hero = E('div', { 'class': 'lbx-st-hero lbx-hfm-hero' }, [
			E('span', { 'class': 'lbx-st-hero-ico lbx-hfm-hero-ico', 'aria-hidden': 'true' }),
			E('div', { 'class': 'lbx-st-hero-txt' }, [
				E('div', { 'class': 'lbx-st-hero-title' }, [ '文件管理 ', E('small', {}, 'FILE MANAGER') ]),
				E('div', { 'class': 'lbx-st-hero-sub' }, '直接浏览与管理主机 OpenWrt 上的文件：列表 / 图标视图、文本编辑与十六进制查看、上传下载、图片 / PDF / 音视频预览、复制移动、压缩解压与 .ipk / .apk 软件包安装。系统目录默认只读保护；所有操作均在宿主以 root 权限执行，请谨慎操作。')
			]),
			E('div', { 'class': 'lbx-st-hero-chips' }, [
				E('span', {}, '主机全盘'), E('span', {}, '在线编辑'), E('span', {}, '压缩解压'), E('span', {}, '软件包安装')
			])
		]);
		try { hero.querySelector('.lbx-hfm-hero-ico').innerHTML = hfmHeroSVG(); } catch (e) { /* ignore */ }

		el.hfmCount = E('span', { 'class': 'lbx-st-count lbx-hfm-where', id: 'lbx-hfm-count' }, '/');
		el.hfmReload = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-reload' }, '刷新');
		el.hfmSettingsBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-settings' }, '设置');

		el.hfmSide = E('div', { 'class': 'lbx-hfm-side', id: 'lbx-hfm-side', 'aria-label': '快速访问与磁盘' }, [
			E('div', { 'class': 'lbx-st-loading' }, '正在读取…')
		]);

		el.hfmBack = E('button', { 'class': 'lbx-hfm-ico-btn', type: 'button', id: 'lbx-hfm-back', 'aria-label': '后退', title: '后退' }, hfmIco('back'));
		el.hfmFwd = E('button', { 'class': 'lbx-hfm-ico-btn', type: 'button', id: 'lbx-hfm-fwd', 'aria-label': '前进', title: '前进' }, hfmIco('forward'));
		el.hfmUp = E('button', { 'class': 'lbx-hfm-ico-btn', type: 'button', id: 'lbx-hfm-up', 'aria-label': '上一级', title: '上一级' }, hfmIco('up'));
		el.hfmHome = E('button', { 'class': 'lbx-hfm-ico-btn', type: 'button', id: 'lbx-hfm-home', 'aria-label': '主目录', title: '主目录' }, hfmIco('home'));
		el.hfmPath = E('input', { 'class': 'lbx-input lbx-hfm-path', id: 'lbx-hfm-path', type: 'text', spellcheck: 'false', autocomplete: 'off', placeholder: '输入绝对路径，例如 /etc/config', 'aria-label': '当前路径' });
		el.hfmGo = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-primary lbx-hfm-go', type: 'button', id: 'lbx-hfm-go' }, '前往');
		var bar = E('div', { 'class': 'lbx-hfm-bar' }, [ el.hfmBack, el.hfmFwd, el.hfmUp, el.hfmHome, el.hfmPath, el.hfmGo ]);

		el.hfmCrumbs = E('div', { 'class': 'lbx-hfm-crumbs', id: 'lbx-hfm-crumbs', 'aria-label': '路径面包屑' });
		el.hfmNewDir = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-newdir' }, '新建文件夹');
		el.hfmNewFile = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-newfile' }, '新建文件');
		el.hfmUploadBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-upload' }, '上传');
		el.hfmPaste = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-paste' }, '粘贴');
		el.hfmClip = E('span', { 'class': 'lbx-hfm-clip', id: 'lbx-hfm-clip', hidden: '' });
		el.hfmView = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-view' }, '图标视图');
		el.hfmHidden = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-hidden', 'aria-pressed': 'false' }, '隐藏文件：隐藏');
		var tools = E('div', { 'class': 'lbx-hfm-tools' }, [ el.hfmNewDir, el.hfmNewFile, el.hfmUploadBtn, el.hfmPaste, el.hfmClip, el.hfmView, el.hfmHidden ]);
		var crumbRow = E('div', { 'class': 'lbx-hfm-crumbrow' }, [ el.hfmCrumbs, tools ]);

		el.hfmWarn = E('div', { 'class': 'lbx-hfm-warn', id: 'lbx-hfm-warn', hidden: '' }, '当前位于受保护的系统目录：重命名 / 删除 / 移动 / 改权限 / 上传等写操作默认会被拒绝。如确需修改，请在右上角「设置」中开启「允许操作系统目录」。');

		el.hfmUpName = E('span', { 'class': 'lbx-hfm-upname', id: 'lbx-hfm-upname' }, '');
		el.hfmUpPct = E('span', { 'class': 'lbx-hfm-uppct', id: 'lbx-hfm-uppct' }, '0%');
		el.hfmUpBar = E('i', { id: 'lbx-hfm-upbar', style: 'width:0%' });
		el.hfmUpProg = E('div', { 'class': 'lbx-hfm-up', id: 'lbx-hfm-upprog', hidden: '' }, [ el.hfmUpName, el.hfmUpPct, E('div', { 'class': 'lbx-hfm-upbar' }, [ el.hfmUpBar ]) ]);

		el.hfmSelInfo = E('span', { 'class': 'lbx-hfm-selinfo', id: 'lbx-hfm-selinfo' }, '');
		el.hfmEditBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-editbtn', hidden: '' }, '编辑');
		el.hfmCopy = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-copy' }, '复制');
		el.hfmCut = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-cut' }, '剪切');
		el.hfmCompress = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-compress' }, '压缩');
		el.hfmPropsBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-props', hidden: '' }, '属性');
		el.hfmDelete = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-danger-ghost', type: 'button', id: 'lbx-hfm-delete' }, '删除');
		el.hfmClear = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-hfm-clear' }, '取消选择');
		el.hfmSelBar = E('div', { 'class': 'lbx-hfm-selbar', id: 'lbx-hfm-selbar', hidden: '' }, [ el.hfmSelInfo, E('span', { 'class': 'lbx-hfm-selacts' }, [ el.hfmEditBtn, el.hfmCopy, el.hfmCut, el.hfmCompress, el.hfmPropsBtn, el.hfmDelete, el.hfmClear ]) ]);

		el.hfmInfo = E('div', { 'class': 'lbx-hfm-info', id: 'lbx-hfm-info' }, '');
		el.hfmList = E('div', { 'class': 'lbx-hfm-list', id: 'lbx-hfm-list' }, [ E('div', { 'class': 'lbx-st-loading' }, '正在读取文件管理数据…') ]);
		el.hfmFile = E('input', { type: 'file', id: 'lbx-hfm-file', multiple: 'multiple', hidden: '' });
		el.hfmStatus = E('div', { 'class': 'lbx-hfm-status' }, [ el.hfmSelBar, el.hfmInfo ]);
		el.hfmContent = E('div', { 'class': 'lbx-hfm-content' }, [ bar, crumbRow, el.hfmWarn, el.hfmUpProg, el.hfmStatus, el.hfmList, el.hfmFile ]);
		el.hfmMain = E('div', { 'class': 'lbx-hfm-main' }, [ el.hfmSide, el.hfmContent ]);

		var card = E('div', { 'class': 'lbx-card lbx-st-card lbx-hfm-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-st-card-title' }, [ '文件浏览 ', el.hfmCount ]),
					E('div', { 'class': 'lbx-st-card-sub' }, '左侧选择快速位置或磁盘，右侧浏览目录：单击选中，双击打开（文本进入编辑器，图片 / PDF / 音视频直接预览，压缩包与软件包先确认），选中后可复制、剪切、压缩或删除，也可点行尾 ⋯ 或右键打开完整菜单。支持拖拽文件到列表上传。')
				]),
				E('div', { 'class': 'lbx-st-acts' }, [ el.hfmReload, el.hfmSettingsBtn ])
			]),
			el.hfmMain
		]);
		host.appendChild(hero);
		host.appendChild(card);

		/* 顶部按钮 */
		el.hfmReload.addEventListener('click', function() { self._hfmLoadNav(true); });
		el.hfmSettingsBtn.addEventListener('click', function() { self._hfmSettings(); });
		el.hfmBack.addEventListener('click', function() { self._hfmBack(); });
		el.hfmFwd.addEventListener('click', function() { self._hfmFwd(); });
		el.hfmUp.addEventListener('click', function() { self._hfmUpDir(); });
		el.hfmHome.addEventListener('click', function() { self._hfmHomeDir(); });
		el.hfmGo.addEventListener('click', function() { self._hfmGo(el.hfmPath.value); });
		el.hfmPath.addEventListener('keydown', function(ev) {
			if (ev.key === 'Enter') { ev.preventDefault(); self._hfmGo(el.hfmPath.value); }
		});
		el.hfmCrumbs.addEventListener('click', function(ev) {
			var b = ev.target && ev.target.closest ? ev.target.closest('[data-hfm-path]') : null;
			if (b) self._hfmGo(b.getAttribute('data-hfm-path'));
		});
		el.hfmSide.addEventListener('click', function(ev) {
			var b = ev.target && ev.target.closest ? ev.target.closest('[data-hfm-path]') : null;
			if (b) self._hfmGo(b.getAttribute('data-hfm-path'));
		});
		el.hfmNewDir.addEventListener('click', function() { self._hfmNewDir(); });
		el.hfmNewFile.addEventListener('click', function() { self._hfmNewFile(); });
		el.hfmUploadBtn.addEventListener('click', function() { el.hfmFile.value = ''; el.hfmFile.click(); });
		el.hfmFile.addEventListener('change', function() {
			var files = Array.prototype.slice.call(el.hfmFile.files || []);
			el.hfmFile.value = '';
			if (files.length) self._hfmUploadFiles(files);
		});
		el.hfmPaste.addEventListener('click', function() { self._hfmPaste(); });
		el.hfmView.addEventListener('click', function() { self._hfmToggleView(); });
		el.hfmHidden.addEventListener('click', function() { self._hfmToggleHidden(); });

		/* 选中操作条 */
		el.hfmEditBtn.addEventListener('click', function() {
			var sel = self._hfmSelPaths();
			if (sel.length === 1) self._hfmEdit(sel[0]);
		});
		el.hfmCopy.addEventListener('click', function() { self._hfmClipSet('copy', self._hfmSelPaths()); });
		el.hfmCut.addEventListener('click', function() { self._hfmClipSet('move', self._hfmSelPaths()); });
		el.hfmCompress.addEventListener('click', function() { self._hfmCompress(self._hfmSelPaths()); });
		el.hfmPropsBtn.addEventListener('click', function() {
			var sel = self._hfmSelPaths();
			if (sel.length === 1) self._hfmProps(self._hfmFind(sel[0]));
		});
		el.hfmDelete.addEventListener('click', function() { self._hfmDelete(self._hfmSelPaths()); });
		el.hfmClear.addEventListener('click', function() { self._hfmSelAll(false); });

		/* 列表事件（事件委托） */
		el.hfmList.addEventListener('click', function(ev) {
			var t = ev.target;
			if (!t || !t.closest) return;
			if (t.closest('[data-hfm-retry]')) { self._hfmLoadNav(self._hfmNav ? true : false); return; }
			var more = t.closest('[data-hfm-more]');
			if (more) {
				ev.preventDefault();
				ev.stopPropagation();
				self._hfmOpenMenu(more.getAttribute('data-hfm-more'), more, null);
				return;
			}
			var row = t.closest('[data-hfm-row]');
			if (!row) return;
			var p = row.getAttribute('data-hfm-row');
			if (t.closest('[data-hfm-ck]')) {
				var ckEl = t.closest('[data-hfm-ck]');
				self._hfmSelSet(p, !!ckEl.checked);
				return;
			}
			if (ev.ctrlKey || ev.metaKey) self._hfmSelSet(p, !self._hfm.sel[p]);
			else if (ev.shiftKey) self._hfmSelRange(p);
			else {
				self._hfm.sel = {};
				self._hfm.sel[p] = true;
				self._hfm.lastSel = p;
				self._hfmSyncSelUI();
			}
		});
		el.hfmList.addEventListener('dblclick', function(ev) {
			var t = ev.target;
			if (!t || !t.closest) return;
			if (t.closest('[data-hfm-ck]') || t.closest('[data-hfm-more]')) return;
			var row = t.closest('[data-hfm-row]');
			if (row) self._hfmOpen(row.getAttribute('data-hfm-row'));
		});
		el.hfmList.addEventListener('contextmenu', function(ev) {
			var t = ev.target;
			var row = t && t.closest ? t.closest('[data-hfm-row]') : null;
			if (!row) return;
			ev.preventDefault();
			self._hfmOpenMenu(row.getAttribute('data-hfm-row'), row, ev);
		});
		el.hfmList.addEventListener('keydown', function(ev) {
			var t = ev.target;
			var row = t && t.closest ? t.closest('[data-hfm-row]') : null;
			if (!row) return;
			if (ev.key === 'Enter') { ev.preventDefault(); self._hfmOpen(row.getAttribute('data-hfm-row')); }
			else if (ev.key === 'Delete') { ev.preventDefault(); self._hfmDelete(self._hfmSelPaths()); }
			else if (ev.key === 'F2') { ev.preventDefault(); self._hfmRename(self._hfmFind(row.getAttribute('data-hfm-row'))); }
		});

		/* 拖拽上传（拖到内容区） */
		el.hfmContent.addEventListener('dragover', function(ev) {
			if (!ev.dataTransfer) return;
			var types = ev.dataTransfer.types || [];
			var hasFile = false;
			for (var i = 0; i < types.length; i++) if (types[i] === 'Files') hasFile = true;
			if (!hasFile) return;
			ev.preventDefault();
			if (ev.dataTransfer.dropEffect) ev.dataTransfer.dropEffect = 'copy';
			el.hfmContent.classList.add('lbx-hfm-drag');
		});
		el.hfmContent.addEventListener('dragleave', function(ev) {
			if (ev.relatedTarget && el.hfmContent.contains(ev.relatedTarget)) return;
			el.hfmContent.classList.remove('lbx-hfm-drag');
		});
		el.hfmContent.addEventListener('drop', function(ev) {
			el.hfmContent.classList.remove('lbx-hfm-drag');
			if (!ev.dataTransfer || !ev.dataTransfer.files || !ev.dataTransfer.files.length) return;
			ev.preventDefault();
			self._hfmUploadFiles(Array.prototype.slice.call(ev.dataTransfer.files));
		});
	},

	_jbStopPoll: function() {
		this._jbSeq = (this._jbSeq || 0) + 1;
		this._jbLoading = false;
		this._jbAgain = false;
	},

	_jbEnsure: function() {
		var host = (this.el && this.el.tabJb) || document.getElementById('lbx-tab-jobs');
		if (!host) return;
		if (!this._jbMounted) {
			this._jbBuild(host);
			this._jbMounted = true;
		}
		if (!this._jbData) this._jbRefresh();
	},

	_jbSetBusy: function(busy) {
		var el = this._jbEl;
		if (!el || !el.refreshBtn) return;
		el.refreshBtn.disabled = !!busy;
		setText(el.refreshBtn, busy ? '刷新中…' : '刷新');
	},

	_jbRefresh: function() {
		var self = this;
		if (this._jbLoading) { this._jbAgain = true; return; }
		this._jbLoading = true;
		var seq = ++this._jbSeq;
		this._jbSetBusy(true);
		this._jbAjax('action=list').then(function(j) {
			if (seq !== self._jbSeq) { self._jbLoading = false; self._jbAgain = false; return; }
			self._jbLoading = false;
			self._jbSetBusy(false);
			if (!j || !j.ok) {
				var msg = (j && j.error) || '未知错误';
				if (self.tab === 'jobs') self.toast('定时任务加载失败：' + msg, 'err', 5200);
				if (!self._jbData) self._jbData = { ok: false, error: msg, jobs: [], subsystems: [] };
				self._jbRender();
				if (self._jbAgain) { self._jbAgain = false; self._jbRefresh(); }
				return;
			}
			self._jbData = j;
			self._jbRender();
			if (self._jbAgain) { self._jbAgain = false; self._jbRefresh(); }
		});
	},

	_jbBuild: function(host) {
		var self = this;
		var el = {};
		this._jbEl = el;
		this._jbData = null;
		this._jbLoading = false;
		this._jbAgain = false;
		this._jbSeq = 0;
		this._jbRunning = {};

		var hero = E('div', { 'class': 'lbx-st-hero lbx-jb-hero' }, [
			E('span', { 'class': 'lbx-st-hero-ico lbx-jb-hero-ico', 'aria-hidden': 'true' }),
			E('div', { 'class': 'lbx-st-hero-txt' }, [
				E('div', { 'class': 'lbx-st-hero-title' }, [ '定时任务 ', E('small', {}, 'SCHEDULED TASKS') ]),
				E('div', { 'class': 'lbx-st-hero-sub' }, '按每天 / 每周 / 每月 / 固定间隔 / 开机后触发：启动、停止或重启子系统，自动备份子系统并清理旧备份，清理包管理器缓存与沙箱缓存，也可以在宿主或子系统内执行自定义命令。由系统 cron 每分钟检查到期任务。')
			]),
			E('div', { 'class': 'lbx-st-hero-chips' }, [
				E('span', {}, '周期调度'),
				E('span', {}, '自动备份'),
				E('span', {}, '缓存清理'),
				E('span', {}, '开机触发')
			])
		]);
		try { hero.querySelector('.lbx-jb-hero-ico').innerHTML = jbHeroSVG(); } catch (e) { /* ignore */ }

		el.jbCount = E('span', { 'class': 'lbx-st-count', id: 'lbx-jb-count' }, '0');
		el.jbWarn = E('div', { 'class': 'lbx-jb-warn', id: 'lbx-jb-warn', hidden: '' });
		el.jbList = E('div', { 'class': 'lbx-jb-list', id: 'lbx-jb-list' }, [
			E('div', { 'class': 'lbx-st-loading' }, '正在读取定时任务…')
		]);
		el.refreshBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', id: 'lbx-jb-refresh' }, '刷新');
		var addBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-primary', type: 'button', id: 'lbx-jb-add' }, '新建任务');
		var listCard = E('div', { 'class': 'lbx-card lbx-st-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-st-card-title' }, [ '任务列表 ', el.jbCount ]),
					E('div', { 'class': 'lbx-st-card-sub' }, '按计划自动执行；可随时「立即运行」测试或查看运行日志。备份、清理等耗时动作在后台执行，完成后自动记录结果。')
				]),
				E('div', { 'class': 'lbx-st-acts' }, [ el.refreshBtn, addBtn ])
			]),
			el.jbWarn,
			el.jbList
		]);

		var tips = E('div', { 'class': 'lbx-card lbx-st-card lbx-jb-tips' }, [
			E('div', { 'class': 'lbx-st-card-title' }, '运行说明'),
			E('div', { 'class': 'lbx-jb-tip' }, [ E('b', {}, '调度方式'), '系统 cron 每分钟调用一次调度检查，到期即执行；设备关机或长时间未运行而错过的计划（超过 1 小时）会跳过并自动重排，不会在开机瞬间集中触发多个任务。' ]),
			E('div', { 'class': 'lbx-jb-tip' }, [ E('b', {}, '开机后触发'), '系统启动约 1 分钟后执行一次，适合开机后自动启动某个子系统或延迟清理。' ]),
			E('div', { 'class': 'lbx-jb-tip' }, [ E('b', {}, '备份'), '仅备份正在运行的子系统（与页面「立即备份」一致）；「成功后保留最近 N 份」仅清理该子系统的旧备份，0 表示不清理。' ]),
			E('div', { 'class': 'lbx-jb-tip' }, [ E('b', {}, '自定义命令'), '在宿主（OpenWrt）或指定子系统内以 root 身份经 /bin/sh 执行单行命令；运行日志保留最近约 16KB 输出。' ]),
			E('div', { 'class': 'lbx-jb-tip' }, [ E('b', {}, '子系统删除'), '删除子系统时，指向它的任务会自动停用（配置与日志保留），可编辑改绑其它子系统后重新启用。' ])
		]);

		host.appendChild(hero);
		host.appendChild(listCard);
		host.appendChild(tips);

		el.refreshBtn.addEventListener('click', function() { self._jbRefresh(); });
		addBtn.addEventListener('click', function() { self._jbEdit(null); });
		el.jbList.addEventListener('click', function(ev) {
			var t = ev.target;
			if (!t || !t.closest) return;
			var btn = t.closest('[data-jb-act]');
			if (!btn || btn.disabled) return;
			ev.preventDefault();
			self._jbAct(btn.getAttribute('data-jb-act'), btn.getAttribute('data-jb-id'));
		});
	},

	_jbRender: function() {
		var j = this._jbData || {};
		var el = this._jbEl;
		if (!el) return;
		var jobs = j.jobs || [];
		setText(el.jbCount, String(jobs.length));
		var warn = '';
		if (j.ok && j.cron_running === false) warn = '系统 cron 服务（crond）未运行，定时任务不会被自动触发。请检查系统计划任务或执行 /etc/init.d/cron start。';
		else if (j.ok && j.cron_running && j.cron_block === false && jobs.length) {
			var anyOn = false;
			for (var i = 0; i < jobs.length; i++) { if (jobs[i].enabled) anyOn = true; }
			if (anyOn) warn = '已启用的任务尚未写入系统 crontab（/etc/crontabs/root），可点击「刷新」或执行 linuxbox job apply 重新同步。';
		}
		if (warn) { el.jbWarn.hidden = false; setText(el.jbWarn, '注意：' + warn); } else el.jbWarn.hidden = true;
		this._jbRenderList(j);
	},

	_jbRenderList: function(j) {
		var box = this._jbEl && this._jbEl.jbList;
		if (!box) return;
		box.innerHTML = '';
		if (!j.ok) {
			box.appendChild(E('div', { 'class': 'lbx-st-empty' }, [
				E('b', {}, '无法获取定时任务列表'),
				E('span', {}, j.error || '请确认已重新安装 LinuxBox 与 lbx-jobs CGI')
			]));
			return;
		}
		var jobs = j.jobs || [];
		if (!jobs.length) {
			box.appendChild(E('div', { 'class': 'lbx-st-empty' }, [
				E('b', {}, '还没有定时任务'),
				E('span', {}, '点击右上角「新建任务」，例如：每天 03:30 自动备份子系统并保留最近 3 份；每周一 04:00 清理包管理器缓存；开机后自动启动子系统。')
			]));
			return;
		}
		var self = this;
		jobs.forEach(function(t) {
			var running = !!t.running || !!(self._jbRunning && self._jbRunning[t.id]);
			var badges = [];
			if (running) badges.push(E('span', { 'class': 'lbx-jb-badge lbx-jb-badge-run' }, [ E('i', { 'class': 'lbx-jb-pulse', 'aria-hidden': 'true' }), '运行中' ]));
			else if (t.enabled) badges.push(E('span', { 'class': 'lbx-jb-badge lbx-jb-badge-on' }, '已启用'));
			else badges.push(E('span', { 'class': 'lbx-jb-badge lbx-jb-badge-off' }, '已停用'));

			var lastParts;
			if (Number(t.last_run || 0) > 0) {
				lastParts = [
					E('span', { 'class': 'lbx-jb-res ' + (t.last_ok ? 'lbx-jb-res-ok' : 'lbx-jb-res-err') }, (t.last_ok ? '成功' : '失败')),
					E('span', { 'class': 'lbx-jb-time' }, (t.last_time || '') + ' · 耗时 ' + (Number(t.last_dur) || 0) + ' 秒'),
					t.last_msg ? E('div', { 'class': 'lbx-jb-lastmsg' }, String(t.last_msg)) : null
				];
			} else {
				lastParts = [ E('span', { 'class': 'lbx-jb-muted' }, running ? '正在执行…' : '尚未运行') ];
			}
			var nextTxt = t.sched === 'boot' ? '下次：开机后' : ('下次：' + (t.next_time || '—'));

			var runBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-primary', type: 'button', 'data-jb-act': 'run', 'data-jb-id': t.id }, running ? '执行中…' : '立即运行');
			if (running) runBtn.disabled = true;
			var logBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-jb-act': 'log', 'data-jb-id': t.id }, '日志');
			var editBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-jb-act': 'edit', 'data-jb-id': t.id }, '编辑');
			var togBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-jb-act': 'toggle', 'data-jb-id': t.id }, t.enabled ? '停用' : '启用');
			var rmBtn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-danger-ghost', type: 'button', 'data-jb-act': 'rm', 'data-jb-id': t.id }, '删除');

			var lines = [
				E('div', { 'class': 'lbx-jb-line' }, [ E('i', {}, '调度'), E('span', {}, t.sched_text || '') ]),
				E('div', { 'class': 'lbx-jb-line' }, [ E('i', {}, '动作'), E('span', {}, t.action_text || '') ]),
				E('div', { 'class': 'lbx-jb-line lbx-jb-line-last' }, [ E('i', {}, '上次') ].concat(lastParts.filter(function(x) { return !!x; })))
			];
			box.appendChild(E('div', { 'class': 'lbx-jb-item' + (t.enabled ? '' : ' lbx-jb-off') + (running ? ' lbx-jb-run' : ''), 'data-jb-id': t.id }, [
				E('div', { 'class': 'lbx-jb-main' }, [
					E('div', { 'class': 'lbx-jb-top' }, badges.concat([
						E('b', { 'class': 'lbx-jb-name' }, t.name),
						E('code', { 'class': 'lbx-jb-id' }, t.id),
						E('span', { 'class': 'lbx-jb-next' }, nextTxt)
					])),
					E('div', { 'class': 'lbx-jb-lines' }, lines)
				]),
				E('div', { 'class': 'lbx-jb-acts' }, [ runBtn, logBtn, editBtn, togBtn, rmBtn ])
			]));
		});
	},

	_jbAct: function(act, id) {
		var self = this;
		var jobs = (this._jbData && this._jbData.jobs) || [];
		var t = null;
		for (var i = 0; i < jobs.length; i++) { if (jobs[i].id === id) { t = jobs[i]; break; } }
		if (!t) return;
		if (act === 'edit') { this._jbEdit(t); return; }
		if (act === 'log') { this._jbLog(t); return; }
		if (act === 'run') { this._jbRun(t); return; }
		if (act === 'toggle') {
			var to = t.enabled ? '0' : '1';
			this._jbAjax('action=set&id=' + encodeURIComponent(t.id) + '&enabled=' + to, { method: 'POST', body: '' }).then(function(j) {
				if (!j || !j.ok) { self.toast('操作失败：' + ((j && j.error) || '未知错误'), 'err', 5600); return; }
				self.toast(t.enabled ? ('已停用任务「' + t.name + '」') : ('已启用任务「' + t.name + '」'), 'ok', 3600);
				self._jbRefresh();
			});
			return;
		}
		if (act === 'rm') {
			this.modalConfirm('删除定时任务', '将删除任务「' + t.name + '」（' + t.id + '）：不再按计划执行，并清除其运行状态与日志。已创建的备份、已清理的缓存不受影响。', '删除', 'danger', function() {
				self._jbAjax('action=rm&id=' + encodeURIComponent(t.id), { method: 'POST', body: '' }).then(function(j) {
					if (!j || !j.ok) { self.toast('删除失败：' + ((j && j.error) || '未知错误'), 'err', 5600); return; }
					self.toast('已删除任务「' + t.name + '」', 'ok', 3400);
					self._jbRefresh();
				});
			});
		}
	},

	_jbRun: function(t) {
		var self = this;
		if (this._jbRunning && this._jbRunning[t.id]) return;
		this._jbRunning = this._jbRunning || {};
		this._jbRunning[t.id] = true;
		this._jbRender();
		this.toast('正在执行任务「' + t.name + '」…', '', 3200);
		this._jbAjax('action=run&id=' + encodeURIComponent(t.id), { method: 'POST', body: '' }).then(function(j) {
			self._jbRunning[t.id] = false;
			if (!j || j.ok === false) {
				self.toast('执行失败：' + ((j && (j.error || j.msg)) || '未知错误'), 'err', 6500);
				self._jbRefresh();
				return;
			}
			if (j.run_ok) self.toast(j.msg || ('任务「' + t.name + '」已执行完成'), 'ok', 5200);
			else self.toast(j.msg || ('任务「' + t.name + '」执行失败'), 'err', 7000);
			self._jbRefresh();
		});
	},

	_jbLog: function(t) {
		var self = this;
		this._jbAjax('action=log&id=' + encodeURIComponent(t.id)).then(function(j) {
			if (!j || !j.ok) { self.toast('日志加载失败：' + ((j && j.error) || '未知错误'), 'err', 5200); return; }
			var txt = j.log || '';
			var body = [
				E('div', { 'class': 'lbx-jb-logmeta' }, '任务「' + t.name + '」' + (t.last_time ? (' · 上次运行 ' + t.last_time) : '') + ' · 显示最近约 16KB 输出'),
				E('pre', { 'class': 'lbx-jb-log' }, txt || '（暂无运行日志）')
			];
			self.openModal({
				title: '运行日志',
				tone: 'primary',
				body: body,
				okText: '关闭',
				onOpen: function(card) {
					var cancel = card.querySelector('#lbx-modal-cancel');
					if (cancel) cancel.hidden = true;
				}
			});
		});
	},

	_jbEdit: function(t) {
		var self = this;
		var subs = (this._jbData && this._jbData.subsystems) || [];
		var isEdit = !!t;
		var opt = function(val, label) { return E('option', { value: String(val) }, label); };
		var nameIn = E('input', { 'class': 'lbx-input', id: 'lbx-jb-f-name', type: 'text', value: t ? t.name : '', placeholder: '例如：每日备份、清理包缓存', maxlength: '48', spellcheck: 'false', autocomplete: 'off' });

		var schedSel = E('select', { 'class': 'lbx-select', id: 'lbx-jb-f-sched' }, [
			opt('daily', '每天'), opt('weekly', '每周'), opt('monthly', '每月'), opt('interval', '固定间隔'), opt('boot', '开机后')
		]);
		schedSel.value = t ? t.sched : 'daily';

		var hourSel = E('select', { 'class': 'lbx-select lbx-jb-num', id: 'lbx-jb-f-hour' });
		for (var h = 0; h < 24; h++) hourSel.appendChild(opt(h, h < 10 ? ('0' + h) : String(h)));
		hourSel.value = String(t ? (Number(t.hour) || 0) : 3);
		var minSel = E('select', { 'class': 'lbx-select lbx-jb-num', id: 'lbx-jb-f-minute' });
		for (var mi = 0; mi < 60; mi++) minSel.appendChild(opt(mi, mi < 10 ? ('0' + mi) : String(mi)));
		minSel.value = String(t ? (Number(t.minute) || 0) : 30);
		var wdSel = E('select', { 'class': 'lbx-select lbx-jb-num', id: 'lbx-jb-f-weekday' }, [
			opt(1, '周一'), opt(2, '周二'), opt(3, '周三'), opt(4, '周四'), opt(5, '周五'), opt(6, '周六'), opt(0, '周日')
		]);
		wdSel.value = String(t ? (Number(t.weekday) || 0) : 1);
		var daySel = E('select', { 'class': 'lbx-select lbx-jb-num', id: 'lbx-jb-f-day' });
		for (var d = 1; d <= 31; d++) daySel.appendChild(opt(d, String(d)));
		daySel.value = String(t ? (Number(t.day) || 1) : 1);
		var everyIn = E('input', { 'class': 'lbx-input lbx-jb-num', id: 'lbx-jb-f-every', type: 'number', min: '1', max: '168', step: '1', value: (t && t.sched === 'interval') ? String(t.every || 1) : '6' });
		var unitSel = E('select', { 'class': 'lbx-select lbx-jb-num', id: 'lbx-jb-f-unit' }, [ opt('hour', '小时'), opt('minute', '分钟') ]);
		unitSel.value = (t && t.sched === 'interval' && t.unit === 'minute') ? 'minute' : 'hour';

		var wdWrap = E('label', { 'class': 'lbx-jb-iw' }, [ E('span', {}, '星期'), wdSel ]);
		var dayWrap = E('label', { 'class': 'lbx-jb-iw' }, [ E('span', {}, '日期'), daySel ]);
		var hourWrap = E('label', { 'class': 'lbx-jb-iw' }, [ E('span', {}, '时'), hourSel ]);
		var minWrap = E('label', { 'class': 'lbx-jb-iw' }, [ E('span', {}, '分'), minSel ]);
		var everyWrap = E('label', { 'class': 'lbx-jb-iw' }, [ E('span', {}, '每'), everyIn ]);
		var unitWrap = E('label', { 'class': 'lbx-jb-iw' }, [ unitSel ]);
		var schedNote = E('small', { 'class': 'lbx-jb-snote', id: 'lbx-jb-f-snote' }, '');

		var makeSubSel = function(id, withAll) {
			var s = E('select', { 'class': 'lbx-select', id: id });
			if (withAll) s.appendChild(opt('*', '全部子系统'));
			subs.forEach(function(x) {
				s.appendChild(opt(x.id, (x.name || x.id) + '（' + x.id + '）' + (x.running ? ' · 运行中' : (x.installed === false ? ' · 未安装' : ''))));
			});
			if (!subs.length) s.appendChild(opt('', '（暂无子系统，请先安装）'));
			return s;
		};
		var subSel = makeSubSel('lbx-jb-f-sub', false);
		if (t && t.sub && t.sub !== '*') subSel.value = t.sub;
		var subAllSel = makeSubSel('lbx-jb-f-suball', true);
		if (t && t.sub) subAllSel.value = t.sub; else subAllSel.value = '*';
		var whereSel = E('select', { 'class': 'lbx-select', id: 'lbx-jb-f-where' }, [ opt('host', '宿主（OpenWrt）'), opt('sub', '指定子系统') ]);
		whereSel.value = (t && t.where === 'sub') ? 'sub' : 'host';
		var execSubSel = makeSubSel('lbx-jb-f-execsub', false);
		if (t && t.sub && t.sub !== '*') execSubSel.value = t.sub;

		var actSel = E('select', { 'class': 'lbx-select', id: 'lbx-jb-f-act' }, [
			opt('backup', '备份子系统'),
			opt('start', '启动子系统'),
			opt('stop', '停止子系统'),
			opt('restart', '重启子系统'),
			opt('clean-backups-keep', '清理旧备份（保留最近 N 份）'),
			opt('clean-backups-older', '清理过期备份（N 天前）'),
			opt('clean-caches', '清理包管理器缓存'),
			opt('clean-sandbox-cache', '清理沙箱基础环境缓存'),
			opt('clean-sandbox-logs', '清理已结束沙箱日志'),
			opt('exec', '执行自定义命令')
		]);
		actSel.value = t ? t.action : 'backup';

		var keepIn = E('input', { 'class': 'lbx-input lbx-jb-num', id: 'lbx-jb-f-keep', type: 'number', min: '0', max: '999', step: '1', value: (t && t.action === 'backup') ? String(t.arg || 0) : '0' });
		var nInit = '3', nMin = '0', nMax = '999';
		if (t && t.action === 'clean-backups-older') { nInit = String(t.arg || 30); nMin = '1'; nMax = '3650'; }
		else if (t && t.action === 'clean-backups-keep') { nInit = String(t.arg || 0); }
		var nIn = E('input', { 'class': 'lbx-input lbx-jb-num', id: 'lbx-jb-f-n', type: 'number', min: nMin, max: nMax, step: '1', value: nInit });
		var nLabel = E('span', {}, '保留份数');
		var execCmdIn = E('textarea', { 'class': 'lbx-input lbx-jb-cmd', id: 'lbx-jb-f-cmd', rows: '2', spellcheck: 'false', placeholder: '例如：uptime  或  apt-get update && apt-get -y upgrade' });
		execCmdIn.value = (t && t.action === 'exec') ? String(t.arg || '') : '';
		var enabledCb = E('input', { type: 'checkbox', id: 'lbx-jb-f-enabled' });
		enabledCb.checked = !t || !!t.enabled;

		var pSub = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'sub' }, [ E('label', { 'for': 'lbx-jb-f-sub' }, '目标子系统'), subSel, E('small', {}, '启动 / 停止 / 重启 / 备份都作用于该子系统；备份要求子系统处于运行中') ]);
		var pKeep = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'keep' }, [ E('label', { 'for': 'lbx-jb-f-keep' }, '备份成功后保留最近 N 份（0 = 不清理）'), keepIn, E('small', {}, '填 3 表示备份完成后仅保留该子系统最新的 3 份备份（含手动备份）；备份失败时不会清理') ]);
		var pSubAll = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'suball' }, [ E('label', { 'for': 'lbx-jb-f-suball' }, '适用子系统'), subAllSel, E('small', {}, '选择「全部子系统」会处理所有子系统的备份或缓存') ]);
		var pN = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'n' }, [ E('label', { 'for': 'lbx-jb-f-n' }, [ nLabel ]), nIn ]);
		var pWhere = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'where' }, [ E('label', { 'for': 'lbx-jb-f-where' }, '执行位置'), whereSel ]);
		var pExecSub = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'execsub' }, [ E('label', { 'for': 'lbx-jb-f-execsub' }, '目标子系统'), execSubSel ]);
		var pCmd = E('div', { 'class': 'lbx-jb-prow lbx-st-field', 'data-param': 'cmd' }, [ E('label', { 'for': 'lbx-jb-f-cmd' }, '命令内容'), execCmdIn, E('small', {}, '单行 shell 命令，最多 512 字节；以 root 权限执行，请确认命令来源可靠') ]);
		var actNote = E('small', { 'class': 'lbx-jb-snote', id: 'lbx-jb-f-anote' }, '');

		var syncSched = function() {
			var v = schedSel.value;
			var timed = (v === 'daily' || v === 'weekly' || v === 'monthly');
			wdWrap.hidden = v !== 'weekly';
			dayWrap.hidden = v !== 'monthly';
			hourWrap.hidden = !timed;
			minWrap.hidden = !timed;
			everyWrap.hidden = v !== 'interval';
			unitWrap.hidden = v !== 'interval';
			everyIn.max = (unitSel.value === 'minute') ? '1440' : '168';
			if (v === 'boot') schedNote.textContent = '系统启动约 1 分钟后触发一次，适合开机后自动启动子系统等场景。';
			else if (v === 'interval') schedNote.textContent = '按固定间隔循环执行，首次执行在启用或保存任务的该间隔之后。';
			else schedNote.textContent = '按设备本地时间触发，系统每分钟检查一次是否到期。';
		};
		var syncAct = function() {
			var a = actSel.value;
			pSub.hidden = !(a === 'start' || a === 'stop' || a === 'restart' || a === 'backup');
			pKeep.hidden = a !== 'backup';
			pSubAll.hidden = !(a === 'clean-backups-keep' || a === 'clean-backups-older' || a === 'clean-caches');
			pN.hidden = !(a === 'clean-backups-keep' || a === 'clean-backups-older');
			pWhere.hidden = a !== 'exec';
			pExecSub.hidden = !(a === 'exec' && whereSel.value === 'sub');
			pCmd.hidden = a !== 'exec';
			if (a === 'clean-backups-keep') {
				nLabel.textContent = '保留最新几份备份'; nIn.min = '0'; nIn.max = '999';
				if (nIn.value === '30' || nIn.value === '') nIn.value = '3';
				actNote.textContent = '按备份修改时间从新到旧保留 N 份，其余旧备份会被删除（无法恢复）。';
			} else if (a === 'clean-backups-older') {
				nLabel.textContent = '删除多少天前的备份'; nIn.min = '1'; nIn.max = '3650';
				if (nIn.value === '3' || nIn.value === '') nIn.value = '30';
				actNote.textContent = '删除修改时间早于 N 天前的所有备份（无法恢复）。';
			} else if (a === 'backup') actNote.textContent = '对正在运行的子系统 rootfs 打包生成 tar.gz 备份（与页面「立即备份」相同）。';
			else if (a === 'start' || a === 'stop' || a === 'restart') actNote.textContent = '对所选子系统执行一次「' + (a === 'start' ? '启动' : (a === 'stop' ? '停止' : '重启')) + '」操作。';
			else if (a === 'clean-caches') actNote.textContent = '清理 apt / apk / dnf / pacman / zypper / xbps 等包管理器缓存，下次安装软件时重新下载索引。';
			else if (a === 'clean-sandbox-cache') actNote.textContent = '删除沙箱 Alpine 基础环境缓存，下次运行沙箱时重新下载。';
			else if (a === 'clean-sandbox-logs') actNote.textContent = '删除已结束沙箱的运行日志（运行中的日志保留）。';
			else if (a === 'exec') actNote.textContent = whereSel.value === 'sub' ? '在所选子系统内以 root 身份执行命令（子系统需处于运行中）。' : '在 OpenWrt 宿主机上以 root 身份执行命令。';
		};
		schedSel.addEventListener('change', syncSched);
		unitSel.addEventListener('change', syncSched);
		actSel.addEventListener('change', syncAct);
		whereSel.addEventListener('change', syncAct);
		syncSched();
		syncAct();

		var collect = function() {
			var sched = schedSel.value, act = actSel.value;
			var timed = (sched === 'daily' || sched === 'weekly' || sched === 'monthly');
			var sub = '', arg = '', where = 'host';
			if (act === 'start' || act === 'stop' || act === 'restart' || act === 'backup') sub = subSel.value || '';
			if (act === 'clean-backups-keep' || act === 'clean-backups-older' || act === 'clean-caches') sub = subAllSel.value || '*';
			if (act === 'backup') arg = String(parseInt(keepIn.value, 10) || 0);
			if (act === 'clean-backups-keep' || act === 'clean-backups-older') arg = String(parseInt(nIn.value, 10) || 0);
			if (act === 'exec') {
				where = whereSel.value === 'sub' ? 'sub' : 'host';
				if (where === 'sub') sub = execSubSel.value || '';
				arg = String(execCmdIn.value || '').replace(/\r/g, '').trim();
			}
			return {
				name: String(nameIn.value || '').trim(), sched: sched,
				hour: timed ? hourSel.value : '0', minute: timed ? minSel.value : '0',
				weekday: sched === 'weekly' ? wdSel.value : '1', day: sched === 'monthly' ? daySel.value : '1',
				every: sched === 'interval' ? String(parseInt(everyIn.value, 10) || 1) : '1', unit: sched === 'interval' ? unitSel.value : 'hour',
				jobact: act, sub: sub, arg: arg, where: where, enabled: enabledCb.checked ? '1' : '0'
			};
		};

		var body = [
			E('div', { 'class': 'lbx-st-form' }, [
				E('div', { 'class': 'lbx-st-field' }, [ E('label', { 'for': 'lbx-jb-f-name' }, '任务名称'), nameIn ]),
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { 'for': 'lbx-jb-f-sched' }, '何时执行'), schedSel,
					E('div', { 'class': 'lbx-jb-srow' }, [ wdWrap, dayWrap, hourWrap, minWrap, everyWrap, unitWrap ]),
					schedNote
				]),
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { 'for': 'lbx-jb-f-act' }, '执行什么'), actSel,
					actNote
				]),
				pSub, pKeep, pSubAll, pN, pWhere, pExecSub, pCmd,
				E('div', { 'class': 'lbx-st-field' }, [
					E('label', { 'class': 'lbx-st-check lbx-st-check-all' }, [ enabledCb, E('span', {}, '启用该任务（取消勾选则仅保存、不自动执行）') ])
				])
			])
		];

		this.openModal({
			title: isEdit ? '编辑定时任务' : '新建定时任务',
			tone: 'primary',
			body: body,
			okText: isEdit ? '保存' : '创建',
			onOpen: function(card, close) {
				var ok = card.querySelector('#lbx-modal-ok');
				if (ok) {
					/* 接管确认按钮：校验失败时保持弹窗打开，不丢失已填内容 */
					var nb = ok.cloneNode(true);
					ok.parentNode.replaceChild(nb, ok);
					nb.addEventListener('click', function() {
						if (nb.disabled) return;
						var v = collect();
						if (!v.name) { self.toast('请输入任务名称', 'warn', 3000); try { nameIn.focus(); } catch (e) { /* ignore */ } return; }
						if (v.sched === 'interval') {
							var ev = parseInt(v.every, 10);
							var mx = v.unit === 'minute' ? 1440 : 168;
							if (isNaN(ev) || ev < 1 || ev > mx) { self.toast('间隔范围：分钟 1-1440，小时 1-168', 'warn', 3400); return; }
						}
						if (v.jobact === 'backup' || v.jobact === 'clean-backups-keep' || v.jobact === 'clean-backups-older') {
							var n = parseInt(v.arg, 10);
							var bad = isNaN(n) || n < 0 || (v.jobact === 'backup' && n > 999) || (v.jobact === 'clean-backups-keep' && n > 999) || (v.jobact === 'clean-backups-older' && (n < 1 || n > 3650));
							if (bad) {
								self.toast(v.jobact === 'clean-backups-older' ? '天数必须为 1-3650' : '保留份数必须为 0-999', 'warn', 3400);
								return;
							}
						}
						if ((v.jobact === 'start' || v.jobact === 'stop' || v.jobact === 'restart' || v.jobact === 'backup') && !v.sub) { self.toast('请选择目标子系统', 'warn', 3000); return; }
						if (v.jobact === 'exec') {
							if (v.where === 'sub' && !v.sub) { self.toast('请选择执行命令的子系统', 'warn', 3000); return; }
							if (!v.arg) { self.toast('请输入要执行的命令', 'warn', 3000); return; }
							if (/[\r\n]/.test(v.arg)) { self.toast('命令只能为单行（不能包含换行）', 'warn', 3400); return; }
							if (v.arg.length > 512) { self.toast('命令过长（最多 512 字节）', 'warn', 3400); return; }
						}
						var qs = 'action=' + (isEdit ? ('set&id=' + encodeURIComponent(t.id)) : 'add') +
							'&name=' + encodeURIComponent(v.name) + '&sched=' + encodeURIComponent(v.sched) +
							'&hour=' + encodeURIComponent(v.hour) + '&minute=' + encodeURIComponent(v.minute) +
							'&weekday=' + encodeURIComponent(v.weekday) + '&day=' + encodeURIComponent(v.day) +
							'&every=' + encodeURIComponent(v.every) + '&unit=' + encodeURIComponent(v.unit) +
							'&jobact=' + encodeURIComponent(v.jobact) + '&sub=' + encodeURIComponent(v.sub) +
							'&arg=' + encodeURIComponent(v.arg) + '&where=' + encodeURIComponent(v.where) + '&enabled=' + v.enabled;
						close();
						self._jbAjax(qs, { method: 'POST', body: '' }).then(function(j) {
							if (!j || !j.ok) { self.toast((isEdit ? '保存失败：' : '创建失败：') + ((j && j.error) || '未知错误'), 'err', 6200); return; }
							self.toast(isEdit ? '定时任务已更新' : ('已创建定时任务「' + (j.name || v.name) + '」'), 'ok', 3600);
							self._jbRefresh();
						});
					});
				}
				try { window.setTimeout(function() { nameIn.focus(); nameIn.select(); }, 40); } catch (e) { /* ignore */ }
			}
		});
	},

	render: function(data) {
		var cat = data[0] || {}, info = data[1] || {};
		var rtData = data[2] || null;
		/* 切换子系统时复用同一份 catalog / 运行环境数据，避免重复慢查询 */
		this._rtData = rtData;
		/* 多子系统：先解析当前子系统（URL ?lbxsub= 优先，其次 localStorage 记忆） */
		this._subResolve();
		/* load 阶段已拉到的子系统列表（可能为空：超时/失败时由 _syncSubbar 再拉） */
		if (data[3] && data[3].length) { this._subs = data[3]; this._subsLoaded = true; }
		/* 页面级主题 class 尽早挂上，避免蓝条/白底闪现 */
		try { document.documentElement.classList.add('lbx-page'); } catch (e) {}
		if (!cat.ok || !info.ok) {
			var msg = (info.error || cat.error || '无法读取 LinuxBox 状态');
			var rootErr = E('div', { 'class': 'lbx-root', id: 'lbx-root' }, [
				E('style', {}, this.css()),
				E('div', { 'class': 'lbx-card', style: 'padding:28px' }, [
					E('div', { 'class': 'lbx-h2' }, 'LinuxBox 状态读取失败'),
					E('div', { 'class': 'lbx-muted', style: 'margin-top:8px' }, String(msg)),
					E('div', { 'class': 'lbx-muted', style: 'margin-top:8px' },
						'请确认已通过安装包安装 LinuxBox（linuxbox info 是否可用），或查看 /tmp/run/linuxbox/job.log。'),
					E('div', { style: 'margin-top:14px' }, [
						E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-reload' }, '重新加载页面')
					])
				])
			]);
			var selfErr = this;
			var rb0 = rootErr.querySelector('#lbx-reload');
			if (rb0) rb0.addEventListener('click', function() { selfErr._hardReload(); });
			/* 升级/重启后的瞬时读取失败：自动重试最多 3 次；成功渲染后会清零计数 */
			try {
				var nTry = parseInt(sessionStorage.getItem('lbx.errReload') || '0', 10) || 0;
				if (nTry < 3) {
					sessionStorage.setItem('lbx.errReload', String(nTry + 1));
					window.setTimeout(function() {
						var rb = document.getElementById('lbx-reload');
						if (rb && document.getElementById('lbx-root') && /状态读取失败/.test(document.body.innerText || '')) rb.click();
					}, 2500);
				}
			} catch (e) { /* ignore */ }
			return rootErr;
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
			jobDoneSig: (info.job && info.job.done) ? [
				info.job.started_at || '', info.job.os || '', info.job.ver || '',
				info.job.ok ? '1' : '0', info.job.phase || ''
			].join('|') : '',
			jobLogText: '',
			jobLogStick: true,
			focusJobOnShow: false,
			uiKey: '',
			modal: null,
			toastTimer: null,
			pollCount: 0,
			busy: null,
			busyToken: 0,
			refreshSeq: 0,
			appliedSeq: 0,
			inflight: null,
			refreshing: false,
			failCount: 0,
			lastOkAt: (this._fromCache && this._cacheAt) ? this._cacheAt : Date.now(),
			staleShown: false,
			ageTimer: null,
			draftActive: false,
			lastSnapAt: 0,
			lastAnnounce: '',
			lastAnnounceAt: 0,
			lastFocus: null
		};
		var st = this.state;
		try { sessionStorage.removeItem('lbx.errReload'); } catch (e) { /* ignore */ }

		/* 默认选中：已安装系统（若目录内有），否则目录默认 */
		var installed = info.installed;
		var isys = installed ? this.findSystem(info.os.id) : null;
		var iver = isys ? this.findVersion(isys, info.os.ver) : null;
		if (isys && iver) {
			st.sel.os = info.os.id;
			st.sel.ver = info.os.ver;
		} else if (isys) {
			st.sel.os = info.os.id;
			st.sel.ver = this.defVer(isys).ver;
		} else {
			st.sel.os = cat.default.os;
			st.sel.ver = cat.default.ver;
		}

		/* 恢复未提交的草稿选择（同标签页刷新后保留） */
		var draft = this._draftRead();
		if (draft && draft.os) {
			var ds = this.findSystem(draft.os);
			if (ds) {
				var dv = this.findVersion(ds, draft.ver) || this.defVer(ds);
				st.sel.os = ds.id;
				st.sel.ver = dv.ver;
				if (draft.diskDir) st.sel.diskDir = draft.diskDir;
				if (draft.disk) st.sel.disk = draft.disk;
				st.draftActive = true;
			}
		}

		var self = this;
		var el = {};
		this.el = el;

		/* ---------- Hero ---------- */
		el.badgeState = E('span', { 'class': 'lbx-badge', id: 'lbx-badge-state' }, '…');
		el.badgeOs = E('span', { 'class': 'lbx-badge lbx-badge-plain', id: 'lbx-badge-os' }, '');
		el.heroIp = E('div', { 'class': 'lbx-ip' }, '—');
		el.heroSub = E('div', { 'class': 'lbx-ip-sub' }, '');
		el.copyIco = E('span', { 'class': 'lbx-copy-ico', 'aria-hidden': 'true' });
		el.copyTxt = E('span', { id: 'lbx-copy-ssh-txt' }, '复制 SSH 命令');
		el.copySsh = E('button', { 'class': 'lbx-copy', type: 'button', id: 'lbx-copy-ssh', 'aria-label': '复制 SSH 登录命令' }, [
			el.copyIco, el.copyTxt
		]);
		el.termIco = E('span', { 'class': 'lbx-copy-ico', 'aria-hidden': 'true' });
		el.termBtn = E('button', { 'class': 'lbx-copy lbx-term-open', type: 'button', id: 'lbx-open-term', 'aria-label': '打开子系统 SSH 终端' }, [
			el.termIco, E('span', { id: 'lbx-open-term-txt' }, '打开终端')
		]);
		el.advIco = E('span', { 'class': 'lbx-copy-ico', 'aria-hidden': 'true' });
		el.advBtn = E('button', { 'class': 'lbx-copy lbx-adv-open', type: 'button', id: 'lbx-open-adv', 'aria-haspopup': 'dialog', 'aria-controls': 'lbx-advmodal', 'aria-label': '打开高级设置弹窗（root 密码、电源与网络、网络模式、启动自启项、子系统文件与日志）' }, [
			el.advIco, E('span', {}, '高级设置')
		]);
		el.delIco = E('span', { 'class': 'lbx-copy-ico', 'aria-hidden': 'true' });
		el.delTxt = E('span', { id: 'lbx-sub-del-txt' }, '删除子系统');
		el.delBtn = E('button', { 'class': 'lbx-copy lbx-sub-del', type: 'button', id: 'lbx-sub-del', 'aria-label': '删除当前子系统（不可恢复）', title: '删除当前子系统及其 rootfs、数据目录与配置（不可恢复）' }, [
			el.delIco, el.delTxt
		]);
		el.heroInstalled = E('div', { 'class': 'lbx-hero-installed' }, [
			E('div', { 'class': 'lbx-hero-ip-label' }, [
				E('span', { 'class': 'lbx-pulse-dot', 'aria-hidden': 'true' }),
				' 子系统独立 IP'
			]),
			el.heroIp,
			el.heroSub,
			E('div', { 'class': 'lbx-hero-actions' }, [ el.copySsh, el.advBtn, el.termBtn, el.delBtn ])
		]);
		el.heroEmpty = E('div', { 'class': 'lbx-hero-empty' }, [
			E('div', { 'class': 'lbx-hero-empty-title' }, '还没有安装系统'),
			E('div', { 'class': 'lbx-hero-empty-sub' }, '在下方选择一个 Linux 发行版，点击安装即可获得带独立 IP、可 SSH 登录的完整子系统。'),
			E('div', { 'class': 'lbx-hero-chips' }, [
				E('span', {}, '独立网络命名空间'), E('span', {}, '不占用 OpenWrt 端口'),
				E('span', {}, 'apt / apk 生态'), E('span', {}, '约 30 秒～1 分钟装完')
			]),
			E('div', { 'class': 'lbx-hero-actions' }, [
				E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-goto-install' }, '选择系统 ↓')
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
					E('a', { 'class': 'lbx-badge lbx-badge-src', href: SRC_URL, target: '_blank', rel: 'noopener noreferrer', 'aria-label': '打开 LinuxBox 开源代码仓库（新窗口）' }, '开源地址 ↗')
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

		/* ---------- 状态过期提示条 ---------- */
		el.staleText = E('span', { id: 'lbx-stale-text' }, '');
		el.stale = E('div', { 'class': 'lbx-stale', id: 'lbx-stale', role: 'status', 'aria-live': 'polite' }, [
			E('span', { 'class': 'lbx-stale-ico', 'aria-hidden': 'true' }, noteIconSVG(true)),
			el.staleText
		]);
		el.stale.hidden = true;

		/* ---------- 图表卡片 ---------- */
		function makeTile(id, title, ico, bodyHTML, footerHTML) {
			var head = E('div', { 'class': 'lbx-tile-head' });
			var icoEl = E('span', { 'class': 'lbx-tile-ico', 'aria-hidden': 'true' });
			icoEl.innerHTML = iconSVG(ico);
			head.appendChild(icoEl);
			head.appendChild(E('span', { 'class': 'lbx-tile-title' }, title));
			var body = E('div', { 'class': 'lbx-tile-body' });
			body.innerHTML = bodyHTML;
			var foot = E('div', { 'class': 'lbx-tile-foot' });
			foot.innerHTML = footerHTML || '';
			return E('div', { 'class': 'lbx-tile lbx-tile-' + id, id: 'lbx-tile-' + id }, [ head, body, foot ]);
		}

		var diskBody =
			'<div class="lbx-ringbox">' +
				'<div class="lbx-ringwrap">' + ringSVG('disk', '#3ccae0') + '</div>' +
				'<div class="lbx-ringcenter"><b id="lbx-v-disk">--</b><small>已用</small></div>' +
			'</div>' +
			'<div class="lbx-tile-info">' +
				'<div class="lbx-tile-big" id="lbx-disk-free">--</div>' +
				'<div class="lbx-tile-cap">可用空间</div>' +
				'<div class="lbx-minibar"><i id="lbx-disk-bar"></i></div>' +
			'</div>';

		var memBody =
			'<div class="lbx-ringbox">' +
				'<div class="lbx-ringwrap">' + ringSVG('mem', '#5a6570') + '</div>' +
				'<div class="lbx-ringcenter"><b id="lbx-v-mem">--</b><small>占用</small></div>' +
			'</div>' +
			'<div class="lbx-tile-info">' +
				'<div class="lbx-tile-big" id="lbx-mem-avail">--</div>' +
				'<div class="lbx-tile-cap">可用内存</div>' +
				'<div class="lbx-minibar lbx-mem"><i id="lbx-mem-bar"></i></div>' +
			'</div>';

		var cpuBody =
			'<div class="lbx-cpu-wrap">' +
				'<div class="lbx-cpu-top">' +
					'<div class="lbx-cpu-num"><b id="lbx-v-cpu">--</b><small>%</small></div>' +
					'<div class="lbx-cpu-meta"><span>核心</span><b id="lbx-cpu-cores">--</b></div>' +
				'</div>' +
				'<div class="lbx-spark" id="lbx-spark">' +
					'<svg viewBox="0 0 260 64" preserveAspectRatio="none" aria-hidden="true">' +
						'<path class="lbx-spark-grid" d="M0 16 H260 M0 32 H260 M0 48 H260"/>' +
						'<path id="lbx-spark-area" class="lbx-spark-area" d=""/>' +
						'<path id="lbx-spark-line" class="lbx-spark-line" d=""/>' +
					'</svg>' +
				'</div>' +
			'</div>';

		var rootBody =
			'<div class="lbx-ringbox">' +
				'<div class="lbx-ringwrap">' + ringSVG('root', '#e67e22') + '</div>' +
				'<div class="lbx-ringcenter"><b id="lbx-v-root">--</b><small id="lbx-v-root-unit">MB</small></div>' +
			'</div>' +
			'<div class="lbx-tile-info">' +
				'<div class="lbx-tile-big lbx-small" id="lbx-root-os">—</div>' +
				'<div class="lbx-tile-cap" id="lbx-root-cap">系统根文件系统</div>' +
				'<div class="lbx-minibar lbx-root"><i id="lbx-root-bar"></i></div>' +
			'</div>';

		var tiles = E('div', { 'class': 'lbx-tiles' }, [
			makeTile('cpu', 'CPU 实时', 'cpu', cpuBody, '<span id="lbx-cpu-sub">—</span>'),
			makeTile('mem', '内存', 'mem', memBody, '<span id="lbx-mem-sub">—</span>'),
			makeTile('disk', '磁盘空间', 'disk', diskBody, '<span id="lbx-disk-sub">—</span>'),
			makeTile('root', '子系统 rootfs', 'box', rootBody, '<span id="lbx-root-sub">—</span>')
		]);

		/* ---------- 安装 / 切换系统 ---------- */
		el.osGrid = E('div', { 'class': 'lbx-os-grid', id: 'lbx-os-grid' });
		el.archNote = E('div', { 'class': 'lbx-hint', id: 'lbx-arch-note', style: 'display:none;margin-top:8px' });
		el.verRow = E('div', { 'class': 'lbx-ver-row', id: 'lbx-ver-row' });
		el.summary = E('div', { 'class': 'lbx-sel-summary', id: 'lbx-sel-summary' });
		el.note = E('div', { 'class': 'lbx-install-note', id: 'lbx-install-note' });
		el.draftClear = E('button', { 'class': 'lbx-linkbtn', id: 'lbx-draft-clear', type: 'button' }, '清除草稿选择');
		el.draftClear.hidden = true;
		el.pwOpt = E('input', {
			'class': 'lbx-input', id: 'lbx-pw-opt', type: 'password',
			placeholder: '可选：留空则默认与 OpenWrt root 密码相同', autocomplete: 'new-password', maxlength: '64',
			'aria-label': '安装时使用的 root 密码（可选）'
		});
		el.pwOptEye = E('button', {
			'class': 'lbx-eye', type: 'button', 'aria-label': '显示密码', 'aria-pressed': 'false', 'data-tip': '显示密码'
		}, eyeSVG(false));
		/* 安装硬盘（自动识别已存在硬盘，可下拉选择） */
		el.diskSelect = E('select', { 'class': 'lbx-select', id: 'lbx-disk-select', 'aria-label': '安装硬盘' });
		el.diskInfo = E('div', { 'class': 'lbx-disk-info', id: 'lbx-disk-info' });
		el.diskBox = E('div', { 'class': 'lbx-disk-box', id: 'lbx-disk-box' }, [
			E('div', { 'class': 'lbx-label' }, '安装硬盘（自动识别已存在硬盘）'),
			E('div', { 'class': 'lbx-select-wrap' }, [ el.diskSelect, E('span', { 'class': 'lbx-select-arrow', 'aria-hidden': 'true' }, '▾') ]),
			el.diskInfo
		]);
		el.dockInfo = E('div', { 'class': 'lbx-dock-info', id: 'lbx-dock-info' });
		el.btnInstall = E('button', { 'class': 'lbx-btn lbx-btn-primary lbx-btn-lg', type: 'button', id: 'lbx-btn-install' }, '开始安装');
		el.btnCancel = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-lg', type: 'button', id: 'lbx-btn-cancel', style: 'display:none' }, '取消任务');
		el.installCard = E('div', { 'class': 'lbx-card lbx-install-card', id: 'lbx-install-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', {}, [
					E('div', { 'class': 'lbx-h2' }, [
						E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }),
						' 安装 / 切换系统'
					]),
					E('div', { 'class': 'lbx-muted' }, '任选发行版与版本：未安装时全新部署；已安装时切换系统或重装会清空并替换当前 rootfs，独立 IP 保持不变。')
				]),
				el.draftClear
			]),
			E('div', { 'class': 'lbx-label' }, '选择发行版'),
			el.osGrid,
			el.archNote,
			E('div', { 'class': 'lbx-label', style: 'margin-top:16px' }, '选择版本'),
			el.verRow,
			el.diskBox,
			el.summary,
			el.note,
			E('div', { 'class': 'lbx-install-pw' }, [
				E('div', { 'class': 'lbx-label' }, 'root 密码（可选）'),
				E('div', { 'class': 'lbx-pw-wrap' }, [ el.pwOpt, el.pwOptEye ]),
				E('div', { 'class': 'lbx-hint' }, '安装时设置自定义密码；留空则同步 OpenWrt root 密码，安装后也可在下方修改。')
			]),
			E('div', { 'class': 'lbx-install-dock', id: 'lbx-install-dock' }, [
				el.dockInfo,
				E('div', { 'class': 'lbx-install-btns' }, [ el.btnCancel, el.btnInstall ])
			])
		]);

		/* ---------- 任务进度面板 ---------- */
		el.jobBar = E('div', { 'class': 'lbx-job-bar', id: 'lbx-job-bar', role: 'progressbar', 'aria-label': '安装进度', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': '0' }, [
			E('i', { id: 'lbx-job-fill' })
		]);
		el.logEl = E('pre', { 'class': 'lbx-term-log', id: 'lbx-job-log', tabindex: '0', 'aria-label': '安装任务日志' }, '');
		el.logJump = E('button', { 'class': 'lbx-log-jump', id: 'lbx-log-jump', type: 'button' }, '↓ 回到底部');
		el.logJump.hidden = true;
		el.announce = E('span', { 'class': 'lbx-sr', id: 'lbx-job-announce', 'aria-live': 'polite', 'aria-atomic': 'true' }, '');
		el.jobPanel = E('div', { 'class': 'lbx-job', id: 'lbx-job', role: 'region', 'aria-label': '安装任务进度', style: 'display:none' }, [
			E('div', { 'class': 'lbx-job-head' }, [
				E('div', { 'class': 'lbx-job-titlewrap' }, [
					E('span', { 'class': 'lbx-spinner', id: 'lbx-job-spin', 'aria-hidden': 'true' }),
					E('div', {}, [
						E('div', { 'class': 'lbx-job-title', id: 'lbx-job-title' }, '安装任务'),
						E('div', { 'class': 'lbx-job-msg', id: 'lbx-job-msg' }, '')
					])
				]),
				E('div', { 'class': 'lbx-job-pct' }, [ E('b', { id: 'lbx-job-pct' }, '0'), E('small', {}, '%') ])
			]),
			el.jobBar,
			E('div', { 'class': 'lbx-steps', id: 'lbx-job-steps' }, [
				E('div', { 'class': 'lbx-step', 'data-min': '0', 'data-max': '60' }, [ E('i'), '准备与下载' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '60', 'data-max': '68' }, [ E('i'), '解压 rootfs' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '68', 'data-max': '90' }, [ E('i'), '网络与组件' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '90', 'data-max': '99' }, [ E('i'), 'SSH 与密码' ]),
				E('div', { 'class': 'lbx-step', 'data-min': '100', 'data-max': '100' }, [ E('i'), '完成' ])
			]),
			E('div', { 'class': 'lbx-term' }, [
				E('div', { 'class': 'lbx-term-bar' }, [
					E('i', { 'class': 'r', 'aria-hidden': 'true' }), E('i', { 'class': 'y', 'aria-hidden': 'true' }), E('i', { 'class': 'g', 'aria-hidden': 'true' }),
					E('span', {}, '/tmp/run/linuxbox/job.log')
				]),
				E('div', { 'class': 'lbx-term-body' }, [ el.logEl, el.logJump ])
			]),
			E('div', { 'class': 'lbx-job-actions' }, [
				E('button', { 'class': 'lbx-btn lbx-btn-danger-ghost', type: 'button', id: 'lbx-job-cancel' }, '取消安装'),
				E('span', { 'class': 'lbx-hint', id: 'lbx-job-hint' }, '')
			]),
			el.announce
		]);

		/* ---------- root 密码卡 ---------- */
		el.pwInput = E('input', {
			'class': 'lbx-input', id: 'lbx-pw-new', type: 'password',
			placeholder: '输入新的 root 密码（4–64 位）', autocomplete: 'new-password', maxlength: '64',
			'aria-label': '新的 root 密码'
		});
		el.pwEye = E('button', {
			'class': 'lbx-eye', type: 'button', 'aria-label': '显示密码', 'aria-pressed': 'false', 'data-tip': '显示密码'
		}, eyeSVG(false));
		el.pwStrength = E('div', { 'class': 'lbx-strength', id: 'lbx-strength', 'aria-hidden': 'true' }, [
			E('i'), E('i'), E('i'), E('i')
		]);
		el.pwStrengthTxt = E('span', { 'class': 'lbx-hint', id: 'lbx-strength-txt' }, '');
		el.btnPasswd = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-btn-passwd' }, '修改 root 密码');
		el.pwBadge = E('span', { 'class': 'lbx-pill', id: 'lbx-pw-badge' }, '…');

		var pwCard = E('div', { 'class': 'lbx-card', id: 'lbx-pw-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' root 密码' ]),
				el.pwBadge
			]),
			E('div', { 'class': 'lbx-pw-wrap' }, [ el.pwInput, el.pwEye ]),
			E('div', { 'class': 'lbx-strength-row' }, [ el.pwStrength, el.pwStrengthTxt ]),
			E('div', { 'class': 'lbx-row-btns' }, [ el.btnPasswd ]),
			E('div', { 'class': 'lbx-hint' }, '修改后立即生效，无需重启；SSH 命令：ssh root@<IP>')
		]);

		/* ---------- 控制卡 ---------- */
		el.btnStart = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-btn-start' }, '启动');
		el.btnStop = E('button', { 'class': 'lbx-btn', type: 'button', id: 'lbx-btn-stop' }, '停止');
		el.btnRestart = E('button', { 'class': 'lbx-btn', type: 'button', id: 'lbx-btn-restart' }, '重启');
		el.btnRefresh = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-btn-refresh' }, '刷新');
		el.cmdIp = E('b', {}, '—');
		el.cmdIp2 = E('b', {}, '—');

		var ctlCard = E('div', { 'class': 'lbx-card', id: 'lbx-ctl-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' 电源与网络' ])
			]),
			E('div', { 'class': 'lbx-ctl-btns' }, [ el.btnStart, el.btnStop, el.btnRestart, el.btnRefresh ]),
			E('div', { 'class': 'lbx-kv' }, [
				E('div', {}, [ E('span', {}, '子系统 IP'), E('code', { 'class': 'lbx-code' }, [ el.cmdIp ]) ]),
				E('div', {}, [ E('span', {}, 'SSH 命令'), E('code', { 'class': 'lbx-code' }, [ 'ssh root@', el.cmdIp2 ]) ]),
				E('div', {}, [ E('span', {}, '终端入口'), E('code', { 'class': 'lbx-code' }, 'linuxbox shell') ])
			])
		]);

		/* ---------- 网络模式（每子系统独立） ---------- */
		el.netMode = E('select', { 'class': 'lbx-select', id: 'lbx-net-mode', 'aria-label': '网络模式' }, [
			E('option', { value: 'dhcp' }, 'DHCP 自动获取'),
			E('option', { value: 'static' }, '静态 IP'),
			E('option', { value: 'gateway' }, '仅网关模式')
		]);
		el.netIp = E('input', { 'class': 'lbx-input', id: 'lbx-net-ip', type: 'text', spellcheck: 'false', placeholder: '192.168.1.250/24', 'aria-label': '静态 IP 与前缀' });
		el.netGw = E('input', { 'class': 'lbx-input', id: 'lbx-net-gw', type: 'text', spellcheck: 'false', placeholder: '192.168.1.1', 'aria-label': '网关' });
		el.netDns = E('input', { 'class': 'lbx-input', id: 'lbx-net-dns', type: 'text', spellcheck: 'false', placeholder: '192.168.1.1', 'aria-label': 'DNS' });
		el.btnNetSave = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-net-save' }, '保存网络');
		el.netNote = E('span', { 'class': 'lbx-hint', id: 'lbx-net-note' }, '');
		var netCard = E('div', { 'class': 'lbx-card lbx-net-card', id: 'lbx-net-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' 网络模式' ]),
				el.netNote
			]),
			E('div', { 'class': 'lbx-net-grid' }, [
				E('label', { 'class': 'lbx-net-field' }, [ E('span', {}, '获取方式'), el.netMode ]),
				E('label', { 'class': 'lbx-net-field' }, [ E('span', {}, '静态 IP'), el.netIp ]),
				E('label', { 'class': 'lbx-net-field' }, [ E('span', {}, '网关'), el.netGw ]),
				E('label', { 'class': 'lbx-net-field' }, [ E('span', {}, 'DNS'), el.netDns ])
			]),
			E('div', { 'class': 'lbx-net-acts' }, [
				el.btnNetSave,
				E('span', { 'class': 'lbx-hint' }, '静态模式需填 IP/前缀；仅网关模式可由网关与 DNS 自动推导 IP。保存后需重启子系统生效。')
			])
		]);

		/* ---------- 启动自启项（每子系统独立） ---------- */
		el.asList = E('div', { 'class': 'lbx-as-list', id: 'lbx-as-list' }, []);
		el.asCmd = E('input', { 'class': 'lbx-input', id: 'lbx-as-cmd', type: 'text', spellcheck: 'false', placeholder: '/usr/bin/myapp --daemon', 'aria-label': '自启命令' });
		el.asName = E('input', { 'class': 'lbx-input', id: 'lbx-as-name', type: 'text', spellcheck: 'false', placeholder: '名称（可选）', 'aria-label': '自启项名称' });
		el.asNet = E('input', { 'class': 'lbx-input', id: 'lbx-as-net', type: 'text', spellcheck: 'false', placeholder: 'lan,gateway,sshd', 'aria-label': '依赖网络条件' });
		el.asPort = E('input', { 'class': 'lbx-input', id: 'lbx-as-port', type: 'text', spellcheck: 'false', placeholder: '端口，如 8080', 'aria-label': '等待监听的端口' });
		el.asKeep = E('input', { id: 'lbx-as-keep', type: 'checkbox' });
		el.btnAsAdd = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-as-add' }, '添加自启');
		el.btnAsRun = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-as-run' }, '立即执行');
		el.btnAsLog = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-as-log' }, '查看日志');
		el.asNote = E('span', { 'class': 'lbx-hint', id: 'lbx-as-note' }, '');
		var asCard = E('div', { 'class': 'lbx-card lbx-as-card', id: 'lbx-as-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' 启动自启项' ]),
				el.asNote
			]),
			el.asList,
			E('div', { 'class': 'lbx-as-form' }, [
				E('label', { 'class': 'lbx-as-field lbx-as-field-cmd' }, [ E('span', {}, '命令'), el.asCmd ]),
				E('label', { 'class': 'lbx-as-field' }, [ E('span', {}, '名称'), el.asName ]),
				E('label', { 'class': 'lbx-as-field' }, [ E('span', {}, '依赖'), el.asNet ]),
				E('label', { 'class': 'lbx-as-field' }, [ E('span', {}, '端口'), el.asPort ]),
				E('label', { 'class': 'lbx-as-field lbx-as-field-keep' }, [ el.asKeep, E('span', {}, '常驻（退出后自动重启）') ])
			]),
			E('div', { 'class': 'lbx-as-acts' }, [ el.btnAsAdd, el.btnAsRun, el.btnAsLog ])
		]);

		/* ---------- 高级卡：资源限制 / 快照备份 / 服务控制 ---------- */
		el.limitMem = E('input', { 'class': 'lbx-input lbx-limit-in', id: 'lbx-limit-mem', type: 'number', min: '0', max: '65536', step: '32', inputmode: 'numeric', placeholder: '0 = 不限', 'aria-label': '内存上限 MB' });
		el.limitCpu = E('input', { 'class': 'lbx-input lbx-limit-in', id: 'lbx-limit-cpu', type: 'number', min: '0', max: '800', step: '10', inputmode: 'numeric', placeholder: '0 = 不限', 'aria-label': 'CPU 上限百分比' });
		el.btnSaveLimits = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-limits-save' }, '保存限制');
		el.btnSyncLimitsCg = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-limits-migrate', title: '把已运行的子系统进程并入资源限制分组' }, '立即生效');
		el.btnBackup = E('button', { 'class': 'lbx-btn', type: 'button', id: 'lbx-backup-now' }, '立即备份');
		el.backupSel = E('select', { 'class': 'lbx-select', id: 'lbx-backup-list', 'aria-label': '备份文件列表' }, [ E('option', { value: '' }, '暂无备份') ]);
		el.btnRestore = E('button', { 'class': 'lbx-btn lbx-btn-danger-ghost', type: 'button', id: 'lbx-backup-restore' }, '从此备份恢复');
		el.btnBackupDel = E('button', { 'class': 'lbx-btn lbx-btn-danger-ghost', type: 'button', id: 'lbx-backup-delete', title: '删除选中的备份' }, '删除备份');
		el.btnBackupDl = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-backup-download', title: '下载选中的备份到本地' }, '下载');
		el.btnBackupRen = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-backup-rename', title: '重命名选中的备份' }, '重命名');
		el.backupInfo = E('span', { 'class': 'lbx-hint', id: 'lbx-backup-info' }, '');
		el.svcList = E('div', { 'class': 'lbx-svc-list', id: 'lbx-svc-list' }, []);
		el.btnSvcRefresh = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-svc-refresh' }, '刷新服务');
		el.svcNote = E('span', { 'class': 'lbx-hint', id: 'lbx-svc-note' }, '');
		el.limNote = E('span', { 'class': 'lbx-hint', id: 'lbx-limit-note' }, '');
		el.hostName = E('input', { 'class': 'lbx-input', id: 'lbx-hostname', type: 'text', maxlength: '63', spellcheck: 'false', autocomplete: 'off', placeholder: 'linuxbox', 'aria-label': '子系统主机名' });
		el.btnSaveHost = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-hostname-save' }, '保存主机名');
		el.hostNote = E('span', { 'class': 'lbx-hint', id: 'lbx-hostname-note' }, '');

		/* ---------- 子系统文件管理 ---------- */
		el.fmPath = E('input', { 'class': 'lbx-input lbx-fm-path', id: 'lbx-fm-path', type: 'text', value: '/etc', spellcheck: 'false', autocomplete: 'off', 'aria-label': '子系统内路径' });
		el.fmGo = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-fm-go' }, '打开');
		el.fmUp = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-fm-up', title: '返回上一级目录' }, '上一级');
		el.fmRefresh = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-fm-refresh', title: '刷新目录' }, '刷新');
		el.fmList = E('div', { 'class': 'lbx-fm-list', id: 'lbx-fm-list' }, []);
		el.fmNote = E('span', { 'class': 'lbx-hint', id: 'lbx-fm-note' }, '可浏览 /etc、/root、/tmp、/opt、/var、/home，编辑或新建文本文件（关键系统文件只读）。');
		el.fmEditorTitle = E('span', { 'class': 'lbx-fm-editor-title', id: 'lbx-fm-editor-title' }, '编辑文件');
		el.fmEditorClose = E('button', { 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini', type: 'button', id: 'lbx-fm-editor-close' }, '关闭');
		el.fmContent = E('textarea', { 'class': 'lbx-fm-textarea', id: 'lbx-fm-content', spellcheck: 'false', 'aria-label': '文件内容' }, '');
		el.fmSave = E('button', { 'class': 'lbx-btn lbx-btn-primary', type: 'button', id: 'lbx-fm-save' }, '保存');
		el.fmEditorNote = E('span', { 'class': 'lbx-hint', id: 'lbx-fm-editor-note' }, '');
		el.fmEditor = E('div', { 'class': 'lbx-fm-editor', id: 'lbx-fm-editor', hidden: '' }, [
			E('div', { 'class': 'lbx-fm-editor-head' }, [ el.fmEditorTitle, el.fmEditorClose ]),
			el.fmContent,
			E('div', { 'class': 'lbx-fm-editor-acts' }, [ el.fmSave, el.fmEditorNote ])
		]);
		/* ---------- 子系统日志 ---------- */
		el.logSrc = E('select', { 'class': 'lbx-select', id: 'lbx-log-src', 'aria-label': '日志来源' }, [ E('option', { value: 'linuxbox' }, 'LinuxBox 宿主日志（启动 / SSH / 网络）') ]);
		el.btnLogRefresh = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-log-refresh' }, '刷新日志');
		el.logView = E('pre', { 'class': 'lbx-term-log lbx-log-view', id: 'lbx-log-view', tabindex: '0', 'aria-label': '日志内容' }, '（点击「刷新日志」加载）');
		el.logNote = E('span', { 'class': 'lbx-hint', id: 'lbx-log-note' }, '');
		var logCard = E('div', { 'class': 'lbx-card lbx-log-card', id: 'lbx-log-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' 子系统日志' ]),
				el.logNote
			]),
			E('div', { 'class': 'lbx-fm-bar' }, [ el.logSrc, el.btnLogRefresh ]),
			el.logView
		]);

		var fmCard = E('div', { 'class': 'lbx-card lbx-fm-card', id: 'lbx-fm-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' 子系统文件' ]),
				el.fmNote
			]),
			E('div', { 'class': 'lbx-fm-bar' }, [ el.fmPath, el.fmGo, el.fmUp, el.fmRefresh ]),
			el.fmList,
			el.fmEditor
		]);

		var advCard = E('div', { 'class': 'lbx-card lbx-adv-card', id: 'lbx-adv-card' }, [
			E('div', { 'class': 'lbx-sec-head' }, [
				E('div', { 'class': 'lbx-h2' }, [ E('span', { 'class': 'lbx-h2-bar', 'aria-hidden': 'true' }), ' 高级设置' ]),
				E('span', { 'class': 'lbx-hint' }, '资源限制 · 快照备份 · 服务控制')
			]),
			E('div', { 'class': 'lbx-adv-grid' }, [
				E('div', { 'class': 'lbx-adv-sec' }, [
					E('div', { 'class': 'lbx-adv-title' }, '资源限制与配额'),
					E('div', { 'class': 'lbx-limit-row' }, [
						E('label', { 'class': 'lbx-limit-field' }, [ E('span', {}, '内存上限'), E('span', { 'class': 'lbx-limit-ctl' }, [ el.limitMem, E('em', {}, 'MB') ]) ]),
						E('label', { 'class': 'lbx-limit-field' }, [ E('span', {}, 'CPU 上限'), E('span', { 'class': 'lbx-limit-ctl' }, [ el.limitCpu, E('em', {}, '%') ]) ]),
						el.btnSaveLimits,
						el.btnSyncLimitsCg
					]),
					el.limNote,
					E('div', { 'class': 'lbx-hint' }, '基于 cgroup v2（/sys/fs/cgroup/linuxbox/limits）写入 memory.max / cpu.max，并将子系统进程（网络命名空间内进程、udhcpc、网页终端等）迁入该分组；0 表示不限。修改后新进程自动继承，已运行的进程可点「立即生效」迁移。')
				]),
				E('div', { 'class': 'lbx-adv-sec' }, [
					E('div', { 'class': 'lbx-adv-title' }, '快照与备份'),
					E('div', { 'class': 'lbx-backup-row' }, [ el.btnBackup, el.backupSel ]),
					E('div', { 'class': 'lbx-backup-row lbx-backup-acts' }, [ el.btnRestore, el.btnBackupDl, el.btnBackupRen, el.btnBackupDel ]),
					el.backupInfo,
					E('div', { 'class': 'lbx-hint' }, '备份为子系统 rootfs 的 tar.gz（排除 /proc /sys /dev 与包缓存），保存在数据目录 backups/ 下；恢复需停止子系统。')
				]),
				E('div', { 'class': 'lbx-adv-sec lbx-svc-sec' }, [
					E('div', { 'class': 'lbx-adv-title lbx-svc-head' }, [ E('span', { 'class': 'lbx-svc-title' }, [ '服务控制 ', el.svcNote ]), el.btnSvcRefresh ]),
					el.svcList
				]),
				E('div', { 'class': 'lbx-adv-sec lbx-host-sec' }, [
					E('div', { 'class': 'lbx-adv-title' }, '主机名'),
					E('div', { 'class': 'lbx-host-row' }, [ el.hostName, el.btnSaveHost ]),
					el.hostNote,
					E('div', { 'class': 'lbx-hint' }, '子系统独立 UTS 命名空间的主机名（默认 linuxbox）；修改后写入 /etc/hostname，并重启子系统内的 sshd，新登录与网页终端显示的 hostname 立即生效，宿主 OpenWrt 主机名不变。')
				])
			])
		]);

		el.updated = E('span', { 'class': 'lbx-updated', id: 'lbx-updated' }, '');
		el.toast = E('div', { 'class': 'lbx-toast', id: 'lbx-toast', role: 'status', 'aria-live': 'polite', 'aria-atomic': 'true' }, '');
		el.modal = E('div', { 'class': 'lbx-modal', id: 'lbx-modal', style: 'display:none', 'aria-hidden': 'true' });

		/* ---------- 高级设置弹窗：统一收纳隐藏的子系统管理模块 ---------- */
		var bottomGrid = E('div', { 'class': 'lbx-bottom-grid' }, [ pwCard, ctlCard ]);
		el.advModalClose = E('button', { 'class': 'lbx-modal-x', type: 'button', id: 'lbx-advmodal-x', 'aria-label': '关闭高级设置弹窗' }, closeSVG());
		var advNavDefs = [
			['lbx-pw-card', 'root 密码'],
			['lbx-ctl-card', '电源与网络'],
			['lbx-adv-card', '高级设置'],
			['lbx-net-card', '网络模式'],
			['lbx-as-card', '启动自启项'],
			['lbx-fm-card', '子系统文件'],
			['lbx-log-card', '子系统日志']
		];
		var advNavBtns = [];
		for (var ai = 0; ai < advNavDefs.length; ai++) {
			advNavBtns.push(E('button', {
				'class': 'lbx-advnav-btn' + (ai === 0 ? ' lbx-advnav-on' : ''),
				type: 'button', 'data-adv-target': advNavDefs[ai][0], 'aria-controls': advNavDefs[ai][0]
			}, advNavDefs[ai][1]));
		}
		el.advNav = E('div', { 'class': 'lbx-advmodal-nav', id: 'lbx-advmodal-nav', role: 'navigation', 'aria-label': '高级设置分区导航' }, advNavBtns);
		el.advBody = E('div', { 'class': 'lbx-advmodal-body', id: 'lbx-advmodal-body' }, [
			bottomGrid,
			advCard,
			netCard,
			asCard,
			fmCard,
			logCard
		]);
		el.advCard = E('div', {
			'class': 'lbx-modal-card lbx-advmodal-card', id: 'lbx-advmodal-card', role: 'dialog', 'aria-modal': 'true',
			'aria-labelledby': 'lbx-advmodal-title', 'aria-describedby': 'lbx-advmodal-sub', tabindex: '-1'
		}, [
			E('div', { 'class': 'lbx-modal-head lbx-advmodal-head' }, [
				E('div', { 'class': 'lbx-advmodal-heading' }, [
					E('div', { 'class': 'lbx-modal-title', id: 'lbx-advmodal-title' }, '高级设置'),
					E('div', { 'class': 'lbx-advmodal-sub', id: 'lbx-advmodal-sub' }, 'root 密码 · 电源与网络 · 资源限制 / 快照备份 / 服务控制 · 网络模式 · 启动自启项 · 子系统文件 · 子系统日志')
				]),
				E('div', { 'class': 'lbx-modal-head-actions' }, [ el.advModalClose ])
			]),
			el.advNav,
			el.advBody
		]);
		el.advModal = E('div', { 'class': 'lbx-modal lbx-advmodal', id: 'lbx-advmodal', style: 'display:none', 'aria-hidden': 'true' }, [ el.advCard ]);

		el.tabLbx = E('div', { 'class': 'lbx-tabs-panel', id: 'lbx-tab-linuxbox' }, [
			hero,
			el.stale,
			E('div', { 'class': 'lbx-section-title' }, [ '实时仪表盘 ', E('small', {}, 'HOST & SUBSYSTEM TELEMETRY') ]),
			tiles,
			el.installCard,
			el.jobPanel,
			E('div', { 'class': 'lbx-foot' }, [
				E('span', {}, [
					'LinuxBox v' + (info.version || '') + ((info.arch_label || (info.host && info.host.arch_label)) ? ' · ' + (info.arch_label || info.host.arch_label) : '') + ' · 数据目录 ' + ((info.host && info.host.data_dir) || '/opt/linuxbox'),
					E('span', { 'class': 'lbx-foot-sep' }, ' · '), el.updated
				]),
				E('span', {}, [
					'独立 netns + veth，端口与 OpenWrt 完全隔离 · ',
					E('a', { 'class': 'lbx-src-link', href: SRC_URL, target: '_blank', rel: 'noopener noreferrer' }, '开源地址')
				])
			])
		]);
		el.tabRt = E('div', { 'class': 'lbx-tabs-panel lbx-tab-rt', id: 'lbx-tab-runtime', hidden: '' });
		el.tabSb = E('div', { 'class': 'lbx-tabs-panel lbx-tab-sb', id: 'lbx-tab-sandbox', hidden: '' });
		el.tabSt = E('div', { 'class': 'lbx-tabs-panel lbx-tab-st', id: 'lbx-tab-storage', hidden: '' });
		el.tabJb = E('div', { 'class': 'lbx-tabs-panel lbx-tab-jb', id: 'lbx-tab-jobs', hidden: '' });
		el.tabFm = E('div', { 'class': 'lbx-tabs-panel lbx-tab-fm', id: 'lbx-tab-files', hidden: '' });

		/* 品牌标题栏（LinuxBox 版本 + 主题切换），不吸顶 */
		var tabBar = E('div', { 'class': 'lbx-tabbar' }, [
			E('div', { 'class': 'lbx-tabbar-brand' }, [
				E('span', { 'class': 'lbx-tabbar-ico', 'aria-hidden': 'true' }),
				E('span', { 'class': 'lbx-tabbar-name' }, [ 'LinuxBox ', E('span', { 'class': 'lbx-brand-ver' }, 'v' + (info.version || '')) ])
			]),
			E('button', { 'class': 'lbx-theme-btn', type: 'button', id: 'lbx-theme-btn', 'aria-label': '切换浅色 / 深色主题', title: '切换浅色 / 深色主题' }, [
				E('span', { 'class': 'lbx-theme-ico', 'aria-hidden': 'true' })
			])
		]);

		/* 独立导航栏（子系统 ↔ 运行环境安装器 ↔ 沙箱 ↔ 存储），与子系统切换栏一起吸顶停靠 */
		var navBar = E('nav', { 'class': 'lbx-navbar', 'aria-label': 'LinuxBox 功能切换' }, [
			E('div', { 'class': 'lbx-tab-list', role: 'tablist' }, [
				E('button', { 'class': 'lbx-tab lbx-tab-active', type: 'button', role: 'tab', 'data-tab': 'linuxbox', 'aria-selected': 'true', 'aria-controls': 'lbx-tab-linuxbox' }, [
					E('span', { 'class': 'lbx-tab-ico lbx-tab-ico-lbx', 'aria-hidden': 'true' }), E('span', { 'class': 'lbx-tab-label' }, '子系统')
				]),
				E('button', { 'class': 'lbx-tab', type: 'button', role: 'tab', 'data-tab': 'runtime', 'aria-selected': 'false', 'aria-controls': 'lbx-tab-runtime' }, [
					E('span', { 'class': 'lbx-tab-ico lbx-tab-ico-rt', 'aria-hidden': 'true' }), E('span', { 'class': 'lbx-tab-label' }, '运行环境')
				]),
				E('button', { 'class': 'lbx-tab', type: 'button', role: 'tab', 'data-tab': 'sandbox', 'aria-selected': 'false', 'aria-controls': 'lbx-tab-sandbox' }, [
					E('span', { 'class': 'lbx-tab-ico lbx-tab-ico-sb', 'aria-hidden': 'true' }), E('span', { 'class': 'lbx-tab-label' }, '沙箱')
				]),
				E('button', { 'class': 'lbx-tab', type: 'button', role: 'tab', 'data-tab': 'storage', 'aria-selected': 'false', 'aria-controls': 'lbx-tab-storage' }, [
					E('span', { 'class': 'lbx-tab-ico lbx-tab-ico-st', 'aria-hidden': 'true' }), E('span', { 'class': 'lbx-tab-label' }, '存储')
				]),
				E('button', { 'class': 'lbx-tab', type: 'button', role: 'tab', 'data-tab': 'jobs', 'aria-selected': 'false', 'aria-controls': 'lbx-tab-jobs' }, [
					E('span', { 'class': 'lbx-tab-ico lbx-tab-ico-jb', 'aria-hidden': 'true' }), E('span', { 'class': 'lbx-tab-label' }, '定时任务')
				]),
				E('button', { 'class': 'lbx-tab', type: 'button', role: 'tab', 'data-tab': 'files', 'aria-selected': 'false', 'aria-controls': 'lbx-tab-files' }, [
					E('span', { 'class': 'lbx-tab-ico lbx-tab-ico-fm', 'aria-hidden': 'true' }), E('span', { 'class': 'lbx-tab-label' }, '文件管理')
				]),
				E('span', { 'class': 'lbx-tab-ind', 'aria-hidden': 'true' })
			])
		]);

		var subBar = E('div', { 'class': 'lbx-subbar', id: 'lbx-subbar' }, [
			E('span', { 'class': 'lbx-subbar-label' }, [ '子系统' ]),
			E('div', { 'class': 'lbx-subbar-chips', id: 'lbx-subbar-chips', role: 'tablist', 'aria-label': '子系统切换' }, [])
		]);
		el.subBar = subBar;
		el.subChips = subBar.querySelector('#lbx-subbar-chips');
		var topDock = E('div', { 'class': 'lbx-topdock', id: 'lbx-topdock' }, [ navBar, subBar ]);

		var root = E('div', { 'class': 'lbx-root', id: 'lbx-root' }, [
			E('style', {}, this.css()),
			tabBar,
			topDock,
			el.tabLbx,
			el.tabRt,
			el.tabSb,
			el.tabSt,
			el.tabJb,
			el.tabFm,
			el.toast,
			el.advModal,
			el.modal
		]);
		el.tabBar = tabBar;
		el.root = root;

		/* 图标（用 innerHTML 注入 SVG） */
		root.querySelector('.lbx-brand-icon').innerHTML = brandLogoSVG(46);
		try {
			var tbIco = tabBar.querySelector('.lbx-tabbar-ico');
			if (tbIco) tbIco.innerHTML = brandLogoSVG(22);
		} catch (e) { /* ignore */ }
		this._bindTabs(root, rtData);
		this._bindTheme(root);
		this._bindSubbar(root);
		this._subPersist(this.subId || this._subResolve());
		el.copyIco.innerHTML = copySVG();
		el.termIco.innerHTML = termSVG();
		el.advIco.innerHTML = slidersSVG();
		el.delIco.innerHTML = trashSVG();

		/* 页面可见性 / 离开时：暂停轮询并保存快照 */
		if (document.__lbxVisHandler) document.removeEventListener('visibilitychange', document.__lbxVisHandler);
		this._vis = function() {
			if (!document.getElementById('lbx-root')) return;
			if (document.hidden) {
				if (self.timer) { clearTimeout(self.timer); self.timer = null; }
				if (self._sbxStopPoll) self._sbxStopPoll();
				self._saveSnap(true);
			} else if (self.tab === 'sandbox') {
				self._sbxKick();
			} else if (self.tab === 'storage') {
				if (self._stMounted) self._stRefresh();
			} else if (self.tab === 'jobs') {
				if (self._jbMounted) self._jbRefresh();
			} else if (self.tab === 'files') {
				if (self._hfmMounted) self._hfmRefresh();
			} else if (self.tab === 'linuxbox') {
				self.refresh(false);
			}
		};
		document.__lbxVisHandler = this._vis;
		document.addEventListener('visibilitychange', this._vis);
		if (window.__lbxPageHide) window.removeEventListener('pagehide', window.__lbxPageHide);
		window.__lbxPageHide = function() {
			self._saveSnap(true);
			if (self._term) self._termClose(self._term);
		};
		window.addEventListener('pagehide', window.__lbxPageHide);

		/* 绑定事件 */
		this.bind(root);

		/* 首次渲染 */
		this.renderCatalog(root);
		this.updateStrength('');
		this.applyInfo(info);
		this._syncDraftBtn();
		var immediate = !!this._fromCache;
		this._fromCache = false;
		/* 根据 URL 参数/记忆恢复上次页面，再应用初始 tab */
		this.tab = this.tabInit();
		if (this.tab === 'runtime' || this.tab === 'sandbox' || this.tab === 'storage' || this.tab === 'jobs' || this.tab === 'files') {
			var initTab = this.tab;
			el.tabLbx.hidden = true;
			el.tabRt.hidden = initTab !== 'runtime';
			el.tabSb.hidden = initTab !== 'sandbox';
			el.tabSt.hidden = initTab !== 'storage';
			el.tabJb.hidden = initTab !== 'jobs';
			el.tabFm.hidden = initTab !== 'files';
			try {
				var btns = root.querySelectorAll('.lbx-tab');
				for (var bi = 0; bi < btns.length; bi++) {
					var on = btns[bi].getAttribute('data-tab') === initTab;
					btns[bi].classList.toggle('lbx-tab-active', on);
					btns[bi].setAttribute('aria-selected', on ? 'true' : 'false');
				}
			} catch (e) { /* ignore */ }
			this._tabApply(initTab, { rtData: rtData });
		} else {
			/* render 返回时 LuCI 尚未把 root 插入文档，下一宏任务再启动轮询，否则 startPoll 会因找不到 #lbx-root 直接返回 */
			var selfPoll = this;
			window.setTimeout(function() { selfPoll.startPoll(immediate); }, 0);
		}
		this.updateStale(true);

		return root;
	},

	/* 浅色 / 深色主题切换（默认浅色；html.lbx-page[data-lbx-theme] 驱动全套 CSS） */
	_themeGet: function() {
		try {
			var t = localStorage.getItem('lbx.theme');
			return (t === 'dark') ? 'dark' : 'light';
		} catch (e) { return 'light'; }
	},
	_themeSet: function(t) {
		t = (t === 'dark') ? 'dark' : 'light';
		try { localStorage.setItem('lbx.theme', t); } catch (e) {}
		this._themeApply(t);
	},
	_themeApply: function(t, scope) {
		try {
			document.documentElement.classList.add('lbx-page');
			if (t === 'dark') document.documentElement.setAttribute('data-lbx-theme', 'dark');
			else document.documentElement.removeAttribute('data-lbx-theme');
		} catch (e) {}
		var btn = (scope && scope.querySelector) ? scope.querySelector('#lbx-theme-btn') : document.getElementById('lbx-theme-btn');
		if (btn) {
			btn.setAttribute('aria-pressed', t === 'dark' ? 'true' : 'false');
			btn.setAttribute('title', t === 'dark' ? '切换为浅色主题' : '切换为深色主题');
			var ico = btn.querySelector('.lbx-theme-ico');
			if (ico) ico.innerHTML = (t === 'dark') ? _themeSunSVG() : _themeMoonSVG();
		}
	},
	/* ---------- 多子系统：顶部子系统栏 ---------- */
	_subs: [],
	_subChipsSig: '',
	_bindSubbar: function(root) {
		/* 新建子系统的入口已移到安装弹窗里，这里不再绑定独立按钮 */
	},
	_syncSubbar: function(info) {
		var self = this;
		if (info && info.sub_id) this.subId = info.sub_id;
		if (this._subsLoaded) { this._mergeSubInfo(info); this._renderSubChips(this._subs); return; }
		if (this._subLoading) return;
		this._subLoading = true;
		/* 不用 execJSON（fs.exec 的 json.field 有输出大小上限，多个子系统时 stdout 为空、code=-8）；直接读 stdout */
		fs.exec('/usr/sbin/linuxbox', ['list']).then(function(res) {
			self._subLoading = false;
			self._subsLoaded = true;
			var out = (res && res.stdout) ? String(res.stdout).trim() : '';
			var list = [];
			try { var j = JSON.parse(out); list = (j && j.items) ? j.items : []; } catch (e) { list = []; }
			if (!list.length) {
				/* 输出为空（被 LuCI json.field 输出上限截断）或解析失败：先读文件（可能已是最新），再让后端写一次后重读 */
				return fs.read('/tmp/run/linuxbox/list.json').then(function(txt) {
					try { var j2 = JSON.parse(String(txt || '')); list = (j2 && j2.items) ? j2.items : []; } catch (e) { list = []; }
				}).catch(function() {}).then(function() {
					if (list.length) return;
					return fs.exec('/usr/sbin/linuxbox', ['list', 'file']).catch(function() {}).then(function() {
						return fs.read('/tmp/run/linuxbox/list.json').then(function(txt2) {
							try { var j3 = JSON.parse(String(txt2 || '')); list = (j3 && j3.items) ? j3.items : []; } catch (e) { list = []; }
						}).catch(function() {});
					});
				}).then(function() {
					self._subs = list;
					self._renderSubChips(list);
				});
			}
			self._subs = list;
			self._renderSubChips(list);
		}).catch(function() { self._subLoading = false; });
	},
	/* 把当前 info 的最新状态合并进子系统列表缓存（安装完成 / 启停 / 换系统后状态即时更新） */
	_mergeSubInfo: function(info) {
		if (!info || !info.sub_id) return;
		var list = this._subs || [];
		for (var i = 0; i < list.length; i++) {
			if (list[i].id !== info.sub_id) continue;
			list[i].running = !!info.running;
			list[i].installed = !!info.installed;
			if (info.ip) list[i].ip = info.ip;
			if (info.installed && info.os && info.os.id) {
				list[i].os = info.os.id;
				list[i].ver = info.os.ver || list[i].ver || '';
			} else if (!info.installed) {
				list[i].os = '';
				list[i].ver = '';
			}
			break;
		}
	},
	/* 安装完成等场景：先本地合并即时刷新 chips，再向后端重拉子系统列表 */
	_reloadSubs: function(info) {
		var cur = info || (this.state && this.state.info);
		this._mergeSubInfo(cur);
		if (this._subs && this._subs.length) this._renderSubChips(this._subs);
		this._subsLoaded = false;
		this._subLoading = false;
		this._syncSubbar(cur);
	},
	/* 子系统栏只读缓存：applyInfo 里直接调用，保证 chips 与当前 subId 一致 */
	_renderSubChipsCached: function() {
		if (this._subs && this._subs.length) this._renderSubChips(this._subs);
	},
	_renderSubChips: function(list) {
		var self = this;
		var host = this.el && this.el.subChips;
		if (!host) return;
		var cur = this.subId || 'linuxbox';
		var systems = (self.state && self.state.catalog && self.state.catalog.systems) || [];
		while (host.firstChild) host.removeChild(host.firstChild);
		list.forEach(function(it) {
			var on = (it.id === cur);
			var st = it.running ? '●' : '○';
			var tip = (it.name || it.id) + ' · ' + (it.os ? (it.os + ' ' + (it.ver || '')) : '未安装') + (it.running && it.ip ? (' · ' + it.ip) : '') + ' · ' + (it.namespace || '');
			/* 上方系统名、下方版本号；未安装时退化为子系统名 + 未安装 */
			var sysName = it.os ? it.os : (it.name || it.id);
			for (var si = 0; si < systems.length; si++) {
				if (systems[si].id === it.os) { sysName = systems[si].name || it.os; break; }
			}
			var verText = it.ver || (it.os ? '—' : '未安装');
			var chip = E('button', {
				'class': 'lbx-subchip' + (on ? ' lbx-subchip-on' : ''),
				type: 'button', role: 'tab', 'aria-selected': on ? 'true' : 'false',
				'data-sub': it.id, title: tip
			}, [
				E('span', { 'class': 'lbx-subchip-line' }, [
					E('span', { 'class': 'lbx-subchip-dot' + (it.running ? ' on' : ''), 'aria-hidden': 'true' }, st),
					E('span', { 'class': 'lbx-subchip-name' }, sysName)
				]),
				E('span', { 'class': 'lbx-subchip-os' }, verText)
			]);
			chip.addEventListener('click', function() { self._switchSub(it.id); });
			host.appendChild(chip);
		});
		/* 「运行环境安装器」页时不显示？——它放在 tabBar 下方，仅子系统 tab 显示 */
		if (this.el && this.el.subBar) this.el.subBar.hidden = (this.tab !== 'linuxbox');
	},
	_tabSubbarVisibility: function() {
		if (this.el && this.el.subBar) this.el.subBar.hidden = (this.tab !== 'linuxbox');
	},
	/* 轻量切换遮罩：挂到 body，不随 view 重建而销毁 */
	_subVeil: function(name) {
		var veil = document.getElementById('lbx-switch-veil');
		if (veil) {
			var t0 = veil.querySelector('.lbx-switch-veil-text');
			if (t0) t0.textContent = '正在切换到「' + name + '」…';
			return veil;
		}
		veil = document.createElement('div');
		veil.className = 'lbx-switch-veil';
		veil.id = 'lbx-switch-veil';
		veil.setAttribute('role', 'status');
		veil.setAttribute('aria-live', 'polite');
		veil.innerHTML = '<div class="lbx-switch-veil-box"><span class="lbx-switch-veil-spin" aria-hidden="true"></span><span class="lbx-switch-veil-text"></span></div>';
		veil.querySelector('.lbx-switch-veil-text').textContent = '正在切换到「' + name + '」…';
		(document.body || document.documentElement).appendChild(veil);
		window.requestAnimationFrame(function() { veil.classList.add('lbx-switch-veil-on'); });
		return veil;
	},
	_subVeilHide: function(veil) {
		if (!veil) return;
		veil.classList.remove('lbx-switch-veil-on');
		window.setTimeout(function() { if (veil.parentNode) veil.parentNode.removeChild(veil); }, 240);
	},
	/* 子系统切换专用轻量加载：只拉目标子系统的 info，目录/安装器数据沿用本次页面已有结果 */
	_subLoad: function() {
		var self = this;
		return this._fetchInfoRetry(2).then(function(info) {
			return [self.state.catalog, info, self._rtData || [], self._subs || []];
		});
	},
	/* 无刷新换根：用新子系统数据重建 view，交叉淡入替换；浏览器不导航、不白屏 */
	_swapSubRoot: function(data, oldRoot, target, veil, opts) {
		var self = this;
		/* 运行环境安装器是全局的：把已渲染的安装器 DOM 迁到新 root，保留安装进度 */
		var rtNode = null;
		try {
			if (this._rtMounted && this.el && this.el.tabRt && this.el.tabRt.firstChild)
				rtNode = this.el.tabRt.removeChild(this.el.tabRt.firstChild);
		} catch (e) { rtNode = null; }

		var newRoot = null;
		try { newRoot = this.render(data); } catch (e) { newRoot = null; }
		if (!newRoot) {
			self._switching = false;
			self._subVeilHide(veil);
			self.toast('切换失败：页面渲染异常', 'err', 4000);
			return;
		}
		if (rtNode && this.el && this.el.tabRt) {
			try { this.el.tabRt.innerHTML = ''; this.el.tabRt.appendChild(rtNode); } catch (e) {}
		}
		if (oldRoot && oldRoot.parentNode) oldRoot.parentNode.replaceChild(newRoot, oldRoot);
		else (document.getElementById('maincontent') || document.body).appendChild(newRoot);

		/* 先上屏（opacity 0），下一帧开始淡入，避免浏览器合并成一次绘制 */
		window.requestAnimationFrame(function() {
			window.requestAnimationFrame(function() {
				newRoot.classList.remove('lbx-swap-pre');
				newRoot.classList.add('lbx-swap-in');
			});
		});
		window.setTimeout(function() {
			newRoot.classList.remove('lbx-swap-in');
			self._switching = false;
			self._subVeilHide(veil);
			self.startPoll();
			self.toast('已切换到「' + (target.name || target.id) + '」', 'ok', 1600);
			if (opts && typeof opts.onDone === 'function') {
				try { opts.onDone(); } catch (e) { self.toast('后续操作失败：' + (e && e.message ? e.message : e), 'err', 4000); }
			}
		}, 380);
		/* 快照属于旧子系统，切换后清掉，避免下次命中错误状态 */
		try { sessionStorage.removeItem(SNAP_KEY); } catch (e) {}
	},
	_switchSub: function(id, opts) {
		opts = opts || {};
		if (!id || id === this.subId || this._switching) return;
		var target = null;
		for (var i = 0; i < this._subs.length; i++) if (this._subs[i].id === id) target = this._subs[i];
		if (!target && !opts.force) return;
		target = target || { id: id, name: id };
		var self = this;
		var prevId = this.subId || 'linuxbox';
		this._switching = true;

		/* 即时反馈：芯片高亮目标 + 过渡遮罩（浏览器不导航、不白屏） */
		var oldRoot = (this.el && this.el.root) || document.getElementById('lbx-root');
		if (oldRoot) {
			oldRoot.classList.add('lbx-sub-switching');
			var chips = oldRoot.querySelectorAll('.lbx-subchip');
			for (var ci = 0; ci < chips.length; ci++) {
				var on = chips[ci].getAttribute('data-sub') === id;
				chips[ci].classList.toggle('lbx-subchip-on', on);
				chips[ci].classList.toggle('lbx-subchip-pending', on);
				chips[ci].setAttribute('aria-selected', on ? 'true' : 'false');
			}
		}
		var veil = this._subVeil(target.name || id);

		/* 暂停旧子系统轮询/终端/页面监听；新的 render 会按新 subId 重建 */
		this._teardown();
		this._subPersist(id);
		withTimeout(this._subLoad(), 8000).then(function(data) {
			var info = data && data[1];
			if (!info || !info.ok) throw new Error((info && info.error) || '状态读取失败');
			self._swapSubRoot(data, oldRoot, target, veil, opts);
		}).catch(function(e) {
			self._switching = false;
			if (oldRoot) oldRoot.classList.remove('lbx-sub-switching');
			self._subVeilHide(veil);
			self._subPersist(prevId);
			self.subId = prevId;
			self.toast('切换失败：' + (e && e.message ? e.message : e), 'err', 4000);
			if (self._vis && !document.__lbxVisHandler) {
				document.__lbxVisHandler = self._vis;
				document.addEventListener('visibilitychange', self._vis);
			}
			self.startPoll();
		});
	},
	/* ---------- 删除当前子系统（二次确认 → 停止 → 删除 → 切到剩余子系统） ---------- */
	_subDeleteAsk: function() {
		var self = this;
		var info = this.state && this.state.info;
		if (!info || !info.ok) { this.toast('状态尚未就绪，请稍后再试', 'warn', 2500); return; }
		if (this.state.busy) { this.toast('有操作正在进行，请稍候', 'warn', 2500); return; }
		if (this.isJobRunning()) { this.toast('安装任务进行中，暂时无法删除子系统', 'warn', 3000); return; }
		if (this.state.failCount >= 2) { this.toast('状态可能已过期，请先点击「刷新」', 'warn', 3000); return; }
		if (this._subs && this._subs.length === 1) {
			this.toast('这是唯一的子系统，不能删除；如需移除整个程序，请在软件包管理或 iStore 中卸载 LinuxBox', 'warn', 4200);
			return;
		}
		var sid = info.sub_id || this.subId || 'linuxbox';
		var sname = info.sub_name || sid;
		var running = !!info.running;
		var txt = '将永久删除当前子系统「' + sname + '」（' + sid + '）' + (running ? '：先停止运行，并' : '，并') +
			'删除其 rootfs 与数据目录（系统内已安装的软件、文件、备份全部丢失）、配置和独立网络/IP，同时移除数据卷与自启项中对该子系统的引用。此操作不可恢复。';
		this.modalConfirm('删除子系统', txt, '删除', 'danger', function() { self._subDeleteDo(); });
	},
	_subDeleteDo: function() {
		var self = this;
		var info = (this.state && this.state.info) || {};
		var sid = info.sub_id || this.subId || 'linuxbox';
		var sname = info.sub_name || sid;
		var running = !!info.running;
		if (this.state.busy) { this.toast('有操作正在进行，请稍候', 'warn', 2500); return; }
		this.setBusy('remove');
		this.toast(running ? '正在停止子系统…' : '正在删除子系统…', 'info', 4000);
		var p = running ? fs.exec('/usr/sbin/linuxbox', this._subArgs(['stop'])) : Promise.resolve({ code: 0 });
		p.then(function(res) {
			if (running && (!res || res.code !== 0)) {
				var em = String((res && (res.stderr || res.stdout)) || '').replace(/^错误:\s*/, '').trim();
				throw new Error('停止失败' + (em ? '：' + em : ''));
			}
			self.toast('正在删除子系统「' + sname + '」…', 'info', 6000);
			return fs.exec('/usr/sbin/linuxbox', self._subArgs(['remove']));
		}).then(function(res) {
			if (!res || res.code !== 0) {
				var em2 = String((res && (res.stderr || res.stdout)) || '').replace(/^错误:\s*/, '').trim();
				throw new Error(em2 || '删除失败');
			}
			self._afterSubRemoved(sname);
		}).catch(function(e) {
			self.clearBusy();
			self.toast('删除子系统失败：' + (e && e.message ? e.message : e), 'err', 6000);
			self.startPoll();
			self.refresh(false);
		});
	},
	_afterSubRemoved: function(sname) {
		var self = this;
		var prevId = this.subId || 'linuxbox';
		this._listLoad().then(function(list) {
			list = list || [];
			var next = '';
			for (var i = 0; i < list.length; i++) {
				if (list[i].id !== prevId) { next = list[i].id; break; }
			}
			if (list.length) {
				self._subs = list;
			} else {
				for (var k = 0; k < (self._subs || []).length; k++) {
					if (self._subs[k].id !== prevId) { next = self._subs[k].id; break; }
				}
			}
			self._subsLoaded = true;
			self._subLoading = false;
			self.clearBusy();
			self._switching = false;
			if (!next) { try { location.reload(); } catch (e) { /* ignore */ } return; }
			self._switchSub(next, { force: true, onDone: function() {
				self.toast('已删除子系统「' + sname + '」', 'ok', 3800);
			} });
		});
	},
	_afterAddSub: function(name, newId, onDone) {
		var self2 = this;
		this.toast('已创建子系统「' + name + '」' + (newId ? '（ID: ' + newId + '）' : ''), 'ok', 2600);
		this._subsLoaded = false;
		this._subLoading = false;
		this._syncSubbar(this.state && this.state.info);
		if (newId) {
			/* 新建后直接无刷新切过去：列表可能尚未返回，force 跳过校验 */
			var known = false;
			for (var i = 0; i < this._subs.length; i++) if (this._subs[i].id === newId) known = true;
			if (!known) this._subs.push({ id: newId, name: name, os: '', running: false });
			window.setTimeout(function() { self2._switchSub(newId, { force: true, onDone: onDone }); }, 220);
		}
	},
	/* 新子系统名称直接用「系统名 + 版本号」，不再弹窗输入；重名自动加 -2/-3 后缀 */
	_autoSubName: function(sys, ver) {
		var base = (String((sys && (sys.name || sys.id)) || 'Linux') + ' ' + String((ver && ver.ver) || '')).trim();
		base = base.replace(/[\/\\'"$`;|&<>]/g, '').trim();
		if (!base) base = 'LinuxBox';
		if (base.length > 16) base = base.slice(0, 16);
		var used = {};
		for (var i = 0; i < this._subs.length; i++) used[this._subs[i].name || this._subs[i].id] = 1;
		if (!used[base]) return base;
		for (var n = 2; n < 100; n++) {
			var suf = '-' + n;
			var cand = base.slice(0, 16 - suf.length) + suf;
			if (!used[cand]) return cand;
		}
		return base.slice(0, 14) + '-9';
	},
	_addSubAuto: function(sys, ver, onCreated) {
		var self = this;
		var name = this._autoSubName(sys, ver);
		fs.exec('/usr/sbin/linuxbox', ['add', name, 'json']).then(function(res) {
			var code = res && res.code;
			var out = String((res && res.stdout) || '').trim();
			var er = String((res && res.stderr) || '').trim();
			if (code !== 0) { self.toast('创建失败：' + (er || out || '未知错误'), 'err', 3600); return; }
			var newId = '';
			try { var j = JSON.parse(out); newId = (j && j.id) || ''; } catch (e) { newId = ''; }
			if (!newId) {
				/* 输出被截断（code 0 但 stdout 空）：读后端写入的 JSON 文件 */
				return fs.read('/tmp/run/linuxbox/add.json').then(function(txt) {
					try { var j2 = JSON.parse(String(txt || '')); newId = (j2 && j2.id) || ''; } catch (e2) { newId = ''; }
					self._afterAddSub(name, newId, onCreated);
				}).catch(function() { self._afterAddSub(name, ''); });
			}
			self._afterAddSub(name, newId, onCreated);
		}).catch(function(e) { self.toast('创建失败：' + (e && e.message ? e.message : e), 'err', 3500); });
	},

	_bindTheme: function(root) {
		var self = this;
		var t = this._themeGet();
		this._themeApply(t, root);
		var btn = root.querySelector('#lbx-theme-btn');
		if (btn) {
			btn.addEventListener('click', function() {
				self._themeSet(self._themeGet() === 'dark' ? 'light' : 'dark');
			});
		}
		/* 离开页面：移除页面级 class，避免影响其他 LuCI 页面 */
		if (window.__lbxThemeLeave) window.removeEventListener('pagehide', window.__lbxThemeLeave);
		window.__lbxThemeLeave = null;
	},

	/* 顶部切换栏事件与键盘支持 + 指示条位置 */
	_bindTabs: function(root, rtData) {
		var self = this;
		var bar = root.querySelector('.lbx-tab-list');
		if (!bar) return;
		var ind = bar.querySelector('.lbx-tab-ind');
		var moveInd = function(tabBtn) {
			if (!ind || !tabBtn) return;
			ind.style.transform = 'translateX(' + tabBtn.offsetLeft + 'px)';
			ind.style.width = tabBtn.offsetWidth + 'px';
		};
		var btns = bar.querySelectorAll('.lbx-tab');
		btns.forEach(function(b, i) {
			b.addEventListener('click', function(ev) {
				ev.preventDefault();
				var t = b.getAttribute('data-tab');
				var prev = self.tab;
				if (prev !== t) {
					self.tab = t;
					try {
						if (history.replaceState) {
							var base = location.href.replace(/#.*$/, '').replace(/[?&]tab=[a-z-]+/i, '');
							history.replaceState(null, '', base + (t === 'linuxbox' ? '' : '#tab=' + t));
						}
					} catch (e) {}
					self._tabApply(t, { prev: prev, rtData: rtData });
				}
				moveInd(b);
			});
			b.addEventListener('keydown', function(ev) {
				var k = ev.key;
				if (k !== 'ArrowRight' && k !== 'ArrowLeft') return;
				ev.preventDefault();
				var n = (k === 'ArrowRight') ? (i + 1) % btns.length : (i - 1 + btns.length) % btns.length;
				btns[n].focus();
				btns[n].click();
			});
		});
		/* 初始指示条 */
		window.setTimeout(function() {
			var act = root.querySelector('.lbx-tab.lbx-tab-active');
			moveInd(act);
		}, 0);
		/* 窗口尺寸变化时重新定位 */
		if (window.__lbxTabResize) window.removeEventListener('resize', window.__lbxTabResize);
		window.__lbxTabResize = function() {
			var a = document.querySelector('.lbx-tab.lbx-tab-active');
			if (!a) return;
			var container = a.closest('.lbx-tab-list');
			if (!container) return;
			var ind2 = container.querySelector('.lbx-tab-ind');
			if (!ind2) return;
			ind2.style.transform = 'translateX(' + a.offsetLeft + 'px)';
			ind2.style.width = a.offsetWidth + 'px';
		};
		window.addEventListener('resize', window.__lbxTabResize);
	},

	/* ---------- 草稿与快照（sessionStorage） ---------- */
	_draftRead: function() {
		try {
			var s = sessionStorage.getItem(DRAFT_KEY);
			if (!s) return null;
			var d = JSON.parse(s);
			return (d && typeof d === 'object') ? d : null;
		} catch (e) { return null; }
	},

	_draftWrite: function() {
		try {
			sessionStorage.setItem(DRAFT_KEY, JSON.stringify({
				os: this.state.sel.os, ver: this.state.sel.ver,
				disk: this.state.sel.disk, diskDir: this.state.sel.diskDir
			}));
			this.state.draftActive = true;
		} catch (e) { /* ignore */ }
		this._syncDraftBtn();
	},

	_draftClear: function() {
		try { sessionStorage.removeItem(DRAFT_KEY); } catch (e) { /* ignore */ }
		this.state.draftActive = false;
		this._syncDraftBtn();
	},

	_syncDraftBtn: function() {
		var b = this.el && this.el.draftClear;
		if (!b) return;
		b.hidden = !this.state.draftActive || this.isBusy() || this.isJobRunning();
	},

	_saveSnap: function(force) {
		if (!this.state) return;
		var now = Date.now();
		if (!force && now - (this.state.lastSnapAt || 0) < 4000) return;
		this.state.lastSnapAt = now;
		try {
			var info = this.state.info;
			if (!info || !this.state.catalog) return;
			var copy = {};
			for (var k in info) if (Object.prototype.hasOwnProperty.call(info, k)) copy[k] = info[k];
			if (copy.job && copy.job.log && copy.job.log.length > 14000) {
				var j = {};
				for (var jk in copy.job) if (Object.prototype.hasOwnProperty.call(copy.job, jk)) j[jk] = copy.job[jk];
				j.log = String(copy.job.log).slice(-12000);
				copy.job = j;
			}
			var snap = { t: now, catalog: this.state.catalog, info: copy };
			sessionStorage.setItem(SNAP_KEY, JSON.stringify(snap));
		} catch (e) { /* ignore quota */ }
	},

	/* ---------- 查找辅助 ---------- */
	findSystem: function(id) {
		var cat = this.state.catalog;
		if (!cat || !cat.systems) return null;
		for (var i = 0; i < cat.systems.length; i++)
			if (cat.systems[i].id === id) return cat.systems[i];
		return null;
	},

	findVersion: function(sys, ver) {
		if (!sys || !sys.versions) return null;
		for (var i = 0; i < sys.versions.length; i++)
			if (sys.versions[i].ver === ver) return sys.versions[i];
		return null;
	},

	defVer: function(sys) {
		if (!sys || !sys.versions || !sys.versions.length) return { ver: '', label: '' };
		for (var i = 0; i < sys.versions.length; i++)
			if (sys.versions[i].recommended) return sys.versions[i];
		return sys.versions[0];
	},

	selSys: function() {
		if (!this.state || !this.state.catalog || !this.state.catalog.systems) return null;
		return this.findSystem(this.state.sel.os) || this.state.catalog.systems[0] || null;
	},

	selVer: function() {
		var s = this.selSys();
		if (!s) return null;
		return this.findVersion(s, this.state.sel.ver) || this.defVer(s);
	},

	isJobRunning: function() {
		var info = this.state && this.state.info;
		return !!(info && info.job && info.job.running);
	},

	isBusy: function() {
		return !!(this.state && this.state.busy);
	},

	/* ---------- 事件绑定 ---------- */
	bind: function(root) {
		var self = this;
		var q = function(sel) { return root.querySelector(sel); };

		/* OS / 版本选择（事件委托） */
		this.el.osGrid.addEventListener('click', function(ev) {
			var btn = ev.target.closest ? ev.target.closest('.lbx-os[data-os]') : null;
			if (!btn || self.isBusy() || self.isJobRunning()) return;
			var id = btn.getAttribute('data-os');
			var sys = self.findSystem(id);
			if (!sys) return;
			if (self.state.sel.os === id) return;
			self.state.sel.os = id;
			var info = self.state.info;
			var cur = self.findVersion(sys, info.os.ver);
			if (info.installed && info.os.id === id && cur) self.state.sel.ver = cur.ver;
			else self.state.sel.ver = self.defVer(sys).ver;
			self._draftWrite();
			self.renderCatalog(root);
			var nb = self.el.osGrid.querySelector('.lbx-os[data-os="' + id + '"]');
			if (nb && document.activeElement !== nb) nb.focus();
		});
		this.el.verRow.addEventListener('click', function(ev) {
			var btn = ev.target.closest ? ev.target.closest('.lbx-ver[data-ver]') : null;
			if (!btn || self.isBusy() || self.isJobRunning()) return;
			var v = btn.getAttribute('data-ver');
			if (self.state.sel.ver === v) return;
			self.state.sel.ver = v;
			self._draftWrite();
			self.updateInstallUI();
		});

		/* 硬盘下拉选择 */
		this.el.diskSelect.addEventListener('change', function() {
			if (self.isBusy() || self.isJobRunning()) return;
			var d = self.findDisk(self.el.diskSelect.value);
			self.state.sel.disk = self.el.diskSelect.value;
			self.state.sel.diskDir = d ? d.data_dir : '';
			self._draftWrite();
			self.updateInstallUI();
		});

		if (this.el.draftClear) this.el.draftClear.addEventListener('click', function() { self.clearDraft(); });
		var goInstall = root.querySelector('#lbx-goto-install');
		if (goInstall) goInstall.addEventListener('click', function() {
			if (self.el.installCard && self.el.installCard.scrollIntoView) {
				try { self.el.installCard.scrollIntoView({ behavior: prefersReduced() ? 'auto' : 'smooth', block: 'start' }); }
				catch (e) { self.el.installCard.scrollIntoView(); }
			}
			var first = self.el.osGrid.querySelector('.lbx-os');
			if (first) first.focus();
		});

		/* 复制 SSH 命令 */
		this.el.copySsh.addEventListener('click', function() {
			var info = self.state.info;
			if (!info.running || !info.ip) { self.toast('系统未运行，暂无 IP', 'warn'); return; }
			var txt = 'ssh root@' + info.ip;
			self.copyText(txt).then(function(ok) {
				self.toast(ok ? '已复制：' + txt : '复制失败，请手动复制', ok ? 'ok' : 'warn');
			});
		});

		/* 打开子系统 SSH 终端 */
		this.el.termBtn.addEventListener('click', function() { self.openTerminal(); });

		/* 高级设置弹窗（收纳 root 密码、电源与网络、网络模式、自启项、文件与日志等模块） */
		this.el.advBtn.addEventListener('click', function() { self.openAdv(); });

		/* 删除当前子系统（位于「打开终端」右侧，二次确认后停止并删除） */
		this.el.delBtn.addEventListener('click', function() { self._subDeleteAsk(); });

		/* 可选密码显示切换 */
		this.el.pwOptEye.addEventListener('click', function() {
			self.togglePwField(self.el.pwOpt, self.el.pwOptEye);
		});
		this.el.pwOpt.addEventListener('keydown', function(ev) {
			if (ev.key === 'Enter') self.confirmInstall();
		});

		/* 安装 / 取消 */
		this.el.btnInstall.addEventListener('click', function() { self.confirmInstall(); });
		this.el.btnCancel.addEventListener('click', function() { self.cancelJob(); });
		var jobCancelBtn = root.querySelector('#lbx-job-cancel');
		if (jobCancelBtn) jobCancelBtn.addEventListener('click', function() { self.cancelJob(); });

		/* 任务日志：滚动位置跟踪 + 回到底部 */
		if (this.el.logEl) {
			this.el.logEl.addEventListener('scroll', function() {
				var atBottom = (self.el.logEl.scrollHeight - self.el.logEl.scrollTop - self.el.logEl.clientHeight) <= 24;
				if (self.state.jobLogStick !== atBottom) {
					self.state.jobLogStick = atBottom;
					self.updateLogJump();
				}
			});
		}
		if (this.el.logJump) this.el.logJump.addEventListener('click', function() { self.jumpLog(); });

		/* root 密码 */
		this.el.pwEye.addEventListener('click', function() {
			self.togglePwField(self.el.pwInput, self.el.pwEye);
		});
		this.el.pwInput.addEventListener('input', function() { self.updateStrength(self.el.pwInput.value); });
		this.el.pwInput.addEventListener('keydown', function(ev) {
			if (ev.key === 'Enter') self.setPassword();
		});
		this.el.btnPasswd.addEventListener('click', function() { self.setPassword(); });

		/* 控制按钮 */
		this.el.btnStart.addEventListener('click', function() { self.ctl('start'); });
		this.el.btnStop.addEventListener('click', function() {
			if (self.isBusy() || self.isJobRunning() || !self.state.info.running) return;
			self.modalConfirm('停止子系统', '停止后将清理虚拟网卡与挂载点，rootfs 会保留，可随时重新启动。', '停止', 'warn', function() {
				self.ctl('stop');
			}, '取消');
		});
		this.el.btnRestart.addEventListener('click', function() { self.ctl('restart'); });
		this.el.btnRefresh.addEventListener('click', function() { self.manualRefresh(); });
		if (this.el.limitMem) this.el.limitMem.addEventListener('input', function() { self._limitsDirty = true; });
		if (this.el.limitCpu) this.el.limitCpu.addEventListener('input', function() { self._limitsDirty = true; });
		if (this.el.btnSaveLimits) this.el.btnSaveLimits.addEventListener('click', function() { self.saveLimits(); });
		if (this.el.btnSaveHost) this.el.btnSaveHost.addEventListener('click', function() { self.saveHostname(); });
		if (this.el.hostName) this.el.hostName.addEventListener('keydown', function(ev) { if (ev.key === 'Enter') { ev.preventDefault(); self.saveHostname(); } });
		this._bindLogs();
		if (this.el.btnSyncLimitsCg) this.el.btnSyncLimitsCg.addEventListener('click', function() { self.syncLimitsToCg(); });
		if (this.el.btnBackup) this.el.btnBackup.addEventListener('click', function() { self.makeBackup(); });
		if (this.el.btnRestore) this.el.btnRestore.addEventListener('click', function() { self.restoreBackup(); });
		if (this.el.btnBackupDel) this.el.btnBackupDel.addEventListener('click', function() { self.deleteBackup(); });
		if (this.el.btnBackupDl) this.el.btnBackupDl.addEventListener('click', function() { self.downloadBackup(); });
		if (this.el.btnBackupRen) this.el.btnBackupRen.addEventListener('click', function() { self.renameBackup(); });
		if (this.el.backupSel) this.el.backupSel.addEventListener('change', function() { self.syncBackupActions(); });
		if (this.el.fmGo) this.el.fmGo.addEventListener('click', function() { self.fmOpen(self.el.fmPath.value || '/etc'); });
		if (this.el.fmUp) this.el.fmUp.addEventListener('click', function() { self.fmUp(); });
		if (this.el.fmRefresh) this.el.fmRefresh.addEventListener('click', function() { self.fmOpen(self._fmPath || '/etc'); });
		if (this.el.fmPath) this.el.fmPath.addEventListener('keydown', function(ev) { if (ev.key === 'Enter') { ev.preventDefault(); self.fmOpen(self.el.fmPath.value || '/etc'); } });
		if (this.el.fmSave) this.el.fmSave.addEventListener('click', function() { self.fmSave(); });
		if (this.el.fmEditorClose) this.el.fmEditorClose.addEventListener('click', function() { self.fmCloseEditor(); });
		if (this.el.fmList) this.el.fmList.addEventListener('click', function(ev) { self.fmListClick(ev); });
		if (this.el.btnSvcRefresh) this.el.btnSvcRefresh.addEventListener('click', function() { self.loadServices(true); });
		if (this.el.btnNetSave) this.el.btnNetSave.addEventListener('click', function() { self.saveNetwork(); });
		if (this.el.netMode) this.el.netMode.addEventListener('change', function() { self.syncNetworkFields(); });
		if (this.el.btnAsAdd) this.el.btnAsAdd.addEventListener('click', function() { self.addAutostart(); });
		if (this.el.btnAsRun) this.el.btnAsRun.addEventListener('click', function() { self.runAutostart(); });
		if (this.el.btnAsLog) this.el.btnAsLog.addEventListener('click', function() { self.showAutostartLog(); });
		if (this.el.asList) this.el.asList.addEventListener('click', function(ev) {
			var b = ev.target.closest ? ev.target.closest('[data-as-act]') : null;
			if (!b) return;
			var nm = b.getAttribute('data-as-name');
			if (b.getAttribute('data-as-act') === 'del') self.delAutostart(nm);
			else self.runAutostart(nm);
		});
		/* 网络与自启属于当前子系统，切换子系统时随页面重载重新拉取 */
		this.syncNetwork();
		this.loadAutostart();
		/* 弹窗：Esc / Tab 焦点陷阱 / 遮罩 pointerdown+click 双重判定 */
		this.el.modal.addEventListener('keydown', function(ev) { self.onModalKey(ev); });
		this.el.modal.addEventListener('pointerdown', function(ev) { self._modalDown = (ev.target === self.el.modal); });
		this.el.modal.addEventListener('pointerup', function(ev) { self._modalUp = (ev.target === self.el.modal); });
		this.el.modal.addEventListener('click', function(ev) {
			/* 终端等 persistent 弹窗只能通过右上角关闭按钮关闭，点遮罩无效 */
			if (ev.target === self.el.modal && self._modalDown && self._modalUp &&
				!(self.state.modal && self.state.modal.persistent)) self.closeModal();
			self._modalDown = false;
			self._modalUp = false;
		});

		/* 高级设置弹窗：关闭按钮 / 遮罩 / 分区导航 */
		if (this.el.advModal) {
			this.el.advModalClose.addEventListener('click', function() { self.closeAdv(); });
			this.el.advModal.addEventListener('keydown', function(ev) { self.onAdvKey(ev); });
			this.el.advModal.addEventListener('pointerdown', function(ev) { self._advDown = (ev.target === self.el.advModal); });
			this.el.advModal.addEventListener('pointerup', function(ev) { self._advUp = (ev.target === self.el.advModal); });
			this.el.advModal.addEventListener('click', function(ev) {
				if (ev.target === self.el.advModal && self._advDown && self._advUp && !self.state.modal) self.closeAdv();
				self._advDown = false;
				self._advUp = false;
			});
			this.el.advNav.addEventListener('click', function(ev) {
				var b = ev.target && ev.target.closest ? ev.target.closest('[data-adv-target]') : null;
				if (!b) return;
				self.advJump(b.getAttribute('data-adv-target'), b);
			});
		}
	},

	togglePwField: function(input, btn) {
		if (!input || !btn || input.disabled) return;
		var show = input.type === 'password';
		input.type = show ? 'text' : 'password';
		btn.setAttribute('aria-pressed', show ? 'true' : 'false');
		btn.setAttribute('aria-label', show ? '隐藏密码' : '显示密码');
		btn.setAttribute('data-tip', show ? '隐藏密码' : '显示密码');
		btn.innerHTML = eyeSVG(show);
	},

	/* ---------- 磁盘 ---------- */
	findDisk: function(id) {
		var disks = (this.state && this.state.info && this.state.info.disks) || [];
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

	diskShortName: function(d) {
		if (!d) return '未检测到硬盘';
		if (d.kind === 'internal') return '内置存储';
		if (d.kind === 'custom') return '当前数据目录';
		return d.model || d.dev || (d.kind === 'unmounted' ? '外置硬盘' : '外置存储');
	},

	diskNeedKB: function() {
		var ver = this.selVer();
		return (Number(ver && ver.installed_mb) + 100) * 1024;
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
		el.diskSelect.disabled = this.isJobRunning() || !!this.state.busy;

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
		setHTML(el.diskInfo, box);
	},

	/* ---------- 系统卡片 ---------- */
	renderCatalog: function(root) {
		var self = this;
		var cat = this.state.catalog;
		var sel = this.state.sel;
		var info = this.state.info;
		var el = this.el;

		if (!cat.systems || !cat.systems.length) {
			el.osGrid.innerHTML = '<div class="lbx-empty">未读取到可用系统目录，请检查 LinuxBox 安装是否完整，或查看 /tmp/run/linuxbox/job.log。</div>';
			if (el.archNote) el.archNote.style.display = 'none';
			this.updateInstallButton();
			return;
		}

		/* 全部系统直接平铺展示，详情（说明/标签/版本数/已安装）始终可见 */
		var buildKey = [
			cat.systems.map(function(s) { return s.id; }).join(','),
			info.installed ? info.os.id + '@' + info.os.ver : 'none'
		].join('|');

		if (this._osBuildKey !== buildKey) {
			this._osBuildKey = buildKey;
			var html = '';
			cat.systems.forEach(function(s) {
				var active = s.id === sel.os;
				var curVer = (info.installed && info.os.id === s.id) ? info.os.ver : '';
				html += '<button type="button" class="lbx-os' + (active ? ' lbx-active' : '') + '" data-os="' + escHtml(s.id) + '" aria-pressed="' + (active ? 'true' : 'false') + '">' +
					'<span class="lbx-os-top">' +
						'<span class="lbx-os-icon" aria-hidden="true">' + osLogoSVG(s.id, 50) + '</span>' +
						'<span class="lbx-os-name"><b>' + escHtml(s.name) + '</b><small>' + escHtml(s.tagline) + '</small></span>' +
						'<span class="lbx-os-check" aria-hidden="true">' + (active ? '✓' : '') + '</span>' +
					'</span>' +
					(curVer ? '<span class="lbx-os-installed">已安装 <b>' + escHtml(curVer) + '</b></span>' : '') +
					'<span class="lbx-os-desc">' + escHtml(s.desc) + '</span>' +
					'<span class="lbx-os-tags">' + (s.tags || []).map(function(t) { return '<i>' + escHtml(t) + '</i>'; }).join('') + '</span>' +
					'<span class="lbx-os-foot">' +
						'<span>' + s.versions.length + ' 个版本可选' + (curVer ? ' · 已安装 ' + escHtml(curVer) : '') + '</span>' +
						'<span class="lbx-os-arrow">' + (active ? '已选择' : '点击选择 →') + '</span>' +
					'</span>' +
				'</button>';
			});
			el.osGrid.innerHTML = html;
		}

		if (el.archNote) {
			var onlyAlpine = cat.systems.length === 1 && cat.systems[0].id === 'alpine';
			if (onlyAlpine) {
				el.archNote.textContent = '当前宿主架构为 ' + (cat.arch_label || cat.arch) + '：该架构仅提供 Alpine Linux 镜像（Ubuntu / Debian / Fedora / Rocky / openEuler / Anolis / openSUSE / Arch 官方未提供该架构），因此仅可选 Alpine（3.22 / 3.20 均可用）。';
				el.archNote.style.display = '';
			} else {
				el.archNote.style.display = 'none';
			}
		}
		this.updateInstallUI();
	},

	/* ---------- 安装区状态 ---------- */
	_diskChanged: function() {
		var info = this.state.info;
		if (!info || !info.installed) return false;
		var disk = this.findDisk(this.state.sel.disk);
		if (!disk) return false;
		var cur = (info.host && info.host.data_dir) || '';
		return !!(disk.data_dir && cur && disk.data_dir !== cur);
	},

	_sameSel: function() {
		var info = this.state.info, sys = this.selSys(), ver = this.selVer();
		if (!info || !info.installed || !sys || !ver) return false;
		return info.os.id === sys.id && info.os.ver === ver.ver && !this._diskChanged();
	},

	installReady: function() {
		var info = this.state.info;
		if (!info) return { ok: false, why: '状态尚未就绪' };
		if (this.state.busy) return { ok: false, why: '有操作正在进行，请稍候' };
		if (this.isJobRunning()) return { ok: false, why: '安装任务正在进行' };
		if (this.state.failCount >= 2) return { ok: false, why: '状态可能过期，请先刷新' };
		var sys = this.selSys(), ver = this.selVer();
		if (!sys || !ver) return { ok: false, why: '请选择系统与版本' };
		var disk = this.findDisk(this.state.sel.disk);
		if (!disk) return { ok: false, why: '未检测到可用硬盘' };
		var du = this.diskUsable(disk);
		if (!du.ok) return { ok: false, why: du.why };
		return { ok: true, why: '' };
	},

	_installBtnText: function() {
		var info = this.state.info;
		if (this.state.busy === 'install-start') return '正在启动安装…';
		if (this.isJobRunning()) return '安装进行中…';
		return '确认安装';
	},

	updateInstallButton: function() {
		var el = this.el;
		if (!el || !el.btnInstall) return;
		var r = this.installReady();
		el.btnInstall.disabled = !r.ok;
		el.btnInstall.setAttribute('aria-disabled', r.ok ? 'false' : 'true');
		setText(el.btnInstall, this._installBtnText());
		if (el.btnCancel) el.btnCancel.style.display = 'none';
	},

	updateInstallUI: function() {
		var self = this;
		var el = this.el;
		var info = this.state.info;
		if (!el || !info || !el.osGrid) return;
		var sys = this.selSys(), ver = this.selVer();
		if (!sys || !ver) {
			this.updateInstallButton();
			this.updateActionStates();
			return;
		}
		if (this.state.sel.ver !== ver.ver) this.state.sel.ver = ver.ver;

		this.renderDisks();
		var disk = this.findDisk(this.state.sel.disk);
		var curDataDir = (info.host && info.host.data_dir) || '';
		var diskDir = disk ? disk.data_dir : curDataDir;
		var diskChanged = !!(info.installed && disk && diskDir && diskDir !== curDataDir);
		var running = this.isJobRunning();
		var busy = !!this.state.busy;
		var lockPick = running || busy;
		var sameOS = info.installed && info.os.id === sys.id && info.os.ver === ver.ver;
		var same = sameOS && !diskChanged;

		/* 版本 pills：仅在系统/安装状态/轮询任务态变化时重建，选中切换只更新类名（不丢焦点、不闪动） */
		var vKey = [
			sys.id,
			sys.versions.map(function(v) { return v.ver; }).join(','),
			info.installed ? info.os.id + '@' + info.os.ver : 'none'
		].join('|');
		if (this._verKey !== vKey) {
			this._verKey = vKey;
			var html = '';
			sys.versions.forEach(function(v) {
				var isCur = info.installed && info.os.id === sys.id && info.os.ver === v.ver;
				html += '<button type="button" class="lbx-ver" data-ver="' + escHtml(v.ver) + '" aria-pressed="false">' +
					'<span class="lbx-ver-main"><b>' + escHtml(v.label) + '</b><small>' + escHtml(v.ver) + (v.codename ? ' · ' + escHtml(v.codename) : '') + '</small></span>' +
					'<span class="lbx-ver-meta">' +
						(v.note ? '<i>' + escHtml(v.note) + '</i>' : '') +
						(isCur ? '<em>当前系统</em>' : '') +
						'<span>↓ ' + v.size_mb + ' MB · 占用约 ' + v.installed_mb + ' MB</span>' +
					'</span>' +
				'</button>';
			});
			el.verRow.innerHTML = html;
		}
		el.verRow.querySelectorAll('.lbx-ver').forEach(function(b) {
			var on = b.getAttribute('data-ver') === ver.ver;
			b.classList.toggle('lbx-active', on);
			b.setAttribute('aria-pressed', on ? 'true' : 'false');
			b.disabled = lockPick;
		});

		/* OS 卡片：同步选中态 / 禁用 */
		el.osGrid.querySelectorAll('.lbx-os[data-os]').forEach(function(b) {
			var on = b.getAttribute('data-os') === sys.id;
			b.classList.toggle('lbx-active', on);
			b.setAttribute('aria-pressed', on ? 'true' : 'false');
			b.disabled = lockPick;
			var ck = b.querySelector('.lbx-os-check');
			if (ck) ck.textContent = on ? '✓' : '';
			var ar = b.querySelector('.lbx-os-arrow');
			if (ar) ar.textContent = on ? '已选择' : '点击选择 →';
		});
		/* 选择摘要 */
		var sumHtml = '<span class="lbx-sum-sys">' + escHtml(sys.name + ' ' + ver.label) + '</span>' +
			'<span>版本 ' + escHtml(ver.ver) + '</span><span>下载 ' + ver.size_mb + ' MB</span><span>预计占用 ' + ver.installed_mb + ' MB</span>' +
			(ver.codename ? '<span>' + escHtml(ver.codename) + '</span>' : '');
		setHTML(el.summary, sumHtml);

		/* 说明条 */
		var noteCls = 'lbx-install-note', noteTxt = '', noteWarn = false;
		if (busy && this.state.busy === 'install-start') {
			noteTxt = '正在启动安装任务，请稍候…';
		} else if (running) {
			noteTxt = '正在执行安装任务，完成后系统将自动切换为新系统并显示新的 IP。';
		} else if (this.state.failCount >= 2) {
			noteWarn = true;
			noteTxt = '暂时无法获取最新状态（状态可能已过期），安装操作已暂停；请先点击「刷新」重试。';
		} else if (busy) {
			noteTxt = '有操作正在进行，完成后可继续选择与安装。';
		} else if (!info.installed) {
			noteTxt = '当前未安装系统。确认后开始下载并部署 ' + sys.name + ' ' + ver.label + '，安装位置 ' + (diskDir || '/opt/linuxbox') + '，全过程自动完成。';
		} else if (diskChanged) {
			noteWarn = true;
			noteTxt = '将把 ' + sys.name + ' ' + ver.label + ' 全新安装到所选硬盘（' + diskDir + '/rootfs）；安装成功后原位置 ' + curDataDir + ' 的 LinuxBox 系统与数据会被清理，独立 IP 与 MAC 保持不变。';
		} else if (same) {
			noteWarn = true;
			noteTxt = '将重新安装当前系统：现有 rootfs 会被清空并重新下载解压，系统内的软件与数据会丢失；独立 IP 与网络配置保持不变。';
		} else {
			noteWarn = true;
			noteTxt = '将替换当前系统 ' + (info.os.name || (info.os.id + ' ' + info.os.ver)) + '：rootfs 目录会被清空并重新安装为 ' +
				sys.name + ' ' + ver.label + '；独立 IP 与 MAC 保持不变' + (info.custom_password ? '，新系统的 root 密码将重置为 OpenWrt root 密码或你在此填写的新密码。' : '。');
		}
		if (noteWarn) noteCls += ' lbx-warn';
		if (el.note.className !== noteCls) el.note.className = noteCls;
		var noteHtml = '<span class="lbx-note-ico" aria-hidden="true">' + noteIconSVG(noteWarn) + '</span><span>' + escHtml(noteTxt) + '</span>';
		setHTML(el.note, noteHtml);

		/* 底部粘性栏摘要 */
		var diskShort = this.diskShortName(disk);
		setHTML(el.dockInfo,
			'<b>' + escHtml(sys.name + ' ' + ver.label) + '</b>' +
			'<small>' + escHtml(ver.ver + ' · ' + diskShort + (info.installed && same ? ' · 重装当前系统' : '')) + '</small>');

		el.installCard.classList.toggle('lbx-busy', lockPick);
		if (el.pwOpt) el.pwOpt.disabled = running || busy;
		if (el.pwOptEye) el.pwOptEye.disabled = running || busy;

		this._syncDraftBtn();
		this.updateInstallButton();
		this.updateActionStates();
	},

	clearDraft: function() {
		if (!this.state || this.isBusy() || this.isJobRunning()) return;
		this._draftClear();
		var info = this.state.info, sel = this.state.sel;
		sel.disk = '';
		sel.diskDir = '';
		var isys = info.installed ? this.findSystem(info.os.id) : null;
		var iver = isys ? this.findVersion(isys, info.os.ver) : null;
		if (isys) {
			sel.os = isys.id;
			sel.ver = (iver || this.defVer(isys)).ver;
		} else if (this.state.catalog.systems && this.state.catalog.systems.length) {
			sel.os = this.state.catalog.default.os;
			sel.ver = this.state.catalog.default.ver;
		}
		this._osBuildKey = '';
		this._verKey = '';
		this.renderCatalog(document.getElementById('lbx-root'));
		this.updateInstallUI();
		this.toast('已清除草稿选择', 'info', 1800);
		if (this.el.btnInstall && !this.el.btnInstall.disabled) this.el.btnInstall.focus();
	},

	/* ---------- 动作按钮状态 ---------- */
	updateActionStates: function() {
		var el = this.el, info = this.state && this.state.info;
		if (!el || !info) return;
		var busy = !!this.state.busy;
		var job = this.isJobRunning();
		var stale = this.state.staleShown || this.state.failCount >= 2;
		var lock = busy || stale;
		var installed = !!info.installed, running = !!info.running;

		el.btnStart.disabled = lock || job || !installed || running;
		el.btnStop.disabled = lock || job || !installed || !running;
		el.btnRestart.disabled = lock || job || !installed || !running;
		el.btnPasswd.disabled = lock || job || !installed || this.state.busy === 'passwd';
		setText(el.btnPasswd, this.state.busy === 'passwd' ? '正在修改…' : '修改 root 密码');
		el.pwInput.disabled = !installed || this.state.busy === 'passwd' || stale;
		el.pwEye.disabled = !installed || this.state.busy === 'passwd' || stale;
		el.btnRefresh.disabled = false;
		setText(el.btnRefresh, this.state.refreshing ? '刷新中…' : '刷新');
		el.copySsh.disabled = !running || !info.ip;
		el.termBtn.disabled = lock || !installed || !running || !info.sshd || !info.ip;
		if (el.delBtn) {
			el.delBtn.disabled = lock || job || this.state.busy === 'remove';
			setText(el.delTxt, this.state.busy === 'remove' ? '正在删除…' : '删除子系统');
		}

		var cancelBtn = this.rootQ('#lbx-job-cancel');
		if (cancelBtn) {
			cancelBtn.disabled = lock || !job;
			setText(cancelBtn, this.state.busy === 'cancel' ? '正在取消…' : '取消安装');
		}

		/* 乐观反馈：密码 / 电源操作进行中 */
		if (this.state.busy === 'passwd') {
			setText(el.pwBadge, '正在修改…');
			if (el.pwBadge.className !== 'lbx-pill') el.pwBadge.className = 'lbx-pill';
		}
		if (this.state.busy === 'start' || this.state.busy === 'stop' || this.state.busy === 'restart') {
			el.badgeState.className = 'lbx-badge lbx-warnbadge lbx-pending';
			setText(el.badgeState, this.state.busy === 'start' ? '正在启动…' : (this.state.busy === 'stop' ? '正在停止…' : '正在重启…'));
		}

		this.updateInstallButton();
		this._syncDraftBtn();
	},

	/* ---------- 状态过期提示 ---------- */
	_updateStaleText: function() {
		if (!this.state || !this.state.staleShown || !this.el || !this.el.staleText) return;
		var age = this.state.lastOkAt ? Math.max(0, Math.floor((Date.now() - this.state.lastOkAt) / 1000)) : -1;
		var ageTxt = age < 0 ? '尚无有效状态' : (age >= 60 ? Math.floor(age / 60) + ' 分钟前' : age + ' 秒前');
		setText(this.el.staleText, '状态可能过期 · 上次更新于 ' + ageTxt + '，危险操作已暂停，点击「刷新」重试。');
	},

	updateStale: function(initial) {
		if (!this.el || !this.el.stale) return;
		var show = this.state.failCount >= 2;
		if (initial && !this.state.staleShown && !show) { this.el.stale.hidden = true; this._syncUpdatedText(); return; }
		if (this.state.staleShown === show) { this._updateStaleText(); return; }
		this.state.staleShown = show;
		this.el.stale.hidden = !show;
		if (show) {
			var self = this;
			if (!this.state.ageTimer) this.state.ageTimer = setInterval(function() { self._updateStaleText(); }, 1000);
		} else if (this.state.ageTimer) {
			clearInterval(this.state.ageTimer);
			this.state.ageTimer = null;
		}
		this._updateStaleText();
		this.updateActionStates();
		this.updateInstallUI();
		this._syncUpdatedText();
	},

	_syncUpdatedText: function() {
		if (!this.el || !this.el.updated) return;
		var t = this.state.lastOkAt ? new Date(this.state.lastOkAt) : null;
		var hh = function(n) { return (n < 10 ? '0' : '') + n; };
		setText(this.el.updated, t ? ('状态更新于 ' + hh(t.getHours()) + ':' + hh(t.getMinutes()) + ':' + hh(t.getSeconds())) : '尚无有效状态');
	},

	/* ---------- 信息渲染 ---------- */
	_advExec: function(args) {
		return fs.exec('/usr/sbin/linuxbox', this._subArgs(args)).then(function(res) {
			return { ok: !!(res && res.code === 0), out: String((res && res.stdout) || '').trim(), err: String((res && res.stderr) || '').trim() };
		});
	},

	/* 长耗时命令（备份/恢复）：临时把 LuCI RPC 默认 20s 超时放宽到 600s，避免大 rootfs 备份被前端提前中断 */
	_advExecLong: function(args) {
		var env = (typeof L !== 'undefined' && L && L.env) ? L.env : null;
		var old = env ? env.rpctimeout : undefined;
		if (env) env.rpctimeout = 600;
		var restore = function() {
			if (!env) return;
			if (old === undefined) { try { delete env.rpctimeout; } catch (e) { env.rpctimeout = old; } }
			else env.rpctimeout = old;
		};
		return this._advExec(args).then(function(r) { restore(); return r; }, function(e) { restore(); throw e; });
	},

	/* ---------- 资源限制 ---------- */
	syncLimits: function(info) {
		var el = this.el;
		if (!el || !el.limitMem) return;
		var lim = (info && info.limits) || {};
		if (!this._limitsDirty) {
			el.limitMem.value = Number(lim.mem_mb) > 0 ? String(lim.mem_mb) : '';
			el.limitCpu.value = Number(lim.cpu_pct) > 0 ? String(lim.cpu_pct) : '';
		}
		var eff = [];
		eff.push(Number(lim.mem_eff_mb) > 0 ? ('内存已生效 ' + lim.mem_eff_mb + ' MB') : '内存不限');
		eff.push(Number(lim.cpu_eff_pct) > 0 ? ('CPU 已生效 ' + lim.cpu_eff_pct + '%') : 'CPU 不限');
		var procs = Number(lim.procs) || 0;
		eff.push(procs > 0 ? ('已迁移 ' + procs + ' 个进程') : '尚未迁移进程');
		setText(el.limNote, eff.join(' · '));
	},

	saveLimits: function() {
		var self = this;
		var mem = Math.max(0, Math.floor(Number(this.el.limitMem.value) || 0));
		var cpu = Math.max(0, Math.floor(Number(this.el.limitCpu.value) || 0));
		if (isNaN(mem) || isNaN(cpu)) { this.toast('请输入有效的数值', 'warn'); return; }
		this.el.btnSaveLimits.disabled = true;
		this._advExec(['limits', String(mem), String(cpu)]).then(function(r) {
			self.el.btnSaveLimits.disabled = false;
			if (!r.ok) { self.toast('保存失败：' + (r.err || r.out || '未知错误'), 'err', 4000); return; }
			self._limitsDirty = false;
			self.toast('资源限制已保存并写入 cgroup', 'ok', 3000);
			self.refresh(true);
		}).catch(function(e) {
			self.el.btnSaveLimits.disabled = false;
			self.toast('保存失败：' + (e && e.message ? e.message : e), 'err', 3500);
		});
	},

	/* 立即生效：把已运行的子系统进程迁移进 cgroup limits 分组（后端 limits 命令会重新写入并迁移） */
	syncLimitsToCg: function() {
		var self = this;
		var mem = Number(this.el.limitMem.value) > 0 ? Math.floor(Number(this.el.limitMem.value)) : 0;
		var cpu = Number(this.el.limitCpu.value) > 0 ? Math.floor(Number(this.el.limitCpu.value)) : 0;
		this.el.btnSyncLimitsCg.disabled = true;
		this._advExec(['limits', String(mem), String(cpu)]).then(function(r) {
			self.el.btnSyncLimitsCg.disabled = false;
			if (!r.ok) { self.toast('迁移失败：' + (r.err || r.out || '未知错误'), 'err', 4000); return; }
			self.toast('已把子系统进程并入资源限制分组', 'ok', 3000);
			self.refresh(true);
		}).catch(function(e) {
			self.el.btnSyncLimitsCg.disabled = false;
			self.toast('迁移失败：' + (e && e.message ? e.message : e), 'err', 3500);
		});
	},

	/* ---------- 主机名 ---------- */
	syncHostname: function(info) {
		var el = this.el;
		if (!el || !el.hostName) return;
		if (document.activeElement === el.hostName) return;
		var h = info && info.hostname ? String(info.hostname) : '';
		if (h && el.hostName.value !== h) el.hostName.value = h;
		setText(el.hostNote, h ? ('当前主机名：' + h) : '');
	},

	saveHostname: function() {
		var self = this;
		var v = String(this.el.hostName.value || '').trim().replace(/[^A-Za-z0-9._-]/g, '');
		if (!v) { this.toast('主机名不能为空（仅字母、数字、点、短横线、下划线）', 'warn', 3000); return; }
		if (v.length > 63) { this.toast('主机名最多 63 个字符', 'warn', 3000); return; }
		this.el.btnSaveHost.disabled = true;
		this._advExec(['hostname', v]).then(function(r) {
			self.el.btnSaveHost.disabled = false;
			if (!r.ok) { self.toast('保存主机名失败：' + (r.err || r.out || '未知错误'), 'err', 4000); return; }
			self.toast('主机名已更新为 ' + v + '（子系统内生效）', 'ok', 3000);
			self.refresh(true);
		}).catch(function(e) {
			self.el.btnSaveHost.disabled = false;
			self.toast('保存主机名失败：' + (e && e.message ? e.message : e), 'err', 3500);
		});
	},

	/* ---------- 子系统日志 ---------- */
	_logSources: null,
	loadLogSources: function(force) {
		var self = this;
		if (!force && this._logSources) return Promise.resolve(this._logSources);
		return this._advExec(['logs']).then(function(r) {
			var list = [];
			if (r.ok) { try { list = (JSON.parse(r.out) || {}).sources || []; } catch (e) { list = []; } }
			self._logSources = list;
			var sel = self.el && self.el.logSrc;
			if (sel) {
				var cur = sel.value;
				while (sel.firstChild) sel.removeChild(sel.firstChild);
				for (var i = 0; i < list.length; i++) sel.appendChild(E('option', { value: list[i].id }, list[i].name || list[i].id));
				// 保留上次选中的源；不存在则选第一个
				var ok = false;
				for (var j = 0; j < list.length; j++) if (list[j].id === cur) ok = true;
				if (ok) sel.value = cur; else if (list.length) sel.value = list[0].id;
			}
			return list;
		}).catch(function() { return []; });
	},
	refreshLogs: function() {
		var self = this;
		var sel = this.el && this.el.logSrc;
		var src = sel ? sel.value : 'linuxbox';
		if (!src) return;
		if (this.el.btnLogRefresh) this.el.btnLogRefresh.disabled = true;
		this._advExec(['logs', src, '200']).then(function(r) {
			if (self.el.btnLogRefresh) self.el.btnLogRefresh.disabled = false;
			var txt = r.ok ? (r.out || '') : ('读取失败：' + (r.err || r.out || '未知错误'));
			if (self.el.logView) self.el.logView.textContent = txt || '（暂无日志）';
			if (self.el.logView) self.el.logView.scrollTop = self.el.logView.scrollHeight;
			setText(self.el.logNote, src === 'linuxbox' ? '宿主 syslog 中 LinuxBox 相关记录' : (src === 'kernel' ? '内核 dmesg（与宿主共享内核）' : ('/var/log/' + src)));
		}).catch(function(e) {
			if (self.el.btnLogRefresh) self.el.btnLogRefresh.disabled = false;
			if (self.el.logView) self.el.logView.textContent = '读取失败：' + (e && e.message ? e.message : e);
		});
	},
	_bindLogs: function() {
		var self = this;
		if (this.el.logSrc) this.el.logSrc.addEventListener('change', function() { self.refreshLogs(); });
		if (this.el.btnLogRefresh) this.el.btnLogRefresh.addEventListener('click', function() {
			self._logSources = null;
			self.loadLogSources(true).then(function() { self.refreshLogs(); });
		});
	},

	/* ---------- 快照备份 ---------- */
	refreshBackups: function() {
		var self = this;
		if (!this.el || !this.el.backupSel) return;
		this._advExec(['backups']).then(function(r) {
			if (!r.ok) return;
			var list = [];
			try { list = JSON.parse(r.out) || []; } catch (e) { list = []; }
			self._backups = list;
			var sel = self.el.backupSel;
			while (sel.firstChild) sel.removeChild(sel.firstChild);
			if (!list.length) {
				sel.appendChild(E('option', { value: '' }, '暂无备份'));
				sel.disabled = true;
				self.syncBackupActions();
				setText(self.el.backupInfo, '');
				return;
			}
			sel.disabled = false;
			for (var i = 0; i < list.length; i++) {
				var b = list[i];
				var label = (b.name || '') + ' · ' + fmtBytes(Number(b.size) || 0) + (b.mtime ? (' · ' + b.mtime) : '');
				sel.appendChild(E('option', { value: b.name || '' }, label));
			}
			/* 选项插入后再同步按钮可用态（此时 sel.value 才有效） */
			self.syncBackupActions();
			setText(self.el.backupInfo, '共 ' + list.length + ' 个备份，位置：备份目录 backups/');
		}).catch(function() {});
	},

	makeBackup: function() {
		var self = this;
		var info = this.state && this.state.info;
		if (!info || !info.running) { this.toast('请先启动子系统再备份', 'warn', 3000); return; }
		this.el.btnBackup.disabled = true;
		this.el.btnBackup.textContent = '备份中…';
		var name = 'lbx-' + new Date().toISOString().replace(/[-:T]/g, '').slice(0, 14) + '.tar.gz';
		this._advExecLong(['backup', name]).then(function(r) {
			self.el.btnBackup.disabled = false;
			self.el.btnBackup.textContent = '立即备份';
			if (!r.ok) { self.toast('备份失败：' + (r.err || r.out || '未知错误'), 'err', 5000); return; }
			self.toast('备份完成：' + name, 'ok', 4000);
			self.refreshBackups();
		}).catch(function(e) {
			self.el.btnBackup.disabled = false;
			self.el.btnBackup.textContent = '立即备份';
			self.toast('备份失败：' + (e && e.message ? e.message : e), 'err', 4000);
		});
	},

	restoreBackup: function() {
		var self = this;
		var name = this.el.backupSel ? this.el.backupSel.value : '';
		if (!name) { this.toast('请选择要恢复的备份', 'warn', 2500); return; }
		this.modalConfirm('从备份恢复子系统', '将用备份「' + name + '」覆盖当前 rootfs（先自动停止子系统，完成后重新启动）。当前系统文件会被替换，请确认已做好备份。', '停止并恢复', 'danger', function() {
			self.toast('正在恢复，请稍候…', 'warn', 4000);
			self._advExecLong(['restore', name, '--force']).then(function(r) {
				if (!r.ok) { self.toast('恢复失败：' + (r.err || r.out || '未知错误'), 'err', 6000); return; }
				self.toast('恢复完成，子系统已重新启动', 'ok', 4500);
				self.refresh(true);
			}).catch(function(e) {
				self.toast('恢复失败：' + (e && e.message ? e.message : e), 'err', 4000);
			});
		}, '取消');
	},

	deleteBackup: function() {
		var self = this;
		var name = this.el.backupSel ? this.el.backupSel.value : '';
		if (!name) { this.toast('请选择要删除的备份', 'warn', 2500); return; }
		this.modalConfirm('删除备份', '将永久删除备份「' + name + '」，删除后无法恢复。', '删除备份', 'danger', function() {
			self._advExec(['backup-rm', name]).then(function(r) {
				if (!r.ok) { self.toast('删除失败：' + (r.err || r.out || '未知错误'), 'err', 5000); return; }
				self.toast('已删除备份：' + name, 'ok', 3500);
				self.refreshBackups();
			}).catch(function(e) {
				self.toast('删除失败：' + (e && e.message ? e.message : e), 'err', 4000);
			});
		}, '取消');
	},

	/* 备份按钮可用态同步（无备份时全部禁用） */
	syncBackupActions: function() {
		var sel = this.el.backupSel;
		var has = !!(sel && !sel.disabled && sel.options && sel.options.length && sel.value);
		if (this.el.btnRestore) this.el.btnRestore.disabled = !has;
		if (this.el.btnBackupDel) this.el.btnBackupDel.disabled = !has;
		if (this.el.btnBackupDl) this.el.btnBackupDl.disabled = !has;
		if (this.el.btnBackupRen) this.el.btnBackupRen.disabled = !has;
	},

	downloadBackup: function() {
		var self = this;
		var name = this.el.backupSel ? this.el.backupSel.value : '';
		if (!name) { this.toast('请选择要下载的备份', 'warn', 2500); return; }
		var url = '/cgi-bin/lbx-backup?name=' + encodeURIComponent(name);
		/* 用 fetch 取二进制再触发保存：避免部分主题拦截 <a download> 或页面 CSP 限制导航 */
		this.toast('正在准备下载：' + name, 'ok', 3000);
		fetch(url, { method: 'GET', credentials: 'same-origin', cache: 'no-store' }).then(function(res) {
			if (!res.ok) return res.text().then(function(t) { throw new Error(t || ('HTTP ' + res.status)); });
			return res.blob();
		}).then(function(blob) {
			var burl = URL.createObjectURL(blob);
			var a = document.createElement('a');
			a.href = burl;
			a.download = name;
			a.style.display = 'none';
			document.body.appendChild(a);
			a.click();
			setTimeout(function() {
				if (a.parentNode) a.parentNode.removeChild(a);
				try { URL.revokeObjectURL(burl); } catch (e) { /* ignore */ }
			}, 4000);
			self.toast('已开始下载：' + name, 'ok', 3000);
		}).catch(function(e) {
			self.toast('下载失败：' + (e && e.message ? e.message : e), 'err', 4500);
		});
	},

	renameBackup: function() {
		var self = this;
		var old = this.el.backupSel ? this.el.backupSel.value : '';
		if (!old) { this.toast('请选择要重命名的备份', 'warn', 2500); return; }
		var base = old.replace(/\.(tar\.gz|tgz)$/i, '');
		var suffix = (old.match(/\.(tar\.gz|tgz)$/i) || ['.tar.gz'])[0];
		this.modalPrompt('重命名备份', '输入新的备份文件名（仅支持字母、数字、. _ - 和空格，自动保留扩展名）。', base, '重命名', function(val) {
			var nv = String(val || '').trim();
			if (!nv) { self.toast('文件名不能为空', 'warn', 2500); return; }
			if (!/\.(tar\.gz|tgz)$/i.test(nv)) nv += suffix;
			if (nv === old) { self.toast('文件名未变化', 'warn', 2000); return; }
			self._advExec(['backup-rename', old, nv]).then(function(r) {
				if (!r.ok) { self.toast('重命名失败：' + (r.err || r.out || '未知错误'), 'err', 5000); return; }
				self.toast('已重命名为：' + nv, 'ok', 3500);
				self.refreshBackups();
			}).catch(function(e) { self.toast('重命名失败：' + (e && e.message ? e.message : e), 'err', 4000); });
		}, '取消');
	},

	/* ---------- 子系统文件管理 ---------- */
	_fmApi: function(action, path, body) {
		var url = '/cgi-bin/lbx-files?action=' + encodeURIComponent(action) + '&path=' + encodeURIComponent(path);
		if (action === 'write' || action === 'delete') {
			return fetch(url, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'text/plain; charset=utf-8' }, body: body == null ? '' : body }).then(function(res) {
				return res.json().then(function(j) { return { ok: res.ok && !j.error, data: j, err: j && j.error ? j.error : ('HTTP ' + res.status) }; });
			});
		}
		return fetch(url, { method: 'GET', credentials: 'same-origin', cache: 'no-store' }).then(function(res) {
			return res.json().then(function(j) { return { ok: res.ok && !j.error, data: j, err: j && j.error ? j.error : ('HTTP ' + res.status) }; });
		});
	},

	fmNormDir: function(p) {
		p = String(p || '').trim() || '/';
		if (p.charAt(0) !== '/') p = '/' + p;
		// 去掉尾部斜杠（根目录除外）
		while (p.length > 1 && p.charAt(p.length - 1) === '/') p = p.slice(0, -1);
		return p;
	},

	fmOpen: function(path) {
		var self = this;
		if (!this.el || !this.el.fmList) return;
		path = this.fmNormDir(path);
		this._fmPath = path;
		if (this.el.fmPath) this.el.fmPath.value = path;
		setText(this.el.fmList, '加载中…');
		this._fmApi('list', path).then(function(r) {
			if (self._fmPath !== path) return;
			if (!r.ok) {
				// 已装好且目录可读但白名单外 → 清空列表并提示，不弹 toast 打扰
				setText(self.el.fmList, r.err || '无法读取目录');
				return;
			}
			self.fmRender(r.data);
		}).catch(function(e) {
			setText(self.el.fmList, '加载失败：' + (e && e.message ? e.message : e));
		});
	},

	fmUp: function() {
		var p = this._fmPath || '/etc';
		if (p === '/' || p.length <= 1) return;
		var idx = p.lastIndexOf('/');
		var parent = idx <= 0 ? '/' : p.slice(0, idx);
		this.fmOpen(parent);
	},

	fmRender: function(data) {
		var self = this;
		var box = this.el.fmList;
		while (box.firstChild) box.removeChild(box.firstChild);
		var entries = (data && data.entries) || [];
		// 排序：目录在前，再按名称
		entries = entries.slice().sort(function(a, b) {
			var ta = a.type === 'dir' ? 0 : 1, tb = b.type === 'dir' ? 0 : 1;
			if (ta !== tb) return ta - tb;
			return String(a.name || '').toLowerCase() < String(b.name || '').toLowerCase() ? -1 : 1;
		});
		if (!entries.length) {
			box.appendChild(E('div', { 'class': 'lbx-fm-empty' }, '空目录'));
			return;
		}
		for (var i = 0; i < entries.length; i++) {
			(function(en) {
				var nm = String(en.name || '');
				var path = (data.path === '/' ? '' : data.path) + '/' + nm;
				var ico = en.type === 'dir' ? '▸' : (en.type === 'link' ? '↪' : '·');
				var cls = 'lbx-fm-item' + (en.type === 'dir' ? ' lbx-fm-dir' : '');
				var sizeTxt = en.type === 'file' ? fmtBytes(en.size) : (en.type === 'link' ? ('-> ' + (en.target || '')) : '');
				var acts = [];
				var isRo = !!en.ro;
				if (en.type === 'file' || en.type === 'link') {
					acts.push(E('button', { type: 'button', 'class': 'lbx-btn lbx-btn-ghost lbx-btn-mini lbx-fm-act', 'data-act': 'edit', 'data-path': path, title: isRo ? '只读查看' : '查看/编辑' }, isRo ? '查看' : '编辑'));
				}
				if (isRo) {
					acts.push(E('span', { 'class': 'lbx-fm-ro', title: '关键系统文件，页面内只读' }, '只读'));
				} else {
					acts.push(E('button', { type: 'button', 'class': 'lbx-btn lbx-btn-danger-ghost lbx-btn-mini lbx-fm-act', 'data-act': 'del', 'data-path': path, title: '删除' }, '删除'));
				}
				box.appendChild(E('div', { 'class': cls, 'data-path': path, 'data-type': en.type || 'file' }, [
					E('span', { 'class': 'lbx-fm-ico', 'aria-hidden': 'true' }, ico),
					E('span', { 'class': 'lbx-fm-name' }, nm),
					E('span', { 'class': 'lbx-fm-meta' }, [ sizeTxt, en.mtime ? (' · ' + en.mtime) : '' ].filter(Boolean).join('')),
					E('span', { 'class': 'lbx-fm-acts' }, acts)
				]));
			})(entries[i]);
		}
	},

	fmListClick: function(ev) {
		var actBtn = ev.target && ev.target.closest ? ev.target.closest('.lbx-fm-act') : null;
		if (actBtn) {
			var act = actBtn.getAttribute('data-act');
			var path = actBtn.getAttribute('data-path');
			if (act === 'edit') this.fmEdit(path);
			else if (act === 'del') this.fmDelete(path);
			return;
		}
		var item = ev.target && ev.target.closest ? ev.target.closest('.lbx-fm-item') : null;
		if (!item) return;
		if (item.getAttribute('data-type') === 'dir') {
			this.fmOpen(item.getAttribute('data-path'));
		} else if (item.getAttribute('data-type') === 'file') {
			this.fmEdit(item.getAttribute('data-path'));
		}
	},

	fmEdit: function(path) {
		var self = this;
		this._fmEditPath = path;
		this._fmApi('read', path).then(function(r) {
			if (!r.ok) { self.toast('无法打开文件：' + (r.err || '未知错误'), 'err', 4000); return; }
			self.fmOpenEditor(path, (r.data && r.data.content) || '', (r.data && r.data.size) || 0);
		}).catch(function(e) { self.toast('无法打开文件：' + (e && e.message ? e.message : e), 'err', 4000); });
	},

	fmIsReadonlyPath: function(path) {
		return /^\/(etc\/passwd|etc\/shadow|etc\/gshadow|etc\/sudoers|etc\/ssh\/sshd_config|etc\/ssh\/ssh_host_[^/]*)$/.test(String(path || ''));
	},

	fmOpenEditor: function(path, content, size) {
		if (!this.el.fmEditor) return;
		this.el.fmEditor.hidden = false;
		var ro = this.fmIsReadonlyPath(path);
		setText(this.el.fmEditorTitle, (ro ? '只读查看：' : '编辑：') + path);
		this.el.fmContent.value = content;
		this.el.fmSave.disabled = ro;
		this.el.fmSave.textContent = ro ? '只读文件' : '保存';
		setText(this.el.fmEditorNote, fmtBytes(size) + (ro ? ' · 关键系统文件，页面内不允许修改' : ' · 保存后立即写入子系统'));
		try { this.el.fmContent.focus(); } catch (e) { /* ignore */ }
	},

	fmCloseEditor: function() {
		if (this.el.fmEditor) this.el.fmEditor.hidden = true;
		this._fmEditPath = '';
	},

	fmSave: function() {
		var self = this;
		var path = this._fmEditPath;
		if (!path) { this.toast('没有打开的文件', 'warn', 2500); return; }
		var content = this.el.fmContent ? this.el.fmContent.value : '';
		this.el.fmSave.disabled = true;
		this._fmApi('write', path, content).then(function(r) {
			self.el.fmSave.disabled = self.fmIsReadonlyPath(path);
			if (!r.ok) { self.toast('保存失败：' + (r.err || '未知错误'), 'err', 5000); return; }
			self.toast('已保存：' + path, 'ok', 3000);
			setText(self.el.fmEditorNote, '已保存 · ' + fmtBytes(content.length));
		}).catch(function(e) {
			self.el.fmSave.disabled = self.fmIsReadonlyPath(path);
			self.toast('保存失败：' + (e && e.message ? e.message : e), 'err', 4000);
		});
	},

	fmDelete: function(path) {
		var self = this;
		this.modalConfirm('删除子文件', '将永久删除「' + path + '」（文件或空目录），无法恢复。', '删除', 'danger', function() {
			self._fmApi('delete', path, '').then(function(r) {
				if (!r.ok) { self.toast('删除失败：' + (r.err || '未知错误'), 'err', 5000); return; }
				self.toast('已删除：' + path, 'ok', 3000);
				if (self._fmEditPath === path) self.fmCloseEditor();
				self.fmOpen(self._fmPath || '/etc');
			}).catch(function(e) { self.toast('删除失败：' + (e && e.message ? e.message : e), 'err', 4000); });
		}, '取消');
	},

	/* ---------- 服务控制 ---------- */
	loadServices: function(force) {
		var self = this;
		if (!this.el || !this.el.svcList) return;
		if (!force && this._svcLoading) return;
		if (!force && this._svcAt && (Date.now() - this._svcAt) < 15000) return;
		this._svcLoading = true;
		this._svcAt = Date.now();
		this._advExec(['services']).then(function(r) {
			self._svcLoading = false;
			if (!r.ok) { setText(self.el.svcNote, '读取失败'); return; }
			var list = [];
			try { list = JSON.parse(r.out) || []; } catch (e) { list = []; }
			self._renderServices(list);
		}).catch(function() { self._svcLoading = false; });
	},

	_renderServices: function(list) {
		var self = this;
		var box = this.el.svcList;
		while (box.firstChild) box.removeChild(box.firstChild);
		var info = this.state.info || {};
		var runnable = !!info.running;
		var isSystemd = list.length && list[0].manager === 'systemd-offline';
		var isRunit = list.length && list[0].manager === 'runit';
		setText(this.el.svcNote, list.length ? ('共 ' + list.length + ' 个服务' + (isSystemd ? '（systemd 发行版：可管理开机自启；启停仅 sshd，其余 systemd 服务需在子系统内操作）' : (isRunit ? '（runit 发行版：可管理开机自启；启停仅 sshd）' : (runnable ? '' : '（子系统未运行，仅可查看/启停自启）')))) : '未发现服务');
		if (!list.length) {
			box.appendChild(E('div', { 'class': 'lbx-hint' }, '子系统内没有 /etc/init.d 服务（部分精简镜像默认不带服务管理）'));
			return;
		}
		for (var i = 0; i < list.length; i++) {
			(function(sv) {
				var st = E('span', { 'class': 'lbx-svc-state ' + (sv.running ? 'on' : 'off') }, sv.running ? '运行中' : '已停止');
				var en = E('span', { 'class': 'lbx-svc-state ' + (sv.enabled ? 'on' : 'off') }, sv.enabled ? '已设自启' : '未设自启');
				var bStart = E('button', { 'class': 'lbx-btn lbx-btn-mini', type: 'button' }, '启动');
				var bStop = E('button', { 'class': 'lbx-btn lbx-btn-mini', type: 'button' }, '停止');
				var bEn = E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button' }, sv.enabled ? '取消自启' : '设自启');
				var sysd = sv.manager === 'systemd-offline' || sv.manager === 'runit';
				var sysdRun = sysd && /^(sshd|ssh)(\.service)?$/.test(sv.name || '');
				bStart.disabled = !runnable || sv.running || (sysd && !sysdRun);
				bStop.disabled = !runnable || !sv.running || (sysd && !sysdRun);
				if (sysd && !sysdRun) { bStart.title = 'systemd 未作为 PID1 运行，无法在页面启停此服务'; bStop.title = bStart.title; }
				var doAct = function(act) {
					self._advExec(['service', act, sv.name]).then(function(r) {
						if (!r.ok) { self.toast(sv.name + ' ' + act + ' 失败：' + (r.err || r.out || ''), 'err', 4000); return; }
						self.toast(sv.name + '：' + act + ' 成功', 'ok', 2500);
						self._svcAt = 0;
						self.loadServices(true);
					}).catch(function(e) { self.toast(sv.name + ' 操作失败：' + (e && e.message ? e.message : e), 'err', 3500); });
				};
				bStart.addEventListener('click', function() { doAct('start'); });
				bStop.addEventListener('click', function() { doAct('stop'); });
				bEn.addEventListener('click', function() { doAct(sv.enabled ? 'disable' : 'enable'); });
				box.appendChild(E('div', { 'class': 'lbx-svc-item' }, [
					E('div', { 'class': 'lbx-svc-main' }, [ E('b', { 'class': 'lbx-svc-name' }, sv.name), E('span', { 'class': 'lbx-svc-desc' }, sv.desc || '') ]),
					E('div', { 'class': 'lbx-svc-badges' }, [ st, en ]),
					E('div', { 'class': 'lbx-svc-acts' }, [ bStart, bStop, bEn ])
				]));
			})(list[i]);
		}
	},

	applyInfo: function(info) {
		this.state.info = info;
		this._checkUiVer(info);
		var el = this.el;
		var host = info.host || {};
		var job = info.job || {};

		/* 任务完成检测：以 job 签名判断，兼容轮询间隙内就已结束的快速任务 */
		var jobSig = job.done ? [
			job.started_at || '', job.os || '', job.ver || '', job.ok ? '1' : '0', job.phase || ''
		].join('|') : '';
		var jobFinishedNow = !!(job.done && jobSig && jobSig !== this.state.jobDoneSig);
		if (job.done && jobSig) this.state.jobDoneSig = jobSig;
		var wasRunning = this.state.jobPrevRunning;
		this.state.jobPrevRunning = !!job.running;
		if (jobFinishedNow || (wasRunning && !job.running)) {
			if (job.ok) {
				this._draftClear();
				if (job.os && job.ver) {
					var sys = this.findSystem(job.os);
					if (sys) {
						this.state.sel.os = job.os;
						this.state.sel.ver = (this.findVersion(sys, job.ver) || this.defVer(sys)).ver;
						this._verKey = '';
						this._osBuildKey = '';
					}
				}
				this.toast('系统安装完成' + (info.ip ? ' · IP ' + info.ip : ''), 'ok', 5000);
				this.renderCatalog(el.root || document.getElementById('lbx-root'));
				this.announce('系统安装完成', true);
				/* 子系统切换栏即时更新（已安装 / 运行中 / 版本号），无需刷新页面 */
				this._reloadSubs(info);
				var selfDone = this;
				window.setTimeout(function() {
					if (selfDone.state && !selfDone.isJobRunning()) selfDone.refresh(false);
				}, 1200);
			} else if (job.phase === 'cancelled') {
				this.toast('已取消安装任务', 'warn', 3500);
				this.announce('安装已取消', true);
			} else {
				this.toast('安装未完成：' + (job.message || '未知错误'), 'err', 6000);
				this.announce('安装失败，请查看任务日志', true);
			}
		}

		/* ---------- Hero ---------- */
		var stateTxt, stateCls;
		if (!info.installed) { stateTxt = '未安装'; stateCls = 'lbx-badge lbx-off'; }
		else if (info.running) { stateTxt = '● 运行中'; stateCls = 'lbx-badge lbx-ok'; }
		else { stateTxt = '○ 已停止'; stateCls = 'lbx-badge lbx-warnbadge'; }
		el.badgeState.className = stateCls;
		setText(el.badgeState, stateTxt);
		setText(el.badgeOs, info.installed ? (info.os.name || (info.os.id + ' ' + info.os.ver)) : '等待部署');

		el.heroInstalled.style.display = info.installed ? '' : 'none';
		el.heroEmpty.style.display = info.installed ? 'none' : '';
		if (info.installed) {
			setText(el.heroIp, info.running && info.ip ? info.ip : '—');
			var subHtml;
			if (info.running) {
				var gw = info.gateway ? ('网关 ' + info.gateway) : '';
				subHtml = '<b>ssh root@' + escHtml(info.ip || '') + '</b>' +
					(info.sshd ? '<span class="lbx-ssh-ok">SSH 已就绪</span>' : '<span class="lbx-ssh-bad">SSH 未就绪</span>') +
					(gw ? '<span>' + escHtml(gw) + '</span>' : '') +
					'<span>' + escHtml(info.os.name || '') + '</span>';
			} else {
				subHtml = '<span>系统已停止，点击下方「启动」恢复网络与 SSH</span>';
			}
			setHTML(el.heroSub, subHtml);
			el.copySsh.style.display = (info.running && info.ip) ? '' : 'none';
		}

		setText(el.stripOs, info.installed ? (info.os.name || (info.os.id + ' ' + info.os.ver)) : '未安装');
		setText(el.stripUp, info.installed ? (info.running ? fmtDur(info.uptime) : '已停止') : '—');
		setText(el.stripSize, info.installed ? fmtKB(info.rootfs_kb) : '—');
		setText(el.stripSsh, info.installed ? (info.sshd ? '运行中' : '未运行') : '—');

		/* ---------- 高级设置联动 ---------- */
		this._syncSubbar(info);
		this._renderSubChipsCached();
		this.syncLimits(info);
		this.syncHostname(info);
		if (info.installed) { this.refreshBackups(); this.loadServices(false); if (!this._fmLoaded) { this._fmLoaded = true; this.fmOpen('/etc'); } }
		if (info.installed && !this._logsLoaded) {
			this._logsLoaded = true;
			var selfLogs = this;
			this.loadLogSources(true).then(function() { selfLogs.refreshLogs(); });
		}

		/* ---------- 图表 ---------- */
		var total = Number(host.disk_total_kb) || 0, free = Number(host.disk_free_kb) || 0;
		var used = Math.max(0, total - free);
		var usedPct = total > 0 ? clampNum(used / total * 100, 0, 100) : 0;
		this.setRing('disk', usedPct);
		var vDisk = this.rootQ('#lbx-v-disk'); if (vDisk) setText(vDisk, Math.round(usedPct) + '%');
		var dFree = this.rootQ('#lbx-disk-free'); if (dFree) setText(dFree, fmtKB(free));
		var dBar = this.rootQ('#lbx-disk-bar'); setWidth(dBar, usedPct);
		var dSub = this.rootQ('#lbx-disk-sub');
		if (dSub) { var dSubTxt = '已用 ' + fmtKB(used) + ' / 共 ' + fmtKB(total); setText(dSub, dSubTxt); dSub.title = dSubTxt + ' · ' + ((host.data_dir) || '/opt/linuxbox'); }

		var memT = Number(host.mem_total_kb) || 0, memA = Number(host.mem_avail_kb) || 0;
		var memU = Math.max(0, memT - memA);
		var memPct = memT > 0 ? clampNum(memU / memT * 100, 0, 100) : 0;
		this.setRing('mem', memPct);
		var vMem = this.rootQ('#lbx-v-mem'); if (vMem) setText(vMem, Math.round(memPct) + '%');
		var mAvail = this.rootQ('#lbx-mem-avail'); if (mAvail) setText(mAvail, fmtKB(memA));
		var mBar = this.rootQ('#lbx-mem-bar'); setWidth(mBar, memPct);
		var mSub = this.rootQ('#lbx-mem-sub');
		if (mSub) { var mSubTxt = '已用 ' + fmtKB(memU) + ' / 共 ' + fmtKB(memT) + ' · 与 OpenWrt 共享'; setText(mSub, mSubTxt); mSub.title = mSubTxt; }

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
		var vCpu = this.rootQ('#lbx-v-cpu'); if (vCpu) setText(vCpu, String(Math.round(cpuNow)));
		this.drawSpark();
		var cCores = this.rootQ('#lbx-cpu-cores'); if (cCores) setText(cCores, ((host.cores || 0) || '—') + ' 核');
		var cSub = this.rootQ('#lbx-cpu-sub');
		if (cSub) { var cSubTxt = '负载 ' + (host.load1 != null ? host.load1 : '—') + ' · ' + (host.kernel || 'Linux'); setText(cSub, cSubTxt); cSub.title = cSubTxt; }

		/* rootfs 占用 */
		var rkb = Number(info.rootfs_kb) || 0;
		var rPct = (rkb > 0 && free > 0) ? clampNum(rkb / (rkb + free) * 100, 0, 100) : 0;
		this.setRing('root', rPct);
		var vRoot = this.rootQ('#lbx-v-root');
		if (vRoot) {
			if (rkb >= 1024) { setText(vRoot, (rkb / 1024).toFixed(0)); var ru = this.rootQ('#lbx-v-root-unit'); if (ru) setText(ru, 'MB'); }
			else { setText(vRoot, String(rkb)); var ru2 = this.rootQ('#lbx-v-root-unit'); if (ru2) setText(ru2, 'MB'); }
		}
		var rOs = this.rootQ('#lbx-root-os'); if (rOs) setText(rOs, info.installed ? (info.os.name || '已安装') : '未安装');
		var rCap = this.rootQ('#lbx-root-cap'); if (rCap) setText(rCap, info.installed ? ('rootfs 占用 · ' + (info.os.ver || '')) : '等待安装系统');
		var rBar = this.rootQ('#lbx-root-bar'); setWidth(rBar, Math.max(rPct, info.installed ? 4 : 0));
		var rSub = this.rootQ('#lbx-root-sub');
		if (rSub) { var rSubTxt = info.installed ? ('系统盘剩余 ' + fmtKB(free) + ' · 占比 ' + rPct.toFixed(1) + '%') : '尚未部署根文件系统'; setText(rSub, rSubTxt); rSub.title = rSubTxt; }

		/* ---------- root 密码状态 ---------- */
		var pwBadge = el.pwBadge;
		if (!info.installed) { setText(pwBadge, '未安装'); pwBadge.className = 'lbx-pill lbx-pill-off'; }
		else if (info.custom_password) { setText(pwBadge, '已自定义密码'); pwBadge.className = 'lbx-pill lbx-pill-ok'; }
		else { setText(pwBadge, '默认：同 OpenWrt root'); pwBadge.className = 'lbx-pill'; }

		/* ---------- 控制信息 ---------- */
		var ipTxt = info.running && info.ip ? info.ip : '—';
		setText(el.cmdIp, ipTxt);
		setText(el.cmdIp2, ipTxt);

		/* ---------- 安装说明 / 按钮 / 任务面板 ---------- */
		this.updateInstallUI();
		this.updateJobPanel(job);
		this.updateActionStates();
		this._syncUpdatedText();
		this._saveSnap(false);
	},

	rootQ: function(sel) {
		var r = (this.el && this.el.root) || document.getElementById('lbx-root');
		return r ? r.querySelector(sel) : null;
	},

	setRing: function(id, pct) {
		var r = this.rootQ('#lbx-ring-' + id);
		if (!r) return;
		pct = clampNum(pct, 0, 100);
		var rounded = Math.round(pct * 10) / 10;
		if (!this._ringCache) this._ringCache = {};
		if (this._ringCache[id] === rounded) return;
		this._ringCache[id] = rounded;
		r.style.strokeDashoffset = String(RING_C * (1 - rounded / 100));
	},

	drawSpark: function() {
		var hist = this.state.cpuHist.slice();
		if (!hist.length) hist = [0];
		if (hist.length === 1) hist = [hist[0], hist[0]];
		/* 按实际样本数铺满整宽：样本少时也不会在右侧挤成一小段 */
		var W = 260, H = 64, padT = 8, padB = 4;
		var n = hist.length;
		var pts = [];
		for (var i = 0; i < n; i++) {
			var x = n > 1 ? (i / (n - 1)) * W : W;
			var v = clampNum(hist[i], 0, 100);
			var y = (H - padB) - (v / 100) * (H - padT - padB);
			pts.push([x, y]);
		}
		function f(v) { return v.toFixed(1); }
		var line = 'M' + f(pts[0][0]) + ' ' + f(pts[0][1]);
		if (n === 2) {
			line += ' L' + f(pts[1][0]) + ' ' + f(pts[1][1]);
		} else {
			/* 二次贝塞尔平滑曲线：控制点取样本点，端点取相邻点中点 */
			for (var k = 1; k < n - 1; k++) {
				var mx = (pts[k][0] + pts[k + 1][0]) / 2;
				var my = (pts[k][1] + pts[k + 1][1]) / 2;
				line += ' Q' + f(pts[k][0]) + ' ' + f(pts[k][1]) + ' ' + f(mx) + ' ' + f(my);
			}
			line += ' L' + f(pts[n - 1][0]) + ' ' + f(pts[n - 1][1]);
		}
		var area = line + ' L' + f(pts[n - 1][0]) + ' ' + H + ' L' + f(pts[0][0]) + ' ' + H + ' Z';
		var ln = this.rootQ('#lbx-spark-line');
		var ar = this.rootQ('#lbx-spark-area');
		if (ln) ln.setAttribute('d', line);
		if (ar) ar.setAttribute('d', area);
	},

	/* ---------- 任务进度面板 ---------- */
	updateLogJump: function() {
		var logEl = this.rootQ('#lbx-job-log');
		var jump = this.rootQ('#lbx-log-jump');
		if (!logEl || !jump) return;
		var canScroll = logEl.scrollHeight > logEl.clientHeight + 4;
		jump.hidden = !!this.state.jobLogStick || !canScroll;
	},

	jumpLog: function() {
		var logEl = this.rootQ('#lbx-job-log');
		if (!logEl) return;
		this.state.jobLogStick = true;
		logEl.scrollTop = logEl.scrollHeight;
		this.updateLogJump();
		try { logEl.focus({ preventScroll: true }); } catch (e) { /* ignore */ }
	},

	scrollToJob: function() {
		var p = this.el && this.el.jobPanel;
		if (!p || !p.scrollIntoView) return;
		try { p.scrollIntoView({ behavior: prefersReduced() ? 'auto' : 'smooth', block: 'start' }); }
		catch (e) { try { p.scrollIntoView(); } catch (e2) { /* ignore */ } }
	},

	announce: function(text, immediate) {
		var el = this.el && this.el.announce;
		if (!el || !text) return;
		var now = Date.now();
		if (!immediate && now - (this.state.lastAnnounceAt || 0) < 1000) return;
		if (text === this.state.lastAnnounce) return;
		this.state.lastAnnounce = text;
		this.state.lastAnnounceAt = now;
		el.textContent = text;
	},

	updateJobPanel: function(job) {
		var el = this.el;
		if (!el || !el.jobPanel) return;

		var busyInstall = this.state.busy === 'install-start';
		var hasJob = !!(job && job.present);

		/* 启动安装的瞬间即展示占位面板（乐观更新） */
		if (busyInstall) {
			var wasHiddenP = el.jobPanel.style.display === 'none';
			el.jobPanel.style.display = '';
			if (wasHiddenP && this.state.focusJobOnShow) {
				this.state.focusJobOnShow = false;
				this.scrollToJob();
			}
			el.jobPanel.classList.remove('lbx-job-ok', 'lbx-job-fail');
			el.jobPanel.classList.add('lbx-job-running');
			var t0 = this.rootQ('#lbx-job-title'); if (t0) setText(t0, '正在启动安装任务…');
			var m0 = this.rootQ('#lbx-job-msg'); if (m0) setText(m0, '正在准备任务环境，请稍候');
			var p0 = this.rootQ('#lbx-job-pct'); if (p0) setText(p0, '0');
			var f0 = this.rootQ('#lbx-job-fill');
			if (f0) { f0.style.width = '0%'; f0.__lbxW = '0%'; f0.className = ''; }
			if (el.jobBar) {
				el.jobBar.setAttribute('aria-valuenow', '0');
				el.jobBar.setAttribute('aria-valuetext', '0%，正在启动安装任务');
			}
			var s0 = this.rootQ('#lbx-job-spin'); if (s0) s0.style.display = '';
			var c0 = this.rootQ('#lbx-job-cancel'); if (c0) c0.style.display = 'none';
			var h0 = this.rootQ('#lbx-job-hint'); if (h0) setText(h0, '正在创建安装任务，随后会自动开始下载。');
			var st0 = this.rootQ('#lbx-job-steps');
			if (st0) st0.querySelectorAll('.lbx-step').forEach(function(st) { st.classList.remove('lbx-step-active', 'lbx-step-done'); });
			return;
		}

		if (!hasJob) {
			if (el.jobPanel.style.display !== 'none') el.jobPanel.style.display = 'none';
			return;
		}
		var nowSrv = Number(this.state.info && this.state.info.now) || 0;
		if (!job.running && job.done && nowSrv > 0 && job.updated_at > 0 && (nowSrv - job.updated_at) > 900) {
			if (el.jobPanel.style.display !== 'none') el.jobPanel.style.display = 'none';
			return;
		}

		var wasHidden = el.jobPanel.style.display === 'none';
		el.jobPanel.style.display = '';
		if (wasHidden && this.state.focusJobOnShow) {
			this.state.focusJobOnShow = false;
			this.scrollToJob();
		}
		var running = !!job.running, done = !!job.done, ok = !!job.ok;
		var pct = clampNum(job.percent || 0, 0, 100);

		var pctEl = this.rootQ('#lbx-job-pct');
		if (pctEl) setText(pctEl, String(Math.round(pct)));
		var fill = this.rootQ('#lbx-job-fill');
		if (fill) {
			setWidth(fill, pct);
			var fcls = ok && done ? 'lbx-fill-ok' : (done && !ok ? 'lbx-fill-fail' : '');
			if (fill.className !== fcls) fill.className = fcls;
		}
		if (el.jobBar) {
			el.jobBar.setAttribute('aria-valuenow', String(Math.round(pct)));
			el.jobBar.setAttribute('aria-valuetext', Math.round(pct) + '%' + (job.message ? '，' + job.message : ''));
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
			if (title) setText(title, '正在安装 ' + sysName);
			if (spin) spin.style.display = '';
			if (cancelBtn) cancelBtn.style.display = '';
			if (hint) setText(hint, '进度会自动更新；安装过程中请勿断电或刷新 OpenWrt。');
			this.announce('安装进度 ' + Math.round(pct) + '%' + (job.message ? '，' + job.message : ''));
		} else if (done && ok) {
			if (title) setText(title, '安装完成 · ' + sysName);
			if (spin) spin.style.display = 'none';
			if (cancelBtn) cancelBtn.style.display = 'none';
			if (hint) setText(hint, '已自动切换为新系统，可 SSH 登录或继续在页面管理。');
			if (this.state.lastAnnounce !== '安装完成') this.announce('安装完成', true);
		} else if (job.phase === 'cancelled') {
			if (title) setText(title, '安装已取消');
			if (spin) spin.style.display = 'none';
			if (cancelBtn) cancelBtn.style.display = 'none';
			if (hint) setText(hint, '可重新选择系统/版本后再次点击安装。');
			if (this.state.lastAnnounce !== '安装已取消') this.announce('安装已取消', true);
		} else {
			if (title) setText(title, '安装失败');
			if (spin) spin.style.display = 'none';
			if (cancelBtn) cancelBtn.style.display = 'none';
			if (hint) setText(hint, '请查看下方日志排查（常见原因：网络源不可达、磁盘空间不足）。');
			if (this.state.lastAnnounce !== '安装失败') this.announce('安装失败', true);
		}
		if (msg) setText(msg, job.message || '');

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

		/* 日志：增量追加；用户上滑后不再强制贴底 */
		var logEl = this.rootQ('#lbx-job-log');
		if (logEl) {
			var txt = job.log || '';
			if (txt !== this.state.jobLogText) {
				if (!txt) {
					if (logEl.textContent !== '（暂无日志）') logEl.textContent = '（暂无日志）';
					logEl.__placeholder = true;
					this.state.jobLogText = '';
					this.state.jobLogStick = true;
				} else if (this.state.jobLogText && txt.indexOf(this.state.jobLogText) === 0) {
					var add = txt.slice(this.state.jobLogText.length);
					if (logEl.__placeholder) { logEl.textContent = ''; logEl.__placeholder = false; }
					if (add) {
						if (logEl.firstChild && logEl.firstChild.nodeType === 3 && logEl.childNodes.length === 1) {
							logEl.firstChild.nodeValue += add;
						} else {
							logEl.appendChild(document.createTextNode(add));
						}
					}
					this.state.jobLogText = txt;
					if (this.state.jobLogStick) logEl.scrollTop = logEl.scrollHeight;
				} else {
					/* 首次展示 / 任务重置：整段替换 */
					logEl.textContent = txt;
					logEl.__placeholder = false;
					this.state.jobLogText = txt;
					if (this.state.jobLogStick || wasHidden) {
						if (wasHidden) this.state.jobLogStick = true;
						logEl.scrollTop = logEl.scrollHeight;
					}
				}
				this.updateLogJump();
			}
		}
	},

	/* ---------- 轮询 ---------- */
	stopPoll: function() {
		if (this.timer) { clearTimeout(this.timer); this.timer = null; }
	},

	_teardown: function() {
		this.stopPoll();
		if (this._sbxStopPoll) this._sbxStopPoll();
		this._sbxMounted = false;
		this._sbxReq = false;
		if (this._stStopPoll) this._stStopPoll();
		this._stMounted = false;
		this._stData = null;
		if (this._jbStopPoll) this._jbStopPoll();
		this._jbMounted = false;
		this._jbData = null;
		this._jbRunning = null;
		if (this._hfmCloseMenu) this._hfmCloseMenu();
		if (this._hfmStopPoll) this._hfmStopPoll();
		this._hfmMounted = false;
		this._hfm = null;
		this._hfmEl = null;
		this._hfmNav = null;
		this._hfmClip = null;
		this._hfmTok = null;
		this._hfmTokExp = 0;
		this._hfmTokP = null;
		this._hfmTaskRefs = null;
		if (this._term) this._termClose(this._term);
		if (this.state && this.state.ageTimer) { clearInterval(this.state.ageTimer); this.state.ageTimer = null; }
		if (document.__lbxVisHandler) { document.removeEventListener('visibilitychange', document.__lbxVisHandler); document.__lbxVisHandler = null; }
		if (window.__lbxPageHide) { window.removeEventListener('pagehide', window.__lbxPageHide); window.__lbxPageHide = null; }
		try {
			if (!document.getElementById('lbx-root')) {
				document.documentElement.classList.remove('lbx-page');
				document.documentElement.removeAttribute('data-lbx-theme');
			}
		} catch (e) {}
	},

	startPoll: function(immediate) {
		var self = this;
		this.stopPoll();
		if (!document.getElementById('lbx-root')) return;
		if (!this.state || this.state.busy || this.state.inflight) return;
		if (document.hidden) return;
		var delay;
		if (immediate) delay = 0;
		else if (this.state.failCount > 0) delay = Math.min(30000, 2000 * Math.pow(2, Math.min(this.state.failCount - 1, 4)));
		else delay = this.isJobRunning() ? 900 : 2000;
		this.timer = setTimeout(function() {
			self.timer = null;
			self.refresh(false);
		}, delay);
	},

	/* ---------- 每子系统网络配置 ---------- */
	syncNetwork: function() {
		if (!this.el || !this.el.netMode) return;
		var n = (this.state.info && this.state.info.network) || {};
		this.el.netMode.value = n.mode || 'dhcp';
		this.el.netIp.value = n.static_ip || '';
		this.el.netGw.value = n.static_gw || '';
		this.el.netDns.value = n.static_dns || '';
		this.syncNetworkFields();
		if (this.el.netNote) this.el.netNote.textContent = '当前：' + (n.mode === 'static' ? '静态 ' + (n.static_ip || '') : (n.mode === 'gateway' ? '仅网关 ' + (n.static_gw || '') : 'DHCP'));
	},

	syncNetworkFields: function() {
		if (!this.el || !this.el.netMode) return;
		var mode = this.el.netMode.value;
		var off = (mode === 'dhcp');
		this.el.netIp.disabled = off;
		this.el.netGw.disabled = (mode === 'dhcp');
		this.el.netDns.disabled = (mode === 'dhcp');
	},

	saveNetwork: function() {
		var self = this;
		if (!this.el || !this.el.netMode) return;
		var mode = this.el.netMode.value;
		var v = function(x) { return ((x && x.value) || '').trim() || '-'; };
		var ip = v(this.el.netIp), gw = v(this.el.netGw), dns = v(this.el.netDns);
		if (mode === 'static' && ip === '-') { this.toast('静态模式需要填写 IP', 'warn'); return; }
		this.toast('正在保存网络配置…');
		fs.exec('/usr/sbin/linuxbox', this._subArgs(['network', 'set', mode, ip, gw, dns])).then(function(res) {
			var out = ((res && res.stdout) || '').trim();
			self.toast('网络配置已保存，重启子系统后生效', 'ok');
			if (self.el.netNote) self.el.netNote.textContent = '已保存：' + mode + '（重启生效）' + (out && out.length < 80 ? ' · ' + out : '');
		}).catch(function(e) { self.toast('保存失败：' + (e && e.message ? e.message : e), 'warn'); });
	},

	/* ---------- 每子系统启动自启项 ---------- */
	loadAutostart: function() {
		var self = this;
		if (!this.el || !this.el.asList) return Promise.resolve([]);
		return fs.exec('/usr/sbin/linuxbox', this._subArgs(['autostart', 'list-json'])).then(function(res) {
			var out = ((res && res.stdout) || '').trim();
			var items = [];
			try { var j = JSON.parse(out); items = (j && j.items) || []; } catch (e) { items = []; }
			self.renderAutostart(items);
			return items;
		}).catch(function() { self.renderAutostart([]); return []; });
	},

	renderAutostart: function(items) {
		if (!this.el || !this.el.asList) return;
		var self = this;
		var box = this.el.asList;
		box.innerHTML = '';
		if (!items.length) {
			box.appendChild(E('div', { 'class': 'lbx-as-empty' }, '暂无自启项：子系统启动后可自动执行命令/脚本。'));
		} else {
			items.forEach(function(it) {
				var meta = [];
				if (it.net) meta.push('依赖 ' + it.net);
				if (it.port) meta.push('端口 ' + it.port);
				if (it.keepalive) meta.push('常驻');
				box.appendChild(E('div', { 'class': 'lbx-as-row' }, [
					E('div', { 'class': 'lbx-as-main' }, [
						E('b', {}, it.name || 'autostart'),
						E('code', { 'class': 'lbx-code' }, it.cmd || ''),
						E('span', { 'class': 'lbx-as-meta' }, meta.join(' · '))
					]),
					E('div', { 'class': 'lbx-as-row-acts' }, [
						E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-ghost', type: 'button', 'data-as-act': 'run', 'data-as-name': it.name || '' }, '执行'),
						E('button', { 'class': 'lbx-btn lbx-btn-mini lbx-btn-danger-ghost', type: 'button', 'data-as-act': 'del', 'data-as-name': it.name || '' }, '删除')
					])
				]));
			});
		}
		if (this.el.asNote) this.el.asNote.textContent = '共 ' + items.length + ' 项' + ((this.state.info && this.state.info.autostart && this.state.info.autostart.state) ? ' · 启动状态 ' + this.state.info.autostart.state : '');
	},

	addAutostart: function() {
		var self = this;
		if (!this.el) return;
		var cmd = (this.el.asCmd.value || '').trim();
		if (!cmd) { this.toast('请填写自启命令', 'warn'); return; }
		var name = (this.el.asName.value || '').trim() || '-';
		var net = (this.el.asNet.value || '').trim() || '-';
		var port = (this.el.asPort.value || '').trim() || '-';
		var keep = this.el.asKeep.checked ? '1' : '0';
		fs.exec('/usr/sbin/linuxbox', this._subArgs(['autostart', 'add', cmd, name, net, port, keep])).then(function() {
			self.el.asCmd.value = ''; self.el.asName.value = ''; self.el.asNet.value = ''; self.el.asPort.value = ''; self.el.asKeep.checked = false;
			self.toast('自启项已添加', 'ok');
			return self.loadAutostart();
		}).catch(function(e) { self.toast('添加失败：' + (e && e.message ? e.message : e), 'warn'); });
	},

	delAutostart: function(name) {
		var self = this;
		if (!name) return;
		this.modalConfirm('删除自启项', '确认删除「' + name + '」？', '删除', 'danger', function() {
			fs.exec('/usr/sbin/linuxbox', self._subArgs(['autostart', 'del', name])).then(function() {
				self.toast('已删除', 'ok'); return self.loadAutostart();
			}).catch(function(e) { self.toast('删除失败：' + (e && e.message ? e.message : e), 'warn'); });
		}, '取消');
	},

	runAutostart: function(name) {
		var self = this;
		var args = this._subArgs(['autostart', 'run']);
		if (name) args.push(name);
		fs.exec('/usr/sbin/linuxbox', args).then(function(res) {
			var out = ((res && res.stdout) || '').trim() || '（无输出）';
			self.modalPrompt('执行结果', out.slice(0, 1200), '', '关闭', function() {}, '关闭');
		}).catch(function(e) { self.toast('执行失败：' + (e && e.message ? e.message : e), 'warn'); });
	},

	showAutostartLog: function() {
		var self = this;
		fs.exec('/usr/sbin/linuxbox', this._subArgs(['autostart', 'log', '80'])).then(function(res) {
			var out = ((res && res.stdout) || '').trim() || '（暂无日志）';
			self.modalPrompt('自启日志', out.slice(0, 1200), '', '关闭', function() {}, '关闭');
		}).catch(function(e) { self.toast('读取失败：' + (e && e.message ? e.message : e), 'warn'); });
	},

	/* 强制刷新当前版本页面脚本并重载；LUCI 的 ?v= 随核心版本不变，不能依赖它过期旧缓存 */
	_hardReload: function() {
		var url = '/luci-static/resources/view/linuxbox/' + LBX_VIEW_FILE + '?t=' + Date.now();
		try {
			fetch(url, { cache: 'reload' }).then(function() { location.reload(); }, function() { location.reload(); });
		} catch (e) { location.reload(); }
	},

	/* 页面脚本版本与后台版本不一致（升级后未刷新/长期开着 Argon SPA 页）时提示刷新 */
	_checkUiVer: function(info) {
		if (!info || !info.version) return;
		var cur = String(info.version);
		var host = document.getElementById('lbx-root');
		var bar = document.getElementById('lbx-verbar');
		if (!LBX_UI_VERSION || cur === LBX_UI_VERSION) {
			if (bar && bar.parentNode) bar.parentNode.removeChild(bar);
			return;
		}
		if (!host) return;
		var self = this;
		if (!bar) {
			bar = E('div', { id: 'lbx-verbar', style: 'display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin:0 0 12px;padding:9px 14px;border-radius:12px;background:#fff7e6;border:1px solid #f5c26b;color:#7a4a00;font-size:12.5px;line-height:1.5;position:relative;z-index:5' }, [
				E('span', { id: 'lbx-verbar-txt', style: 'flex:1 1 260px' }, ''),
				E('button', { type: 'button', id: 'lbx-verbar-btn', style: 'padding:4px 12px;border-radius:8px;border:1px solid #e0a43a;background:#fff;color:#7a4a00;font-weight:700;cursor:pointer' }, '刷新页面')
			]);
			var bb = bar.querySelector('#lbx-verbar-btn');
			if (bb) bb.addEventListener('click', function() { self._hardReload(); });
		}
		var txt = bar.querySelector('#lbx-verbar-txt');
		if (txt) txt.textContent = '后台已升级到 v' + cur + '，当前页面脚本仍为 v' + LBX_UI_VERSION + '，点右侧刷新即可加载最新界面。';
		if (bar.parentNode !== host || host.firstChild !== bar) {
			try { host.insertBefore(bar, host.firstChild); } catch (e) {}
		}
	},

	/* catalog 读取：stdout 被截断时让后端写 /tmp/run/linuxbox/catalog.json 再读 */
	_fetchCatalog: function() {
		return fs.exec('/usr/sbin/linuxbox', ['catalog']).then(function(res) {
			var out = (res && res.stdout) ? String(res.stdout).trim() : '';
			if (out) {
				try {
					var cat = JSON.parse(out);
					if (cat && cat.ok !== false) return cat;
				} catch (e) { /* fallthrough */ }
			}
			return fs.exec('/usr/sbin/linuxbox', ['catalog', 'file']).then(function() {
				return fs.read('/tmp/run/linuxbox/catalog.json');
			}).then(function(txt) {
				try {
					var cat2 = JSON.parse(String(txt || ''));
					return (cat2 && cat2.ok !== false) ? cat2 : { ok: false, error: '返回内容不是有效 JSON' };
				} catch (e2) { return { ok: false, error: '返回内容不是有效 JSON' }; }
			}).catch(function() {
				return { ok: false, error: '返回内容不是有效 JSON' };
			});
		}).catch(function(e) {
			return { ok: false, error: String(e && e.message ? e.message : e) };
		});
	},

	_fetchCatalogRetry: function(maxRetry) {
		var self = this;
		var tries = 0;
		var limit = (typeof maxRetry === 'number' && maxRetry > 0) ? maxRetry : 2;
		function attempt() {
			return self._fetchCatalog().then(function(cat) {
				if (cat && cat.ok !== false) return cat;
				if (tries >= limit) return cat;
				tries++;
				return new Promise(function(resolve) { setTimeout(resolve, 300 * tries); }).then(attempt);
			});
		}
		return attempt();
	},

	/* 状态读取偶发失败时做有限次重试，避免 rpcd/ubus 瞬时抖动直接把页面替换成错误页 */
	_fetchInfoRetry: function(maxRetry) {
		var self = this;
		var tries = 0;
		var limit = (typeof maxRetry === 'number' && maxRetry > 0) ? maxRetry : 2;
		function attempt() {
			return self._fetchInfo().then(function(info) {
				if (info && info.ok) return info;
				if (tries >= limit) return info;
				tries++;
				return new Promise(function(resolve) { setTimeout(resolve, 300 * tries); }).then(attempt);
			});
		}
		return attempt();
	},

	_fetchInfo: function() {
		var self = this;
		return fs.exec('/usr/sbin/linuxbox', this._subArgs(['info'])).then(function(res) {
			var out = (res && res.stdout) ? res.stdout.trim() : '';
			if (out) {
				try {
					var info = JSON.parse(out);
					return (info && typeof info === 'object') ? info : { ok: false, error: '返回内容不是有效 JSON' };
				} catch (e) { /* fallthrough to file */ }
			}
			/* stdout 为空或解析失败：LuCI json.field 上限（code -8）会丢弃大输出 → 让后端写文件再读 */
			var tmp = '/tmp/run/linuxbox/info.' + (self.subId || 'linuxbox') + '.json';
			return fs.exec('/usr/sbin/linuxbox', self._subArgs(['info', 'file'])).then(function(r2) {
				/* info file 也可能因输出上限丢 stdout，但此时文件已写好，直接读 */
				return fs.read(tmp);
			}).then(function(txt) {
				try {
					var info2 = JSON.parse(String(txt || ''));
					return (info2 && typeof info2 === 'object') ? info2 : { ok: false, error: '返回内容不是有效 JSON' };
				} catch (e2) { return { ok: false, error: '返回内容不是有效 JSON' }; }
			}).catch(function(e2) {
				/* 文件读取失败：兜底再直接执行一次 info（覆盖状态目录刚重建的竞态） */
				return self.execJSON(self._subArgs(['info'])).then(function(info3) {
					return (info3 && info3.ok) ? info3 : { ok: false, error: '返回内容不是有效 JSON' };
				});
			});
		}).catch(function(e) {
			return { ok: false, error: String(e && e.message ? e.message : e) };
		});
	},

	refresh: function(manual) {
		var self = this;
		if (!this.state || !document.getElementById('lbx-root')) {
			if (this.state) this._teardown();
			return Promise.resolve();
		}
		if (this.state.busy) return Promise.resolve();
		if (this.state.inflight) return this.state.inflight;

		var reqId = ++this.state.refreshSeq;
		var p = withTimeout(this._fetchInfo(), 12000).then(function(info) {
			/* 已被更新的请求或状态变更取代：丢弃迟到响应 */
			if (reqId !== self.state.refreshSeq) return;
			if (info && info.ok) {
				self.state.appliedSeq = reqId;
				self.state.failCount = 0;
				self.state.lastOkAt = Date.now();
				self.updateStale();
				self.applyInfo(info);
			} else {
				self.state.failCount++;
				self.updateStale();
				if (manual) self.toast('刷新失败：状态读取失败，将自动重试', 'err', 4000);
			}
		}).catch(function() {
			if (reqId !== self.state.refreshSeq) return;
			self.state.failCount++;
			self.updateStale();
			if (manual) self.toast('刷新失败：状态读取超时，将自动重试', 'err', 4000);
		}).then(function() {
			if (self.state.inflight === p) self.state.inflight = null;
			if (reqId === self.state.refreshSeq) self.startPoll();
		});
		this.state.inflight = p;
		return p;
	},

	manualRefresh: function() {
		var self = this;
		if (!this.state) return;
		if (this.state.busy) { this.toast('有操作正在进行，请稍候再刷新', 'warn', 2500); return; }
		if (this.state.refreshing) return;
		if (this.state.inflight) { return; }
		this.state.refreshing = true;
		this.updateActionStates();
		this.refresh(true).then(function() {
			self.state.refreshing = false;
			self.updateActionStates();
			if (self.state.failCount === 0) self.toast('状态已刷新', 'ok', 1400);
		});
	},

	_waitFor: function(predicate, timeoutMs, token) {
		var self = this;
		var t0 = Date.now();
		return new Promise(function(resolve) {
			function check() {
				if (token != null && self.state.busyToken !== token) { resolve(null); return; }
				withTimeout(self._fetchInfo(), 8000).then(function(info) {
					if (token != null && self.state.busyToken !== token) { resolve(null); return; }
					if (info && info.ok && predicate(info)) { resolve(info); return; }
					if (Date.now() - t0 >= timeoutMs) { resolve(null); return; }
					setTimeout(check, 500);
				}).catch(function() {
					if (Date.now() - t0 >= timeoutMs) { resolve(null); return; }
					setTimeout(check, 700);
				});
			}
			check();
		});
	},

	waitForState: function(wantRunning, timeoutMs, token) {
		if (wantRunning) {
			return this._waitFor(function(info) { return !!info.running && !!info.ip; }, timeoutMs, token);
		}
		return this._waitFor(function(info) { return !info.running; }, timeoutMs, token);
	},

	waitForJob: function(timeoutMs, token) {
		return this._waitFor(function(info) {
			return !!(info.job && (info.job.running || info.job.done || info.job.present));
		}, timeoutMs, token);
	},

	/* ---------- 忙碌状态（操作互斥） ---------- */
	setBusy: function(op) {
		if (!this.state) return;
		this.state.busy = op;
		this.state.busyToken = (this.state.busyToken || 0) + 1;
		this.stopPoll();
		/* 使操作前发出的状态请求失效，避免迟到响应覆盖乐观状态 */
		if (this.state.inflight) {
			this.state.refreshSeq++;
			this.state.inflight = null;
		}
		if (this.el && this.el.root) this.el.root.setAttribute('aria-busy', 'true');
		if (op === 'install-start') {
			this.state.focusJobOnShow = true;
			this.updateJobPanel(this.state.info && this.state.info.job);
		}
		this.updateActionStates();
		this.updateInstallUI();
	},

	clearBusy: function() {
		if (!this.state) return;
		var op = this.state.busy;
		this.state.busy = null;
		this.state.busyToken = (this.state.busyToken || 0) + 1;
		if (this.el && this.el.root) this.el.root.setAttribute('aria-busy', this.isJobRunning() ? 'true' : 'false');
		if (op === 'install-start' && this.el) {
			this.updateJobPanel(this.state.info && this.state.info.job);
		}
		this.updateActionStates();
		this.updateInstallUI();
	},

	/* ---------- 操作 ---------- */
	ctl: function(cmd) {
		var self = this;
		if (this.state.busy) { this.toast('有操作正在进行，请稍候', 'warn', 2500); return; }
		if (this.isJobRunning()) { this.toast('安装任务进行中，暂时无法执行该操作', 'warn', 3000); return; }
		if (this.state.failCount >= 2) { this.toast('状态可能已过期，请先点击「刷新」', 'warn', 3000); return; }

		var label = cmd === 'start' ? '正在启动…' : (cmd === 'stop' ? '正在停止…' : '正在重启…');
		this.setBusy(cmd);
		var token = this.state.busyToken;
		this.toast(label, 'info', 1800);

		fs.exec('/usr/sbin/linuxbox', this._subArgs([cmd])).then(function(res) {
			if (res && res.code === 0) {
				return self.waitForState(cmd !== 'stop', 15000, token).then(function(info) {
					self.clearBusy();
					if (info) {
						self.state.appliedSeq++;
						self.state.failCount = 0;
						self.state.lastOkAt = Date.now();
						self.updateStale();
						self.applyInfo(info);
						if (cmd !== 'stop' && !info.sshd) {
							self.toast('已启动，但 SSH 服务尚未就绪，请查看日志', 'warn', 5000);
						} else {
							var doneTxt = cmd === 'start' ? ('已启动' + (info.ip ? ' · ' + info.ip : '')) : (cmd === 'stop' ? '已停止' : '已重启');
							self.toast(doneTxt, 'ok', 3000);
						}
					} else {
						self.toast('命令已执行，但状态确认超时，请点击「刷新」查看', 'warn', 5000);
					}
					self.startPoll();
				});
			}
			var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
			self.clearBusy();
			self.toast('操作失败：' + (e || '未知错误'), 'err', 5000);
			self.refresh(false);
		}).catch(function(err) {
			self.clearBusy();
			self.toast('操作失败：' + String(err && err.message ? err.message : err), 'err', 5000);
			self.refresh(false);
		});
	},

	confirmInstall: function() {
		var self = this;
		if (this.state.busy) { this.toast('有操作正在进行，请稍候', 'warn', 2500); return; }
		if (this.isJobRunning()) { this.toast('已有安装任务正在进行', 'warn', 3000); return; }
		if (this.state.failCount >= 2) { this.toast('状态可能已过期，请先点击「刷新」', 'warn', 3000); return; }
		var info = this.state.info;
		var sys = this.selSys(), ver = this.selVer();
		if (!sys || !ver) { this.toast('系统目录为空，无法安装', 'warn', 4000); return; }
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
		if (pw && (pw.length < 4 || pw.length > 64 || pw.indexOf(':') >= 0 || pw.indexOf('\n') >= 0)) {
			this.toast('root 密码需为 4–64 位且不能包含冒号或换行', 'warn', 4000);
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
		/* 已有子系统：弹窗里选择「新建子系统并安装」还是「重装当前子系统」 */
		var targetNew = null;
		if (info.installed) {
			body.push(E('div', { 'class': 'lbx-mhint', style: 'margin-top:14px;font-weight:600;color:var(--lbx-ink)' }, '当前子系统已安装系统，请选择安装方式：'));
			targetNew = E('input', {
				type: 'radio', name: 'lbx-install-target', value: 'new',
				id: 'lbx-target-new', checked: 'checked'
			});
			body.push(E('label', { 'class': 'lbx-install-target', 'for': 'lbx-target-new' }, [
				targetNew,
				E('span', { 'class': 'lbx-install-target-txt' }, [
					E('b', {}, '新建子系统「' + self._autoSubName(sys, ver) + '」'),
					E('span', {}, '以系统名 + 版本号命名，独立配置与 IP，当前子系统保持不变')
				])
			]));
			body.push(E('label', { 'class': 'lbx-install-target', 'for': 'lbx-target-reinstall' }, [
				E('input', { type: 'radio', name: 'lbx-install-target', value: 'reinstall', id: 'lbx-target-reinstall' }),
				E('span', { 'class': 'lbx-install-target-txt' }, [
					E('b', {}, '重装当前子系统'),
					E('span', {}, '清空当前 rootfs 重新安装，系统内软件与数据会丢失')
				])
			]));
			body.push(E('div', { 'class': 'lbx-mwarn' },
				diskChanged
					? '注意：新系统将安装到所选硬盘 ' + disk.data_dir + '；仅选择「重装当前子系统」时原位置 ' + curDataDir + ' 的数据会被删除。'
					: '注意：仅选择「重装当前子系统」会清空现有 rootfs，系统内已有软件与数据会丢失；选择「新建子系统」当前系统不受影响。'));
		} else if (diskChanged) {
			body.push(E('div', { 'class': 'lbx-mwarn' },
				'注意：新系统将安装到所选硬盘 ' + disk.data_dir + '；安装成功后原位置 ' + curDataDir + ' 上的 LinuxBox 系统与数据会被删除，该硬盘上的其他文件不受影响。'));
		} else if (replacing || same) {
			body.push(E('div', { 'class': 'lbx-mwarn' },
				replacing
					? '注意：将清空现有 rootfs 并安装新系统，系统内已有软件与数据会丢失；独立 IP / MAC 保持不变。'
					: '注意：将清空当前 rootfs 并重新下载解压，系统内已有软件与数据会丢失。'));
		}
		if (disk.kind === 'unmounted') {
			body.push(E('div', { 'class': 'lbx-mhint' },
				'所选硬盘尚未挂载：安装时会自动挂载到 ' + (disk.mount || '') + ' 并配置开机自动挂载。'));
		}
		body.push(E('div', { 'class': 'lbx-mhint' },
			'安装期间请不要断电或关闭页面；约需 30 秒（Alpine）到 1–2 分钟（Ubuntu）。'));

		this.openModal({
			title: '确认安装',
			tone: 'primary',
			body: body,
			okText: '确认安装',
			cancelText: '取消',
			onOk: function() {
				if (targetNew && targetNew.checked) {
					/* 新建子系统（系统名+版本号）→ 无刷新切换过去 → 在新子系统里启动安装 */
					self._addSubAuto(sys, ver, function() { self.startInstall(sys, ver, pw, disk.id); });
				} else {
					self.startInstall(sys, ver, pw, disk.id);
				}
			}
		});
	},

	startInstall: function(sys, ver, pw, diskId) {
		var self = this;
		if (this.state.busy || this.isJobRunning()) { this.toast('已有安装任务正在进行', 'warn', 3000); return; }
		this.setBusy('install-start');
		var token = this.state.busyToken;
		fs.exec('/usr/sbin/linuxbox', this._subArgs(['install', sys.id, ver.ver, pw || '', '1', diskId || ''])).then(function(res) {
			if (res && res.code === 0) {
				return self.waitForJob(10000, token).then(function(info) {
					self.clearBusy();
					if (info) {
						self.state.appliedSeq++;
						self.state.failCount = 0;
						self.state.lastOkAt = Date.now();
						self.state.jobPrevRunning = !!(info.job && info.job.running);
						self.updateStale();
						self.applyInfo(info);
						if (info.job && info.job.running) self.toast('安装任务已启动', 'ok', 2500);
						else if (info.job && info.job.done && info.job.ok) self.toast('安装任务已快速完成', 'ok', 3000);
						else self.toast('安装任务未运行，请查看任务面板', 'warn', 4000);
					} else {
						self.toast('安装命令已提交，任务启动较慢，正在刷新状态…', 'info', 3500);
					}
					self.startPoll();
				});
			}
			var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
			self.clearBusy();
			self.toast('启动安装失败：' + (e || '未知错误'), 'err', 6000);
			self.refresh(false);
		}).catch(function(err) {
			self.clearBusy();
			self.toast('启动安装失败：' + String(err && err.message ? err.message : err), 'err', 6000);
			self.refresh(false);
		});
	},

	cancelJob: function() {
		var self = this;
		if (this.state.busy || !this.isJobRunning()) return;
		this.modalConfirm('取消安装任务', '已下载/解压的文件会被清理，系统停留在当前状态，可稍后重新安装。', '取消任务', 'warn', function() {
			self.setBusy('cancel');
			fs.exec('/usr/sbin/linuxbox', this._subArgs(['install-stop'])).then(function(res) {
				self.clearBusy();
				if (res && res.code === 0) self.toast('已取消安装', 'warn', 3000);
				else {
					var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
					self.toast('取消失败：' + (e || '未知错误'), 'err', 4000);
				}
				self.refresh(false);
			}).catch(function(err) {
				self.clearBusy();
				self.toast('取消失败：' + String(err && err.message ? err.message : err), 'err', 4000);
				self.refresh(false);
			});
		}, '继续安装');
	},

	setPassword: function() {
		var self = this;
		var info = this.state.info;
		if (!info.installed) { this.toast('请先安装系统', 'warn'); return; }
		if (this.state.busy) { this.toast('有操作正在进行，请稍候', 'warn', 2500); return; }
		if (this.isJobRunning()) { this.toast('安装任务进行中，请稍后再修改密码', 'warn', 3000); return; }
		if (this.state.failCount >= 2) { this.toast('状态可能已过期，请先点击「刷新」', 'warn', 3000); return; }
		var pw = this.el.pwInput.value || '';
		if (pw.length < 4 || pw.length > 64) { this.toast('密码长度需为 4–64 位', 'warn'); return; }
		if (pw.indexOf(':') >= 0 || pw.indexOf('\n') >= 0) { this.toast('密码不能包含冒号或换行', 'warn'); return; }
		this.setBusy('passwd');
		fs.exec('/usr/sbin/linuxbox', this._subArgs(['passwd', pw])).then(function(res) {
			self.clearBusy();
			if (res && res.code === 0) {
				self.el.pwInput.value = '';
				self.updateStrength('');
				self.toast('root 密码已更新' + (info.ip ? '，可用 ssh root@' + info.ip + ' 登录' : ''), 'ok', 4500);
			} else {
				var e = ((res && (res.stderr || res.stdout)) || '').trim().split('\n').pop();
				self.toast('修改失败：' + (e || '未知错误'), 'err', 5000);
			}
			self.refresh(false);
		}).catch(function(err) {
			self.clearBusy();
			self.toast('修改失败：' + String(err && err.message ? err.message : err), 'err', 5000);
			self.refresh(false);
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
		setText(this.el.pwStrengthTxt, pw ? ('强度：' + txt) : '4–64 位，建议字母 + 数字 + 符号组合');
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
		el.setAttribute('aria-live', type === 'err' ? 'assertive' : 'polite');
		setText(el, text);
		el.className = 'lbx-toast lbx-show' + (type ? ' lbx-toast-' + type : '');
		var self = this;
		if (this.state.toastTimer) clearTimeout(this.state.toastTimer);
		this.state.toastTimer = setTimeout(function() {
			if (el) el.className = 'lbx-toast';
			self.state.toastTimer = null;
		}, ms || 3000);
	},

	/* ---------- 高级设置弹窗 ---------- */
	_advNavSet: function(id) {
		var nav = this.el && this.el.advNav;
		if (!nav) return;
		var btns = nav.querySelectorAll('[data-adv-target]');
		for (var i = 0; i < btns.length; i++) {
			var on = btns[i].getAttribute('data-adv-target') === id;
			btns[i].classList.toggle('lbx-advnav-on', on);
			btns[i].setAttribute('aria-current', on ? 'true' : 'false');
		}
	},

	advJump: function(id, btn) {
		if (!id) return;
		var body = this.el && this.el.advBody;
		var target = document.getElementById(id);
		if (!body || !target || !body.contains(target)) return;
		this._advNavSet(id);
		var top = target.getBoundingClientRect().top - body.getBoundingClientRect().top + body.scrollTop - 2;
		try {
			body.scrollTo({ top: Math.max(0, top), behavior: prefersReduced() ? 'auto' : 'smooth' });
		} catch (e) { body.scrollTop = Math.max(0, top); }
		if (btn && btn.scrollIntoView) {
			try { btn.scrollIntoView({ block: 'nearest', inline: 'center', behavior: prefersReduced() ? 'auto' : 'smooth' }); } catch (e2) { /* ignore */ }
		}
	},

	openAdv: function() {
		var self = this;
		var modal = this.el && this.el.advModal;
		if (!modal || !this.el.advCard) return;
		if (this.state.advModal || this.state.modal) return;
		if (this.state.advModalTimer) { clearTimeout(this.state.advModalTimer); this.state.advModalTimer = null; }
		this._advLastFocus = document.activeElement;
		this._advSeq = (this._advSeq || 0) + 1;
		var token = this._advSeq;
		if (this.el.advBody) this.el.advBody.scrollTop = 0;
		this._advNavSet('lbx-pw-card');
		modal.style.display = 'flex';
		modal.setAttribute('aria-hidden', 'false');
		modal.classList.remove('lbx-modal-show');
		void modal.offsetWidth;
		this.state.advModal = { token: token, card: this.el.advCard };
		requestAnimationFrame(function() {
			if (self.state.advModal && self.state.advModal.token === token) modal.classList.add('lbx-modal-show');
		});
		var focusTarget = this.el.advModalClose || this.el.advCard;
		requestAnimationFrame(function() {
			if (!self.state.advModal || self.state.advModal.token !== token) return;
			try { focusTarget.focus({ preventScroll: true }); } catch (e) { try { focusTarget.focus(); } catch (e2) { /* ignore */ } }
		});
	},

	closeAdv: function() {
		var self = this;
		var modal = this.el && this.el.advModal;
		if (!modal || !this.state.advModal) return;
		this.state.advModal = null;
		modal.classList.remove('lbx-modal-show');
		if (this.state.advModalTimer) clearTimeout(this.state.advModalTimer);
		this.state.advModalTimer = setTimeout(function() {
			self.state.advModalTimer = null;
			if (self.state.advModal) return;
			modal.style.display = 'none';
			modal.setAttribute('aria-hidden', 'true');
			var lf = self._advLastFocus;
			if (lf && lf.focus && document.contains(lf) && !lf.disabled) {
				try { lf.focus({ preventScroll: true }); } catch (e) { try { lf.focus(); } catch (e2) { /* ignore */ } }
			}
		}, prefersReduced() ? 0 : 190);
	},

	onAdvKey: function(ev) {
		if (!this.state || !this.state.advModal) return;
		/* 上层还有确认弹窗时，Esc 与焦点陷阱交给确认弹窗处理 */
		if (this.state.modal) return;
		if (ev.key === 'Escape' || ev.key === 'Esc') {
			ev.preventDefault();
			ev.stopPropagation();
			this.closeAdv();
			return;
		}
		if (ev.key !== 'Tab') return;
		var card = this.state.advModal.card;
		if (!card) return;
		var list = card.querySelectorAll('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])');
		var f = [];
		for (var i = 0; i < list.length; i++) {
			if (!list[i].disabled && list[i].offsetParent !== null) f.push(list[i]);
		}
		if (!f.length) { ev.preventDefault(); return; }
		var first = f[0], last = f[f.length - 1], active = document.activeElement;
		if (ev.shiftKey) {
			if (active === first || !card.contains(active)) { ev.preventDefault(); last.focus(); }
		} else if (active === last || !card.contains(active)) { ev.preventDefault(); first.focus(); }
	},

	openModal: function(opt) {
		var self = this;
		var modal = this.el && this.el.modal;
		if (!modal) return;
		if (this.state.modalCloseTimer) { clearTimeout(this.state.modalCloseTimer); this.state.modalCloseTimer = null; }
		/* 若前一个弹窗仍打开（异常切换），先关闭以触发其清理（例如终端会话） */
		if (this.state.modal) { try { this.state.modal.close(); } catch (e) { /* ignore */ } }
		this._modalSeq = (this._modalSeq || 0) + 1;
		var token = this._modalSeq;
		var lastFocus = document.activeElement;
		var persistent = !!opt.persistent;

		while (modal.firstChild) modal.removeChild(modal.firstChild);
		var okBtn = null, cancelBtn = null;
		if (!persistent) {
			okBtn = E('button', { 'class': 'lbx-btn ' + (opt.tone === 'danger' ? 'lbx-btn-danger' : 'lbx-btn-primary'), type: 'button', id: 'lbx-modal-ok' }, opt.okText || '确认');
			cancelBtn = E('button', { 'class': 'lbx-btn lbx-btn-ghost', type: 'button', id: 'lbx-modal-cancel' }, opt.cancelText || '取消');
		}
		var closeBtn = E('button', { 'class': 'lbx-modal-x', type: 'button', id: 'lbx-modal-x', 'aria-label': opt.closeLabel || '关闭对话框' }, closeSVG());
		/* 可选：标题栏附加按钮（如终端弹窗的最大化/还原），由 opt.headButtons 传入 [{id, label, svg, onClick, hidden}] */
		var headBtns = [];
		if (opt.headButtons && opt.headButtons.length) {
			for (var hb = 0; hb < opt.headButtons.length; hb++) {
				(function(def) {
					var b = E('button', { 'class': 'lbx-modal-x lbx-modal-hbtn' + (def.cls ? ' ' + def.cls : ''), type: 'button', id: def.id || ('lbx-modal-hb-' + hb), 'aria-label': def.label || '按钮' }, def.svg || '');
					b.title = def.label || '';
					if (def.hidden) b.hidden = true;
					if (def.onClick) b.addEventListener('click', function(ev) { try { def.onClick(ev, b); } catch (e) { /* ignore */ } });
					headBtns.push(b);
				})(opt.headButtons[hb]);
			}
		}

		var closed = false;
		var close = function() {
			if (closed) return;
			closed = true;
			if (opt.onClose) { try { opt.onClose(); } catch (e) { /* ignore */ } }
			modal.classList.remove('lbx-modal-show');
			self.state.modal = null;
			self.state.modalCloseTimer = setTimeout(function() {
				modal.style.display = 'none';
				modal.setAttribute('aria-hidden', 'true');
				self.state.modalCloseTimer = null;
				if (lastFocus && lastFocus.focus && document.contains(lastFocus) && !lastFocus.disabled) {
					try { lastFocus.focus({ preventScroll: true }); } catch (e) { try { lastFocus.focus(); } catch (e2) { /* ignore */ } }
				}
			}, prefersReduced() ? 0 : 190);
		};

		if (cancelBtn) cancelBtn.addEventListener('click', close);
		closeBtn.addEventListener('click', close);
		if (okBtn) okBtn.addEventListener('click', function() {
			if (okBtn.disabled) return;
			okBtn.disabled = true;
			var fn = opt.onOk;
			close();
			if (fn) fn();
		});

		var headRight = E('div', { 'class': 'lbx-modal-head-actions' }, [ closeBtn ]);
		if (headBtns.length) {
			/* 顺序：最大化/还原（主按钮邻位）在前，关闭在最右 */
			for (var hb2 = headBtns.length - 1; hb2 >= 0; hb2--) headRight.insertBefore(headBtns[hb2], headRight.firstChild);
		}
		var children = [
			E('div', { 'class': 'lbx-modal-head' }, [
				E('div', { 'class': 'lbx-modal-title', id: 'lbx-modal-title' }, opt.title || '确认操作'),
				headRight
			]),
			E('div', { 'class': 'lbx-modal-body', id: 'lbx-modal-body' }, opt.body || [])
		];
		if (!persistent) children.push(E('div', { 'class': 'lbx-modal-foot' }, [ cancelBtn, okBtn ]));

		var card = E('div', {
			'class': 'lbx-modal-card lbx-tone-' + (opt.tone || 'primary') + (opt.cardClass ? ' ' + opt.cardClass : ''),
			role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'lbx-modal-title', 'aria-describedby': 'lbx-modal-body'
		}, children);
		modal.appendChild(card);
		modal.style.display = 'flex';
		modal.setAttribute('aria-hidden', 'false');
		modal.classList.remove('lbx-modal-show');
		void modal.offsetWidth;
		requestAnimationFrame(function() {
			if (token === self._modalSeq && !closed) modal.classList.add('lbx-modal-show');
		});
		this.state.modal = { close: close, token: token, card: card, persistent: persistent, headButtons: headBtns };
		if (opt.onOpen) { try { opt.onOpen(card, close); } catch (e) { /* ignore */ } }
		var focusTarget = opt.focusEl || (persistent ? closeBtn : ((opt.tone === 'danger' || opt.tone === 'warn') ? cancelBtn : okBtn));
		requestAnimationFrame(function() {
			if (token === self._modalSeq && !closed && focusTarget && focusTarget.focus) { try { focusTarget.focus(); } catch (e) { /* ignore */ } }
		});
	},

	closeModal: function() {
		if (this.state && this.state.modal) this.state.modal.close();
	},

	onModalKey: function(ev) {
		if (!this.state || !this.state.modal) return;
		if (ev.key === 'Escape' || ev.key === 'Esc') {
			ev.preventDefault();
			ev.stopPropagation();
			/* 终端等 persistent 弹窗忽略 Esc：只能点击右上角关闭按钮 */
			if (!this.state.modal.persistent) this.closeModal();
			return;
		}
		if (ev.key !== 'Tab') return;
		var card = this.state.modal.card;
		if (!card) return;
		var list = card.querySelectorAll('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])');
		var f = [];
		for (var i = 0; i < list.length; i++) {
			if (!list[i].disabled && list[i].offsetParent !== null) f.push(list[i]);
		}
		if (!f.length) { ev.preventDefault(); return; }
		var first = f[0], last = f[f.length - 1];
		var active = document.activeElement;
		if (ev.shiftKey) {
			if (active === first || !card.contains(active)) { ev.preventDefault(); last.focus(); }
		} else {
			if (active === last || !card.contains(active)) { ev.preventDefault(); first.focus(); }
		}
	},

	modalConfirm: function(title, text, okText, tone, onOk, cancelText) {
		var body = [
			E('div', { 'class': 'lbx-mtext' }, text),
			E('div', { 'class': 'lbx-mhint' }, '点击确认后立即执行。')
		];
		this.openModal({ title: title, tone: tone, body: body, okText: okText, cancelText: cancelText || '取消', onOk: onOk });
	},

	modalPrompt: function(title, text, defaultValue, okText, onOk, cancelText) {
		var self = this;
		var input = E('input', { 'class': 'lbx-input lbx-mfield', id: 'lbx-modal-input', type: 'text', value: defaultValue == null ? '' : String(defaultValue), spellcheck: 'false', autocomplete: 'off', 'aria-label': title });
		var body = [
			E('div', { 'class': 'lbx-mtext' }, text),
			input
		];
		this.openModal({
			title: title, tone: 'primary', body: body, okText: okText || '确认', cancelText: cancelText || '取消',
			focusEl: input,
			onOpen: function(card) {
				input.addEventListener('keydown', function(ev) {
					if (ev.key === 'Enter' && !ev.isComposing) {
						ev.preventDefault();
						var ok = card.querySelector('#lbx-modal-ok');
						if (ok && !ok.disabled) ok.click();
					}
				});
			},
			onOk: function() { if (onOk) onOk(String(input.value || '').trim()); }
		});
		/* openModal 的 onOpen 会在焦点设置前执行，这里再确保输入框获得焦点 */
		requestAnimationFrame(function() { try { input.focus(); input.select(); } catch (e) { /* ignore */ } });
	},

	/* ---------- 子系统 SSH 终端弹窗 ---------- */
	openTerminal: function() {
		var self = this;
		var info = this.state && this.state.info;
		if (!info || !info.installed || !info.running || !info.ip) {
			this.toast('子系统未运行，无法打开终端', 'warn', 2500);
			return;
		}
		if (!info.sshd) {
			this.toast('SSH 服务尚未就绪，请稍后再试', 'warn', 2500);
			return;
		}
		if (this._term) return;

		var host = (info.os && info.os.id) ? String(info.os.id) : 'linuxbox';
		var osName = (info.os && info.os.name) ? info.os.name : host;
		var xtermCss = E('link', { rel: 'stylesheet', href: '/luci-static/resources/view/linuxbox/xterm.css', 'aria-hidden': 'true' });
		var termEl = E('div', { 'class': 'lbx-ssh-term', id: 'lbx-ssh-term', role: 'application', tabindex: '0', 'aria-label': '子系统 SSH 终端' });
		var statusDot = E('i', { 'aria-hidden': 'true' });
		var statusTxt = E('span', { id: 'lbx-ssh-status-txt' }, '正在连接…');
		var statusEl = E('span', { 'class': 'lbx-ssh-status', id: 'lbx-ssh-status' }, [ statusDot, statusTxt ]);
		var reconnectBtn = E('button', { 'class': 'lbx-ssh-reconnect', id: 'lbx-ssh-reconnect', type: 'button' }, '重新连接');
		reconnectBtn.hidden = true;

		var screen = E('div', { 'class': 'lbx-ssh-screen', id: 'lbx-ssh-screen' }, [
			E('div', { 'class': 'lbx-ssh-bar' }, [
				E('span', { 'class': 'lbx-ssh-dots', 'aria-hidden': 'true' }, [ E('i'), E('i'), E('i') ]),
				E('code', { 'class': 'lbx-ssh-target' }, 'root@' + info.ip),
				statusEl,
				reconnectBtn
			]),
			E('div', { 'class': 'lbx-ssh-body' }, [ xtermCss, termEl ]),
			E('div', { 'class': 'lbx-ssh-keybar', id: 'lbx-ssh-keybar', role: 'toolbar', 'aria-label': '终端快捷键' }, [
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'esc', title: 'Esc' }, 'Esc'),
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'tab', title: 'Tab 补全' }, 'Tab'),
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'ctrlc', title: 'Ctrl+C 中断' }, 'Ctrl+C'),
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'ctrld', title: 'Ctrl+D 结束输入' }, 'Ctrl+D'),
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'ctrll', title: 'Ctrl+L 清屏' }, 'Ctrl+L'),
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'up', title: '上一条历史命令' }, '↑'),
				E('button', { type: 'button', 'class': 'lbx-kb', 'data-key': 'down', title: '下一条历史命令' }, '↓')
			]),
			E('div', { 'class': 'lbx-ssh-toast', id: 'lbx-ssh-toast', role: 'status', 'aria-live': 'polite' }, '已复制'),
			E('div', { 'class': 'lbx-ctxmenu', id: 'lbx-ctxmenu', role: 'menu', hidden: '' }, [
				E('button', { type: 'button', 'class': 'lbx-ctxitem', 'data-act': 'copy', role: 'menuitem' }, '复制'),
				E('button', { type: 'button', 'class': 'lbx-ctxitem', 'data-act': 'paste', role: 'menuitem' }, '粘贴'),
				E('button', { type: 'button', 'class': 'lbx-ctxitem', 'data-act': 'selectall', role: 'menuitem' }, '全选'),
				E('button', { type: 'button', 'class': 'lbx-ctxitem', 'data-act': 'clear', role: 'menuitem' }, '清屏')
			])
		]);

		var t = {
			gen: 0, stopped: false, ws: null, term: null, fit: null, ro: null,
			host: host, osName: osName, ip: info.ip, ready: false, connected: false,
			maximized: false, maxBtn: null, keybar: null, toastEl: null, ctxEl: null, toastTimer: null, ctxOpen: false,
			statusEl: statusEl, statusTxt: statusTxt, reconnectBtn: reconnectBtn, screen: screen, termEl: termEl
		};
		this._term = t;
		this._termSetStatus(t, 'warn', '正在连接…');

		this.openModal({
			title: 'SSH 终端',
			body: [ screen ],
			persistent: true,
			cardClass: 'lbx-modal-ssh-card',
			closeLabel: '关闭终端',
			headButtons: [ {
				id: 'lbx-modal-max', label: '最大化终端', svg: maximizeSVG(),
				cls: 'lbx-modal-maxbtn',
				onClick: function(ev) { if (ev) { ev.preventDefault(); ev.stopPropagation(); } self._termToggleMax(t); }
			} ],
			onOpen: function(card, closeFn) {
				t.card = card;
				t.closeFn = closeFn;
				t.maxBtn = card.querySelector('#lbx-modal-max');
				self._termBind(t);
				self._termStart(t);
				self._termApplyMax(t, false);
			},
			onClose: function() {
				var modalEl = t.card && t.card.parentNode;
				if (modalEl && modalEl.classList) modalEl.classList.remove('lbx-modal-maxed');
				self._termClose(t);
			}
		});
	},

	/* 终端弹窗最大化 / 还原：只切换卡片 CSS 类与按钮图标，随后重新 fit 终端的行列数并同步到 PTY */
	_termApplyMax: function(t, on) {
		var self = this;
		if (!t || t.stopped) return;
		t.maximized = !!on;
		if (t.card) {
			if (on) t.card.classList.add('lbx-modal-ssh-max');
			else t.card.classList.remove('lbx-modal-ssh-max');
		}
		var modalEl = t.card && t.card.parentNode;
		if (modalEl && modalEl.classList) {
			if (on) modalEl.classList.add('lbx-modal-maxed');
			else modalEl.classList.remove('lbx-modal-maxed');
		}
		var btn = t.maxBtn || (t.card && t.card.querySelector('#lbx-modal-max'));
		if (btn) t.maxBtn = btn;
		if (btn) {
			btn.innerHTML = on ? restoreSVG() : maximizeSVG();
			btn.setAttribute('aria-label', on ? '还原终端窗口' : '最大化终端');
			btn.title = on ? '还原终端窗口' : '最大化终端';
			btn.setAttribute('aria-pressed', on ? 'true' : 'false');
		}
		t.maximized = !!on;
		/* 等 CSS 过渡/布局稳定后再 fit 终端，保证 xterm 依据新尺寸计算行列 */
		var refit = function() { if (t && !t.stopped) { self._termFit(t); self._termSyncSize(t); } };
		requestAnimationFrame(function() { requestAnimationFrame(refit); });
		setTimeout(refit, 120);
		setTimeout(refit, 320);
	},

	_termSyncSize: function(t) {
		if (!t || t.stopped || !t.term || !t.term.cols) return;
		if (t.__lastCols === t.term.cols && t.__lastRows === t.term.rows) return;
		t.__lastCols = t.term.cols; t.__lastRows = t.term.rows;
		try { if (t.ws && t.ws.readyState === 1) { t.lastCols = 0; t.lastRows = 0; this._termSendResize(t, t.term.cols, t.term.rows); } } catch (e) { /* ignore */ }
	},

	_termToggleMax: function(t) {
		this._termApplyMax(t, !(t && t.maximized));
	},

	_termBind: function(t) {
		var self = this;
		t.keybar = t.screen.querySelector('#lbx-ssh-keybar');
		t.toastEl = t.screen.querySelector('#lbx-ssh-toast');
		t.ctxEl = t.screen.querySelector('#lbx-ctxmenu');
		/* 原生 paste 事件（右键菜单点击 / Ctrl+Shift+V / 浏览器菜单粘贴）：
		 *  - 浏览器带出文本时 xterm 已通过 onData 送达，这里只清零待确认标记；
		 *  - HTTP 非安全上下文里部分浏览器允许粘贴事件但不带数据（clipboardData 为空），此时由这里
		 *    以 `t.__pasteSeq > 0` 识别并弹出一次温和提示，避免「什么都没发生」的困惑。 */
		t.screen.addEventListener('paste', function(ev) {
			t.__pasteSeq = 0; /* 原生 paste 已到达：取消 _termPaste 的兜底定时器 */
			var cd = ev && ev.clipboardData;
			var data = '';
			try { data = cd ? cd.getData('text/plain') : ''; } catch (e) { data = ''; }
			/* 部分浏览器在 HTTP / 无头环境下允许 paste 事件但不带数据：给一次明确的权限提示，
			 * 不误报成「浏览器不支持」；HTTPS 下带数据则静默通过 */
			if (!data) self._termToast(t, '未能读取剪贴板，请允许浏览器访问剪贴板或改用 HTTPS 页面', 2400);
		}, true);
		/* 点击终端区域：允许拖选复制；否则把焦点交还终端，便于直接输入 */
		t.screen.addEventListener('mousedown', function(ev) {
			if (t.stopped) return;
			var tag = ev.target && ev.target.tagName ? ev.target.tagName.toLowerCase() : '';
			if (tag === 'button') return;
			self._termHideCtx(t);
		});
		t.screen.addEventListener('click', function(ev) {
			if (t.stopped || !t.term) return;
			var tag = ev.target && ev.target.tagName ? ev.target.tagName.toLowerCase() : '';
			if (tag === 'button') return;
			/* 快捷键条与弹出菜单上的点击不抢焦点 */
			if (ev.target && ev.target.closest && (ev.target.closest('#lbx-ssh-keybar') || ev.target.closest('#lbx-ctxmenu'))) return;
			var sel = '';
			try { sel = window.getSelection ? String(window.getSelection()) : ''; } catch (e) { sel = ''; }
			if (sel) return;
			try { t.term.focus(); } catch (e) { /* ignore */ }
		});
		/* 快捷键条：按下后向 PTY 发送对应控制序列，并保持终端焦点 */
		if (t.keybar) {
			t.keybar.addEventListener('mousedown', function(ev) { ev.preventDefault(); });
			t.keybar.addEventListener('click', function(ev) {
				var b = ev.target && ev.target.closest ? ev.target.closest('.lbx-kb') : null;
				if (!b || t.stopped) return;
				var k = b.getAttribute('data-key');
				var seq = '';
				if (k === 'esc') seq = '\x1b';
				else if (k === 'tab') seq = '\t';
				else if (k === 'ctrlc') seq = '\x03';
				else if (k === 'ctrld') seq = '\x04';
				else if (k === 'ctrll') seq = '\x0c';
				else if (k === 'up') seq = '\x1b[A';
				else if (k === 'down') seq = '\x1b[B';
				if (seq) self._termSendInput(t, seq);
				try { if (t.term) t.term.focus(); } catch (e) { /* ignore */ }
			});
		}
		/* 右键：弹出复制/粘贴菜单；菜单按钮在内部走原生粘贴事件（浏览器授予用户激活），不阻止默认行为 */
		t.screen.addEventListener('contextmenu', function(ev) {
			if (t.stopped) return;
			if (ev.target && ev.target.closest && (ev.target.closest('#lbx-ssh-keybar') || ev.target.closest('#lbx-ctxmenu'))) return;
			ev.preventDefault();
			self._termShowCtx(t, ev.clientX, ev.clientY);
		});
		document.addEventListener('mousedown', function(ev) {
			if (!t.ctxOpen) return;
			if (t.ctxEl && ev.target && ev.target.closest && ev.target.closest('#lbx-ctxmenu')) return;
			self._termHideCtx(t);
		}, true);
		if (t.ctxEl) {
			/* 菜单项：mousedown 阻止默认行为避免焦点丢失/文本选区塌缩；click 保持默认行为（user activation），菜单不拦截 paste 冒泡 */
			t.ctxEl.addEventListener('mousedown', function(ev) { if (ev.target && ev.target.closest && ev.target.closest('.lbx-ctxitem')) ev.preventDefault(); });
			t.ctxEl.addEventListener('click', function(ev) {
				var b = ev.target && ev.target.closest ? ev.target.closest('.lbx-ctxitem') : null;
				if (!b) return;
				var act = b.getAttribute('data-act');
				self._termHideCtx(t);
				var keepFocus = true;
				if (act === 'copy') self._termCopySelection(t);
				else if (act === 'paste') {
					/* 不再依赖「聚焦终端等浏览器原生粘贴」：点击是受信任手势，直接用 Clipboard API 读剪贴板；
					 * HTTP 非安全上下文没有 readText 时走 execCommand('paste') 兜底，仍不行才提示 */
					self._termPaste(t);
					try { if (t.term) t.term.focus(); } catch (e) { /* ignore */ }
					keepFocus = false;
				} else if (act === 'selectall') {
					try { if (t.term) t.term.selectAll(); } catch (e) { /* ignore */ }
					self._termCopySelection(t);
				} else if (act === 'clear') {
					try { if (t.term) t.term.clear(); } catch (e) { /* ignore */ }
				}
				if (keepFocus) { try { if (t.term) t.term.focus(); } catch (e) { /* ignore */ } }
			});
		}
		t.reconnectBtn.addEventListener('click', function() {
			if (t.stopped || t.connected) return;
			self._termReconnect(t);
		});
	},

	/* 终端内选择文本后自动复制：鼠标松开后若存在选区，复制并显示 2 秒「已复制」提示 */
	_termInitSelection: function(t) {
		var self = this;
		if (!t.termEl || t.__selBound) return;
		t.__selBound = true;
		var onUp = function() {
			setTimeout(function() {
				if (t.stopped || !t.term) return;
				var sel = '';
				try { sel = t.term.getSelection ? String(t.term.getSelection()) : ''; } catch (e) { sel = ''; }
				if (!sel) return;
				self._termCopyText(t, sel);
			}, 0);
		};
		t.termEl.addEventListener('mouseup', onUp);
		t.termEl.addEventListener('touchend', onUp, { passive: true });
	},

	_termToast: function(t, txt, ms) {
		if (!t || !t.toastEl) return;
		setText(t.toastEl, txt);
		t.toastEl.classList.add('lbx-show');
		if (t.toastTimer) clearTimeout(t.toastTimer);
		t.toastTimer = setTimeout(function() {
			if (t.toastEl) t.toastEl.classList.remove('lbx-show');
			t.toastTimer = null;
		}, ms || 2000);
	},

	_termCopyText: function(t, txt) {
		var self = this;
		txt = String(txt == null ? '' : txt);
		if (!txt) return;
		var done = function(ok) {
			self._termToast(t, ok ? '已复制' : '复制失败（请检查浏览器剪贴板权限）', 2000);
		};
		var fallback = function() {
			try {
				var ta = document.createElement('textarea');
				ta.value = txt;
				ta.setAttribute('readonly', '');
				ta.style.position = 'fixed'; ta.style.left = '-9999px'; ta.style.top = '0';
				document.body.appendChild(ta);
				ta.select();
				var ok = false;
				try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
				document.body.removeChild(ta);
				done(ok);
			} catch (e) { done(false); }
		};
		try {
			if (navigator.clipboard && navigator.clipboard.writeText) {
				navigator.clipboard.writeText(txt).then(function() { done(true); }, fallback);
			} else {
				fallback();
			}
		} catch (e) { fallback(); }
	},

	_termCopySelection: function(t) {
		if (!t || !t.term) return;
		var sel = '';
		try { sel = t.term.getSelection ? String(t.term.getSelection()) : ''; } catch (e) { sel = ''; }
		if (!sel) { this._termToast(t, '请先选中要复制的文本', 1600); return; }
		this._termCopyText(t, sel);
	},

	/* 粘贴：不再用「先读剪贴板再写入」的旧方式（HTTP 非安全上下文没有 navigator.clipboard，会误报不支持），
	 * 而是依赖浏览器原生 paste 事件（由 xterm 的 textarea 接收并通过 onData 写入 PTY）：
	 *  - 右键菜单「粘贴」是受信任点击，浏览器会允许对已聚焦终端执行原生粘贴；
	 *  - Ctrl+Shift+V / Shift+Insert 交给浏览器默认处理（Ctrl+Shift+V 在多数浏览器是「无格式粘贴」语义）。
	 * 仅在浏览器拒绝（无原生 paste 到达）时给出一次温和提示。 */
	_termPaste: function(t) {
		var self = this;
		if (!t || t.stopped) return;
		var seq = (t.__pasteSeq = (t.__pasteSeq || 0) + 1);
		t.__pasteAt = Date.now();
		var insert = function(txt) {
			if (!txt) return;
			t.__pasteSeq = 0; /* 已插入：取消兜底定时器 */
			var s = String(txt);
			if (s.indexOf('\r') >= 0 && s.indexOf('\n') < 0) s = s.replace(/\r/g, '\r\n');
			self._termSendInput(t, s);
		};
		/* 1) Clipboard API（HTTPS / localhost 安全上下文） */
		try {
			if (navigator.clipboard && navigator.clipboard.readText) {
				navigator.clipboard.readText().then(insert, function() { /* 无权限：转兜底 */ });
				return;
			}
		} catch (e) { /* ignore */ }
		/* 2) 非安全上下文（HTTP）：execCommand('paste') 在部分浏览器可用 */
		var legacy = function() {
			try {
				var ta = document.createElement('textarea');
				ta.setAttribute('aria-hidden', 'true');
				ta.style.position = 'fixed'; ta.style.left = '-9999px'; ta.style.top = '0';
				document.body.appendChild(ta);
				ta.focus();
				var ok = false;
				try { ok = document.execCommand('paste'); } catch (e) { ok = false; }
				var v = ta.value;
				document.body.removeChild(ta);
				if (ok && v) { insert(v); return true; }
			} catch (e) { /* ignore */ }
			return false;
		};
		if (legacy()) return;
		/* 3) 都不行：给一次温和提示（说明改用 HTTPS 或手动快捷键，不再误报「浏览器不支持」） */
		setTimeout(function() {
			if (t.__pasteSeq !== seq) return;
			self._termToast(t, '无法读取剪贴板，请改用 HTTPS 页面或手动 Ctrl+Shift+V 粘贴', 2400);
		}, 600);
	},

	_termShowCtx: function(t, x, y) {
		if (!t.ctxEl) return;
		var rect = t.screen.getBoundingClientRect();
		var mx = Math.max(6, Math.min(x - rect.left, rect.width - 132));
		var my = Math.max(6, Math.min(y - rect.top, rect.height - 130));
		t.ctxEl.style.left = Math.round(mx) + 'px';
		t.ctxEl.style.top = Math.round(my) + 'px';
		t.ctxEl.hidden = false;
		t.ctxOpen = true;
	},

	_termHideCtx: function(t) {
		if (!t || !t.ctxEl || !t.ctxOpen) return;
		t.ctxEl.hidden = true;
		t.ctxOpen = false;
	},

	_termSetStatus: function(t, kind, txt) {
		var cls = 'lbx-ssh-status' + (kind ? ' ' + kind : '');
		if (t.statusEl.className !== cls) t.statusEl.className = cls;
		setText(t.statusTxt, txt);
	},

	_termEnsureLib: function() {
		var self = this;
		if (window.Terminal) return Promise.resolve(true);
		if (self._xtermP) return self._xtermP;
		var load = function(src) {
			return new Promise(function(resolve) {
				var s = document.createElement('script');
				s.src = src;
				s.async = true;
				s.onload = function() { resolve(!!window.Terminal); };
				s.onerror = function() { resolve(false); };
				document.head.appendChild(s);
			});
		};
		self._xtermP = load('/luci-static/resources/view/linuxbox/xterm.js').then(function(ok) {
			if (!ok || !window.Terminal) return false;
			return load('/luci-static/resources/view/linuxbox/addon-fit.js').then(function(ok2) {
				return !!(ok2 && window.FitAddon && window.FitAddon.FitAddon);
			});
		}, function() { return false; });
		return self._xtermP;
	},

	_termBuild: function(t) {
		var self = this;
		if (t.term) return t.term;
		var TermCtor = window.Terminal;
		var term = new TermCtor({
			cursorBlink: true,
			cursorStyle: 'block',
			fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", "Courier New", monospace',
			fontSize: 13,
			lineHeight: 1.2,
			letterSpacing: 0,
			scrollback: 5000,
			allowProposedApi: false,
			convertEol: false,
			rightClickSelectsWord: false,
			macOptionIsMeta: false,
			theme: {
				background: '#0a1017',
				foreground: '#d5e3ee',
				cursor: '#5fe3c0',
				cursorAccent: '#0a1017',
				selectionBackground: 'rgba(95, 227, 192, .32)',
				black: '#0a1017', red: '#ff7b82', green: '#5fe3a0', yellow: '#f5d98a', blue: '#7fb8f5', magenta: '#d3a6ff', cyan: '#5fe3c0', white: '#d5e3ee',
				brightBlack: '#5b6b7c', brightRed: '#ffa3a8', brightGreen: '#8df0bd', brightYellow: '#ffe7a8', brightBlue: '#a7d1ff', brightMagenta: '#e6c6ff', brightCyan: '#8ff0dc', brightWhite: '#ffffff'
			}
		});
		var fit = null;
		try {
			if (window.FitAddon && window.FitAddon.FitAddon) {
				fit = new window.FitAddon.FitAddon();
				term.loadAddon(fit);
			}
		} catch (e) { fit = null; }
		term.open(t.termEl);
		t.term = term;
		t.fit = fit;
		/* 键盘快捷键：Ctrl+Shift+C 复制选中、Ctrl+Shift+V 粘贴、Ctrl+Insert 复制、Shift+Insert 粘贴 */
		try {
			term.attachCustomKeyEventHandler(function(ev) {
				/* 粘贴（Ctrl+Shift+V / Shift+Insert / 右键菜单「粘贴」）完全不拦截：统一交给浏览器原生粘贴流程
				 * （xterm 的隐藏 textarea 收到 paste 事件后经 onData → PTY；内容/提示由 _termBind 的 paste 监听处理） */
				if (ev.type === 'paste' || ev.type !== 'keydown') return true;
				var k = (ev.key || '').toLowerCase();
				/* Ctrl+V 被浏览器保留给终端粘贴语义（xterm 会当作字面 ^V 发送），这里把「粘贴」快捷键显式放行给默认浏览器行为 */
				if (ev.ctrlKey && ev.shiftKey && k === 'v') return true;
				if ((ev.ctrlKey && ev.shiftKey && k === 'c') || (ev.ctrlKey && k === 'insert' && !ev.shiftKey)) {
					if (term.hasSelection && term.hasSelection()) self._termCopySelection(t);
					return false;
				}
				if (ev.ctrlKey && ev.shiftKey && k === 'a') {
					try { term.selectAll(); } catch (e) { /* ignore */ }
					return false;
				}
				return true;
			});
		} catch (e) { /* ignore */ }
		self._termInitSelection(t);
		term.onData(function(data) {
			self._termSendInput(t, data);
		});
		term.onResize(function(sz) {
			self._termSendResize(t, sz.cols, sz.rows);
		});
		/* 交互式全屏程序（vim/htop 等）启用备用屏幕时不会自动带入，这里在退出时恢复提示：靠 shell 自身完成 */
		if (window.ResizeObserver) {
			try {
				t.ro = new ResizeObserver(function() { self._termFit(t); self._termSyncSize(t); });
				t.ro.observe(t.termEl);
			} catch (e) { t.ro = null; }
		}
		this._termFit(t);
		return term;
	},

	_termFit: function(t) {
		if (!t || t.stopped || !t.term || !t.fit) return;
		var r = t.termEl.getBoundingClientRect();
		if (r.width < 40 || r.height < 30) return;
		try { t.fit.fit(); } catch (e) { /* ignore */ }
	},

	_termSendResize: function(t, cols, rows) {
		if (!t || t.stopped || !t.connected || !t.ws || t.ws.readyState !== 1) return;
		if (!cols || !rows) return;
		if (t.lastCols === cols && t.lastRows === rows) return;
		t.lastCols = cols; t.lastRows = rows;
		try { t.ws.send(JSON.stringify({ type: 'resize', cols: cols, rows: rows })); } catch (e) { /* ignore */ }
	},

	_termSendInput: function(t, data) {
		if (!t || t.stopped || !t.connected || !t.ws || t.ws.readyState !== 1) return;
		try {
			var enc = new TextEncoder();
			t.ws.send(enc.encode(data));
		} catch (e) {
			/* 发送失败：交给 onclose 统一处理 */
		}
	},

	_termCfg: function(id) {
		/* 向 CGI 取本次打开的终端配置：{port, token, tls}（后端按需启动、每次打开轮换令牌） */
		return fetch('/cgi-bin/lbx-term?id=' + encodeURIComponent(id), { method: 'GET', cache: 'no-store', credentials: 'same-origin' }).then(function(res) {
			if (!res.ok) {
				return res.text().then(function(txt) {
					var msg = '';
					try { msg = (JSON.parse(txt) || {}).error || ''; } catch (e) { msg = ''; }
					throw new Error(msg || ('HTTP ' + res.status));
				});
			}
			return res.json();
		});
	},

	_termNewId: function() {
		var hex = '0123456789abcdef', s = '';
		try {
			if (window.crypto && window.crypto.getRandomValues) {
				var a = new Uint8Array(16);
				window.crypto.getRandomValues(a);
				for (var i = 0; i < 16; i++) s += hex.charAt(a[i] >> 4) + hex.charAt(a[i] & 15);
				return s;
			}
		} catch (e) { /* ignore */ }
		for (var j = 0; j < 32; j++) s += hex.charAt(Math.floor(Math.random() * 16));
		return s;
	},

	_termStart: function(t) {
		var self = this;
		if (!t || t.stopped || this._term !== t) return;
		t.gen++;
		var gen = t.gen;
		t.connected = false;
		t.ready = false;
		t.lastCols = 0; t.lastRows = 0;
		this._termSetStatus(t, 'warn', '正在连接…');
		t.reconnectBtn.hidden = true;
		if (t.ws) {
			try { t.ws.onopen = t.ws.onmessage = t.ws.onclose = t.ws.onerror = null; t.ws.close(); } catch (e) { /* ignore */ }
			t.ws = null;
		}
		this._termEnsureLib().then(function(ok) {
			if (self._term !== t || t.stopped || gen !== t.gen) return;
			if (!ok) {
				self._termFail(t, '终端组件加载失败，请刷新页面重试', false);
				return;
			}
			var term = self._termBuild(t);
			if (t.fresh !== false) {
				term.reset();
				term.clear();
			}
			t.fresh = false;
			self._termFit(t);
			self._termCfg(self._termNewId()).then(function(cfg) {
				if (self._term !== t || t.stopped || gen !== t.gen) return;
				if (!cfg || !cfg.port || !cfg.token) {
					self._termFail(t, '终端服务返回异常', true);
					return;
				}
				self._termOpenWs(t, gen, cfg);
			}, function(err) {
				if (self._term !== t || t.stopped || gen !== t.gen) return;
				self._termFail(t, String(err && err.message ? err.message : (err || '无法连接终端服务')), true);
			});
		}, function() {
			if (self._term !== t || t.stopped || gen !== t.gen) return;
			self._termFail(t, '终端组件加载失败，请刷新页面重试', false);
		});
	},

	_termOpenWs: function(t, gen, cfg) {
		var self = this;
		/* HTTP 页面用明文 ws（同源且非混合内容，避免浏览器对自签证书报警）；HTTPS 页面用 wss（失败自动回退 ws） */
		var httpsPage = (window.location && window.location.protocol === 'https:');
		var scheme = (cfg && cfg.tls && httpsPage) ? 'wss:' : 'ws:';
		var url = scheme + '//' + window.location.hostname + ':' + cfg.port + '/ws/' + cfg.token;
		var ws;
		try { ws = new WebSocket(url); } catch (e) {
			this._termFail(t, '无法连接终端服务', true);
			return;
		}
		t.ws = ws;
		try { ws.binaryType = 'arraybuffer'; } catch (e) { /* ignore */ }
		ws.onopen = function() {
			if (self._term !== t || t.stopped || gen !== t.gen) { try { ws.close(); } catch (e) { /* ignore */ } return; }
			t.connected = true;
			t.ready = false;
			self._termSetStatus(t, 'ok', '已连接');
			self._termFit(t);
			var cols = t.term ? t.term.cols : 0, rows = t.term ? t.term.rows : 0;
			if (cols && rows) self._termSendResize(t, cols, rows);
			try { if (t.term) t.term.focus(); } catch (e) { /* ignore */ }
		};
		ws.onmessage = function(ev) {
			if (self._term !== t || t.stopped || gen !== t.gen) return;
			if (typeof ev.data === 'string') {
				try {
					var m = JSON.parse(ev.data);
					if (m && m.type === 'exit') { self._termDead(t, ''); return; }
					if (m && m.type === 'error') { self._termFail(t, m.message || '终端服务错误', true); return; }
				} catch (e) { /* 普通文本输出，按终端内容写入 */ }
				if (t.term) t.term.write(ev.data);
				return;
			}
			var buf = ev.data instanceof ArrayBuffer ? ev.data : null;
			if (!buf) return;
			var bytes = new Uint8Array(buf);
			if (t.term) {
				var s = '';
				for (var off = 0; off < bytes.length; off += 0x8000) {
					s += String.fromCharCode.apply(null, bytes.subarray(off, Math.min(off + 0x8000, bytes.length)));
				}
				t.term.write(s);
			}
		};
		ws.onerror = function() { /* 由 onclose 统一处理 */ };
		ws.onclose = function() {
			if (self._term !== t || t.stopped || gen !== t.gen) return;
			if (t.ws === ws) t.ws = null;
			if (t.connected) { self._termDead(t, ''); return; }
			/* HTTPS 页面的 wss 使用本机自签名证书：浏览器校验失败时自动回退 ws 再试一次 */
			if (cfg && cfg.tls && !cfg._retry) {
				cfg._retry = true;
				self._termOpenWs(t, gen, { port: cfg.port, token: cfg.token, tls: false });
				return;
			}
			self._termFail(t, '无法连接终端服务，请检查子系统是否运行', true);
		};
	},

	_termFail: function(t, msg, canReconnect) {
		if (!t || t.stopped) return;
		t.connected = false;
		if (t.ws) { try { t.ws.close(); } catch (e) { /* ignore */ } t.ws = null; }
		this._termSetStatus(t, 'err', '连接失败');
		this._termWrite(t, '\r\n连接失败：' + (msg || '未知错误') + '\r\n');
		t.reconnectBtn.hidden = !canReconnect;
	},

	_termDead: function(t, msg) {
		if (!t || t.stopped) return;
		var was = t.connected;
		t.connected = false;
		if (t.ws) { try { t.ws.close(); } catch (e) { /* ignore */ } t.ws = null; }
		if (!was) return;
		this._termSetStatus(t, 'err', '已断开');
		this._termWrite(t, '\r\n[终端会话已结束' + (msg ? '：' + msg : '') + ']\r\n');
		t.reconnectBtn.hidden = false;
	},

	_termReconnect: function(t) {
		if (!t || t.stopped) return;
		this._termStart(t);
	},

	_termWrite: function(t, txt) {
		if (t.term) t.term.write(txt);
	},

	_termClose: function(t) {
		if (!t || t.stopped) return;
		t.stopped = true;
		t.gen++;
		if (this._term === t) this._term = null;
		if (t.ro) { try { t.ro.disconnect(); } catch (e) { /* ignore */ } t.ro = null; }
		if (t.toastTimer) { clearTimeout(t.toastTimer); t.toastTimer = null; }
		this._termHideCtx(t);
		if (t.ws) {
			try { t.ws.onopen = t.ws.onmessage = t.ws.onclose = t.ws.onerror = null; t.ws.close(); } catch (e) { /* ignore */ }
			t.ws = null;
		}
		if (t.term) {
			try { t.term.dispose(); } catch (e) { /* ignore */ }
			t.term = null;
		}
	},

	/* ---------- 样式 ---------- */
	css: function() {
		return `
#lbx-root {
	scroll-behavior: smooth;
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
	--lbx-shadow: 0 1px 2px rgba(15, 23, 42, .04), 0 10px 26px -18px rgba(15, 23, 42, .18);
	display: flex;
	flex-direction: column;
	gap: 16px;
	max-width: 1240px;
	margin: 0 auto;
	padding: 6px 2px 40px;
	color: var(--lbx-ink);
	font-family: inherit;
	-webkit-font-smoothing: antialiased;
}
#lbx-root, #lbx-root * { box-sizing: border-box; }
#lbx-root [hidden] { display: none !important; }
#lbx-root button { font-family: inherit; cursor: pointer; }
#lbx-root button:disabled { cursor: not-allowed; }
#lbx-root button:focus-visible, #lbx-root a:focus-visible, #lbx-root [tabindex]:focus-visible { outline: 2px solid var(--lbx-accent); outline-offset: 2px; }
#lbx-root .lbx-input:focus-visible, #lbx-root .lbx-select:focus-visible { outline: none; }
#lbx-root .lbx-muted { color: var(--lbx-muted); font-size: 13px; line-height: 1.6; }
#lbx-root .lbx-hint { color: var(--lbx-muted); font-size: 12px; line-height: 1.55; }
#lbx-root .lbx-h2 { display: flex; align-items: center; font-size: 17px; font-weight: 800; letter-spacing: .2px; }
#lbx-root .lbx-h2-bar { display: inline-block; width: 4px; height: 16px; border-radius: 4px; background: var(--lbx-accent); margin-right: 9px; }
#lbx-root .lbx-sr { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
#lbx-root .lbx-linkbtn { font-size: 12px; font-weight: 700; color: var(--lbx-accent); background: transparent; border: 1px solid var(--lbx-border); border-radius: 999px; padding: 6px 11px; min-height: 32px; white-space: nowrap; }
#lbx-root .lbx-empty { padding: 18px; border: 1px dashed var(--lbx-border); border-radius: 14px; color: var(--lbx-muted); font-size: 13px; }

/* ---------- 顶部切换栏（LinuxBox ↔ 运行环境安装器） ---------- */
#lbx-root { --lbx-ease-out: cubic-bezier(.23, 1, .32, 1); --lbx-ease-in-out: cubic-bezier(.77, 0, .175, 1); }
#lbx-root .lbx-tabbar { position: relative; display: flex; align-items: center; gap: 14px; flex-wrap: wrap; padding: 8px 10px 8px 12px; background: var(--lbx-card); border: 1px solid var(--lbx-border); border-radius: 16px; box-shadow: var(--lbx-shadow); }
#lbx-root .lbx-tabbar-brand { display: flex; align-items: center; gap: 9px; flex: 0 0 auto; }
#lbx-root .lbx-tabbar-ico { width: 26px; height: 26px; border-radius: 8px; flex: 0 0 auto; display: inline-flex; }
#lbx-root .lbx-tabbar-ico svg { display: block; width: 26px; height: 26px; }
#lbx-root .lbx-tabbar-name { font-size: 15px; font-weight: 800; letter-spacing: .2px; display: inline-flex; align-items: center; gap: 7px; }
#lbx-root .lbx-tabbar-name .lbx-brand-ver { font-size: 11px; padding: 1px 7px; }
/* 独立导航栏（子系统 / 运行环境安装器）+ 子系统切换栏：同处一个吸顶停靠区，避免相互遮挡 */
#lbx-root .lbx-topdock {
	position: sticky; top: 8px; z-index: 30;
	display: flex; flex-direction: column; gap: 6px;
	padding: 6px;
	background: rgba(255, 255, 255, .88);
	-webkit-backdrop-filter: blur(16px) saturate(150%); backdrop-filter: blur(16px) saturate(150%);
	border: 1px solid rgba(15, 23, 42, .08);
	border-radius: 18px;
	box-shadow: 0 1px 0 rgba(255, 255, 255, .85) inset, 0 14px 30px -22px rgba(15, 23, 42, .5);
}
#lbx-root .lbx-navbar { display: flex; align-items: center; }
#lbx-root .lbx-navbar .lbx-tab-list { margin-left: 0; width: 100%; flex: 1 1 auto; }
#lbx-root .lbx-tab-list { position: relative; display: flex; align-items: center; gap: 4px; margin-left: auto; padding: 3px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); border-radius: 11px; }
#lbx-root .lbx-tab { position: relative; z-index: 1; display: inline-flex; align-items: center; gap: 7px; padding: 7px 14px; border: 0; border-radius: 9px; background: transparent; color: var(--lbx-muted); font-size: 13px; font-weight: 700; white-space: nowrap; cursor: pointer; transition: color .18s ease, transform .16s var(--lbx-ease-out); }
#lbx-root .lbx-tab:hover { color: var(--lbx-ink); }
#lbx-root .lbx-tab:active { transform: scale(.97); }
#lbx-root .lbx-tab.lbx-tab-active { color: #fff; }
#lbx-root .lbx-tab-ico { display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; font-size: 13px; line-height: 1; }
#lbx-root .lbx-tab-ind { position: absolute; top: 3px; left: 0; height: calc(100% - 6px); width: 0; border-radius: 9px; background: var(--lbx-accent); box-shadow: 0 2px 8px rgba(24, 163, 186, .35); transition: transform .25s var(--lbx-ease-in-out), width .25s var(--lbx-ease-in-out); pointer-events: none; }
#lbx-root .lbx-tabs-panel { display: flex; flex-direction: column; gap: 16px; }
#lbx-root .lbx-tabs-panel[hidden] { display: none !important; }
#lbx-root .lbx-tab-on { animation: lbxTabIn .24s var(--lbx-ease-out); }
@keyframes lbxTabIn { from { opacity: 0; transform: translateY(6px); } to { opacity: 1; transform: none; } }
#lbx-root .lbx-tab-rt { margin-top: 0; }
#lbx-root .lbx-tab-rt #re-root { max-width: none; margin: 0; }
/* 内嵌的运行环境安装器：跟随 LinuxBox 卡片圆角/字体，去掉自带外边距 */
#lbx-root .lbx-tab-rt #re-root { padding: 0; background: transparent; max-width: none; }
#lbx-root .lbx-tab-rt #re-root .re-card { box-shadow: var(--lbx-shadow); border-color: var(--lbx-border); border-radius: 16px; }
@media (max-width: 720px) {
	#lbx-root .lbx-tabbar { border-radius: 14px; flex-wrap: nowrap; }
	#lbx-root .lbx-tab-list { margin-left: 0; flex: 1 1 180px; width: auto; min-width: 0; justify-content: stretch; }
	#lbx-root .lbx-tabbar-brand { flex: 1 1 auto; min-width: 0; }
	#lbx-root .lbx-theme-btn { width: 38px; height: 38px; margin-left: auto; }
	#lbx-root .lbx-tab-list .lbx-tab { flex: 1 1 auto; justify-content: center; }
	#lbx-root .lbx-tab { flex: 1 1 0; justify-content: center; }
	#lbx-root .lbx-navbar .lbx-tab-list { width: 100%; }
}


/* ---------- 工具提示（悬停意图：悬停延迟出现，键盘聚焦立即出现） ---------- */
#lbx-root [data-tip] { position: relative; }
#lbx-root [data-tip]::after {
	content: attr(data-tip);
	position: absolute; right: 0; bottom: calc(100% + 7px); z-index: 30;
	padding: 4px 8px; border-radius: 7px; background: #2c2f34; color: #f4f6f9;
	font-size: 11.5px; font-weight: 600; line-height: 1.4; white-space: nowrap;
	opacity: 0; pointer-events: none; transform: translateY(3px);
	transition: opacity .15s ease, transform .15s ease;
}
#lbx-root [data-tip]:focus-visible::after { opacity: 1; transform: translateY(0); }
#lbx-root [data-tip]:disabled::after { display: none; }

/* ---------- Hero ---------- */
#lbx-root .lbx-hero {
	position: relative; overflow: hidden; border-radius: 24px;
	padding: 25px 27px 21px;
	background: var(--lbx-card);
	color: var(--lbx-ink);
	border: 1px solid rgba(24, 163, 186, .18);
	box-shadow: var(--lbx-shadow);
	isolation: isolate;
}
#lbx-root .lbx-hero-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
#lbx-root .lbx-brand { display: flex; align-items: center; gap: 13px; }
#lbx-root .lbx-brand-icon { width: 46px; height: 46px; border-radius: 14px; flex: 0 0 auto; }
#lbx-root .lbx-brand-icon svg { display: block; }
#lbx-root .lbx-brand-name { font-size: 22px; font-weight: 800; letter-spacing: .4px; display: flex; align-items: center; gap: 8px; }
#lbx-root .lbx-brand-ver { font-size: 12px; font-weight: 700; padding: 2px 8px; border-radius: 999px; background: rgba(24, 163, 186, .1); border: 1px solid rgba(24, 163, 186, .25); color: var(--lbx-accent); letter-spacing: .4px; }
#lbx-root .lbx-brand-sub { font-size: 12.5px; color: var(--lbx-muted); margin-top: 3px; letter-spacing: .3px; }
#lbx-root .lbx-hero-badges { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
#lbx-root .lbx-badge { display: inline-flex; align-items: center; gap: 6px; padding: 6px 13px; border-radius: 999px; font-size: 12.5px; font-weight: 700; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-ink); white-space: nowrap; }
#lbx-root .lbx-badge.lbx-ok { background: var(--lbx-ok-bg); border-color: rgba(29, 143, 76, .3); color: var(--lbx-ok); }
#lbx-root .lbx-badge.lbx-warnbadge { background: var(--lbx-warn-bg); border-color: rgba(180, 116, 0, .28); color: var(--lbx-warn); }
#lbx-root .lbx-badge.lbx-off { background: var(--lbx-subtle); border-color: var(--lbx-border); color: var(--lbx-muted); }
#lbx-root .lbx-badge.lbx-pending { animation: lbxPulseSoft 1.2s ease-in-out infinite; }
#lbx-root .lbx-badge-plain { font-weight: 600; color: var(--lbx-muted); }
#lbx-root .lbx-badge-src { text-decoration: none; color: var(--lbx-accent); border-color: rgba(24, 163, 186, .35); cursor: pointer; transition: background .18s, border-color .18s; }
#lbx-root .lbx-src-link { color: var(--lbx-accent); text-decoration: none; font-weight: 600; }
@keyframes lbxPulseSoft { 0%,100% { opacity: 1; } 50% { opacity: .62; } }

#lbx-root .lbx-hero-installed { padding-top: 20px; }
#lbx-root .lbx-hero-ip-label { font-size: 12px; letter-spacing: 1.4px; color: var(--lbx-accent); text-transform: uppercase; display: flex; align-items: center; gap: 7px; }
#lbx-root .lbx-pulse-dot { width: 8px; height: 8px; border-radius: 50%; background: #1d8f4c; display: inline-block; animation: lbxPing 2.4s ease-out infinite; }
@keyframes lbxPing { 0% { box-shadow: 0 0 0 0 rgba(29,143,76,.45); } 100% { box-shadow: 0 0 0 10px rgba(29,143,76,0); } }
#lbx-root .lbx-ip {
	font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace;
	font-size: clamp(30px, 4.2vw, 48px); font-weight: 800; line-height: 1.15; letter-spacing: 1px;
	margin: 6px 0 4px;
	color: var(--lbx-ink);
	word-break: break-all;
	font-variant-numeric: tabular-nums;
}
#lbx-root .lbx-ip-sub { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; font-size: 13.5px; color: var(--lbx-muted); }
#lbx-root .lbx-ip-sub b { font-family: ui-monospace, Menlo, Consolas, monospace; color: var(--lbx-ink); font-weight: 600; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); padding: 2px 9px; border-radius: 8px; }
#lbx-root .lbx-ip-sub span { display: inline-flex; align-items: center; gap: 5px; }
#lbx-root .lbx-ssh-ok { color: var(--lbx-ok); }
#lbx-root .lbx-ssh-bad { color: var(--lbx-danger); }
#lbx-root .lbx-hero-actions { margin-top: 14px; display: flex; gap: 10px; flex-wrap: wrap; }
#lbx-root .lbx-copy { display: inline-flex; align-items: center; gap: 8px; padding: 9px 15px; border-radius: 11px; border: 1px solid rgba(24, 163, 186, .3); background: var(--lbx-subtle); color: var(--lbx-ink); font-size: 13px; font-weight: 600; transition: background .2s, border-color .2s; }
#lbx-root .lbx-copy-ico { width: 15px; height: 15px; display: inline-flex; align-items: center; justify-content: center; color: var(--lbx-accent); flex: 0 0 auto; }
#lbx-root .lbx-copy-ico svg { display: block; }

#lbx-root .lbx-hero-empty { padding-top: 18px; max-width: 720px; }
#lbx-root .lbx-hero-empty-title { font-size: 28px; font-weight: 800; letter-spacing: .4px; }
#lbx-root .lbx-hero-empty-sub { margin-top: 6px; font-size: 14px; color: var(--lbx-muted); line-height: 1.7; }
#lbx-root .lbx-hero-chips { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 14px; }
#lbx-root .lbx-hero-chips span { font-size: 12px; padding: 5px 11px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-muted); }

#lbx-root .lbx-hero-strip { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--lbx-border); }
#lbx-root .lbx-strip-cell { display: flex; flex-direction: column; gap: 3px; min-width: 0; }
#lbx-root .lbx-strip-cell span { font-size: 12px; color: var(--lbx-muted); letter-spacing: .4px; }
#lbx-root .lbx-strip-cell b { font-size: 14px; color: var(--lbx-ink); font-weight: 700; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; font-variant-numeric: tabular-nums; }

/* ---------- 状态过期提示 ---------- */
#lbx-root .lbx-stale { display: flex; align-items: center; gap: 9px; padding: 10px 14px; border-radius: 12px; background: var(--lbx-warn-bg); border: 1px solid rgba(180, 116, 0, .3); color: var(--lbx-warn); font-size: 12.5px; font-weight: 600; line-height: 1.5; }
#lbx-root .lbx-stale-ico { display: inline-flex; flex: 0 0 auto; }

/* ---------- 章节标题 / 卡片 ---------- */
#lbx-root .lbx-section-title { display: flex; align-items: baseline; gap: 10px; margin: 0 4px; font-size: 15px; font-weight: 800; letter-spacing: .3px; }
#lbx-root .lbx-section-title small { font-size: 11px; font-weight: 600; letter-spacing: 1.2px; color: var(--lbx-muted); opacity: .78; }
#lbx-root .lbx-card { background: var(--lbx-card); border: 1px solid var(--lbx-border); border-radius: 20px; padding: 20px 22px; box-shadow: var(--lbx-shadow); }
#lbx-root .lbx-sec-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; margin-bottom: 14px; flex-wrap: wrap; }
#lbx-root .lbx-label { font-size: 12px; font-weight: 700; color: var(--lbx-muted); letter-spacing: .5px; margin-bottom: 8px; }

/* ---------- 仪表盘 ---------- */
#lbx-root .lbx-tiles { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
#lbx-root .lbx-tile {
	--tile-accent: #0F9E99;
	--tile-soft: rgba(15, 158, 153, .10);
	--tile-track: rgba(15, 23, 42, .07);
	display: flex;
	flex-direction: column;
	background: var(--lbx-card);
	border: 1px solid var(--lbx-border);
	border-radius: 20px;
	padding: 15px 16px 13px;
	position: relative;
	overflow: hidden;
	transition: transform .2s cubic-bezier(.23, 1, .32, 1), box-shadow .2s ease, border-color .2s ease;
}
#lbx-root .lbx-tiles .lbx-tile-disk { --tile-accent: #0F9E99; --tile-soft: rgba(15, 158, 153, .10); }
#lbx-root .lbx-tiles .lbx-tile-mem { --tile-accent: #3B82F6; --tile-soft: rgba(59, 130, 246, .10); }
#lbx-root .lbx-tiles .lbx-tile-cpu { --tile-accent: #10B981; --tile-soft: rgba(16, 185, 129, .10); }
#lbx-root .lbx-tiles .lbx-tile-root { --tile-accent: #F97316; --tile-soft: rgba(249, 115, 22, .10); }
#lbx-root .lbx-tile::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 2px; background: var(--lbx-border); opacity: .9; }
#lbx-root .lbx-tile-head { display: flex; align-items: center; gap: 9px; margin-bottom: 12px; }
#lbx-root .lbx-tile-ico { width: 28px; height: 28px; border-radius: 9px; background: var(--tile-soft); color: var(--tile-accent); display: inline-flex; align-items: center; justify-content: center; flex: 0 0 auto; }
#lbx-root .lbx-tile-ico svg { width: 16px; height: 16px; }
#lbx-root .lbx-tile-title { font-size: 13.5px; font-weight: 700; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-tile-body { display: flex; align-items: center; gap: 13px; min-height: 100px; flex: 1 1 auto; }
#lbx-root .lbx-tile-foot { margin-top: 11px; padding-top: 9px; border-top: 1px dashed var(--lbx-border); font-size: 11.5px; color: var(--lbx-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-ringbox { position: relative; width: 98px; height: 98px; flex: 0 0 auto; }
#lbx-root .lbx-ringwrap { width: 98px; height: 98px; }
#lbx-root .lbx-ring { width: 100%; height: 100%; display: block; overflow: visible; }
#lbx-root .lbx-ring-bg { fill: none; stroke: var(--tile-track); stroke-width: 10; }
#lbx-root .lbx-ring-fg { fill: none; stroke: var(--tile-accent); stroke-width: 10; stroke-linecap: round; stroke-dasharray: 301.59; stroke-dashoffset: 301.59; transition: stroke-dashoffset .26s linear; }
#lbx-root .lbx-ringcenter { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; pointer-events: none; padding-bottom: 2px; }
#lbx-root .lbx-ringcenter b { font-size: 22px; font-weight: 800; line-height: 1; color: var(--lbx-ink); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-ringcenter small { font-size: 11px; color: var(--lbx-muted); margin-top: 4px; letter-spacing: .4px; }
#lbx-root .lbx-tile-info { min-width: 0; flex: 1 1 auto; }
#lbx-root .lbx-tile-big { font-size: 20px; font-weight: 800; color: var(--lbx-ink); line-height: 1.15; font-variant-numeric: tabular-nums; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-tile-big.lbx-small { font-size: 13.5px; white-space: normal; line-height: 1.35; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
#lbx-root .lbx-tile-cap { font-size: 11.5px; color: var(--lbx-muted); margin-top: 4px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-minibar { margin-top: 10px; height: 6px; border-radius: 999px; background: var(--tile-track); overflow: hidden; }
#lbx-root .lbx-minibar i { display: block; height: 100%; width: 0; border-radius: 999px; background: var(--tile-accent); transition: width .24s linear; }
#lbx-root .lbx-cpu-wrap { width: 100%; min-width: 0; display: flex; flex-direction: column; gap: 8px; }
#lbx-root .lbx-cpu-top { display: flex; align-items: flex-end; justify-content: space-between; gap: 10px; }
#lbx-root .lbx-cpu-num { display: flex; align-items: baseline; gap: 2px; }
#lbx-root .lbx-cpu-num b { font-size: 30px; font-weight: 800; color: var(--lbx-ink); line-height: 1; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-cpu-num small { font-size: 13px; color: var(--lbx-muted); font-weight: 700; }
#lbx-root .lbx-cpu-meta { display: flex; flex-direction: column; align-items: flex-end; gap: 2px; padding-bottom: 2px; line-height: 1.2; }
#lbx-root .lbx-cpu-meta span { font-size: 10.5px; color: var(--lbx-muted); letter-spacing: .4px; }
#lbx-root .lbx-cpu-meta b { font-size: 12.5px; font-weight: 700; color: var(--lbx-ink); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-spark { width: 100%; height: 46px; flex: 1 1 auto; min-height: 40px; }
#lbx-root .lbx-spark svg { width: 100%; height: 100%; display: block; overflow: visible; }
#lbx-root .lbx-spark-grid { fill: none; stroke: var(--tile-track); stroke-width: 1; vector-effect: non-scaling-stroke; }
#lbx-root .lbx-spark-area { fill: var(--tile-accent); fill-opacity: .13; stroke: none; }
#lbx-root .lbx-spark-line { fill: none; stroke: var(--tile-accent); stroke-width: 2.2; stroke-linecap: round; stroke-linejoin: round; vector-effect: non-scaling-stroke; }

/* ---------- 安装/切换 ---------- */
#lbx-root .lbx-os-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px; align-items: stretch; }
#lbx-root .lbx-os-grid .lbx-os { animation: lbxCardIn .28s cubic-bezier(.23, 1, .32, 1) both; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(1) { animation-delay: 0ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(2) { animation-delay: 40ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(3) { animation-delay: 80ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(4) { animation-delay: 110ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(5) { animation-delay: 140ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(6) { animation-delay: 165ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(7) { animation-delay: 185ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(8) { animation-delay: 205ms; }
#lbx-root .lbx-os-grid .lbx-os:nth-child(9) { animation-delay: 220ms; }
@keyframes lbxCardIn { from { opacity: 0; transform: translateY(8px) scale(.985); } to { opacity: 1; transform: none; } }
#lbx-root .lbx-os {
	position: relative; overflow: hidden; text-align: left; display: flex; flex-direction: column; gap: 8px;
	padding: 13px 14px 12px; border-radius: 16px; border: 2px solid var(--lbx-border); background: var(--lbx-card);
	color: var(--lbx-ink); transition: border-color .18s ease, background .18s ease, box-shadow .18s ease;
}
#lbx-root .lbx-os.lbx-active { border-color: var(--lbx-accent); }
#lbx-root .lbx-os:disabled { opacity: .62; }
#lbx-root .lbx-os-top { display: flex; align-items: center; gap: 11px; }
#lbx-root .lbx-os-icon { width: 48px; height: 48px; flex: 0 0 auto; display: inline-flex; align-items: center; justify-content: center; }
#lbx-root .lbx-os-icon svg { display: block; border-radius: 13px; }
#lbx-root .lbx-os-name { display: flex; flex-direction: column; min-width: 0; flex: 1 1 auto; }
#lbx-root .lbx-os-name b { font-size: 17px; font-weight: 800; line-height: 1.25; }
#lbx-root .lbx-os-name small { font-size: 12px; color: var(--lbx-muted); margin-top: 2px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-os-check { width: 24px; height: 24px; border-radius: 50%; border: 2px solid var(--lbx-border); display: inline-flex; align-items: center; justify-content: center; font-size: 13px; font-weight: 800; color: #ffffff; flex: 0 0 auto; transition: background .18s, border-color .18s; }
#lbx-root .lbx-os.lbx-active .lbx-os-check { background: var(--lbx-accent); border-color: transparent; }
#lbx-root .lbx-os-installed { display: inline-flex; align-self: flex-start; font-size: 11.5px; font-weight: 600; color: var(--lbx-ok); background: var(--lbx-ok-bg); border-radius: 999px; padding: 2px 9px; }
#lbx-root .lbx-os-installed b { font-weight: 800; margin-left: 4px; }
/* 所有发行版卡片直接铺开显示完整详情（说明 / 标签 / 版本数 / 已安装版本） */
#lbx-root .lbx-os-desc { display: block; font-size: 12.5px; color: var(--lbx-muted); line-height: 1.6; }
#lbx-root .lbx-os-tags { display: flex; flex-wrap: wrap; gap: 5px; }
#lbx-root .lbx-os-foot { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: auto; padding-top: 8px; border-top: 1px dashed var(--lbx-border); font-size: 12px; color: var(--lbx-muted); }
#lbx-root .lbx-os-tags i { font-style: normal; font-size: 11.5px; font-weight: 700; letter-spacing: .2px; padding: 2px 8px; border-radius: 999px; background: var(--lbx-subtle); color: var(--lbx-muted); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-os-arrow { font-weight: 700; color: var(--lbx-accent); white-space: nowrap; }

#lbx-root .lbx-ver-row { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
#lbx-root .lbx-ver {
	display: flex; align-items: center; justify-content: space-between; gap: 10px; text-align: left;
	padding: 11px 14px; border-radius: 13px; border: 2px solid var(--lbx-border); background: var(--lbx-card); color: var(--lbx-ink);
	transition: border-color .18s ease, background .18s ease; flex-wrap: wrap;
}
#lbx-root .lbx-ver.lbx-active { border-color: var(--lbx-accent); }
#lbx-root .lbx-ver:disabled { opacity: .6; }
#lbx-root .lbx-ver-main { display: flex; flex-direction: column; min-width: 0; }
#lbx-root .lbx-ver-main b { font-size: 14.5px; font-weight: 800; }
#lbx-root .lbx-ver-main small { font-size: 12px; color: var(--lbx-muted); margin-top: 2px; }
#lbx-root .lbx-ver-meta { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; justify-content: flex-end; font-size: 12px; color: var(--lbx-muted); }
#lbx-root .lbx-ver-meta i { font-style: normal; font-weight: 700; padding: 2px 7px; border-radius: 999px; background: rgba(24, 163, 186, .12); color: var(--lbx-accent); }
#lbx-root .lbx-ver-meta em { font-style: normal; font-weight: 700; padding: 2px 7px; border-radius: 999px; background: var(--lbx-ok-bg); color: var(--lbx-ok); }
#lbx-root .lbx-ver-meta span { white-space: nowrap; font-variant-numeric: tabular-nums; }

#lbx-root .lbx-sel-summary { display: flex; flex-wrap: wrap; align-items: center; gap: 7px 14px; margin-top: 13px; padding: 10px 13px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12.5px; color: var(--lbx-muted); }
#lbx-root .lbx-sel-summary .lbx-sum-sys { font-weight: 800; color: var(--lbx-ink); font-size: 13.5px; }
#lbx-root .lbx-install-note { display: flex; gap: 8px; align-items: flex-start; margin-top: 10px; padding: 10px 12px; border-radius: 12px; font-size: 12.5px; line-height: 1.6; background: var(--lbx-subtle); color: var(--lbx-ink); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-install-note.lbx-warn { background: var(--lbx-warn-bg); border-color: rgba(180, 116, 0, .25); color: var(--lbx-warn); }
#lbx-root .lbx-note-ico { flex: 0 0 auto; display: inline-flex; margin-top: 1px; }

#lbx-root .lbx-install-pw { margin-top: 15px; max-width: 560px; }
#lbx-root .lbx-install-dock {
	position: sticky; bottom: 12px; z-index: 20;
	display: flex; align-items: center; justify-content: space-between; gap: 12px;
	margin-top: 16px; padding: 10px 12px 10px 16px;
	border-radius: 16px; background: var(--lbx-card); border: 1px solid var(--lbx-border);
	box-shadow: 0 12px 32px -14px rgba(15, 23, 42, .35);
}
#lbx-root .lbx-dock-info { display: flex; flex-direction: column; min-width: 0; }
#lbx-root .lbx-dock-info b { font-size: 13.5px; font-weight: 800; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-dock-info small { font-size: 12px; color: var(--lbx-muted); margin-top: 2px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-install-btns { display: flex; gap: 10px; align-items: center; flex: 0 0 auto; }

/* ---------- 安装硬盘下拉 ---------- */
#lbx-root .lbx-disk-box { margin-top: 16px; }
#lbx-root .lbx-select-wrap { position: relative; display: flex; align-items: center; }
#lbx-root .lbx-select {
	width: 100%; height: auto; min-height: 44px; padding: 11px 40px 11px 13px; border-radius: 13px; border: 1.5px solid var(--lbx-border);
	background: var(--lbx-subtle); color: var(--lbx-ink); font-size: 13.5px; font-weight: 600; line-height: 1.4;
	outline: none; appearance: none; -webkit-appearance: none; -moz-appearance: none; cursor: pointer;
	transition: border-color .2s, box-shadow .2s, background .2s; text-overflow: ellipsis; font-family: inherit;
}
#lbx-root .lbx-select:focus { border-color: var(--lbx-accent); box-shadow: 0 0 0 3px rgba(24, 163, 186, .16); background: var(--lbx-card); }
#lbx-root .lbx-select:disabled { opacity: .55; cursor: not-allowed; }
#lbx-root .lbx-select option { background: var(--lbx-card); color: var(--lbx-ink); }
#lbx-root .lbx-select-arrow { position: absolute; right: 14px; top: 50%; transform: translateY(-50%); pointer-events: none; color: var(--lbx-muted); font-size: 12px; line-height: 1; }
#lbx-root .lbx-disk-info { display: flex; flex-wrap: wrap; align-items: center; gap: 5px 14px; margin-top: 8px; padding: 9px 12px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12px; line-height: 1.5; color: var(--lbx-muted); }
#lbx-root .lbx-disk-info b { color: var(--lbx-ink); font-weight: 700; }
#lbx-root .lbx-disk-info .lbx-disk-path { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; word-break: break-all; }
#lbx-root .lbx-disk-info .lbx-disk-warn { color: var(--lbx-warn); font-weight: 700; }

#lbx-root .lbx-input { width: 100%; height: auto; min-height: 42px; padding: 10px 12px; border-radius: 12px; border: 1.5px solid var(--lbx-border); background: var(--lbx-subtle); color: var(--lbx-ink); font-size: 13.5px; line-height: 1.4; outline: none; transition: border-color .2s, box-shadow .2s; }
#lbx-root .lbx-input::placeholder { color: var(--lbx-muted); opacity: .75; }
#lbx-root .lbx-input:focus { border-color: var(--lbx-accent); box-shadow: 0 0 0 3px rgba(24, 163, 186, .16); background: var(--lbx-card); }
#lbx-root .lbx-input:disabled { opacity: .55; }
#lbx-root .lbx-pw-wrap { position: relative; display: flex; align-items: center; }
#lbx-root .lbx-pw-wrap .lbx-input { padding-right: 44px; }
#lbx-root .lbx-eye { position: absolute; right: 5px; top: 50%; transform: translateY(-50%); width: 34px; height: 34px; border: 0; border-radius: 9px; background: transparent; color: var(--lbx-muted); display: inline-flex; align-items: center; justify-content: center; opacity: .8; transition: background .18s, opacity .18s; }
#lbx-root .lbx-eye svg { display: block; }
#lbx-root .lbx-eye[aria-pressed="true"] { color: var(--lbx-accent); opacity: 1; }
#lbx-root .lbx-eye:disabled { opacity: .3; }

#lbx-root .lbx-btn { display: inline-flex; align-items: center; justify-content: center; gap: 7px; padding: 10px 16px; min-height: 40px; border-radius: 11px; border: 1.5px solid var(--lbx-border); background: var(--lbx-card); color: var(--lbx-ink); font-size: 13px; font-weight: 700; transition: border-color .18s ease, background .18s ease, box-shadow .18s ease, transform .12s ease; white-space: nowrap; }
#lbx-root .lbx-btn:active:not(:disabled) { transform: scale(.985); }
#lbx-root .lbx-btn:disabled { opacity: .48; box-shadow: none; }
#lbx-root .lbx-btn-primary { border-color: transparent; color: #ffffff; background: var(--lbx-accent); box-shadow: 0 8px 20px -10px rgba(24, 163, 186, .65); }
#lbx-root .lbx-btn-lg { padding: 13px 24px; min-height: 48px; border-radius: 14px; font-size: 14.5px; letter-spacing: .3px; }
#lbx-root .lbx-btn-ghost { background: transparent; }
#lbx-root .lbx-btn-danger { border-color: transparent; color: #ffffff; background: #d93036; box-shadow: 0 8px 20px -10px rgba(217, 48, 54, .6); }
#lbx-root .lbx-btn-danger-ghost { color: var(--lbx-danger); border-color: rgba(217, 48, 54, .35); background: var(--lbx-danger-bg); }

/* ---------- 任务进度 ---------- */
#lbx-root .lbx-job { border-radius: 18px; padding: 16px 18px 14px; background: var(--lbx-card); color: var(--lbx-ink); border: 1px solid var(--lbx-border); box-shadow: var(--lbx-shadow); position: relative; overflow: hidden; scroll-margin-top: 84px; }
#lbx-root .lbx-job::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 2px; background: var(--lbx-accent); }
#lbx-root .lbx-job-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; }
#lbx-root .lbx-job-titlewrap { display: flex; align-items: center; gap: 11px; min-width: 0; }
#lbx-root .lbx-job-title { font-size: 15.5px; font-weight: 800; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-job-msg { font-size: 12px; color: var(--lbx-muted); margin-top: 3px; word-break: break-word; }
#lbx-root .lbx-job-pct { display: flex; align-items: baseline; gap: 2px; flex: 0 0 auto; }
#lbx-root .lbx-job-pct b { font-size: 30px; font-weight: 800; line-height: 1; color: var(--lbx-accent); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-job-pct small { font-size: 12px; color: var(--lbx-muted); font-weight: 700; }
#lbx-root .lbx-spinner { width: 20px; height: 20px; border-radius: 50%; border: 2.5px solid rgba(24, 163, 186, .2); border-top-color: var(--lbx-accent); animation: lbxSpin .85s linear infinite; flex: 0 0 auto; }
@keyframes lbxSpin { to { transform: rotate(360deg); } }
#lbx-root .lbx-job-ok .lbx-job-title { color: var(--lbx-ok); }
#lbx-root .lbx-job-fail .lbx-job-title { color: var(--lbx-danger); }
#lbx-root .lbx-job-bar { height: 9px; border-radius: 999px; background: rgba(110, 119, 129, .16); overflow: hidden; margin: 13px 0 12px; }
#lbx-root .lbx-job-bar i { display: block; height: 100%; width: 0; border-radius: 999px; background: var(--lbx-accent); transition: width .35s linear; }
#lbx-root .lbx-job-bar i.lbx-fill-ok { background: var(--lbx-ok); }
#lbx-root .lbx-job-bar i.lbx-fill-fail { background: #d93036; }
#lbx-root .lbx-steps { display: flex; flex-wrap: wrap; gap: 6px 8px; margin-bottom: 12px; }
#lbx-root .lbx-step { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; padding: 4px 10px; border-radius: 999px; background: var(--lbx-subtle); color: var(--lbx-muted); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-step i { width: 6px; height: 6px; border-radius: 50%; background: #b8c2cc; display: inline-block; }
#lbx-root .lbx-step.lbx-step-active { color: var(--lbx-accent); background: rgba(24, 163, 186, .12); border-color: rgba(24, 163, 186, .45); }
#lbx-root .lbx-step.lbx-step-active i { background: var(--lbx-accent); animation: lbxPulseSoft 1.2s ease-in-out infinite; }
#lbx-root .lbx-step.lbx-step-done { color: var(--lbx-ok); background: rgba(29, 143, 76, .08); border-color: rgba(29, 143, 76, .25); }
#lbx-root .lbx-step.lbx-step-done i { background: var(--lbx-ok); }
#lbx-root .lbx-term { border-radius: 12px; overflow: hidden; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-term-bar { display: flex; align-items: center; gap: 5px; padding: 7px 10px; background: var(--lbx-subtle); border-bottom: 1px solid var(--lbx-border); font-size: 11.5px; color: var(--lbx-muted); font-family: ui-monospace, Menlo, Consolas, monospace; }
#lbx-root .lbx-term-bar i { width: 9px; height: 9px; border-radius: 50%; display: inline-block; }
#lbx-root .lbx-term-bar i.r { background: #e06066; } #lbx-root .lbx-term-bar i.y { background: #dba21f; } #lbx-root .lbx-term-bar i.g { background: #1d8f4c; }
#lbx-root .lbx-term-bar span { margin-left: 6px; }
#lbx-root .lbx-term-body { position: relative; }
#lbx-root .lbx-term-log { margin: 0; padding: 10px 12px; max-height: 190px; overflow: auto; overscroll-behavior: contain; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; line-height: 1.65; color: var(--lbx-ink); white-space: pre-wrap; word-break: break-word; }
#lbx-root .lbx-term-log::-webkit-scrollbar { width: 8px; }
#lbx-root .lbx-term-log::-webkit-scrollbar-thumb { background: #c9d2da; border-radius: 8px; }
#lbx-root .lbx-log-jump { position: absolute; right: 12px; bottom: 10px; display: inline-flex; align-items: center; gap: 4px; padding: 6px 11px; border-radius: 999px; border: 1px solid var(--lbx-border); background: var(--lbx-card); color: var(--lbx-accent); font-size: 12px; font-weight: 700; box-shadow: 0 4px 12px rgba(15, 23, 42, .14); }
#lbx-root .lbx-job-actions { display: flex; align-items: center; gap: 12px; margin-top: 11px; flex-wrap: wrap; }
#lbx-root .lbx-job-actions .lbx-hint { color: var(--lbx-muted); }
#lbx-root .lbx-job-ok .lbx-job-actions .lbx-btn-danger-ghost, #lbx-root .lbx-job-fail .lbx-job-actions .lbx-btn-danger-ghost { display: none; }

/* ---------- 底部两栏 ---------- */
#lbx-root .lbx-bottom-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; align-items: start; }
#lbx-root .lbx-adv-card { margin-top: 16px; }
#lbx-root .lbx-adv-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
#lbx-root .lbx-fm-card { margin-top: 16px; }
#lbx-root .lbx-log-card { margin-top: 16px; }
#lbx-root .lbx-log-card .lbx-fm-bar .lbx-select { flex: 1 1 280px; min-width: 0; height: 42px; }
#lbx-root .lbx-log-view { max-height: 360px; min-height: 120px; margin: 0; }
#lbx-root .lbx-fm-bar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-bottom: 10px; }
#lbx-root .lbx-fm-path { flex: 1 1 220px; min-width: 0; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; }
#lbx-root .lbx-fm-bar .lbx-btn { flex: 0 0 auto; }
#lbx-root .lbx-fm-list { display: flex; flex-direction: column; gap: 4px; max-height: 320px; overflow-y: auto; border: 1px solid var(--lbx-border); border-radius: 12px; background: var(--lbx-subtle); padding: 6px; }
#lbx-root .lbx-fm-item { display: flex; align-items: center; gap: 8px; padding: 6px 8px; border-radius: 8px; font-size: 12.5px; cursor: pointer; min-width: 0; }
#lbx-root .lbx-fm-item { transition: background-color .16s ease, transform .16s cubic-bezier(.23, 1, .32, 1); }
#lbx-root .lbx-fm-item:hover { background: var(--lbx-card); }
#lbx-root .lbx-fm-ico { flex: 0 0 14px; text-align: center; color: var(--lbx-accent); font-weight: 700; }
#lbx-root .lbx-fm-name { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--lbx-ink); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
#lbx-root .lbx-fm-dir .lbx-fm-name { font-weight: 700; }
#lbx-root .lbx-fm-meta { flex: 0 0 auto; color: var(--lbx-muted); font-size: 11px; white-space: nowrap; max-width: 46%; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-fm-acts { display: flex; gap: 4px; flex: 0 0 auto; }
#lbx-root .lbx-fm-empty { padding: 14px; color: var(--lbx-muted); font-size: 12.5px; text-align: center; }
#lbx-root .lbx-fm-ro { font-size: 10.5px; font-weight: 700; color: var(--lbx-muted); border: 1px solid var(--lbx-border); border-radius: 999px; padding: 2px 7px; white-space: nowrap; }
#lbx-root .lbx-fm-editor { animation: lbxCardIn .24s cubic-bezier(.23, 1, .32, 1); margin-top: 10px; border: 1px solid var(--lbx-border); border-radius: 12px; background: var(--lbx-card); padding: 10px; }
#lbx-root .lbx-fm-editor[hidden] { display: none !important; }
#lbx-root .lbx-fm-editor-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 8px; }
#lbx-root .lbx-fm-editor-title { font-size: 12.5px; font-weight: 700; color: var(--lbx-ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-fm-textarea { width: 100%; min-height: 180px; resize: vertical; padding: 10px 12px; border-radius: 10px; border: 1.5px solid var(--lbx-border); background: var(--lbx-subtle); color: var(--lbx-ink); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; line-height: 1.55; outline: none; }
#lbx-root .lbx-fm-editor-acts { display: flex; align-items: center; gap: 10px; margin-top: 8px; flex-wrap: wrap; }
@media (max-width: 640px) {
  #lbx-root .lbx-fm-meta { display: none; }
  #lbx-root .lbx-fm-item { flex-wrap: wrap; }
}
#lbx-root .lbx-adv-sec { min-width: 0; padding: 12px 14px; border: 1px solid var(--lbx-border); border-radius: 14px; background: var(--lbx-subtle); display: flex; flex-direction: column; gap: 8px; }
#lbx-root .lbx-adv-title { font-size: 13px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-host-row { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
#lbx-root .lbx-host-row .lbx-input { flex: 1 1 140px; min-width: 0; height: 42px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
#lbx-root .lbx-host-row .lbx-btn { flex: 0 0 auto; }
#lbx-root .lbx-limit-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 10px; align-items: end; }
#lbx-root .lbx-limit-field { display: flex; flex-direction: column; gap: 4px; font-size: 11.5px; color: var(--lbx-muted); min-width: 0; }
#lbx-root .lbx-limit-field > span { font-weight: 600; }
#lbx-root .lbx-limit-ctl { position: relative; display: flex; align-items: center; min-width: 0; }
#lbx-root .lbx-limit-row .lbx-input { width: 100%; min-width: 0; height: 42px; padding: 0 46px 0 12px; font-variant-numeric: tabular-nums; -moz-appearance: textfield; }
#lbx-root .lbx-limit-row .lbx-input::-webkit-outer-spin-button, #lbx-root .lbx-limit-row .lbx-input::-webkit-inner-spin-button { -webkit-appearance: none; margin: 0; }
#lbx-root .lbx-limit-ctl em { position: absolute; right: 12px; top: 50%; transform: translateY(-50%); font-style: normal; font-size: 11.5px; font-weight: 700; color: var(--lbx-muted); pointer-events: none; }
#lbx-root .lbx-limit-row .lbx-btn { grid-column: 1 / -1; width: 100%; }
#lbx-root .lbx-backup-row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
#lbx-root .lbx-backup-row .lbx-select { flex: 1 1 140px; min-width: 0; }
#lbx-root .lbx-backup-acts { justify-content: flex-start; }
#lbx-root .lbx-backup-acts .lbx-btn { flex: 1 1 0; min-width: 0; padding-left: 10px; padding-right: 10px; }
#lbx-root .lbx-svc-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
#lbx-root .lbx-svc-title { display: inline-flex; align-items: baseline; gap: 4px; min-width: 0; }
#lbx-root .lbx-svc-head .lbx-btn { flex: 0 0 auto; }
#lbx-root .lbx-svc-list { display: flex; flex-direction: column; gap: 6px; max-height: 190px; overflow-y: auto; }
#lbx-root .lbx-svc-item { display: flex; align-items: center; gap: 8px; padding: 7px 9px; border: 1px solid var(--lbx-border); border-radius: 10px; background: var(--lbx-card); flex-wrap: wrap; }
#lbx-root .lbx-svc-main { flex: 1 1 120px; min-width: 0; display: flex; flex-direction: column; }
#lbx-root .lbx-svc-name { font-size: 12.5px; font-weight: 800; color: var(--lbx-ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-svc-desc { font-size: 11px; color: var(--lbx-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-svc-badges { display: flex; gap: 4px; flex-wrap: wrap; }
#lbx-root .lbx-svc-state { font-size: 10.5px; font-weight: 700; padding: 2px 6px; border-radius: 999px; border: 1px solid var(--lbx-border); color: var(--lbx-muted); white-space: nowrap; }
#lbx-root .lbx-svc-state.on { color: var(--lbx-ok); border-color: rgba(29, 143, 76, .45); background: rgba(29, 143, 76, .09); }
#lbx-root .lbx-svc-acts { display: flex; gap: 5px; }
#lbx-root .lbx-btn-mini { min-height: 0 !important; padding: 4px 9px !important; font-size: 11.5px !important; border-radius: 8px !important; line-height: 1.2; }
@media (max-width: 1080px) { #lbx-root .lbx-adv-grid { grid-template-columns: 1fr; } }
#lbx-root .lbx-bottom-grid .lbx-card { height: 100%; }
#lbx-root .lbx-pill { display: inline-flex; align-items: center; font-size: 12px; font-weight: 700; padding: 4px 10px; border-radius: 999px; background: var(--lbx-subtle); color: var(--lbx-muted); border: 1px solid var(--lbx-border); white-space: nowrap; }
#lbx-root .lbx-pill-ok { background: var(--lbx-ok-bg); color: var(--lbx-ok); border-color: transparent; }
#lbx-root .lbx-pill-off { opacity: .7; }
#lbx-root .lbx-strength-row { display: flex; align-items: center; gap: 10px; margin-top: 8px; }
#lbx-root .lbx-strength { display: flex; gap: 4px; flex: 0 0 auto; }
#lbx-root .lbx-strength i { width: 34px; height: 4px; border-radius: 4px; background: rgba(127, 127, 127, .18); display: block; transition: background .2s; }
#lbx-root .lbx-strength i.on.s1 { background: #d93036; }
#lbx-root .lbx-strength i.on.s2 { background: #e67e22; }
#lbx-root .lbx-strength i.on.s3 { background: #18a3ba; }
#lbx-root .lbx-strength i.on.s4 { background: #1d8f4c; }
#lbx-root .lbx-row-btns { display: flex; gap: 10px; margin-top: 11px; }
#lbx-root .lbx-ctl-btns { display: flex; flex-wrap: wrap; gap: 8px; }
#lbx-root .lbx-kv { display: flex; flex-direction: column; gap: 8px; margin-top: 14px; }
#lbx-root .lbx-kv > div { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 8px 11px; border-radius: 10px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12.5px; }
#lbx-root .lbx-kv span { color: var(--lbx-muted); flex: 0 0 auto; }
#lbx-root .lbx-code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; color: var(--lbx-ink); font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-foot { display: flex; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 0 4px; font-size: 12px; color: var(--lbx-muted); }
#lbx-root .lbx-foot-sep { margin: 0 6px; opacity: .5; }
#lbx-root .lbx-updated { font-variant-numeric: tabular-nums; }

/* ---------- Toast / Modal ---------- */
#lbx-root .lbx-toast { position: fixed; right: 22px; bottom: 22px; z-index: 9999; max-width: min(460px, calc(100vw - 44px)); padding: 11px 16px; border-radius: 12px; background: #2c2f34; color: #f4f6f9; font-size: 13px; font-weight: 600; line-height: 1.5; box-shadow: 0 16px 40px rgba(20, 22, 25, .4); border: 1px solid rgba(255, 255, 255, .14); opacity: 0; transform: translateY(14px) scale(.985); transform-origin: bottom right; pointer-events: none; transition: opacity .4s ease, transform .4s ease; word-break: break-word; }
#lbx-root .lbx-toast.lbx-show { opacity: 1; transform: translateY(0); }
#lbx-root .lbx-toast-ok { border-color: rgba(82, 220, 139, .55); }
#lbx-root .lbx-toast-err { border-color: rgba(255, 107, 114, .65); }
#lbx-root .lbx-toast-warn { border-color: rgba(245, 205, 100, .55); }
#lbx-root .lbx-modal { position: fixed; inset: 0; z-index: 9998; display: none; align-items: center; justify-content: center; padding: 20px; background: rgba(20, 22, 25, .55); backdrop-filter: blur(5px); opacity: 0; transition: opacity .24s cubic-bezier(.23, 1, .32, 1); overscroll-behavior: contain; }
#lbx-root .lbx-modal.lbx-modal-show { opacity: 1; }
#lbx-root .lbx-modal.lbx-modal-maxed { padding: 0; background: #0a1017; backdrop-filter: none; }
#lbx-root .lbx-modal-card { width: min(470px, 100%); max-height: 86vh; overflow: auto; overscroll-behavior: contain; background: var(--lbx-card); color: var(--lbx-ink); border: 1px solid var(--lbx-border); border-radius: 20px; padding: 20px 22px 18px; box-shadow: 0 30px 70px rgba(20, 22, 25, .35); transform: translateY(10px) scale(.96); opacity: 0; transform-origin: center; transition: transform .24s cubic-bezier(.23, 1, .32, 1), opacity .24s cubic-bezier(.23, 1, .32, 1); position: relative; }
#lbx-root .lbx-modal-show .lbx-modal-card { transform: translateY(0) scale(1); opacity: 1; }
#lbx-root .lbx-modal-card::before { content: ''; position: absolute; inset: 0 0 auto 0; height: 3px; border-radius: 20px 20px 0 0; background: var(--lbx-accent); }
#lbx-root .lbx-tone-warn::before { background: #e67e22; }
#lbx-root .lbx-tone-danger::before { background: #d93036; }
#lbx-root .lbx-modal-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; margin-bottom: 13px; }
#lbx-root .lbx-modal-title { font-size: 17px; font-weight: 800; }
#lbx-root .lbx-modal-x { width: 34px; height: 34px; border: 0; border-radius: 9px; background: var(--lbx-subtle); color: var(--lbx-muted); display: inline-flex; align-items: center; justify-content: center; flex: 0 0 auto; }
#lbx-root .lbx-modal-x svg { display: block; }
#lbx-root .lbx-mrow { display: flex; justify-content: space-between; gap: 14px; padding: 8px 0; border-bottom: 1px dashed var(--lbx-border); font-size: 13px; }
#lbx-root .lbx-mrow span { color: var(--lbx-muted); flex: 0 0 auto; }
#lbx-root .lbx-mrow b { text-align: right; word-break: break-word; }
#lbx-root .lbx-mwarn { margin-top: 11px; padding: 10px 12px; border-radius: 11px; background: var(--lbx-warn-bg); color: var(--lbx-warn); font-size: 12.5px; line-height: 1.6; font-weight: 600; }
#lbx-root .lbx-mhint { margin-top: 10px; font-size: 12px; color: var(--lbx-muted); line-height: 1.6; }
#lbx-root .lbx-mtext { font-size: 13.5px; line-height: 1.75; }
#lbx-root .lbx-modal-foot { display: flex; justify-content: flex-end; gap: 9px; margin-top: 16px; }

/* ---------- 高级设置弹窗（统一收纳隐藏的子系统管理模块） ---------- */
#lbx-root .lbx-modal.lbx-advmodal { padding: 16px; }
#lbx-root .lbx-advmodal-card { width: min(1060px, calc(100vw - 32px)); max-height: min(92vh, 960px); padding: 0; overflow: hidden; display: flex; flex-direction: column; }
#lbx-root .lbx-advmodal-card:focus { outline: none; }
#lbx-root .lbx-advmodal-head { flex: 0 0 auto; align-items: flex-start; margin: 0; padding: 18px 18px 12px 20px; }
#lbx-root .lbx-advmodal-heading { min-width: 0; }
#lbx-root .lbx-advmodal-sub { margin-top: 4px; color: var(--lbx-muted); font-size: 12px; line-height: 1.55; }
#lbx-root .lbx-advmodal-nav { flex: 0 0 auto; display: flex; align-items: center; gap: 7px; padding: 0 20px 12px; overflow-x: auto; overflow-y: hidden; border-bottom: 1px solid var(--lbx-border); scrollbar-width: none; -webkit-overflow-scrolling: touch; }
#lbx-root .lbx-advmodal-nav::-webkit-scrollbar { display: none; }
#lbx-root .lbx-advnav-btn { flex: 0 0 auto; min-height: 32px; padding: 6px 12px; border-radius: 999px; border: 1px solid var(--lbx-border); background: var(--lbx-subtle); color: var(--lbx-muted); font-size: 12px; font-weight: 700; line-height: 1.4; transition: color .18s, background .18s, border-color .18s; }
#lbx-root .lbx-advnav-btn:hover { color: var(--lbx-ink); border-color: rgba(24, 163, 186, .45); }
#lbx-root .lbx-advnav-btn.lbx-advnav-on { color: #ffffff; background: linear-gradient(135deg, #0D9488, #14B8A6); border-color: transparent; box-shadow: 0 8px 18px -12px rgba(13, 148, 136, .8); }
#lbx-root .lbx-advmodal-body { flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding: 16px 20px 22px; display: flex; flex-direction: column; gap: 14px; background: var(--lbx-subtle); }
#lbx-root .lbx-advmodal-body > .lbx-card, #lbx-root .lbx-advmodal-body > .lbx-bottom-grid { margin-top: 0; }
#lbx-root .lbx-advmodal-body > .lbx-bottom-grid { gap: 14px; }
#lbx-root .lbx-advmodal-body .lbx-card { box-shadow: 0 1px 2px rgba(15, 23, 42, .04); }

/* ---------- SSH 终端弹窗 ---------- */
#lbx-root .lbx-modal-card.lbx-modal-ssh-card { width: min(880px, 100%); height: min(76vh, 620px); max-height: min(88vh, 760px); padding: 0; overflow: hidden; display: flex; flex-direction: column; background: #0d141c; color: #dbe7ef; border-color: rgba(255,255,255,.12); }
#lbx-root .lbx-modal-card.lbx-modal-ssh-card::before { display: none; }
#lbx-root .lbx-modal-ssh-card .lbx-modal-head { flex: 0 0 auto; margin: 0; padding: 11px 12px 11px 16px; background: #111b26; border-bottom: 1px solid rgba(255,255,255,.08); }
#lbx-root .lbx-modal-ssh-card .lbx-modal-title { font-size: 14px; font-weight: 700; color: #e8f1f7; letter-spacing: .3px; }
#lbx-root .lbx-modal-ssh-card .lbx-modal-x { background: rgba(255,255,255,.08); color: #a9bccd; }
#lbx-root .lbx-modal-head-actions { display: inline-flex; align-items: center; gap: 8px; flex: 0 0 auto; }
#lbx-root .lbx-modal-card.lbx-modal-ssh-card.lbx-modal-ssh-max { width: 100%; height: 100%; max-height: none; border-radius: 14px; }
#lbx-root .lbx-modal-ssh-card .lbx-modal-x[hidden] { display: none; }
#lbx-root .lbx-modal-ssh-card .lbx-modal-body { flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; padding: 0; }
#lbx-root .lbx-ssh-screen { flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; position: relative; }
#lbx-root .lbx-ssh-keybar { flex: 0 0 auto; display: flex; align-items: center; gap: 6px; padding: 6px 10px 8px; background: #0d1620; border-top: 1px solid rgba(255,255,255,.06); overflow-x: auto; overflow-y: hidden; scrollbar-width: none; -webkit-overflow-scrolling: touch; }
#lbx-root .lbx-ssh-keybar::-webkit-scrollbar { display: none; }
#lbx-root .lbx-kb { flex: 0 0 auto; min-width: 38px; height: 30px; padding: 0 10px; border: 1px solid rgba(255,255,255,.14); border-radius: 8px; background: rgba(255,255,255,.07); color: #cfe0ee; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; font-weight: 700; line-height: 1; cursor: pointer; -webkit-tap-highlight-color: transparent; }
#lbx-root .lbx-kb:hover { background: rgba(60, 202, 224, .18); border-color: rgba(60, 202, 224, .55); color: #ffffff; }
#lbx-root .lbx-kb:active { background: rgba(60, 202, 224, .3); }
#lbx-root .lbx-ssh-toast { position: absolute; left: 50%; bottom: 58px; transform: translate(-50%, 8px); padding: 6px 14px; border-radius: 999px; background: rgba(18, 30, 42, .92); border: 1px solid rgba(95, 227, 192, .55); color: #b9f5e6; font-size: 12.5px; font-weight: 700; letter-spacing: .2px; white-space: nowrap; opacity: 0; pointer-events: none; transition: opacity .18s ease, transform .18s ease; z-index: 5; box-shadow: 0 6px 18px rgba(0,0,0,.35); }
#lbx-root .lbx-ssh-toast.lbx-show { opacity: 1; transform: translate(-50%, 0); }
#lbx-root .lbx-ctxmenu { position: absolute; z-index: 20; min-width: 126px; padding: 5px; border-radius: 10px; background: #101b27; border: 1px solid rgba(255,255,255,.14); box-shadow: 0 12px 30px rgba(0,0,0,.5); display: flex; flex-direction: column; gap: 2px; }
#lbx-root .lbx-ctxmenu[hidden] { display: none; }
#lbx-root .lbx-ctxitem { display: block; width: 100%; padding: 8px 12px; border: 0; border-radius: 7px; background: transparent; color: #dbe7ef; font-size: 13px; text-align: left; cursor: pointer; white-space: nowrap; }
#lbx-root .lbx-ctxitem:hover { background: rgba(60, 202, 224, .2); color: #ffffff; }
#lbx-root .lbx-ssh-bar { flex: 0 0 auto; display: flex; align-items: center; gap: 9px; padding: 8px 14px; background: #0f1822; border-bottom: 1px solid rgba(255,255,255,.07); font-size: 12px; color: #93a7b9; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace; min-width: 0; }
#lbx-root .lbx-ssh-dots { display: inline-flex; gap: 5px; flex: 0 0 auto; }
#lbx-root .lbx-ssh-dots i { width: 9px; height: 9px; border-radius: 50%; display: inline-block; background: #435366; }
#lbx-root .lbx-ssh-dots i:nth-child(1) { background: #ff5f57; }
#lbx-root .lbx-ssh-dots i:nth-child(2) { background: #febc2e; }
#lbx-root .lbx-ssh-dots i:nth-child(3) { background: #28c840; }
#lbx-root .lbx-ssh-target { font-family: inherit; color: #c9deee; background: rgba(255,255,255,.06); border: 1px solid rgba(255,255,255,.08); padding: 2px 8px; border-radius: 6px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0; }
#lbx-root .lbx-ssh-status { margin-left: auto; display: inline-flex; align-items: center; gap: 6px; color: #8fa5b8; white-space: nowrap; flex: 0 0 auto; }
#lbx-root .lbx-ssh-status i { width: 8px; height: 8px; border-radius: 50%; background: #64748b; display: inline-block; flex: 0 0 auto; }
#lbx-root .lbx-ssh-status.ok { color: #8ce6b0; }
#lbx-root .lbx-ssh-status.ok i { background: #34d399; }
#lbx-root .lbx-ssh-status.warn { color: #f5d98a; }
#lbx-root .lbx-ssh-status.warn i { background: #f5cd64; }
#lbx-root .lbx-ssh-status.err { color: #ff9aa0; }
#lbx-root .lbx-ssh-status.err i { background: #ff7b82; }
#lbx-root .lbx-ssh-reconnect { flex: 0 0 auto; min-height: 28px; padding: 3px 10px; border-radius: 8px; border: 1px solid rgba(60, 202, 224, .45); background: rgba(60, 202, 224, .12); color: #8fe6f5; font-size: 12px; font-weight: 700; }
#lbx-root .lbx-ssh-reconnect[hidden] { display: none; }
#lbx-root .lbx-ssh-body { flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; background: #0a1017; overflow: hidden; }
#lbx-root .lbx-ssh-term { flex: 1 1 auto; min-height: 0; width: 100%; padding: 10px 12px 8px 14px; box-sizing: border-box; overflow: hidden; outline: 0; }
#lbx-root .lbx-ssh-term .xterm { height: 100%; }
#lbx-root .lbx-ssh-term .xterm-viewport { background-color: #0a1017 !important; }
#lbx-root .lbx-ssh-term .xterm-viewport::-webkit-scrollbar { width: 9px; }
#lbx-root .lbx-ssh-term .xterm-viewport::-webkit-scrollbar-thumb { background: #2b3948; border-radius: 9px; }

/* ---------- 悬停效果（仅支持悬停的设备启用，避免触摸粘滞） ---------- */
@media (hover: hover) {
	#lbx-root .lbx-badge-src:hover { background: rgba(24, 163, 186, .12); border-color: rgba(24, 163, 186, .55); }
	#lbx-root .lbx-src-link:hover { text-decoration: underline; }
	#lbx-root .lbx-copy:hover:not(:disabled) { background: var(--lbx-card); border-color: rgba(24, 163, 186, .55); }
	#lbx-root .lbx-os:not(:disabled):hover { border-color: rgba(24, 163, 186, .55); }
	#lbx-root .lbx-os.lbx-active:hover { border-color: var(--lbx-accent); }
	#lbx-root .lbx-ver:not(:disabled):hover { border-color: rgba(24, 163, 186, .5); }
	#lbx-root .lbx-ver.lbx-active:hover { border-color: var(--lbx-accent); }
	#lbx-root .lbx-select:hover:not(:disabled) { border-color: rgba(24, 163, 186, .5); }
	#lbx-root .lbx-eye:hover:not(:disabled) { background: rgba(127, 127, 127, .12); opacity: 1; }
	#lbx-root .lbx-btn:hover:not(:disabled) { border-color: rgba(24, 163, 186, .55); }
	#lbx-root .lbx-btn-primary:hover:not(:disabled) { background: #1597ad; border-color: transparent; }
	#lbx-root .lbx-btn-danger:hover:not(:disabled) { background: #c42b30; border-color: transparent; }
	#lbx-root .lbx-btn-danger-ghost:hover:not(:disabled) { border-color: var(--lbx-danger); background: var(--lbx-danger-bg); color: var(--lbx-danger); }
	#lbx-root .lbx-modal-x:hover { color: var(--lbx-ink); background: var(--lbx-border); }
	#lbx-root .lbx-modal-ssh-card .lbx-modal-x:hover { color: #ffffff; background: rgba(255,255,255,.16); }
	#lbx-root .lbx-modal-ssh-card .lbx-modal-maxbtn:hover { color: #8fe6f5; background: rgba(60, 202, 224, .18); }
	#lbx-root .lbx-ssh-reconnect:hover { background: rgba(60, 202, 224, .22); border-color: rgba(60, 202, 224, .7); }
	#lbx-root .lbx-linkbtn:hover { border-color: rgba(24, 163, 186, .5); }
	#lbx-root [data-tip]:hover::after { opacity: 1; transform: translateY(0); transition-delay: .35s; }
}

/* ---------- 深色模式（跟随 Maofan 主题 html[data-darkmode="true"]） ---------- */
html[data-darkmode="true"] #lbx-root .lbx-hero {
	background: #141619;
	color: #ffffff;
	border-color: rgba(60, 202, 224, .18);
}
html[data-darkmode="true"] #lbx-root .lbx-brand-ver { background: rgba(255,255,255,.14); border-color: rgba(255,255,255,.22); color: #d4f2f7; }
html[data-darkmode="true"] #lbx-root .lbx-brand-sub { color: rgba(224, 240, 244, .74); }
html[data-darkmode="true"] #lbx-root .lbx-badge { background: rgba(255,255,255,.12); border-color: rgba(255,255,255,.2); color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-badge.lbx-ok { background: rgba(82, 220, 139, .16); border-color: rgba(82, 220, 139, .45); color: #9ae8bb; }
html[data-darkmode="true"] #lbx-root .lbx-badge.lbx-warnbadge { background: rgba(245, 205, 100, .16); border-color: rgba(245, 205, 100, .45); color: #f5d98a; }
html[data-darkmode="true"] #lbx-root .lbx-badge.lbx-off { background: rgba(152, 162, 179, .16); border-color: rgba(152, 162, 179, .4); color: #c5ced4; }
html[data-darkmode="true"] #lbx-root .lbx-badge-plain { color: #d6edf2; }
html[data-darkmode="true"] #lbx-root .lbx-badge-src { color: #7fe0f0; border-color: rgba(127, 224, 240, .4); }
html[data-darkmode="true"] #lbx-root .lbx-src-link { color: #7fe0f0; }
html[data-darkmode="true"] #lbx-root .lbx-hero-ip-label { color: rgba(212, 242, 247, .82); }
html[data-darkmode="true"] #lbx-root .lbx-pulse-dot { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-ip { color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-ip-sub { color: rgba(224, 240, 244, .84); }
html[data-darkmode="true"] #lbx-root .lbx-ip-sub b { color: #ffffff; background: rgba(255,255,255,.1); border-color: rgba(255,255,255,.14); }
html[data-darkmode="true"] #lbx-root .lbx-ssh-ok { color: #8ce6b0; }
html[data-darkmode="true"] #lbx-root .lbx-ssh-bad { color: #ff9a9e; }
html[data-darkmode="true"] #lbx-root .lbx-copy { border-color: rgba(255,255,255,.22); background: rgba(255,255,255,.1); color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-copy-ico { color: #d4f2f7; }
html[data-darkmode="true"] #lbx-root .lbx-hero-empty-sub { color: rgba(224, 240, 244, .82); }
html[data-darkmode="true"] #lbx-root .lbx-hero-chips span { background: rgba(255,255,255,.09); border-color: rgba(255,255,255,.16); color: #d6edf2; }
html[data-darkmode="true"] #lbx-root .lbx-hero-strip { border-top-color: rgba(255,255,255,.13); }
html[data-darkmode="true"] #lbx-root .lbx-strip-cell span { color: rgba(203, 224, 230, .72); }
html[data-darkmode="true"] #lbx-root .lbx-strip-cell b { color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-select { background: #181b1f; color: #eef1f5; border-color: #2c313b; }
html[data-darkmode="true"] #lbx-root .lbx-select:focus { background: #1d2126; border-color: #3ccae0; box-shadow: 0 0 0 3px rgba(60, 202, 224, .18); }
html[data-darkmode="true"] #lbx-root .lbx-select option { background: #181b1f; color: #eef1f5; }
html[data-darkmode="true"] #lbx-root .lbx-disk-info { background: #181b1f; border-color: #2c313b; color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-disk-info b { color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-disk-info .lbx-disk-warn { color: #f5cd64; }
html[data-darkmode="true"] #lbx-root .lbx-install-dock { background: #141619; border-color: #2c313b; box-shadow: 0 14px 34px rgba(0, 0, 0, .5); }
html[data-darkmode="true"] #lbx-root .lbx-dock-info b { color: #ffffff; }
html[data-darkmode="true"] #lbx-root .lbx-dock-info small { color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-os-installed { background: rgba(82, 220, 139, .14); color: #8ce6b0; }
html[data-darkmode="true"] #lbx-root .lbx-stale { background: rgba(245, 205, 100, .14); border-color: rgba(245, 205, 100, .38); color: #f5d98a; }
html[data-darkmode="true"] #lbx-root .lbx-log-jump { background: #1d2126; border-color: #2c313b; color: #7fe0f0; }
html[data-darkmode="true"] #lbx-root .lbx-term { background: #0f1215; border-color: #2c313b; }
html[data-darkmode="true"] #lbx-root .lbx-term-bar { background: #1d2025; border-bottom-color: #2c313b; color: #8b949e; }
html[data-darkmode="true"] #lbx-root .lbx-term-bar i.r { background: #ff858b; } html[data-darkmode="true"] #lbx-root .lbx-term-bar i.y { background: #f5cd64; } html[data-darkmode="true"] #lbx-root .lbx-term-bar i.g { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-term-log { color: #bfe0e6; }
html[data-darkmode="true"] #lbx-root .lbx-term-log::-webkit-scrollbar-thumb { background: #343b44; }
html[data-darkmode="true"] #lbx-root .lbx-toast { background: #f2f5f7; color: #141619; border-color: rgba(15, 23, 42, .2); }
html[data-darkmode="true"] #lbx-root [data-tip]::after { background: #f2f5f7; color: #141619; }

html[data-darkmode="true"] #lbx-root .lbx-job { background: #141619; color: #eef1f5; border-color: #2c313b; }
html[data-darkmode="true"] #lbx-root .lbx-job-title { color: #ffffff; }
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
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-active { color: #ffffff; background: rgba(24, 163, 186, .24); border-color: rgba(60, 202, 224, .55); }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-active i { background: #3ccae0; }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-done { color: #8ce6b0; background: rgba(82, 220, 139, .1); border-color: rgba(82, 220, 139, .26); }
html[data-darkmode="true"] #lbx-root .lbx-step.lbx-step-done i { background: #52dc8b; }
html[data-darkmode="true"] #lbx-root .lbx-job-actions .lbx-hint { color: #98a2b3; }
html[data-darkmode="true"] #lbx-root .lbx-job-actions .lbx-btn-danger-ghost { background: rgba(255, 107, 114, .14); border-color: rgba(255, 107, 114, .38); color: #ff9aa0; }

/* ---------- 响应式 ---------- */
@media (max-width: 1080px) {
	#lbx-root .lbx-tiles { grid-template-columns: repeat(2, minmax(0, 1fr)); }
	#lbx-root .lbx-os-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 720px) {
	#lbx-root { padding-bottom: 28px; }
	#lbx-root .lbx-hero { padding: 20px 18px 18px; border-radius: 20px; }
	#lbx-root .lbx-hero-strip { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
	#lbx-root .lbx-os-grid, #lbx-root .lbx-ver-row, #lbx-root .lbx-bottom-grid { grid-template-columns: 1fr; }
	#lbx-root .lbx-tiles { grid-template-columns: 1fr; }
	#lbx-root .lbx-card { padding: 17px 16px; }
	#lbx-root .lbx-section-title small { display: none; }
	#lbx-root .lbx-install-dock { flex-direction: column; align-items: stretch; padding: 10px; bottom: 8px; }
	#lbx-root .lbx-install-btns { width: 100%; }
	#lbx-root .lbx-install-btns .lbx-btn { flex: 1 1 auto; min-height: 46px; }
	#lbx-root .lbx-modal-foot { flex-direction: column-reverse; }
	#lbx-root .lbx-modal-foot .lbx-btn { width: 100%; min-height: 46px; }
	#lbx-root .lbx-modal-card.lbx-modal-ssh-card { width: 100%; height: min(80vh, 640px); max-height: 86vh; border-radius: 16px; }
	#lbx-root .lbx-modal-card.lbx-modal-ssh-card.lbx-modal-ssh-max { width: 100%; height: 100%; max-height: none; border-radius: 0; }
	#lbx-root .lbx-ssh-bar { gap: 7px; padding: 8px 10px; }
	#lbx-root .lbx-ssh-term { padding: 8px 6px 6px 10px; }
	#lbx-root .lbx-kb { height: 34px; min-width: 42px; padding: 0 11px; font-size: 12.5px; }
	#lbx-root .lbx-ssh-keybar { padding: 6px 8px 8px; }
	#lbx-root .lbx-btn { min-height: 44px; }
}
@media (pointer: coarse) {
	#lbx-root .lbx-btn, #lbx-root .lbx-copy, #lbx-root .lbx-linkbtn { min-height: 44px; }
	#lbx-root .lbx-eye { width: 42px; height: 42px; }
	#lbx-root .lbx-modal-x { width: 42px; height: 42px; }
	#lbx-root .lbx-ctl-btns { gap: 10px; }
	#lbx-root .lbx-ctl-btns .lbx-btn { min-height: 44px; }
	#lbx-root .lbx-pw-wrap .lbx-input { padding-right: 50px; }
}
/* ---------- 交互反馈（按压 / 过渡） ---------- */
#lbx-root .lbx-btn:active:not(:disabled), #lbx-root .lbx-linkbtn:active, #lbx-root .lbx-os:active:not(:disabled), #lbx-root .lbx-ver:active:not(:disabled), #lbx-root .lbx-copy:active:not(:disabled), #lbx-root .lbx-modal-x:active, #lbx-root .lbx-eye:active, #lbx-root .lbx-fm-item:active { transform: scale(.97); }
#lbx-root .lbx-os, #lbx-root .lbx-ver, #lbx-root .lbx-btn, #lbx-root .lbx-linkbtn, #lbx-root .lbx-fm-item { transition: border-color .18s ease, background .18s ease, box-shadow .18s ease, transform .16s var(--lbx-ease-out); }
#lbx-root .lbx-fm-item:hover { background: var(--lbx-subtle); }
#lbx-root .lbx-fm-item { border-radius: 8px; }


/* ================= LinuxBox 浅色主题（默认）· Mist Teal =================
   依据 UI/UX Pro Max 配色库：Productivity Tool（teal focus #0D9488）/ Trust blue #0F172A 文字，
   #F8FAFC 底 / #FFFFFF 卡 / #E2E8F0 边 / #475569 副文本。同时覆盖 LuCI 主题（Argon/Aurora）的
   蓝白界面（顶部蓝条 .bg-primary、白侧栏高亮），换成统一的浅雾青视觉。仅在本页 html.lbx-page 生效。 */
html.lbx-page { background: #EEF2F6; }
html.lbx-page body { background: #EEF2F6; }
html.lbx-page .main { background: transparent; }
html.lbx-page .main-right {
	background:
		radial-gradient(1100px 520px at 8% -8%, rgba(13, 148, 136, .12), transparent 62%),
		radial-gradient(900px 460px at 100% 0%, rgba(56, 189, 248, .10), transparent 60%),
		linear-gradient(180deg, #F4F7FA 0%, #EEF2F6 46%, #EDF1F6 100%);
}
/* 顶部栏（含「收件箱」指示器）：桌面端整条隐藏，移动端只保留侧栏开关 .showSide */
html.lbx-page header.bg-primary { display: none !important; }
@media (max-width: 1024px) {
	/* 移动端：保留原顶栏高度与侧栏开关，只隐藏「收件箱」指示器与品牌字 */
	html.lbx-page header.bg-primary { display: block !important; height: auto; background: transparent !important; border-bottom: 0; box-shadow: none; }
	html.lbx-page header.bg-primary .fill, html.lbx-page header.bg-primary .container { background: transparent !important; }
	html.lbx-page header.bg-primary .brand, html.lbx-page header.bg-primary #indicators { display: none !important; }
	html.lbx-page header.bg-primary > .fill > .container { position: relative; min-height: 48px; display: flex; align-items: center; }
	html.lbx-page header.bg-primary .flex1 { display: flex; align-items: center; height: 48px; }
	html.lbx-page header.bg-primary .showSide { position: absolute; left: 12px; top: 50%; transform: translateY(-50%); margin: 0; color: #0F172A; }
	html.lbx-page header.bg-primary .showSide::before { color: #0F172A !important; background: transparent !important; }
	html.lbx-page[data-lbx-theme="dark"] header.bg-primary .showSide { color: #E2E8F0; }
	html.lbx-page[data-lbx-theme="dark"] header.bg-primary .showSide::before { color: #E2E8F0 !important; }
	html.lbx-page[data-lbx-theme="dark"] header.bg-primary .showSide { color: #E2E8F0; }
}
/* 顶部蓝条 → 浅色玻璃条 */
html.lbx-page header.bg-primary {
	background: rgba(255, 255, 255, .78) !important;
	-webkit-backdrop-filter: blur(14px) saturate(140%); backdrop-filter: blur(14px) saturate(140%);
	color: #0F172A;
	border-bottom: 1px solid rgba(15, 23, 42, .08);
	box-shadow: 0 6px 24px -18px rgba(15, 23, 42, .35);
}
html.lbx-page header.bg-primary .fill { background: transparent !important; }
html.lbx-page header.bg-primary::after, html.lbx-page header.bg-primary::before { background: transparent !important; content: none !important; }
html.lbx-page header.bg-primary a, html.lbx-page header.bg-primary span, html.lbx-page header.bg-primary div { color: #0F172A; }
html.lbx-page header.bg-primary .primary, html.lbx-page header.bg-primary .button { color: #0F172A; }
/* 左侧菜单：保留白底，但高亮改为 teal */
html.lbx-page #mainmenu.main-left {
	background: rgba(255, 255, 255, .86);
	border-right: 1px solid rgba(15, 23, 42, .06);
}
html.lbx-page #mainmenu .menu.active, html.lbx-page .main-left .menu.active {
	background: linear-gradient(135deg, #0D9488, #14B8A6) !important;
	color: #FFFFFF !important;
	box-shadow: 0 8px 18px -10px rgba(13, 148, 136, .65);
}
html.lbx-page #mainmenu .menu:hover:not(.active), html.lbx-page .main-left .menu:hover:not(.active) { background: rgba(13, 148, 136, .08); }
/* 去掉 LuCI 页面外层多余的白色容器/阴影（LBX 自己就是卡片容器） */
html.lbx-page #maincontent > .container > .cbi-pages, html.lbx-page #maincontent > .container { background: transparent; }
html.lbx-page #view { padding: 0 !important; background: transparent; box-shadow: none; }
html.lbx-page #maincontent { padding-top: 14px; }
html.lbx-page footer { background: transparent; }

/* ---- LinuxBox 浅色组件 ---- */
#lbx-root {
	--lbx-card: #ffffff;
	--lbx-subtle: #f2f6f8;
	--lbx-ink: #0F172A;
	--lbx-muted: #5B6675;
	--lbx-border: #E1E8EF;
	--lbx-accent: #0D9488;
	--lbx-accent-2: #0EA5E9;
	--lbx-ok: #047857;
	--lbx-ok-bg: #E6F6F0;
	--lbx-warn: #92400E;
	--lbx-warn-bg: #FEF3C7;
	--lbx-danger: #DC2626;
	--lbx-danger-bg: #FEE2E2;
	--lbx-grad: linear-gradient(135deg, #0D9488 0%, #14B8A6 55%, #22C55E 100%);
	--lbx-shadow: 0 1px 2px rgba(15, 23, 42, .04), 0 14px 34px -22px rgba(15, 23, 42, .22);
}
/* ---------- 多子系统：停靠区内的子系统切换栏 ---------- */
#lbx-root .lbx-subbar {
	display: flex; align-items: center; gap: 10px; flex-wrap: wrap;
	padding: 7px 8px 3px 10px;
	background: transparent;
	border-top: 1px solid rgba(15, 23, 42, .07);
}
#lbx-root .lbx-subbar[hidden] { display: none !important; }
#lbx-root .lbx-subbar-label { flex: 0 0 auto; font-size: 12px; font-weight: 800; color: var(--lbx-muted); letter-spacing: .3px; }
#lbx-root .lbx-subbar-chips { display: flex; flex-wrap: wrap; gap: 6px; flex: 1 1 240px; min-width: 0; }
#lbx-root .lbx-subchip {
	display: inline-flex; flex-direction: column; align-items: flex-start; gap: 0; min-height: 42px;
	padding: 5px 12px 4px; border-radius: 12px;
	border: 1px solid var(--lbx-border); background: var(--lbx-card); color: var(--lbx-ink);
	font-size: 12.5px; font-weight: 700; cursor: pointer; white-space: nowrap;
	transition: border-color .18s ease, background-color .18s ease, color .18s ease, transform .16s var(--lbx-ease-out);
}
#lbx-root .lbx-subchip-line { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; }
#lbx-root .lbx-subchip:hover { border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-subchip:active { transform: scale(.96); }
#lbx-root .lbx-subchip-on { background: var(--lbx-grad); border-color: transparent; color: #fff; box-shadow: 0 4px 14px -6px rgba(13, 148, 136, .55); }
#lbx-root .lbx-subchip-dot { font-size: 10px; line-height: 1; opacity: .75; }
#lbx-root .lbx-subchip-dot.on { opacity: 1; }
#lbx-root .lbx-subchip-os { font-size: 10.5px; font-weight: 600; line-height: 1.2; opacity: .68; padding-left: 13px; margin-top: 1px; }
#lbx-root .lbx-subchip-on .lbx-subchip-os { opacity: .92; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-topdock {
	background: rgba(10, 16, 30, .84); border-color: rgba(148, 163, 184, .16);
	box-shadow: 0 1px 0 rgba(255, 255, 255, .05) inset, 0 14px 30px -20px rgba(0, 0, 0, .7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-subbar {
	background: transparent; border-color: transparent; border-top-color: rgba(148, 163, 184, .14);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-subchip { background: rgba(2, 6, 23, .45); border-color: rgba(148, 163, 184, .18); color: var(--lbx-ink); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-subchip-on { background: var(--lbx-grad); color: #fff; }
@media (max-width: 640px) {
	#lbx-root .lbx-topdock { top: 6px; padding: 5px; border-radius: 16px; gap: 4px; }
	#lbx-root .lbx-subbar { padding: 6px 6px 2px 8px; gap: 6px; }
	#lbx-root .lbx-subbar-chips { flex: 1 1 100%; order: 3; flex-wrap: nowrap; overflow-x: auto; padding-bottom: 3px; scrollbar-width: none; }
	#lbx-root .lbx-subbar-chips::-webkit-scrollbar { display: none; }
}
#lbx-root .lbx-tabbar {
	position: relative;
	flex-wrap: nowrap;
	background: rgba(255, 255, 255, .84);
	-webkit-backdrop-filter: blur(14px) saturate(150%); backdrop-filter: blur(14px) saturate(150%);
	border: 1px solid rgba(15, 23, 42, .07);
	border-radius: 18px;
	box-shadow: 0 1px 0 rgba(255,255,255,.8) inset, 0 14px 30px -22px rgba(15, 23, 42, .45);
	padding: 9px 10px 9px 14px;
}
#lbx-root .lbx-tabbar-ico, #lbx-root .lbx-tabbar-ico svg { width: 28px; height: 28px; border-radius: 9px; }
#lbx-root .lbx-tabbar-name { font-size: 15.5px; font-weight: 800; letter-spacing: .2px; color: #0F172A; }
#lbx-root .lbx-tabbar-name .lbx-brand-ver { color: #0F766E; background: rgba(13, 148, 136, .10); border: 1px solid rgba(13, 148, 136, .28); font-family: ui-monospace, Menlo, monospace; }
#lbx-root .lbx-tab-list {
	background: #F1F5F8; border: 1px solid rgba(15, 23, 42, .06); border-radius: 13px; padding: 4px; gap: 4px;
	box-shadow: inset 0 1px 2px rgba(15, 23, 42, .06);
}
/* 六个切换方块等宽（子系统 / 运行环境 / 沙箱 / 存储 / 定时任务 / 文件管理）：短标签留白居中 */
#lbx-root .lbx-tab-list { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); }
#lbx-root .lbx-tab-list .lbx-tab { justify-content: center; white-space: nowrap; gap: 0; }
#lbx-root .lbx-tab-ico { display: none; }
#lbx-root .lbx-tab-list .lbx-tab { grid-row: 1; }
#lbx-root .lbx-tab { color: #5B6675; border-radius: 10px; padding: 7px 15px; min-height: 34px; font-weight: 700; }
#lbx-root .lbx-tab:hover { color: #0F172A; }
#lbx-root .lbx-tab.lbx-tab-active { color: #ffffff; font-weight: 800; }
#lbx-root .lbx-tab-ind {
	background: linear-gradient(135deg, #0D9488, #14B8A6 60%, #22C55E);
	border-radius: 10px;
	box-shadow: 0 6px 14px -6px rgba(13, 148, 136, .7);
}
#lbx-root .lbx-theme-btn {
	display: inline-flex; align-items: center; justify-content: center; width: 36px; height: 36px; flex: 0 0 auto;
	margin-left: auto; border-radius: 11px; border: 1px solid rgba(15, 23, 42, .08);
	background: rgba(255, 255, 255, .7); color: #334155; cursor: pointer;
	transition: background-color .18s ease, color .18s ease, border-color .18s ease, transform .16s var(--lbx-ease-out);
}
#lbx-root .lbx-theme-btn:hover { background: #ffffff; color: #0D9488; border-color: rgba(13, 148, 136, .32); }
#lbx-root .lbx-theme-btn:active { transform: scale(.94); }
#lbx-root .lbx-theme-btn svg { width: 18px; height: 18px; display: block; }

/* Hero：白底 + 淡青极光 */
#lbx-root .lbx-hero {
	background:
		radial-gradient(720px 300px at 6% -10%, rgba(13, 148, 136, .13), transparent 62%),
		radial-gradient(620px 280px at 98% 108%, rgba(56, 189, 248, .12), transparent 60%),
		linear-gradient(165deg, #ffffff 0%, #fbfdfe 100%);
	border: 1px solid rgba(15, 23, 42, .07);
	border-radius: 22px;
	box-shadow: 0 1px 0 #fff inset, 0 20px 44px -28px rgba(15, 23, 42, .25);
	padding: 24px 26px 20px;
}
#lbx-root .lbx-brand-icon { border-radius: 14px; box-shadow: 0 10px 22px -10px rgba(13, 148, 136, .75); }
#lbx-root .lbx-brand-name { color: #0F172A; }
#lbx-root .lbx-brand-sub { color: #5B6675; }
#lbx-root .lbx-brand-ver { font-family: ui-monospace, Menlo, monospace; color: #0F766E; background: rgba(13, 148, 136, .10); border: 1px solid rgba(13, 148, 136, .28); }
#lbx-root .lbx-badge { background: #F1F5F8; border-color: #DCE4EC; color: #1E293B; }
#lbx-root .lbx-badge.lbx-ok { background: #E6F6F0; border-color: rgba(4, 120, 87, .28); color: #047857; }
#lbx-root .lbx-badge.lbx-warnbadge { background: #FEF3C7; border-color: rgba(146, 64, 14, .26); color: #92400E; }
#lbx-root .lbx-badge.lbx-off { background: #F1F5F8; border-color: #DCE4EC; color: #5B6675; }
#lbx-root .lbx-badge-plain { color: #475569; }
#lbx-root .lbx-badge-src { color: #0F766E; border-color: rgba(13, 148, 136, .32); background: rgba(13, 148, 136, .06); }
#lbx-root .lbx-badge-src:hover { background: rgba(13, 148, 136, .14); }
#lbx-root .lbx-src-link { color: #0F766E; }
#lbx-root .lbx-hero-ip-label { color: #0F766E; letter-spacing: 1.6px; font-weight: 700; }
#lbx-root .lbx-pulse-dot { background: #10B981; }
#lbx-root .lbx-ip {
	font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
	font-weight: 800; letter-spacing: .5px;
	background: linear-gradient(92deg, #0F172A 10%, #0F766E 60%, #0D9488 100%);
	-webkit-background-clip: text; background-clip: text; color: transparent; -webkit-text-fill-color: transparent;
}
#lbx-root .lbx-ip-sub { color: #475569; }
#lbx-root .lbx-ip-sub b { color: #0F172A; background: #F1F5F8; border-color: #DCE4EC; }
#lbx-root .lbx-ip-sub span { color: #475569; }
#lbx-root .lbx-ssh-ok { color: #047857; }
#lbx-root .lbx-ssh-bad { color: #DC2626; }
#lbx-root .lbx-copy { border: 1px solid #D5DEE8; background: #ffffff; color: #0F172A; border-radius: 12px; box-shadow: 0 1px 2px rgba(15,23,42,.04); }
#lbx-root .lbx-copy:hover { background: #F0FDFA; border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-copy-ico { color: #0D9488; }
#lbx-root .lbx-hero-empty-title { color: #0F172A; }
#lbx-root .lbx-hero-empty-sub { color: #475569; }
#lbx-root .lbx-hero-chips span { background: #F1F5F8; border-color: #DCE4EC; color: #475569; }
#lbx-root .lbx-hero-strip { border-top: 1px solid #E6ECF2; }
#lbx-root .lbx-strip-cell span { color: #5B6675; font-size: 11.5px; letter-spacing: .6px; text-transform: uppercase; }
#lbx-root .lbx-strip-cell b { color: #0F172A; font-size: 14.5px; }
#lbx-root .lbx-section-title { color: #0F172A; }
#lbx-root .lbx-section-title small { color: #0F766E; opacity: .8; letter-spacing: 1.6px; }
#lbx-root .lbx-card { background: #ffffff; border: 1px solid rgba(15, 23, 42, .07); border-radius: 20px; box-shadow: var(--lbx-shadow); }
#lbx-root .lbx-tile {
	background: #ffffff; border: 1px solid rgba(15, 23, 42, .07); border-radius: 20px;
	box-shadow: 0 1px 0 #fff inset, 0 16px 36px -28px rgba(15, 23, 42, .28);
}
#lbx-root .lbx-tile::before { display: none; }
#lbx-root .lbx-tile::after { content: ''; position: absolute; inset: 0 0 auto 0; height: 2px; pointer-events: none; }
#lbx-root .lbx-tiles .lbx-tile-disk::after { background: linear-gradient(90deg, #14B8A6, transparent 70%); }
#lbx-root .lbx-tiles .lbx-tile-mem::after { background: linear-gradient(90deg, #60A5FA, transparent 70%); }
#lbx-root .lbx-tiles .lbx-tile-cpu::after { background: linear-gradient(90deg, #34D399, transparent 70%); }
#lbx-root .lbx-tiles .lbx-tile-root::after { background: linear-gradient(90deg, #FB923C, transparent 70%); }
#lbx-root .lbx-tile:hover { border-color: rgba(13, 148, 136, .28); transform: translateY(-2px); box-shadow: 0 1px 0 #fff inset, 0 22px 42px -26px rgba(15, 23, 42, .32); }
#lbx-root .lbx-tile-title { color: #334155; }
#lbx-root .lbx-tile-big { color: #0F172A; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; font-weight: 700; }
#lbx-root .lbx-tile-big.lbx-small { font-family: inherit; font-weight: 800; }
#lbx-root .lbx-tile-cap { color: #5B6675; }
#lbx-root .lbx-tile-foot { border-top: 1px dashed #E1E8EF; color: #5B6675; }
#lbx-root .lbx-ringcenter b { color: #0F172A; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
#lbx-root .lbx-cpu-num b { color: #0F172A; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
#lbx-root .lbx-cpu-meta b { color: #334155; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
#lbx-root .lbx-os { background: #ffffff; border: 1.5px solid #E1E8EF; border-radius: 18px; color: #0F172A; }
#lbx-root .lbx-os:not(:disabled):hover { border-color: rgba(13, 148, 136, .45); box-shadow: 0 14px 30px -20px rgba(13, 148, 136, .5); }
#lbx-root .lbx-os.lbx-active {
	border-color: #0D9488;
	background: linear-gradient(160deg, rgba(13, 148, 136, .09), rgba(20, 184, 166, .04) 55%, #ffffff);
	box-shadow: 0 0 0 3px rgba(13, 148, 136, .14), 0 16px 32px -18px rgba(13, 148, 136, .5);
}
#lbx-root .lbx-os-check { color: transparent; border-color: #CBD5E1; background: #fff; }
#lbx-root .lbx-os.lbx-active .lbx-os-check { background: linear-gradient(135deg, #0D9488, #22C55E); border-color: transparent; color: #ffffff; }
#lbx-root .lbx-os-installed { color: #047857; background: #E6F6F0; }
#lbx-root .lbx-os-tags i { background: #F1F5F8; color: #475569; border-color: #DCE4EC; }
#lbx-root .lbx-os-arrow { color: #0F766E; }
#lbx-root .lbx-ver { background: #ffffff; border: 1.5px solid #E1E8EF; border-radius: 14px; }
#lbx-root .lbx-ver:not(:disabled):hover { border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-ver.lbx-active {
	border-color: #0D9488;
	background: linear-gradient(150deg, rgba(13, 148, 136, .09), #ffffff);
	box-shadow: 0 0 0 3px rgba(13, 148, 136, .12);
}
#lbx-root .lbx-ver-meta i { background: rgba(13, 148, 136, .10); color: #0F766E; }
#lbx-root .lbx-ver-meta em { background: #E6F6F0; color: #047857; }
#lbx-root .lbx-sel-summary { background: #F1F5F8; border-color: #DCE4EC; }
#lbx-root .lbx-install-note { background: #F1F5F8; border-color: #DCE4EC; }
#lbx-root .lbx-install-note.lbx-warn { background: #FEF3C7; border-color: rgba(146, 64, 14, .24); color: #92400E; }
#lbx-root .lbx-install-dock {
	background: rgba(255, 255, 255, .9);
	-webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
	border: 1px solid rgba(15, 23, 42, .09);
	box-shadow: 0 18px 40px -18px rgba(15, 23, 42, .3);
}
#lbx-root .lbx-input, #lbx-root .lbx-select { background: #ffffff; color: #0F172A; border: 1px solid #D5DEE8; border-radius: 10px; }
#lbx-root .lbx-input:focus, #lbx-root .lbx-select:focus { border-color: #0D9488; box-shadow: 0 0 0 3px rgba(13, 148, 136, .14); background: #fff; }
#lbx-root .lbx-disk-info { background: #F1F5F8; border-color: #DCE4EC; color: #475569; }
#lbx-root .lbx-btn { border: 1px solid #D5DEE8; background: #ffffff; color: #0F172A; border-radius: 12px; }
#lbx-root .lbx-btn:hover:not(:disabled) { background: #F8FAFC; border-color: #B9C6D4; }
#lbx-root .lbx-btn-primary {
	border-color: transparent; color: #ffffff; font-weight: 800;
	background: var(--lbx-grad);
	box-shadow: 0 10px 22px -12px rgba(13, 148, 136, .8), 0 1px 0 rgba(255,255,255,.28) inset;
}
#lbx-root .lbx-btn-primary:hover:not(:disabled) { filter: brightness(1.06); background: var(--lbx-grad); }
#lbx-root .lbx-btn-danger { border-color: transparent; color: #fff; background: linear-gradient(135deg, #DC2626, #F97316); box-shadow: 0 10px 22px -12px rgba(220, 38, 38, .7); }
#lbx-root .lbx-btn-danger-ghost { color: #B91C1C; border-color: rgba(220, 38, 38, .36); background: #FEE2E2; }
#lbx-root .lbx-linkbtn { color: #0F766E; border-color: rgba(13, 148, 136, .3); background: rgba(13, 148, 136, .06); }
#lbx-root .lbx-job { background: #ffffff; border: 1px solid rgba(15, 23, 42, .07); border-radius: 18px; }
#lbx-root .lbx-job-pct b { color: #0D9488; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
#lbx-root .lbx-job-bar { background: #E6ECF2; }
#lbx-root .lbx-job-bar i { background: var(--lbx-grad); }
#lbx-root .lbx-step { background: #F1F5F8; border-color: #DCE4EC; }
#lbx-root .lbx-step.lbx-step-active { color: #0F172A; background: rgba(13, 148, 136, .12); border-color: rgba(13, 148, 136, .5); }
#lbx-root .lbx-step.lbx-step-active i { background: #0D9488; }
#lbx-root .lbx-step.lbx-step-done { color: #047857; background: #E6F6F0; border-color: rgba(4, 120, 87, .24); }
#lbx-root .lbx-step.lbx-step-done i { background: #10B981; }
#lbx-root .lbx-term { background: #F7FAFC; border-color: #DCE4EC; }
#lbx-root .lbx-log-jump { background: #F1F5F8; border-color: #DCE4EC; color: #0F766E; }
#lbx-root .lbx-modal { background: rgba(15, 23, 42, .42); }
#lbx-root .lbx-modal-card { background: #ffffff; color: #0F172A; border-color: #E1E8EF; box-shadow: 0 40px 90px -30px rgba(15, 23, 42, .45); }
#lbx-root .lbx-modal-title { color: #0F172A; }
#lbx-root .lbx-modal-body { color: #475569; }
#lbx-root .lbx-toast { background: #0F172A; color: #F8FAFC; border: 1px solid rgba(20, 184, 166, .45); box-shadow: 0 18px 44px -14px rgba(15, 23, 42, .55); }
#lbx-root .lbx-kv > div { background: #F1F5F8; border-color: #DCE4EC; }
#lbx-root .lbx-kv code.lbx-code { background: #ffffff; border: 1px solid #DCE4EC; border-radius: 7px; padding: 2px 8px; color: #0F172A; }
#lbx-root code, #lbx-root kbd, #lbx-root samp { background: transparent; }
#lbx-root .lbx-adv-sec { border-top-color: #E1E8EF; background: #F7FAFC; border: 1px solid #E1E8EF; border-radius: 14px; }
#lbx-root .lbx-svc { background: #ffffff; border-color: #DCE4EC; }
#lbx-root .lbx-fm-item { border-bottom-color: #EDF1F5; }
#lbx-root .lbx-fm-item:hover { background: #F0FDFA; }
#lbx-root .lbx-fm-editor { background: #F7FAFC; border-color: #DCE4EC; }
#lbx-root .lbx-pill { background: #F1F5F8; color: #475569; border-color: #DCE4EC; }
#lbx-root .lbx-foot { color: #5B6675; }

/* 内嵌运行环境安装器：浅色统一 */
html.lbx-page #lbx-root .lbx-tab-rt #re-root { color-scheme: light; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-card { background: #ffffff; border: 1px solid rgba(15, 23, 42, .07); border-radius: 18px; box-shadow: var(--lbx-shadow); }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn { background: #ffffff; border-color: #D5DEE8; color: #0F172A; border-radius: 10px; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn:hover { background: #F8FAFC; border-color: #B9C6D4; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn:focus-visible { outline: 2px solid #0D9488; border-color: #0D9488; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn-danger { background: #FEE2E2; border-color: rgba(220, 38, 38, .3); color: #DC2626; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn-danger:hover { background: #FECACA; border-color: rgba(220, 38, 38, .45); }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn-inst { background: var(--lbx-grad); border-color: transparent; color: #ffffff; font-weight: 800; box-shadow: 0 8px 18px -10px rgba(13, 148, 136, .7); }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn-inst:hover { filter: brightness(1.06); background: var(--lbx-grad); border-color: transparent; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-btn-inst:disabled { background: #E6ECF2; border-color: #D5DEE8; color: #94A3B8; box-shadow: none; opacity: 1; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-input, html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-select { background-color: #ffffff; border-color: #D5DEE8; color: #0F172A; border-radius: 10px; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-input:focus, html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-select:focus { border-color: #0D9488; box-shadow: 0 0 0 3px rgba(13, 148, 136, .14); }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-select option { background: #ffffff; color: #0F172A; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-row { border-top-color: #EDF1F5; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-row:hover { background: rgba(13, 148, 136, .05); }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-row-title b { color: #0F172A; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root input[type=checkbox], html.lbx-page #lbx-root .lbx-tab-rt #re-root input[type=radio] { border-color: #B9C6D4; background-color: #ffffff; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root input[type=checkbox]:checked, html.lbx-page #lbx-root .lbx-tab-rt #re-root input[type=radio]:checked { background-color: #0D9488; border-color: #0D9488; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-badge { background: #F1F5F8; color: #475569; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-badge.re-ok { background: #E6F6F0; color: #047857; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-pbar { background: #E6ECF2; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-pbar>i { background: var(--lbx-grad); }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-log { background: #F7FAFC; border-color: #DCE4EC; color: #1E293B; border-radius: 12px; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-foot { border-top-color: #E1E8EF; }
html.lbx-page #lbx-root .lbx-tab-rt #re-root .re-author a { color: #0F766E; }

/* 深色切换时的页面外层（顶部/背景/菜单）也跟随变暗 */
html.lbx-page[data-lbx-theme="dark"] { background: #070C16; }
html.lbx-page[data-lbx-theme="dark"] body { background: #070C16; }
html.lbx-page[data-lbx-theme="dark"] .main-right {
	background:
		radial-gradient(1100px 560px at 6% -10%, rgba(24, 163, 186, .18), transparent 62%),
		radial-gradient(900px 480px at 100% 0%, rgba(34, 197, 94, .12), transparent 60%),
		linear-gradient(180deg, #0A1120 0%, #070C16 100%);
}
html.lbx-page[data-lbx-theme="dark"] header.bg-primary {
	background: rgba(11, 18, 32, .82) !important;
	color: #E2E8F0;
	border-bottom: 1px solid rgba(148, 163, 184, .18);
	box-shadow: 0 10px 30px -20px rgba(0, 0, 0, .8);
}
html.lbx-page[data-lbx-theme="dark"] header.bg-primary::after, html.lbx-page[data-lbx-theme="dark"] header.bg-primary::before { background: transparent !important; content: none !important; }
html.lbx-page[data-lbx-theme="dark"] header.bg-primary a, html.lbx-page[data-lbx-theme="dark"] header.bg-primary span, html.lbx-page[data-lbx-theme="dark"] header.bg-primary div { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #mainmenu.main-left { background: #0B1220; border-right: 1px solid rgba(148, 163, 184, .14); }
html.lbx-page[data-lbx-theme="dark"] #mainmenu .menu { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #mainmenu .menu.active { background: linear-gradient(135deg, #0D9488, #14B8A6) !important; color: #ffffff !important; }
html.lbx-page[data-lbx-theme="dark"] #mainmenu .menu:hover:not(.active) { background: rgba(148, 163, 184, .1); }
html.lbx-page[data-lbx-theme="dark"] footer { background: transparent; color: #64748B; }

/* ================= LinuxBox 视觉重构 v2（Aurora Glass · Dark Dev Tool） =================
   设计依据：UI/UX Pro Max —— Developer Tool / IDE 暗色调色板（#0F172A 系）+ Glassmorphism
   + Bento 卡片网格 + JetBrains Mono 数值排版；仅作用于 html.lbx-page[data-lbx-theme="dark"] #lbx-root，不影响 LuCI 主题。 */
html.lbx-page[data-lbx-theme="dark"] #lbx-root {
	--lbx-card: rgba(27, 35, 54, .72);
	--lbx-subtle: rgba(148, 163, 184, .10);
	--lbx-ink: #F8FAFC;
	--lbx-muted: #94A3B8;
	--lbx-border: rgba(148, 163, 184, .16);
	--lbx-accent: #2dd4bf;
	--lbx-ok: #4ade80;
	--lbx-ok-bg: rgba(34, 197, 94, .14);
	--lbx-warn: #fbbf24;
	--lbx-warn-bg: rgba(251, 191, 36, .12);
	--lbx-danger: #f87171;
	--lbx-danger-bg: rgba(248, 113, 113, .14);
	--lbx-shadow: 0 1px 0 rgba(255,255,255,.04) inset, 0 18px 40px -24px rgba(0, 0, 0, .65);
	--lbx-accent-2: #22c55e;
	--lbx-grad: linear-gradient(135deg, #18a3ba 0%, #2dd4bf 45%, #22c55e 100%);
	--lbx-grad-soft: linear-gradient(135deg, rgba(24,163,186,.22), rgba(34,197,94,.14));
	--lbx-glass: rgba(15, 23, 42, .55);
	color-scheme: dark;
	position: relative;
	isolation: isolate;
	padding: 18px 18px 36px;
	border-radius: 26px;
	background:
		radial-gradient(900px 420px at -8% -12%, rgba(24, 163, 186, .30), transparent 60%),
		radial-gradient(760px 380px at 108% -6%, rgba(34, 197, 94, .16), transparent 62%),
		radial-gradient(900px 520px at 50% 118%, rgba(59, 130, 246, .14), transparent 62%),
		#0b1220;
	border: 1px solid rgba(148, 163, 184, .18);
	box-shadow: 0 30px 70px -40px rgba(2, 6, 23, .85);
	overflow: clip;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root::before {
	content: ''; position: absolute; inset: 0; pointer-events: none; z-index: -1;
	background: linear-gradient(180deg, rgba(255,255,255,.05), transparent 22%);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-muted { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hint { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-h2 { color: var(--lbx-ink); letter-spacing: .2px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-h2-bar { background: var(--lbx-grad); height: 18px; width: 4px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-section-title { color: var(--lbx-ink); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-section-title small { color: #7dd3fc; opacity: .72; letter-spacing: 1.6px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-label { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-code, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-name { color: var(--lbx-ink); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-linkbtn { color: var(--lbx-accent); border-color: rgba(45, 212, 191, .3); background: rgba(45, 212, 191, .06); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-linkbtn:hover { background: rgba(45, 212, 191, .14); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-empty { color: var(--lbx-muted); border-color: rgba(148, 163, 184, .22); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root button:focus-visible, html.lbx-page[data-lbx-theme="dark"] #lbx-root a:focus-visible, html.lbx-page[data-lbx-theme="dark"] #lbx-root [tabindex]:focus-visible { outline: 2px solid #5eead4; outline-offset: 2px; }

/* ---- 顶部切换栏：玻璃条 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar {
	background: rgba(15, 23, 42, .60);
	-webkit-backdrop-filter: blur(16px) saturate(140%); backdrop-filter: blur(16px) saturate(140%);
	border: 1px solid rgba(148, 163, 184, .18);
	border-radius: 18px;
	padding: 9px 12px 9px 14px;
	box-shadow: 0 1px 0 rgba(255,255,255,.05) inset, 0 12px 30px -20px rgba(0,0,0,.7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar-ico, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar-ico svg { width: 28px; height: 28px; border-radius: 9px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar-name { color: var(--lbx-ink); font-size: 15.5px; letter-spacing: .3px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar-name .lbx-brand-ver {
	color: #5eead4; background: rgba(45, 212, 191, .12); border: 1px solid rgba(45, 212, 191, .32);
	font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-weight: 700;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-list {
	background: rgba(2, 6, 23, .55);
	border: 1px solid rgba(148, 163, 184, .14);
	border-radius: 13px; padding: 4px; gap: 4px;
	box-shadow: inset 0 1px 2px rgba(0,0,0,.35);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab { color: #94A3B8; border-radius: 10px; padding: 7px 15px; min-height: 34px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab:hover { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab.lbx-tab-active { color: #06121a; font-weight: 800; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-ind {
	background: var(--lbx-grad);
	border-radius: 10px;
	box-shadow: 0 4px 14px -4px rgba(45, 212, 191, .65), 0 0 0 1px rgba(255,255,255,.10) inset;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-ico svg { display: block; }

/* ---- Hero：极光渐变 + 玻璃 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero {
	background:
		radial-gradient(620px 260px at 12% 0%, rgba(45, 212, 191, .22), transparent 62%),
		radial-gradient(520px 240px at 92% 100%, rgba(34, 197, 94, .16), transparent 60%),
		linear-gradient(160deg, rgba(27, 35, 54, .82), rgba(15, 23, 42, .78));
	-webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
	border: 1px solid rgba(148, 163, 184, .20);
	border-radius: 22px;
	box-shadow: 0 1px 0 rgba(255,255,255,.06) inset, 0 24px 50px -30px rgba(0,0,0,.8);
	padding: 24px 26px 20px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-brand-name { color: #F8FAFC; letter-spacing: .4px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-brand-sub { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-brand-ver {
	font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
	color: #5eead4; background: rgba(45, 212, 191, .12); border: 1px solid rgba(45, 212, 191, .35);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-brand-icon { border-radius: 14px; box-shadow: 0 10px 24px -10px rgba(24, 163, 186, .8); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .22); color: #e2e8f0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge.lbx-ok { background: rgba(34, 197, 94, .16); border-color: rgba(74, 222, 128, .42); color: #86efac; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge.lbx-warnbadge { background: rgba(251, 191, 36, .14); border-color: rgba(251, 191, 36, .4); color: #fcd34d; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge.lbx-off { background: rgba(148, 163, 184, .10); border-color: rgba(148, 163, 184, .2); color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge-plain { color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge-src { color: #5eead4; border-color: rgba(45, 212, 191, .38); background: rgba(45, 212, 191, .08); text-decoration: none; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-badge-src:hover { background: rgba(45, 212, 191, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-src-link { color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-installed { padding-top: 18px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-ip-label { color: #5eead4; letter-spacing: 1.6px; font-weight: 700; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ip {
	font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
	font-weight: 800; letter-spacing: .5px;
	background: linear-gradient(92deg, #ffffff 20%, #99f6e4 65%, #86efac 100%);
	-webkit-background-clip: text; background-clip: text; color: transparent;
	-webkit-text-fill-color: transparent;
	filter: drop-shadow(0 6px 24px rgba(45, 212, 191, .22));
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ip-sub { color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ip-sub b { color: #f8fafc; background: rgba(2, 6, 23, .55); border-color: rgba(148, 163, 184, .22); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ip-sub span { color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ssh-ok { color: #4ade80; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ssh-bad { color: #f87171; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-pulse-dot { background: #4ade80; box-shadow: 0 0 0 0 rgba(74, 222, 128, .55); animation: lbxPing 2.4s ease-out infinite; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-actions { margin-top: 16px; gap: 10px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-copy {
	border: 1px solid rgba(148, 163, 184, .26);
	background: rgba(15, 23, 42, .55);
	color: #e2e8f0;
	-webkit-backdrop-filter: blur(8px); backdrop-filter: blur(8px);
	border-radius: 12px; min-height: 40px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-copy:hover { background: rgba(45, 212, 191, .12); border-color: rgba(45, 212, 191, .45); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-copy-ico { color: #5eead4; }
/* 删除当前子系统按钮（「打开终端」右侧，危险色） */
#lbx-root .lbx-copy.lbx-sub-del { color: #B91C1C; border-color: rgba(220, 38, 38, .32); background: #ffffff; }
#lbx-root .lbx-copy.lbx-sub-del:hover:not(:disabled) { background: #FEF2F2; border-color: rgba(220, 38, 38, .55); }
#lbx-root .lbx-copy.lbx-sub-del .lbx-copy-ico { color: #DC2626; }
#lbx-root .lbx-copy.lbx-sub-del:disabled { opacity: .55; cursor: not-allowed; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-copy.lbx-sub-del { color: #fca5a5; border-color: rgba(248, 113, 113, .38); background: rgba(248, 113, 113, .10); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-copy.lbx-sub-del:hover:not(:disabled) { background: rgba(248, 113, 113, .20); border-color: rgba(248, 113, 113, .55); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-copy.lbx-sub-del .lbx-copy-ico { color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-empty-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-empty-sub { color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-chips span { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .22); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero-strip { border-top: 1px solid rgba(148, 163, 184, .16); gap: 12px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-strip-cell { padding: 2px 0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-strip-cell span { color: var(--lbx-muted); font-size: 11.5px; letter-spacing: .6px; text-transform: uppercase; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-strip-cell b { color: #F8FAFC; font-size: 14.5px; font-variant-numeric: tabular-nums; }

/* ---- 过期提示 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-stale { background: rgba(251, 191, 36, .1); border-color: rgba(251, 191, 36, .3); color: #fcd34d; }

/* ---- 卡片 / Bento 仪表盘栅格 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-card {
	background: rgba(27, 35, 54, .62);
	-webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
	border: 1px solid rgba(148, 163, 184, .18);
	border-radius: 20px;
	box-shadow: 0 1px 0 rgba(255,255,255,.05) inset, 0 18px 40px -28px rgba(0,0,0,.7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles { gap: 14px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile {
	--tile-track: rgba(148, 163, 184, .18);
	background: rgba(27, 35, 54, .62);
	-webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
	border: 1px solid rgba(148, 163, 184, .16);
	border-radius: 20px; padding: 15px 16px 13px;
	box-shadow: 0 1px 0 rgba(255,255,255,.05) inset, 0 18px 40px -28px rgba(0,0,0,.7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-disk { --tile-accent: #2DD4BF; --tile-soft: rgba(45, 212, 191, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-mem { --tile-accent: #60A5FA; --tile-soft: rgba(96, 165, 250, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-cpu { --tile-accent: #34D399; --tile-soft: rgba(52, 211, 153, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-root { --tile-accent: #FB923C; --tile-soft: rgba(251, 146, 60, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile::before { display: none; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile::after {
	content: ''; position: absolute; inset: 0 0 auto 0; height: 1px; pointer-events: none;
	background: linear-gradient(90deg, transparent, rgba(94, 234, 212, .45), transparent);
	opacity: .8;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-disk::after { background: linear-gradient(90deg, rgba(45,212,191,.75), transparent 70%); opacity: 1; height: 2px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-mem::after { background: linear-gradient(90deg, rgba(96,165,250,.7), transparent 70%); opacity: 1; height: 2px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-cpu::after { background: linear-gradient(90deg, rgba(74,222,128,.7), transparent 70%); opacity: 1; height: 2px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tiles .lbx-tile-root::after { background: linear-gradient(90deg, rgba(251,146,60,.75), transparent 70%); opacity: 1; height: 2px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile:hover { border-color: rgba(45, 212, 191, .32); transform: translateY(-2px); box-shadow: 0 1px 0 rgba(255,255,255,.06) inset, 0 24px 46px -26px rgba(0, 0, 0, .85); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile-title { color: #e2e8f0; font-weight: 700; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile-big { color: #F8FAFC; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-weight: 700; letter-spacing: -.2px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile-big.lbx-small { font-family: inherit; font-weight: 800; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile-cap { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile-foot { border-top: 1px dashed rgba(148, 163, 184, .18); color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ringcenter b { color: #F8FAFC; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ringcenter small { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-cpu-num b { color: #F8FAFC; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-cpu-num small { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-cpu-meta span { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-cpu-meta b { color: #e2e8f0; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }

/* ---- 安装 / 切换系统 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os {
	background: rgba(27, 35, 54, .58);
	-webkit-backdrop-filter: blur(10px); backdrop-filter: blur(10px);
	border: 1.5px solid rgba(148, 163, 184, .16);
	border-radius: 18px; padding: 14px 15px 13px;
	color: #F8FAFC;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os:not(:disabled):hover { border-color: rgba(45, 212, 191, .45); background: rgba(27, 35, 54, .78); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os.lbx-active {
	border-color: #2dd4bf;
	background: linear-gradient(160deg, rgba(45, 212, 191, .14), rgba(34, 197, 94, .06) 55%, rgba(27, 35, 54, .6));
	box-shadow: 0 0 0 3px rgba(45, 212, 191, .16), 0 16px 36px -18px rgba(45, 212, 191, .45);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-name b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-name small { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-desc { color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-check { border-color: rgba(148, 163, 184, .35); color: transparent; background: rgba(2, 6, 23, .35); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os.lbx-active .lbx-os-check { background: var(--lbx-grad); border-color: transparent; color: #05201a; box-shadow: 0 4px 12px -4px rgba(45, 212, 191, .7); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-installed { color: #86efac; background: rgba(34, 197, 94, .14); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-tags i { background: rgba(148, 163, 184, .12); color: #cbd5e1; border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-foot { border-top: 1px dashed rgba(148, 163, 184, .18); color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os-arrow { color: #5eead4; }

html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver {
	background: rgba(27, 35, 54, .55);
	border: 1.5px solid rgba(148, 163, 184, .16);
	color: #F8FAFC; border-radius: 14px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver:not(:disabled):hover { border-color: rgba(45, 212, 191, .45); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver.lbx-active {
	border-color: #2dd4bf;
	background: linear-gradient(150deg, rgba(45, 212, 191, .16), rgba(27, 35, 54, .6));
	box-shadow: 0 0 0 3px rgba(45, 212, 191, .14);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver-main b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver-main small { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver-meta { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver-meta i { background: rgba(45, 212, 191, .14); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-ver-meta em { background: rgba(34, 197, 94, .14); color: #86efac; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sel-summary { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .18); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sel-summary .lbx-sum-sys { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-note { background: rgba(2, 6, 23, .35); border-color: rgba(148, 163, 184, .18); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-note.lbx-warn { background: rgba(251, 191, 36, .1); border-color: rgba(251, 191, 36, .3); color: #fcd34d; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-dock {
	background: rgba(15, 23, 42, .82);
	-webkit-backdrop-filter: blur(16px); backdrop-filter: blur(16px);
	border: 1px solid rgba(148, 163, 184, .22);
	box-shadow: 0 18px 40px -18px rgba(0, 0, 0, .8);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-dock-info b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-dock-info small { color: var(--lbx-muted); }

/* ---- 表单控件 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-input, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-select {
	background: rgba(2, 6, 23, .45); color: #F8FAFC;
	border: 1px solid rgba(148, 163, 184, .22); border-radius: 10px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-input::placeholder { color: #64748b; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-select option { background: #131c2e; color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-input:focus, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-select:focus { border-color: #2dd4bf; box-shadow: 0 0 0 3px rgba(45, 212, 191, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-disk-info { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .18); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-disk-info b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-disk-info .lbx-disk-warn { color: #fbbf24; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-eye { color: var(--lbx-muted); }

/* ---- 按钮 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn {
	border: 1px solid rgba(148, 163, 184, .24);
	background: rgba(148, 163, 184, .08);
	color: #F8FAFC;
	border-radius: 12px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn:hover:not(:disabled) { background: rgba(148, 163, 184, .16); border-color: rgba(148, 163, 184, .36); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-primary {
	border-color: transparent; color: #04211c; font-weight: 800;
	background: var(--lbx-grad);
	box-shadow: 0 10px 24px -10px rgba(45, 212, 191, .75), 0 1px 0 rgba(255,255,255,.35) inset;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-primary:hover:not(:disabled) { filter: brightness(1.08); background: var(--lbx-grad); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-ghost { background: transparent; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-ghost:hover:not(:disabled) { background: rgba(148, 163, 184, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-danger { border-color: transparent; color: #fff; background: linear-gradient(135deg, #ef4444, #f97316); box-shadow: 0 10px 24px -10px rgba(239, 68, 68, .65); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-danger-ghost { color: #fca5a5; border-color: rgba(248, 113, 113, .38); background: rgba(248, 113, 113, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-danger-ghost:hover:not(:disabled) { background: rgba(248, 113, 113, .22); }

/* ---- 安装进度 / 步骤 / 日志 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job {
	background: rgba(27, 35, 54, .72); color: #F8FAFC;
	border: 1px solid rgba(148, 163, 184, .2); border-radius: 18px;
	-webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-msg { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-pct b { color: #5eead4; font-family: "JetBrains Mono", ui-monospace, Menlo, monospace; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-pct small { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-spinner { border-color: rgba(45, 212, 191, .22); border-top-color: #2dd4bf; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-ok .lbx-job-title { color: #86efac; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-fail .lbx-job-title { color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-bar { background: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-bar i { background: var(--lbx-grad); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-bar i.lbx-fill-ok { background: linear-gradient(90deg, #22c55e, #4ade80); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-bar i.lbx-fill-fail { background: #f87171; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-step { background: rgba(148, 163, 184, .08); color: var(--lbx-muted); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-step i { background: #475569; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-step.lbx-step-active { color: #F8FAFC; background: rgba(45, 212, 191, .16); border-color: rgba(45, 212, 191, .55); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-step.lbx-step-active i { background: #2dd4bf; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-step.lbx-step-done { color: #86efac; background: rgba(34, 197, 94, .12); border-color: rgba(74, 222, 128, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-step.lbx-step-done i { background: #4ade80; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-job-actions .lbx-hint { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-log-jump { background: rgba(45, 212, 191, .12); border-color: rgba(45, 212, 191, .35); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term { background: rgba(2, 6, 23, .6); border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term-bar { background: rgba(15, 23, 42, .7); border-bottom-color: rgba(148, 163, 184, .16); color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term-bar i.r { background: #ff858b; } html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term-bar i.y { background: #fbbf24; } html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term-bar i.g { background: #4ade80; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term-log { color: #bfe0e6; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-term-log::-webkit-scrollbar-thumb { background: rgba(148, 163, 184, .3); }

/* ---- 底栏 / 高级设置 / 文件管理 / 服务 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-bottom-grid { gap: 14px; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-adv-sec { border-top-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-adv-title, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-svc-title { color: #e2e8f0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-adv-title .lbx-h2-bar { background: var(--lbx-grad); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-svc { background: rgba(2, 6, 23, .35); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-svc-name { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-svc-desc { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-svc-state { border-color: rgba(148, 163, 184, .24); color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-pill { background: rgba(148, 163, 184, .12); color: #cbd5e1; border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-item:hover { background: rgba(45, 212, 191, .08); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-ro { color: var(--lbx-muted); border-color: rgba(148, 163, 184, .24); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-editor { background: rgba(2, 6, 23, .5); border-color: rgba(148, 163, 184, .22); color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-editor-title { color: #e2e8f0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-meta { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-foot { color: var(--lbx-muted); border-top-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-foot-sep { color: rgba(148, 163, 184, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-updated { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-limit-row label { color: #cbd5e1; }

/* ---- 修正 code 默认浅灰背景 / 其他残留浅色 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root code, html.lbx-page[data-lbx-theme="dark"] #lbx-root kbd, html.lbx-page[data-lbx-theme="dark"] #lbx-root samp { background: transparent; color: inherit; padding: 0; border-radius: 0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-kv code.lbx-code { background: rgba(2, 6, 23, .45); border: 1px solid rgba(148, 163, 184, .16); border-radius: 7px; padding: 2px 8px; color: #e2e8f0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-kv > div { background: rgba(2, 6, 23, .32); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-backup-list, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-backup-row { border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-adv-sec { border-top-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-backup-row .lbx-input, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-backup-row .lbx-select { background: rgba(2, 6, 23, .45); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root hr { border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-svc-list { border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-list, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-bar { border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-fm-item { border-bottom-color: rgba(148, 163, 184, .1); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sum-sys, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-dock-sys { color: #F8FAFC; }

/* ---- 模态 / Toast / Tooltip ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-modal { background: rgba(2, 6, 23, .62); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-modal-card {
	background: rgba(20, 28, 44, .92);
	-webkit-backdrop-filter: blur(20px); backdrop-filter: blur(20px);
	color: #F8FAFC; border-color: rgba(148, 163, 184, .24);
	box-shadow: 0 40px 90px -30px rgba(0, 0, 0, .85), 0 1px 0 rgba(255,255,255,.06) inset;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-modal-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-modal-body { color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-modal-x { background: rgba(148, 163, 184, .14); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-modal-x:hover { background: rgba(148, 163, 184, .26); color: #fff; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-advmodal-body { background: rgba(2, 6, 23, .32); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-advmodal-nav { border-bottom-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-advnav-btn { background: rgba(148, 163, 184, .10); border-color: rgba(148, 163, 184, .2); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-advnav-btn:hover { color: #f8fafc; border-color: rgba(45, 212, 191, .45); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-advnav-btn.lbx-advnav-on { background: var(--lbx-grad); color: #ffffff; border-color: transparent; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-advmodal-body .lbx-card { box-shadow: var(--lbx-shadow); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-adv-sec { background: rgba(2, 6, 23, .35); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-toast {
	background: rgba(15, 23, 42, .92); color: #F8FAFC;
	border: 1px solid rgba(45, 212, 191, .35);
	-webkit-backdrop-filter: blur(12px); backdrop-filter: blur(12px);
	box-shadow: 0 18px 44px -14px rgba(0, 0, 0, .7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-toast-err { border-color: rgba(248, 113, 113, .6); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root [data-tip]::after { background: #0f172a; color: #e2e8f0; border: 1px solid rgba(148, 163, 184, .28); }

/* ---- 内嵌运行环境安装器：暗色化（作用域 .lbx-tab-rt） ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root { color-scheme: dark; color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-h1 { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-intro,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-hint,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-desc,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-size,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-ver,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-pdesc,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-ovtext,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-mode-tip { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-card {
	background: rgba(27, 35, 54, .62);
	-webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
	border: 1px solid rgba(148, 163, 184, .18);
	border-radius: 18px;
	box-shadow: 0 1px 0 rgba(255,255,255,.05) inset, 0 18px 40px -28px rgba(0,0,0,.7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-card-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn {
	background: rgba(148, 163, 184, .08); border-color: rgba(148, 163, 184, .24); color: #F8FAFC;
	border-radius: 10px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn:hover { background: rgba(148, 163, 184, .16); border-color: rgba(148, 163, 184, .36); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn:active { background: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn:disabled:hover { background: rgba(148, 163, 184, .08); border-color: rgba(148, 163, 184, .24); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn:focus-visible { outline: 2px solid #5eead4; border-color: #2dd4bf; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-danger { background: rgba(248, 113, 113, .12); border-color: rgba(248, 113, 113, .34); color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-danger:hover { background: rgba(248, 113, 113, .22); border-color: rgba(248, 113, 113, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-inst {
	background: var(--lbx-grad); border-color: transparent; color: #04211c; font-weight: 800;
	box-shadow: 0 8px 20px -10px rgba(45, 212, 191, .7);
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-inst:hover { filter: brightness(1.08); background: var(--lbx-grad); border-color: transparent; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-inst:active { filter: brightness(.95); background: var(--lbx-grad); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-inst:disabled { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .2); color: #64748b; box-shadow: none; opacity: 1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-btn-inst:disabled:hover { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-input,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-select {
	background-color: rgba(2, 6, 23, .5); border-color: rgba(148, 163, 184, .22); color: #F8FAFC;
	border-radius: 10px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-input::placeholder { color: #64748b; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-select option { background: #131c2e; color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-input:focus,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-select:focus { border-color: #2dd4bf; box-shadow: 0 0 0 3px rgba(45, 212, 191, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-select {
	background-image: url("data:image/svg+xml;charset=utf-8,%3Csvg xmlns=%22http://www.w3.org/2000/svg%22 viewBox=%220 0 16 16%22 fill=%22none%22 stroke=%22%2394a3b8%22 stroke-width=%221.6%22 stroke-linecap=%22round%22 stroke-linejoin=%22round%22%3E%3Cpath d=%22M4 6l4 4 4-4%22/%3E%3C/svg%3E");
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=checkbox],
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=radio] { border-color: rgba(148, 163, 184, .42); background-color: rgba(2, 6, 23, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=checkbox]:hover,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=radio]:hover { border-color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=checkbox]:checked,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=radio]:checked { background-color: #2dd4bf; border-color: #2dd4bf; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=checkbox]:checked { background-image: url("data:image/svg+xml;charset=utf-8,%3Csvg xmlns=%22http://www.w3.org/2000/svg%22 viewBox=%220 0 16 16%22 fill=%22none%22 stroke=%22%2304211c%22 stroke-width=%222.2%22 stroke-linecap=%22round%22 stroke-linejoin=%22round%22%3E%3Cpath d=%22M3.5 8.5l3 3 6-7%22/%3E%3C/svg%3E"); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root input[type=radio]:checked { background-image: radial-gradient(circle at center, #04211c 0 3.2px, transparent 3.6px); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-row { border-top-color: rgba(148, 163, 184, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-row:hover { background: rgba(45, 212, 191, .06); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-row-title b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-badge { background: rgba(148, 163, 184, .14); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-badge.re-ok { background: rgba(34, 197, 94, .16); color: #86efac; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-pbar { background: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-pbar>i { background: var(--lbx-grad); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-pbar.re-ok>i { background: linear-gradient(90deg, #22c55e, #4ade80); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-pbar.re-err>i { background: #f87171; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-pbar.re-stop>i { background: #64748b; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-ovpct { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-radio { color: #e2e8f0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-log {
	background: rgba(2, 6, 23, .6); border-color: rgba(148, 163, 184, .2); color: #cbeee8;
	border-radius: 12px;
}
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-foot { border-top-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-author { color: var(--lbx-muted); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-author a { color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-msg,
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab-rt #re-root .re-error { color: #fca5a5; }

/* ---- 网络模式 / 启动自启 ---- */
#lbx-root .lbx-net-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-top: 14px; }
#lbx-root .lbx-net-field { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: var(--lbx-muted); }
#lbx-root .lbx-net-acts { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; margin-top: 14px; }
#lbx-root .lbx-net-card .lbx-hint { margin: 0; }
#lbx-root .lbx-as-list { display: flex; flex-direction: column; gap: 8px; margin: 12px 0 14px; }
#lbx-root .lbx-as-empty { padding: 14px; border: 1px dashed var(--lbx-border); border-radius: 10px; color: var(--lbx-muted); font-size: 12.5px; }
#lbx-root .lbx-as-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 10px 12px; border: 1px solid var(--lbx-border); border-radius: 10px; background: var(--lbx-subtle); }
#lbx-root .lbx-as-main { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; min-width: 0; }
#lbx-root .lbx-as-main b { font-size: 13px; }
#lbx-root .lbx-as-main code { font-size: 11.5px; word-break: break-all; }
#lbx-root .lbx-as-meta { font-size: 11px; color: var(--lbx-muted); }
#lbx-root .lbx-as-row-acts { display: flex; gap: 6px; flex-shrink: 0; }
#lbx-root .lbx-as-form { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 10px; }
#lbx-root .lbx-as-field { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: var(--lbx-muted); }
#lbx-root .lbx-as-field-cmd { grid-column: 1 / -1; }
#lbx-root .lbx-as-field-keep { flex-direction: row; align-items: center; gap: 8px; color: var(--lbx-ink); font-size: 12.5px; }
#lbx-root .lbx-as-acts { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 12px; }

/* ---- 响应式补充 / 移动端 ---- */
@media (max-width: 720px) {
	html.lbx-page[data-lbx-theme="dark"] #lbx-root { padding: 12px 10px 30px; border-radius: 20px; }
	html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar { padding: 8px 8px 8px 10px; gap: 8px; }
	html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tabbar-name { font-size: 14px; }
	html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tab { padding: 7px 11px; font-size: 12.5px; }
	html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hero { padding: 18px 16px 16px; border-radius: 18px; }
	html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-card, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-tile, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-os { border-radius: 16px; }
}

/* ---- 安装弹窗：新建子系统 / 重装当前子系统 ---- */
#lbx-root .lbx-install-target { display: flex; align-items: flex-start; gap: 10px; padding: 10px 12px; margin-top: 8px; border: 1px solid var(--lbx-border); border-radius: 12px; background: var(--lbx-subtle); font-size: 12.5px; line-height: 1.5; cursor: pointer; transition: border-color .16s ease, background .16s ease, box-shadow .16s ease; }
#lbx-root .lbx-install-target:hover { border-color: rgba(24, 163, 186, .45); }
#lbx-root .lbx-install-target input { margin: 2px 0 0; width: 16px; height: 16px; accent-color: var(--lbx-accent); flex: 0 0 auto; cursor: pointer; }
#lbx-root .lbx-install-target-txt { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
#lbx-root .lbx-install-target-txt b { font-size: 13px; font-weight: 700; color: var(--lbx-ink); line-height: 1.45; word-break: break-word; }
#lbx-root .lbx-install-target-txt span { font-size: 12px; line-height: 1.55; color: var(--lbx-muted); }
#lbx-root .lbx-install-target:has(input:checked) { border-color: var(--lbx-accent); background: rgba(13, 148, 136, .08); box-shadow: 0 0 0 1px var(--lbx-accent) inset; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-target { background: rgba(148, 163, 184, .08); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-target:hover { border-color: rgba(45, 212, 191, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-target:has(input:checked) { border-color: var(--lbx-accent); background: rgba(45, 212, 191, .12); box-shadow: 0 0 0 1px var(--lbx-accent) inset; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-target-txt b { color: #f1f5f9; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-install-target-txt span { color: #94a3b8; }
/* ---- 子系统无刷新切换：即时反馈 + 交叉淡入 ---- */
#lbx-root.lbx-sub-switching .lbx-tabs-panel { opacity: .42; transform: translateY(-4px); filter: blur(1px); transition: opacity .18s ease, transform .18s ease, filter .18s ease; }
#lbx-root .lbx-subchip-pending { animation: lbxChipPulse 1s ease-in-out infinite; }
@keyframes lbxChipPulse {
	0%, 100% { box-shadow: 0 0 0 0 rgba(13, 148, 136, .48); }
	50% { box-shadow: 0 0 0 6px rgba(13, 148, 136, 0); }
}
#lbx-root.lbx-swap-pre { opacity: 0; transform: translateY(10px) scale(.994); }
#lbx-root.lbx-swap-in { animation: lbxSwapIn .34s cubic-bezier(.2, .75, .2, 1) both; }
@keyframes lbxSwapIn {
	from { opacity: 0; transform: translateY(10px) scale(.994); }
	to { opacity: 1; transform: none; }
}
.lbx-switch-veil {
	position: fixed; inset: 0; z-index: 9999;
	display: flex; align-items: center; justify-content: center;
	background: rgba(226, 232, 240, .42);
	-webkit-backdrop-filter: blur(3px); backdrop-filter: blur(3px);
	opacity: 0; transition: opacity .18s ease;
}
.lbx-switch-veil-on { opacity: 1; }
.lbx-switch-veil-box {
	display: flex; align-items: center; gap: 10px;
	padding: 10px 18px; border-radius: 999px;
	background: rgba(255, 255, 255, .95); border: 1px solid rgba(15, 23, 42, .08);
	box-shadow: 0 12px 40px -16px rgba(15, 23, 42, .45);
	color: #0F766E; font-size: 13px; font-weight: 700;
}
.lbx-switch-veil-spin { width: 15px; height: 15px; border-radius: 50%; border: 2px solid rgba(13, 148, 136, .2); border-top-color: #0D9488; animation: lbxVeilSpin .7s linear infinite; }
@keyframes lbxVeilSpin { to { transform: rotate(360deg); } }
html.lbx-page[data-lbx-theme="dark"] .lbx-switch-veil { background: rgba(2, 6, 23, .52); }
html.lbx-page[data-lbx-theme="dark"] .lbx-switch-veil-box { background: rgba(15, 23, 42, .95); border-color: rgba(148, 163, 184, .18); color: #5eead4; }
@media (max-width: 720px) {
	#lbx-root .lbx-modal.lbx-advmodal { padding: 8px; }
	#lbx-root .lbx-advmodal-card { width: 100%; max-height: calc(100vh - 16px); border-radius: 18px; }
	#lbx-root .lbx-advmodal-head { padding: 15px 14px 10px; }
	#lbx-root .lbx-advmodal-sub { font-size: 11px; }
	#lbx-root .lbx-advmodal-nav { padding: 0 14px 10px; gap: 6px; }
	#lbx-root .lbx-advmodal-body { padding: 12px 14px 18px; gap: 12px; }
	#lbx-root .lbx-advmodal-body .lbx-card { padding: 16px 14px; border-radius: 16px; }
	#lbx-root .lbx-advmodal-body > .lbx-bottom-grid { gap: 12px; }
}
/* ================= 沙箱（一次性隔离运行） ================= */
#lbx-root .lbx-sbx-hero {
	position: relative; display: flex; align-items: center; gap: 15px; flex-wrap: wrap;
	padding: 17px 20px 17px 24px; border-radius: 20px;
	background: var(--lbx-card); border: 1px solid var(--lbx-border); box-shadow: var(--lbx-shadow);
	overflow: hidden;
}
#lbx-root .lbx-sbx-hero::before { content: ''; position: absolute; inset: 0 auto 0 0; width: 5px; background: var(--lbx-grad); }
#lbx-root .lbx-sbx-hero-ico { flex: 0 0 auto; display: inline-flex; width: 44px; height: 44px; }
#lbx-root .lbx-sbx-hero-ico svg { width: 44px; height: 44px; display: block; border-radius: 13px; box-shadow: 0 8px 18px -10px rgba(13, 148, 136, .8); }
#lbx-root .lbx-sbx-hero-txt { flex: 1 1 260px; min-width: 0; }
#lbx-root .lbx-sbx-hero-title { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; font-size: 19px; font-weight: 800; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-sbx-hero-title small { font-size: 10.5px; font-weight: 700; letter-spacing: 1.4px; color: var(--lbx-muted); opacity: .8; }
#lbx-root .lbx-sbx-hero-sub { margin-top: 4px; font-size: 12.5px; line-height: 1.65; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-hero-chips { display: flex; flex-wrap: wrap; gap: 6px; margin-left: auto; }
#lbx-root .lbx-sbx-hero-chips span { font-size: 11.5px; font-weight: 700; padding: 4px 10px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-muted); white-space: nowrap; }
#lbx-root .lbx-sbx-card-title { font-size: 15.5px; font-weight: 800; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-sbx-card-sub { margin-top: 3px; font-size: 12.5px; line-height: 1.6; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-linkbtn { border: 0; background: transparent; color: var(--lbx-accent); font-size: 12.5px; font-weight: 700; cursor: pointer; padding: 6px 9px; border-radius: 9px; white-space: nowrap; transition: background .18s ease; }
#lbx-root .lbx-sbx-linkbtn:hover { background: rgba(13, 148, 136, .1); }
#lbx-root .lbx-sbx-src-tabs { display: inline-flex; gap: 4px; padding: 4px; margin-top: 14px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); flex-wrap: wrap; }
#lbx-root .lbx-sbx-src-tab { border: 0; background: transparent; color: var(--lbx-muted); font-size: 12.5px; font-weight: 700; padding: 7px 14px; border-radius: 9px; cursor: pointer; white-space: nowrap; transition: background .18s ease, color .18s ease, box-shadow .18s ease; }
#lbx-root .lbx-sbx-src-tab:hover { color: var(--lbx-ink); }
#lbx-root .lbx-sbx-src-tab.lbx-sbx-src-on { background: var(--lbx-card); color: var(--lbx-accent); box-shadow: 0 1px 2px rgba(15, 23, 42, .08), 0 4px 10px -6px rgba(15, 23, 42, .25); }
#lbx-root .lbx-sbx-pane { margin-top: 10px; }
#lbx-root .lbx-sbx-pane[hidden] { display: none !important; }
#lbx-root .lbx-sbx-code {
	display: block; width: 100%; min-height: 150px; resize: vertical; box-sizing: border-box;
	padding: 12px 14px; border-radius: 13px; border: 1.5px solid var(--lbx-border);
	background: #F7FAFC; color: #0F172A;
	font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
	font-size: 12.5px; line-height: 1.65; outline: none; tab-size: 2;
	transition: border-color .2s, box-shadow .2s;
}
#lbx-root .lbx-sbx-code:focus { border-color: var(--lbx-accent); box-shadow: 0 0 0 3px rgba(13, 148, 136, .14); background: var(--lbx-card); }
#lbx-root .lbx-sbx-code::placeholder { color: var(--lbx-muted); opacity: .7; }
#lbx-root .lbx-sbx-drop { position: relative; display: flex; align-items: center; gap: 14px; padding: 18px; border-radius: 14px; border: 1.5px dashed var(--lbx-border); background: var(--lbx-subtle); cursor: pointer; transition: border-color .18s ease, background .18s ease; }
#lbx-root .lbx-sbx-drop:hover { border-color: var(--lbx-accent); background: rgba(13, 148, 136, .06); }
#lbx-root .lbx-sbx-fileinput { position: absolute; width: 1px; height: 1px; opacity: 0; pointer-events: none; }
#lbx-root .lbx-sbx-drop-ico { width: 38px; height: 38px; flex: 0 0 auto; border-radius: 11px; background: rgba(13, 148, 136, .12); color: var(--lbx-accent); display: inline-flex; align-items: center; justify-content: center; font-size: 18px; font-weight: 800; }
#lbx-root .lbx-sbx-drop-txt { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
#lbx-root .lbx-sbx-drop-txt b { font-size: 13.5px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-sbx-drop-txt small { font-size: 12px; color: var(--lbx-muted); line-height: 1.5; }
#lbx-root .lbx-sbx-fileinfo { margin-top: 8px; display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 9px 12px; border-radius: 11px; background: rgba(13, 148, 136, .08); border: 1px solid rgba(13, 148, 136, .22); font-size: 12.5px; color: var(--lbx-ink); }
#lbx-root .lbx-sbx-fileinfo[hidden] { display: none !important; }
#lbx-root .lbx-sbx-fileinfo b { font-weight: 800; word-break: break-all; }
#lbx-root .lbx-sbx-fileinfo button { border: 0; background: transparent; color: var(--lbx-danger); font-size: 12px; font-weight: 700; cursor: pointer; padding: 3px 8px; border-radius: 8px; }
#lbx-root .lbx-sbx-fileinfo button:hover { background: var(--lbx-danger-bg); }
#lbx-root .lbx-sbx-hint { margin-top: 8px; font-size: 12px; line-height: 1.6; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-url { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; }
#lbx-root .lbx-sbx-label { margin: 16px 2px 8px; font-size: 12px; font-weight: 800; color: var(--lbx-muted); letter-spacing: .5px; }
#lbx-root .lbx-sbx-nets { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
#lbx-root .lbx-sbx-net {
	display: flex; flex-direction: column; align-items: flex-start; gap: 5px; text-align: left;
	padding: 12px 13px; border-radius: 14px; border: 1.5px solid var(--lbx-border);
	background: var(--lbx-card); color: var(--lbx-ink); cursor: pointer;
	transition: border-color .18s ease, background .18s ease, transform .14s var(--lbx-ease-out), box-shadow .18s ease;
}
#lbx-root .lbx-sbx-net:hover { border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-sbx-net:active { transform: scale(.985); }
#lbx-root .lbx-sbx-net.lbx-sbx-net-on { border-color: var(--lbx-accent); background: rgba(13, 148, 136, .07); box-shadow: 0 0 0 1px var(--lbx-accent) inset; }
#lbx-root .lbx-sbx-net-head { display: flex; align-items: center; gap: 7px; }
#lbx-root .lbx-sbx-net-head b { font-size: 13.5px; font-weight: 800; }
#lbx-root .lbx-sbx-radio { width: 15px; height: 15px; flex: 0 0 auto; border-radius: 50%; border: 2px solid var(--lbx-border); display: inline-flex; align-items: center; justify-content: center; transition: border-color .18s ease; }
#lbx-root .lbx-sbx-radio::after { content: ''; width: 7px; height: 7px; border-radius: 50%; background: var(--lbx-accent); transform: scale(0); transition: transform .16s var(--lbx-ease-out); }
#lbx-root .lbx-sbx-net.lbx-sbx-net-on .lbx-sbx-radio { border-color: var(--lbx-accent); }
#lbx-root .lbx-sbx-net.lbx-sbx-net-on .lbx-sbx-radio::after { transform: scale(1); }
#lbx-root .lbx-sbx-net-desc { font-size: 11.5px; line-height: 1.55; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-note { margin-top: 8px; padding: 8px 11px; border-radius: 10px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12px; line-height: 1.55; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; margin-top: 14px; }
#lbx-root .lbx-sbx-field { display: flex; flex-direction: column; gap: 5px; min-width: 0; }
#lbx-root .lbx-sbx-field label { font-size: 11.5px; font-weight: 800; color: var(--lbx-muted); letter-spacing: .3px; padding-left: 2px; }
#lbx-root .lbx-sbx-field .lbx-input { min-height: 38px; padding: 8px 11px; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 13px; font-weight: 700; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-sbx-field small { font-size: 10.5px; line-height: 1.4; color: var(--lbx-muted); opacity: .85; padding-left: 2px; }
#lbx-root .lbx-sbx-keep { display: flex; align-items: flex-start; gap: 10px; margin-top: 14px; padding: 11px 13px; border-radius: 13px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); cursor: pointer; }
#lbx-root .lbx-sbx-keep input { margin: 2px 0 0; width: 16px; height: 16px; accent-color: var(--lbx-accent); flex: 0 0 auto; cursor: pointer; }
#lbx-root .lbx-sbx-keep-txt { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
#lbx-root .lbx-sbx-keep-txt b { font-size: 13px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-sbx-keep-txt small { font-size: 11.5px; line-height: 1.55; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-dock { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; margin-top: 14px; padding-top: 14px; border-top: 1px dashed var(--lbx-border); }
#lbx-root .lbx-sbx-dock-info { display: flex; flex-direction: column; gap: 2px; min-width: 0; flex: 1 1 220px; }
#lbx-root .lbx-sbx-dock-info b { font-size: 13px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-sbx-dock-info small { font-size: 11.5px; line-height: 1.5; color: var(--lbx-muted); }
#lbx-root #lbx-sbx-run { flex: 0 0 auto; min-width: 148px; }
#lbx-root .lbx-sbx-count { display: inline-flex; align-items: center; justify-content: center; min-width: 22px; height: 20px; padding: 0 7px; margin-left: 4px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 11.5px; font-weight: 800; color: var(--lbx-muted); vertical-align: 1px; }
#lbx-root .lbx-sbx-listacts { display: flex; gap: 6px; align-items: center; }
#lbx-root .lbx-sbx-items { display: flex; flex-direction: column; gap: 8px; }
#lbx-root .lbx-sbx-item { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding: 11px 13px; border-radius: 14px; cursor: pointer; background: var(--lbx-card); border: 1.5px solid var(--lbx-border); transition: border-color .18s ease, background .18s ease, box-shadow .18s ease; }
#lbx-root .lbx-sbx-item:hover { border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-sbx-item:focus-visible { outline: 2px solid var(--lbx-accent); outline-offset: 2px; }
#lbx-root .lbx-sbx-item-on { border-color: var(--lbx-accent); background: rgba(13, 148, 136, .05); box-shadow: 0 0 0 1px var(--lbx-accent) inset; }
#lbx-root .lbx-sbx-item-main { flex: 1 1 320px; min-width: 0; display: flex; flex-direction: column; gap: 6px; }
#lbx-root .lbx-sbx-item-top { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-sbx-name { font-size: 14px; font-weight: 800; color: var(--lbx-ink); max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-sbx-idtxt { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; font-weight: 600; color: var(--lbx-muted); background: var(--lbx-subtle); border: 1px solid var(--lbx-border); border-radius: 6px; padding: 1px 6px; }
#lbx-root .lbx-sbx-time { font-size: 11.5px; color: var(--lbx-muted); font-variant-numeric: tabular-nums; margin-left: auto; }
#lbx-root .lbx-sbx-meta { display: flex; flex-wrap: wrap; gap: 5px 6px; font-size: 11.5px; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-mchip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); white-space: nowrap; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-sbx-mchip i { font-style: normal; opacity: .65; }
#lbx-root .lbx-sbx-item-acts { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; flex: 0 0 auto; }
#lbx-root .lbx-btn-keep { border-color: rgba(13, 148, 136, .35); background: rgba(13, 148, 136, .08); color: var(--lbx-accent); }
#lbx-root .lbx-btn-keep:hover:not(:disabled) { background: rgba(13, 148, 136, .16); border-color: var(--lbx-accent); }
#lbx-root .lbx-sbx-badge { display: inline-flex; align-items: center; gap: 5px; padding: 3px 9px; border-radius: 999px; font-size: 11px; font-weight: 800; letter-spacing: .2px; white-space: nowrap; border: 1px solid transparent; }
#lbx-root .lbx-sbx-badge-run { background: rgba(13, 148, 136, .12); color: #0F766E; border-color: rgba(13, 148, 136, .3); }
#lbx-root .lbx-sbx-badge-ok { background: var(--lbx-ok-bg); color: var(--lbx-ok); border-color: rgba(4, 120, 87, .22); }
#lbx-root .lbx-sbx-badge-warn { background: var(--lbx-warn-bg); color: var(--lbx-warn); border-color: rgba(146, 64, 14, .22); }
#lbx-root .lbx-sbx-badge-err { background: var(--lbx-danger-bg); color: var(--lbx-danger); border-color: rgba(220, 38, 38, .24); }
#lbx-root .lbx-sbx-badge-info { background: rgba(14, 165, 233, .12); color: #0369A1; border-color: rgba(14, 165, 233, .3); }
#lbx-root .lbx-sbx-badge-mute { background: var(--lbx-subtle); color: var(--lbx-muted); border-color: var(--lbx-border); }
#lbx-root .lbx-sbx-pulse { display: inline-block; width: 6px; height: 6px; border-radius: 50%; background: currentColor; animation: lbxSbxPulse 1.2s ease-in-out infinite; }
@keyframes lbxSbxPulse { 0%, 100% { opacity: 1; transform: scale(1); } 50% { opacity: .35; transform: scale(.72); } }
#lbx-root .lbx-sbx-empty { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 4px; text-align: center; padding: 22px 14px; border-radius: 14px; border: 1px dashed var(--lbx-border); background: var(--lbx-subtle); color: var(--lbx-muted); font-size: 12.5px; line-height: 1.6; }
#lbx-root .lbx-sbx-empty b { font-size: 13px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-sbx-empty small { font-size: 12px; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-empty-sm { padding: 13px 11px; font-size: 11.5px; align-items: flex-start; text-align: left; }
#lbx-root .lbx-sbx-empty[hidden] { display: none !important; }
#lbx-root .lbx-sbx-detail[hidden] { display: none !important; }
#lbx-root .lbx-sbx-detail-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-sbx-detail-title { font-size: 15px; font-weight: 800; color: var(--lbx-ink); word-break: break-all; }
#lbx-root .lbx-sbx-detail-acts { display: flex; gap: 6px; align-items: center; }
#lbx-root .lbx-sbx-err { margin-bottom: 12px; padding: 9px 12px; border-radius: 11px; background: var(--lbx-danger-bg); border: 1px solid rgba(220, 38, 38, .25); color: var(--lbx-danger); font-size: 12.5px; font-weight: 600; line-height: 1.55; word-break: break-word; }
#lbx-root .lbx-sbx-err[hidden] { display: none !important; }
#lbx-root .lbx-sbx-stats { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; }
#lbx-root .lbx-sbx-stat { display: flex; flex-direction: column; gap: 3px; padding: 9px 11px; border-radius: 11px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); min-width: 0; }
#lbx-root .lbx-sbx-stat small { font-size: 10.5px; font-weight: 700; color: var(--lbx-muted); letter-spacing: .3px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-sbx-stat b { font-size: 13px; font-weight: 800; color: var(--lbx-ink); font-variant-numeric: tabular-nums; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
#lbx-root .lbx-sbx-blk { margin-top: 14px; min-width: 0; }
#lbx-root .lbx-sbx-blk-head { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; margin-bottom: 7px; flex-wrap: wrap; }
#lbx-root .lbx-sbx-blk-head b { font-size: 13px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-sbx-blk-sub { font-size: 11.5px; color: var(--lbx-muted); }
#lbx-root .lbx-sbx-log {
	margin: 0; padding: 12px 14px; max-height: 300px; overflow: auto; min-height: 64px; box-sizing: border-box;
	border-radius: 13px; border: 1px solid #DCE4EC; background: #F7FAFC; color: #1E293B;
	font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
	font-size: 12px; line-height: 1.65; white-space: pre-wrap; word-break: break-word; tab-size: 2;
}
#lbx-root .lbx-sbx-two { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
#lbx-root .lbx-sbx-conns { display: flex; flex-wrap: wrap; gap: 5px; }
#lbx-root .lbx-sbx-conn { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; font-weight: 600; padding: 3px 8px; border-radius: 8px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-ink); white-space: nowrap; }
#lbx-root .lbx-sbx-conns .lbx-sbx-empty { flex: 1 1 100%; }
#lbx-root .lbx-sbx-files { display: flex; flex-direction: column; gap: 8px; }
#lbx-root .lbx-sbx-fgrp { padding: 9px 11px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-sbx-fhead { display: flex; align-items: center; gap: 6px; font-size: 11.5px; font-weight: 800; color: var(--lbx-ink); margin-bottom: 5px; }
#lbx-root .lbx-sbx-fdot { display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; border-radius: 5px; font-size: 11px; font-weight: 800; font-style: normal; color: #fff; background: #0D9488; }
#lbx-root .lbx-sbx-fdot-mod { background: #D97706; }
#lbx-root .lbx-sbx-fdot-del { background: #DC2626; }
#lbx-root .lbx-sbx-flist { display: flex; flex-wrap: wrap; gap: 4px; }
#lbx-root .lbx-sbx-flist code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; padding: 1px 6px; border-radius: 6px; background: var(--lbx-card); border: 1px solid var(--lbx-border); color: var(--lbx-ink); word-break: break-all; }

/* ---- 沙箱深色 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-hero { background: linear-gradient(160deg, rgba(27, 35, 54, .82), rgba(15, 23, 42, .72)); border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-hero-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-hero-title small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-hero-sub { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-hero-chips span { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .2); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-card-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-card-sub { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-linkbtn { color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-linkbtn:hover { background: rgba(45, 212, 191, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-src-tabs { background: rgba(2, 6, 23, .5); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-src-tab { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-src-tab:hover { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-src-tab.lbx-sbx-src-on { background: rgba(45, 212, 191, .14); color: #5eead4; box-shadow: inset 0 0 0 1px rgba(45, 212, 191, .35); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-code { background: rgba(2, 6, 23, .55); border-color: rgba(148, 163, 184, .22); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-code:focus { border-color: #2dd4bf; box-shadow: 0 0 0 3px rgba(45, 212, 191, .16); background: rgba(2, 6, 23, .7); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-code::placeholder { color: #64748B; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-drop { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .26); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-drop:hover { border-color: #2dd4bf; background: rgba(45, 212, 191, .08); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-drop-ico { background: rgba(45, 212, 191, .14); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-drop-txt b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-drop-txt small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-hint { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-fileinfo { background: rgba(45, 212, 191, .1); border-color: rgba(45, 212, 191, .3); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-fileinfo button { color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-label { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-net { background: rgba(15, 23, 42, .5); border-color: rgba(148, 163, 184, .2); color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-net:hover { border-color: rgba(45, 212, 191, .55); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-net.lbx-sbx-net-on { border-color: #2dd4bf; background: rgba(45, 212, 191, .12); box-shadow: 0 0 0 1px #2dd4bf inset; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-radio { border-color: rgba(148, 163, 184, .42); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-radio::after { background: #2dd4bf; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-net-desc { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-note { background: rgba(2, 6, 23, .38); border-color: rgba(148, 163, 184, .14); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-field label { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-field .lbx-input { background: rgba(2, 6, 23, .45); border-color: rgba(148, 163, 184, .22); color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-field small { color: #64748B; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-keep { background: rgba(2, 6, 23, .38); border-color: rgba(148, 163, 184, .14); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-keep-txt b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-keep-txt small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-dock { border-top-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-dock-info b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-dock-info small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-count { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .2); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-item { background: rgba(15, 23, 42, .45); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-item:hover { border-color: rgba(45, 212, 191, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-item-on { border-color: #2dd4bf; background: rgba(45, 212, 191, .08); box-shadow: 0 0 0 1px #2dd4bf inset; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-name { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-idtxt { background: rgba(2, 6, 23, .55); border-color: rgba(148, 163, 184, .2); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-time { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-mchip { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .16); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-keep { border-color: rgba(45, 212, 191, .35); background: rgba(45, 212, 191, .1); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-keep:hover:not(:disabled) { background: rgba(45, 212, 191, .2); border-color: #2dd4bf; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-badge-run { background: rgba(45, 212, 191, .12); color: #5eead4; border-color: rgba(45, 212, 191, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-badge-ok { background: rgba(34, 197, 94, .16); color: #86efac; border-color: rgba(74, 222, 128, .38); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-badge-warn { background: rgba(251, 191, 36, .14); color: #fcd34d; border-color: rgba(251, 191, 36, .36); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-badge-err { background: rgba(248, 113, 113, .14); color: #fca5a5; border-color: rgba(248, 113, 113, .36); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-badge-info { background: rgba(56, 189, 248, .14); color: #7dd3fc; border-color: rgba(56, 189, 248, .34); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-badge-mute { background: rgba(148, 163, 184, .1); color: #94A3B8; border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-empty { background: rgba(2, 6, 23, .34); border-color: rgba(148, 163, 184, .2); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-empty b { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-empty small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-detail-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-err { background: rgba(248, 113, 113, .12); border-color: rgba(248, 113, 113, .3); color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-stat { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .14); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-stat small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-stat b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-blk-head b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-blk-sub { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-log { background: rgba(2, 6, 23, .62); border-color: rgba(148, 163, 184, .2); color: #dbeafe; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-conn { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .18); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-fgrp { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .14); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-fhead { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-sbx-flist code { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .18); color: #E2E8F0; }
@media (max-width: 860px) {
	#lbx-root .lbx-sbx-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
	#lbx-root .lbx-sbx-stats { grid-template-columns: repeat(2, minmax(0, 1fr)); }
	#lbx-root .lbx-sbx-two { grid-template-columns: 1fr; gap: 0; }
}
@media (max-width: 720px) {
	#lbx-root .lbx-sbx-nets { grid-template-columns: 1fr; }
	#lbx-root .lbx-sbx-hero { padding: 14px 14px 13px 18px; gap: 11px; border-radius: 16px; }
	#lbx-root .lbx-sbx-hero-chips { margin-left: 0; }
	#lbx-root .lbx-sbx-item { padding: 10px 11px; }
	#lbx-root .lbx-sbx-item-acts { width: 100%; justify-content: flex-end; }
	#lbx-root .lbx-sbx-time { margin-left: 0; }
	#lbx-root .lbx-sbx-log { max-height: 240px; }
	#lbx-root .lbx-tab { padding: 7px 6px; font-size: 12px; }
}
/* ================= 存储（数据卷与容量清理） ================= */
#lbx-root .lbx-st-hero {
	position: relative; display: flex; align-items: center; gap: 15px; flex-wrap: wrap;
	padding: 17px 20px 17px 24px; border-radius: 20px;
	background: var(--lbx-card); border: 1px solid var(--lbx-border); box-shadow: var(--lbx-shadow);
	overflow: hidden;
}
#lbx-root .lbx-st-hero::before { content: ''; position: absolute; inset: 0 auto 0 0; width: 5px; background: var(--lbx-grad); }
#lbx-root .lbx-st-hero-ico { flex: 0 0 auto; display: inline-flex; width: 44px; height: 44px; }
#lbx-root .lbx-st-hero-ico svg { width: 44px; height: 44px; display: block; border-radius: 13px; box-shadow: 0 8px 18px -10px rgba(13, 148, 136, .8); }
#lbx-root .lbx-st-hero-txt { flex: 1 1 260px; min-width: 0; }
#lbx-root .lbx-st-hero-title { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; font-size: 19px; font-weight: 800; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-st-hero-title small { font-size: 10.5px; font-weight: 700; letter-spacing: 1.4px; color: var(--lbx-muted); opacity: .8; }
#lbx-root .lbx-st-hero-sub { margin-top: 4px; font-size: 12.5px; line-height: 1.65; color: var(--lbx-muted); }
#lbx-root .lbx-st-hero-chips { display: flex; flex-wrap: wrap; gap: 6px; margin-left: auto; }
#lbx-root .lbx-st-hero-chips span { font-size: 11.5px; font-weight: 700; padding: 4px 10px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-muted); white-space: nowrap; }
#lbx-root .lbx-st-card-title { font-size: 15.5px; font-weight: 800; color: var(--lbx-ink); letter-spacing: .2px; }
#lbx-root .lbx-st-card-sub { margin-top: 3px; font-size: 12.5px; line-height: 1.6; color: var(--lbx-muted); }
#lbx-root .lbx-st-acts { display: flex; align-items: center; gap: 6px; }
#lbx-root .lbx-st-count { display: inline-flex; align-items: center; justify-content: center; min-width: 22px; height: 20px; padding: 0 7px; margin-left: 4px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 11.5px; font-weight: 800; color: var(--lbx-muted); vertical-align: 1px; }
#lbx-root .lbx-st-loading { padding: 18px 12px; text-align: center; font-size: 12.5px; color: var(--lbx-muted); }
#lbx-root .lbx-st-hint { margin: 4px 0 10px; font-size: 11.5px; line-height: 1.6; color: var(--lbx-muted); }
#lbx-root .lbx-st-muted { color: var(--lbx-muted); }

/* 容量概览 */
#lbx-root .lbx-st-capbox { margin-top: 12px; }
#lbx-root .lbx-st-fs { padding: 13px 14px; border-radius: 14px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-st-fs-head { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
#lbx-root .lbx-st-fs-main { font-size: 12.5px; color: var(--lbx-muted); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-st-fs-main b { font-size: 15px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-st-fs-pct { font-size: 14px; font-weight: 800; color: var(--lbx-accent); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-st-bar { position: relative; height: 9px; margin-top: 8px; border-radius: 999px; background: rgba(15, 23, 42, .08); overflow: hidden; }
#lbx-root .lbx-st-bar-fill { display: block; height: 100%; border-radius: 999px; background: linear-gradient(90deg, #0D9488, #14B8A6 60%, #22C55E); transition: width .4s var(--lbx-ease-out); }
#lbx-root .lbx-st-bar-fill.lbx-st-bar-warn { background: linear-gradient(90deg, #D97706, #F59E0B); }
#lbx-root .lbx-st-bar-fill.lbx-st-bar-err { background: linear-gradient(90deg, #B91C1C, #EF4444); }
#lbx-root .lbx-st-fs-meta { display: flex; flex-wrap: wrap; gap: 5px 14px; margin-top: 9px; font-size: 11.5px; color: var(--lbx-muted); }
#lbx-root .lbx-st-fs-meta b { color: var(--lbx-ink); font-weight: 800; }
#lbx-root .lbx-st-fs-meta code, #lbx-root .lbx-st-mini-code { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; font-weight: 600; padding: 1px 6px; border-radius: 6px; background: var(--lbx-card); border: 1px solid var(--lbx-border); color: var(--lbx-ink); word-break: break-all; }

#lbx-root .lbx-st-tbl { margin-top: 12px; border: 1px solid var(--lbx-border); border-radius: 14px; overflow-x: auto; background: var(--lbx-card); }
#lbx-root .lbx-st-tr { display: grid; grid-template-columns: minmax(130px, 1.35fr) 80px 90px 128px 88px minmax(130px, 1.45fr); align-items: center; gap: 10px; min-width: 690px; padding: 9px 13px; border-top: 1px solid var(--lbx-border); font-size: 12.5px; color: var(--lbx-ink); }
#lbx-root .lbx-st-tr.lbx-st-th { border-top: 0; background: var(--lbx-subtle); font-size: 11px; font-weight: 800; color: var(--lbx-muted); letter-spacing: .3px; }
#lbx-root .lbx-st-c-name { display: flex; flex-direction: column; gap: 1px; min-width: 0; }
#lbx-root .lbx-st-c-name b { font-size: 13px; font-weight: 800; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-st-c-name small { font-size: 11px; color: var(--lbx-muted); font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-st-c-state { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: var(--lbx-muted); white-space: nowrap; }
#lbx-root .lbx-st-dot { width: 7px; height: 7px; border-radius: 50%; background: #94A3B8; flex: 0 0 auto; }
#lbx-root .lbx-st-dot-on { background: #10B981; box-shadow: 0 0 0 3px rgba(16, 185, 129, .16); }
#lbx-root .lbx-st-num { font-variant-numeric: tabular-nums; font-size: 12px; font-weight: 600; color: var(--lbx-ink); white-space: nowrap; }
#lbx-root .lbx-st-c-vols { display: flex; flex-wrap: wrap; gap: 4px; min-width: 0; }
#lbx-root .lbx-st-mini-code { font-size: 10.5px; padding: 1px 5px; }

/* 数据卷列表 */
#lbx-root .lbx-st-vols { display: flex; flex-direction: column; gap: 9px; margin-top: 12px; }
#lbx-root .lbx-st-vol { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding: 12px 13px; border-radius: 15px; background: var(--lbx-card); border: 1.5px solid var(--lbx-border); transition: border-color .18s ease, box-shadow .18s ease; }
#lbx-root .lbx-st-vol:hover { border-color: rgba(13, 148, 136, .4); }
#lbx-root .lbx-st-vol-off { opacity: .72; }
#lbx-root .lbx-st-vol-main { flex: 1 1 320px; min-width: 0; display: flex; flex-direction: column; gap: 6px; }
#lbx-root .lbx-st-vol-top { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-st-vol-name { font-size: 14px; font-weight: 800; color: var(--lbx-ink); max-width: 260px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-st-vol-id { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; font-weight: 600; color: var(--lbx-muted); background: var(--lbx-subtle); border: 1px solid var(--lbx-border); border-radius: 6px; padding: 1px 6px; }
#lbx-root .lbx-st-badge { display: inline-flex; align-items: center; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 800; letter-spacing: .2px; white-space: nowrap; border: 1px solid transparent; }
#lbx-root .lbx-st-badge-rw { background: rgba(13, 148, 136, .12); color: #0F766E; border-color: rgba(13, 148, 136, .3); }
#lbx-root .lbx-st-badge-ro { background: rgba(14, 165, 233, .12); color: #0369A1; border-color: rgba(14, 165, 233, .3); }
#lbx-root .lbx-st-badge-off { background: var(--lbx-subtle); color: var(--lbx-muted); border-color: var(--lbx-border); }
#lbx-root .lbx-st-badge-err { background: var(--lbx-danger-bg); color: var(--lbx-danger); border-color: rgba(220, 38, 38, .24); }
#lbx-root .lbx-st-vol-path { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-st-vol-path code { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; font-weight: 600; padding: 2px 7px; border-radius: 7px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-ink); word-break: break-all; }
#lbx-root .lbx-st-vol-path .lbx-st-path-dst { color: var(--lbx-accent); border-color: rgba(13, 148, 136, .3); background: rgba(13, 148, 136, .06); }
#lbx-root .lbx-st-arrow { color: var(--lbx-muted); font-weight: 800; font-size: 13px; }
#lbx-root .lbx-st-vol-meta { display: flex; flex-wrap: wrap; gap: 4px 14px; font-size: 11.5px; color: var(--lbx-muted); }
#lbx-root .lbx-st-vol-meta b { color: var(--lbx-ink); font-weight: 700; }
#lbx-root .lbx-st-vol-acts { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; flex: 0 0 auto; }
#lbx-root .lbx-btn-danger-ghost { border-color: rgba(220, 38, 38, .28); color: var(--lbx-danger); }
#lbx-root .lbx-btn-danger-ghost:hover:not(:disabled) { background: var(--lbx-danger-bg); border-color: rgba(220, 38, 38, .45); }

#lbx-root .lbx-st-empty { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 4px; text-align: center; padding: 22px 14px; border-radius: 14px; border: 1px dashed var(--lbx-border); background: var(--lbx-subtle); color: var(--lbx-muted); font-size: 12.5px; line-height: 1.65; }
#lbx-root .lbx-st-empty b { font-size: 13px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-st-empty-sm { padding: 12px 11px; font-size: 11.5px; align-items: flex-start; text-align: left; }

/* 容量清理 */
#lbx-root .lbx-st-blk { padding-top: 14px; margin-top: 14px; border-top: 1px dashed var(--lbx-border); }
#lbx-root .lbx-st-blk:first-child { padding-top: 0; margin-top: 10px; border-top: 0; }
#lbx-root .lbx-st-blk-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; margin-bottom: 8px; }
#lbx-root .lbx-st-blk-head b { font-size: 13.5px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-st-blk-sub { font-size: 11.5px; color: var(--lbx-muted); font-weight: 600; }
#lbx-root .lbx-st-clean-ctl { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; margin-bottom: 9px; }
#lbx-root .lbx-st-mini { min-height: 34px; height: 34px; padding: 4px 9px; font-size: 12px; border-radius: 10px; }
#lbx-root select.lbx-st-mini { width: auto; max-width: 100%; padding-right: 24px; }
#lbx-root .lbx-st-days { width: 68px; text-align: center; font-variant-numeric: tabular-nums; font-weight: 700; }
#lbx-root .lbx-st-ctl-sep { font-size: 11.5px; color: var(--lbx-muted); padding: 0 2px; }
#lbx-root .lbx-st-dayswrap { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--lbx-muted); white-space: nowrap; }
#lbx-root .lbx-st-bklist { max-height: 190px; overflow: auto; border-radius: 12px; border: 1px solid var(--lbx-border); background: var(--lbx-card); }
#lbx-root .lbx-st-bklist .lbx-st-empty { border: 0; border-radius: 12px; }
#lbx-root .lbx-st-bkrow { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 7px 11px; border-top: 1px solid var(--lbx-border); font-size: 11.5px; }
#lbx-root .lbx-st-bkrow:first-child { border-top: 0; }
#lbx-root .lbx-st-bkname { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-weight: 600; color: var(--lbx-ink); word-break: break-all; }
#lbx-root .lbx-st-bkmeta { color: var(--lbx-muted); white-space: nowrap; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-st-bkmore { padding: 6px 11px; font-size: 11px; }
#lbx-root .lbx-st-cacherows { display: flex; flex-direction: column; gap: 7px; }
#lbx-root .lbx-st-clean-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 9px 11px; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); }
#lbx-root .lbx-st-clean-info { flex: 1 1 220px; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
#lbx-root .lbx-st-clean-info b { font-size: 12.5px; font-weight: 800; color: var(--lbx-ink); }
#lbx-root .lbx-st-clean-info small { font-size: 11px; line-height: 1.5; color: var(--lbx-muted); word-break: break-word; }
#lbx-root .lbx-st-clean-size { font-size: 12px; font-weight: 800; color: var(--lbx-ink); font-variant-numeric: tabular-nums; white-space: nowrap; margin-left: auto; }

/* 新建 / 编辑数据卷弹窗表单 */
#lbx-root .lbx-st-form { display: flex; flex-direction: column; gap: 12px; }
#lbx-root .lbx-st-field { display: flex; flex-direction: column; gap: 5px; min-width: 0; }
#lbx-root .lbx-st-field > label { font-size: 12px; font-weight: 800; color: var(--lbx-muted); letter-spacing: .3px; }
#lbx-root .lbx-st-field .lbx-input, #lbx-root .lbx-st-field .lbx-select { width: 100%; box-sizing: border-box; min-height: 38px; }
#lbx-root .lbx-st-field small { font-size: 11px; line-height: 1.55; color: var(--lbx-muted); overflow-wrap: anywhere; word-break: break-word; }
#lbx-root .lbx-st-mono { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; }
#lbx-root .lbx-st-subpick { display: flex; flex-wrap: wrap; gap: 6px 8px; }
#lbx-root .lbx-st-subpick-off { opacity: .45; }
#lbx-root .lbx-st-check { display: inline-flex; align-items: center; gap: 6px; padding: 6px 9px; border-radius: 9px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12px; color: var(--lbx-ink); cursor: pointer; user-select: none; }
#lbx-root .lbx-st-check input { margin: 0; width: 15px; height: 15px; accent-color: var(--lbx-accent); cursor: pointer; }
#lbx-root .lbx-st-check-all { font-weight: 700; }

/* ---- 存储深色 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-hero { background: linear-gradient(160deg, rgba(27, 35, 54, .82), rgba(15, 23, 42, .72)); border-color: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-hero-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-hero-title small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-hero-sub { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-hero-chips span { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .2); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-card-title { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-card-sub { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-count { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .2); color: #cbd5e1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-loading { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-hint, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-muted { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs { background: rgba(2, 6, 23, .38); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs-main { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs-main b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs-pct { color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-bar { background: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs-meta { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs-meta b { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-fs-meta code, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-mini-code { background: rgba(148, 163, 184, .12); border-color: rgba(148, 163, 184, .2); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-tbl { background: rgba(15, 23, 42, .5); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-tr { border-top-color: rgba(148, 163, 184, .14); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-tr.lbx-st-th { background: rgba(148, 163, 184, .08); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-c-name b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-c-name small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-c-state { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-num { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol { background: rgba(15, 23, 42, .45); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol:hover { border-color: rgba(45, 212, 191, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol-name { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol-id { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .18); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-badge-rw { background: rgba(45, 212, 191, .12); color: #5eead4; border-color: rgba(45, 212, 191, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-badge-ro { background: rgba(56, 189, 248, .12); color: #7dd3fc; border-color: rgba(56, 189, 248, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-badge-off { background: rgba(148, 163, 184, .1); color: #94A3B8; border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-badge-err { background: rgba(220, 38, 38, .14); color: #fca5a5; border-color: rgba(220, 38, 38, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol-path code { background: rgba(2, 6, 23, .5); border-color: rgba(148, 163, 184, .2); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol-path .lbx-st-path-dst { color: #5eead4; border-color: rgba(45, 212, 191, .3); background: rgba(45, 212, 191, .1); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol-meta { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-vol-meta b { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-danger-ghost { color: #fca5a5; border-color: rgba(248, 113, 113, .32); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-btn-danger-ghost:hover:not(:disabled) { background: rgba(220, 38, 38, .16); border-color: rgba(248, 113, 113, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-empty { background: rgba(2, 6, 23, .38); border-color: rgba(148, 163, 184, .2); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-empty b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-blk { border-top-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-blk-head b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-blk-sub { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-bklist { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-bkrow { border-top-color: rgba(148, 163, 184, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-bkname { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-bkmeta { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-clean-row { background: rgba(2, 6, 23, .38); border-color: rgba(148, 163, 184, .14); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-clean-info b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-clean-info small { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-clean-size { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-field > label { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-field small { color: #7c8ba1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-st-check { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .18); color: #E2E8F0; }
@media (max-width: 720px) {
	#lbx-root .lbx-st-hero { padding: 14px 14px 13px 18px; gap: 11px; border-radius: 16px; }
	#lbx-root .lbx-st-hero-chips { margin-left: 0; }
	#lbx-root .lbx-st-vol { padding: 10px 11px; }
	#lbx-root .lbx-st-vol-acts { width: 100%; justify-content: flex-end; }
	#lbx-root .lbx-st-clean-row { align-items: flex-start; }
	#lbx-root .lbx-st-ctl-sep { display: none; }
	#lbx-root .lbx-tab { padding: 7px 0; font-size: 10.5px; }
}

/* ================= 定时任务（周期调度 / 自动备份 / 清理） ================= */
@keyframes lbxJbPulse { 0%, 100% { opacity: 1; } 50% { opacity: .35; } }
#lbx-root .lbx-jb-list { display: flex; flex-direction: column; gap: 9px; margin-top: 12px; }
#lbx-root .lbx-jb-warn { margin-top: 10px; padding: 9px 12px; border-radius: 12px; background: rgba(245, 158, 11, .12); border: 1px solid rgba(245, 158, 11, .35); color: #92400E; font-size: 12px; line-height: 1.6; overflow-wrap: anywhere; }
#lbx-root .lbx-jb-item { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding: 12px 13px; border-radius: 15px; background: var(--lbx-card); border: 1.5px solid var(--lbx-border); transition: border-color .18s ease, box-shadow .18s ease; }
#lbx-root .lbx-jb-item:hover { border-color: rgba(13, 148, 136, .4); }
#lbx-root .lbx-jb-off { opacity: .74; }
#lbx-root .lbx-jb-run { border-color: rgba(245, 158, 11, .5); }
#lbx-root .lbx-jb-main { flex: 1 1 360px; min-width: 0; display: flex; flex-direction: column; gap: 7px; }
#lbx-root .lbx-jb-top { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-jb-name { font-size: 14px; font-weight: 800; color: var(--lbx-ink); overflow-wrap: anywhere; min-width: 0; }
#lbx-root .lbx-jb-id { font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11px; font-weight: 600; color: var(--lbx-muted); background: var(--lbx-subtle); border: 1px solid var(--lbx-border); border-radius: 6px; padding: 1px 6px; white-space: nowrap; }
#lbx-root .lbx-jb-next { margin-left: auto; font-size: 11.5px; font-weight: 700; color: var(--lbx-muted); white-space: nowrap; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-jb-badge { display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 800; letter-spacing: .2px; white-space: nowrap; border: 1px solid transparent; }
#lbx-root .lbx-jb-badge-on { background: rgba(13, 148, 136, .12); color: #0F766E; border-color: rgba(13, 148, 136, .3); }
#lbx-root .lbx-jb-badge-off { background: var(--lbx-subtle); color: var(--lbx-muted); border-color: var(--lbx-border); }
#lbx-root .lbx-jb-badge-run { background: rgba(245, 158, 11, .14); color: #B45309; border-color: rgba(245, 158, 11, .4); }
#lbx-root .lbx-jb-pulse { display: inline-block; width: 6px; height: 6px; border-radius: 50%; background: #D97706; animation: lbxJbPulse 1s ease-in-out infinite; }
#lbx-root .lbx-jb-lines { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
#lbx-root .lbx-jb-line { display: flex; align-items: baseline; gap: 7px; font-size: 12px; line-height: 1.55; color: var(--lbx-ink); min-width: 0; }
#lbx-root .lbx-jb-line > i { flex: 0 0 auto; font-style: normal; font-size: 10.5px; font-weight: 800; color: var(--lbx-muted); background: var(--lbx-subtle); border: 1px solid var(--lbx-border); border-radius: 5px; padding: 0 5px; letter-spacing: .3px; white-space: nowrap; }
#lbx-root .lbx-jb-line > span { min-width: 0; overflow-wrap: anywhere; }
#lbx-root .lbx-jb-line-last { flex-wrap: wrap; }
#lbx-root .lbx-jb-res { font-size: 11px; font-weight: 800; padding: 1px 7px; border-radius: 999px; }
#lbx-root .lbx-jb-res-ok { background: rgba(16, 185, 129, .14); color: #047857; border: 1px solid rgba(16, 185, 129, .3); }
#lbx-root .lbx-jb-res-err { background: var(--lbx-danger-bg); color: var(--lbx-danger); border: 1px solid rgba(220, 38, 38, .25); }
#lbx-root .lbx-jb-time { font-size: 11.5px; color: var(--lbx-muted); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-jb-lastmsg { flex: 1 1 100%; font-size: 11.5px; color: var(--lbx-muted); line-height: 1.55; overflow-wrap: anywhere; padding-left: 2px; }
#lbx-root .lbx-jb-muted { color: var(--lbx-muted); font-size: 12px; }
#lbx-root .lbx-jb-acts { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; flex: 0 0 auto; }

#lbx-root .lbx-jb-tip { margin-top: 8px; font-size: 12px; line-height: 1.65; color: var(--lbx-muted); overflow-wrap: anywhere; }
#lbx-root .lbx-jb-tip b { color: var(--lbx-ink); margin-right: 6px; font-weight: 800; }

/* 新建 / 编辑任务弹窗 */
#lbx-root .lbx-jb-srow { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-top: 2px; }
#lbx-root .lbx-jb-iw { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; font-weight: 700; color: var(--lbx-muted); white-space: nowrap; }
#lbx-root .lbx-st-field .lbx-input.lbx-jb-num, #lbx-root .lbx-st-field select.lbx-jb-num { width: auto; min-width: 70px; max-width: 100%; }
#lbx-root .lbx-st-field input.lbx-jb-num { width: 86px; text-align: center; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-jb-snote { font-size: 11px; line-height: 1.55; color: var(--lbx-muted); overflow-wrap: anywhere; }
#lbx-root .lbx-jb-prow[hidden], #lbx-root .lbx-jb-iw[hidden], #lbx-root .lbx-jb-warn[hidden] { display: none !important; }
#lbx-root .lbx-st-field textarea.lbx-jb-cmd { min-height: 68px; padding: 8px 10px; resize: vertical; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; line-height: 1.5; }
#lbx-root .lbx-jb-logmeta { font-size: 11.5px; line-height: 1.55; color: var(--lbx-muted); margin-bottom: 8px; overflow-wrap: anywhere; }
#lbx-root .lbx-jb-log { margin: 0; padding: 12px; max-height: 340px; overflow: auto; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-ink); font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; }

/* ---- 定时任务深色 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-item { background: rgba(15, 23, 42, .45); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-item:hover { border-color: rgba(45, 212, 191, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-run { border-color: rgba(251, 191, 36, .5); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-name { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-id { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .18); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-next, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-muted, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-time, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-lastmsg { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-line { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-line > i { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .18); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-badge-on { background: rgba(45, 212, 191, .12); color: #5eead4; border-color: rgba(45, 212, 191, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-badge-off { background: rgba(148, 163, 184, .1); color: #94A3B8; border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-badge-run { background: rgba(245, 158, 11, .14); color: #fbbf24; border-color: rgba(245, 158, 11, .35); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-res-ok { background: rgba(16, 185, 129, .14); color: #6ee7b7; border-color: rgba(16, 185, 129, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-res-err { background: rgba(220, 38, 38, .14); color: #fca5a5; border-color: rgba(220, 38, 38, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-warn { background: rgba(245, 158, 11, .1); border-color: rgba(245, 158, 11, .3); color: #fcd34d; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-tip { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-tip b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-iw { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-snote { color: #7c8ba1; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-jb-log { background: rgba(2, 6, 23, .55); border-color: rgba(148, 163, 184, .18); color: #E2E8F0; }
@media (max-width: 720px) {
	#lbx-root .lbx-jb-item { padding: 10px 11px; }
	#lbx-root .lbx-jb-acts { width: 100%; justify-content: flex-end; }
	#lbx-root .lbx-jb-next { margin-left: 0; }
	#lbx-root .lbx-jb-tip { font-size: 11.5px; }
	#lbx-root .lbx-tab-list { gap: 2px; padding: 3px; }
	#lbx-root .lbx-tab { padding: 6px 0; font-size: 10px; }
}


/* ================= 文件管理（主机文件浏览器，移植 Harbor File） ================= */
#lbx-root .lbx-hfm-card { padding: 18px 18px 16px; }
#lbx-root .lbx-hfm-where { max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; vertical-align: middle; }
#lbx-root .lbx-hfm-main { display: flex; align-items: flex-start; gap: 14px; min-width: 0; }
#lbx-root .lbx-hfm-side { flex: 0 0 208px; width: 208px; display: flex; flex-direction: column; gap: 10px; min-width: 0; padding: 10px; border-radius: 14px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); box-sizing: border-box; }
#lbx-root .lbx-hfm-sgroup { display: flex; flex-direction: column; gap: 3px; min-width: 0; }
#lbx-root .lbx-hfm-stitle { padding: 3px 6px 2px; font-size: 10.5px; font-weight: 800; letter-spacing: .6px; color: var(--lbx-muted); }
#lbx-root .lbx-hfm-sitems { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
#lbx-root .lbx-hfm-snav { display: flex; align-items: center; gap: 7px; width: 100%; padding: 6px 8px; border: 0; border-radius: 8px; background: transparent; color: var(--lbx-ink); font-size: 12.5px; font-weight: 600; text-align: left; cursor: pointer; min-width: 0; box-sizing: border-box; transition: background-color .15s ease, color .15s ease; }
#lbx-root .lbx-hfm-snav:hover { background: var(--lbx-card); color: #0D9488; }
#lbx-root .lbx-hfm-snav.lbx-hfm-snav-on { background: rgba(13, 148, 136, .12); color: #0F766E; font-weight: 800; }
#lbx-root .lbx-hfm-snav .lbl { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
#lbx-root .lbx-hfm-si { flex: 0 0 auto; display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; color: var(--lbx-muted); }
#lbx-root .lbx-hfm-snav:hover .lbx-hfm-si, #lbx-root .lbx-hfm-snav.lbx-hfm-snav-on .lbx-hfm-si { color: inherit; }
#lbx-root .lbx-hfm-disk { display: flex; flex-direction: column; gap: 4px; width: 100%; padding: 7px 8px; border: 1px solid var(--lbx-border); border-radius: 10px; background: var(--lbx-card); color: var(--lbx-ink); text-align: left; cursor: pointer; min-width: 0; box-sizing: border-box; transition: border-color .15s ease; }
#lbx-root .lbx-hfm-disk:hover { border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-hfm-disk-on { border-color: rgba(13, 148, 136, .55); box-shadow: 0 0 0 2px rgba(13, 148, 136, .12); }
#lbx-root .lbx-hfm-disk-top { display: flex; align-items: center; justify-content: space-between; gap: 6px; font-size: 12px; font-weight: 800; min-width: 0; }
#lbx-root .lbx-hfm-disk-name { display: inline-flex; align-items: center; gap: 5px; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-hfm-disk-name svg { flex: 0 0 auto; }
#lbx-root .lbx-hfm-disk-pct { flex: 0 0 auto; font-size: 11px; font-weight: 800; color: var(--lbx-muted); font-variant-numeric: tabular-nums; }
#lbx-root .lbx-hfm-diskbar { height: 5px; border-radius: 999px; background: var(--lbx-border); overflow: hidden; }
#lbx-root .lbx-hfm-diskbar i { display: block; height: 100%; border-radius: 999px; background: var(--lbx-grad); }
#lbx-root .lbx-hfm-disk-meta { font-size: 10.5px; line-height: 1.45; color: var(--lbx-muted); overflow-wrap: anywhere; }
#lbx-root .lbx-hfm-content { flex: 1 1 0; min-width: 0; display: flex; flex-direction: column; gap: 8px; }
#lbx-root .lbx-hfm-bar { display: flex; align-items: center; gap: 6px; min-width: 0; }
#lbx-root .lbx-hfm-ico-btn { flex: 0 0 auto; display: inline-flex; align-items: center; justify-content: center; width: 32px; height: 32px; padding: 0; border: 1px solid var(--lbx-border); border-radius: 9px; background: var(--lbx-card); color: var(--lbx-muted); cursor: pointer; transition: color .15s ease, border-color .15s ease, background-color .15s ease; }
#lbx-root .lbx-hfm-ico-btn:hover:not(:disabled) { color: #0F766E; border-color: rgba(13, 148, 136, .5); background: var(--lbx-subtle); }
#lbx-root .lbx-hfm-ico-btn:disabled { opacity: .4; cursor: not-allowed; }
#lbx-root .lbx-hfm-path { flex: 1 1 auto; min-width: 0; height: 32px; min-height: 32px; padding: 4px 10px; font-size: 12.5px; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; border-radius: 9px; box-sizing: border-box; }
#lbx-root .lbx-hfm-go { flex: 0 0 auto; }
#lbx-root .lbx-hfm-crumbrow { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-hfm-crumbs { flex: 1 1 220px; display: flex; align-items: center; gap: 2px; flex-wrap: wrap; min-width: 0; padding: 3px 6px; border-radius: 9px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); box-sizing: border-box; }
#lbx-root .lbx-hfm-crumb { padding: 2px 6px; border: 0; border-radius: 6px; background: transparent; color: var(--lbx-muted); font-size: 12px; font-weight: 700; cursor: pointer; max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-hfm-crumb:hover { color: #0F766E; background: var(--lbx-card); }
#lbx-root .lbx-hfm-crumb-cur { color: var(--lbx-ink); font-weight: 800; }
#lbx-root .lbx-hfm-csep { color: var(--lbx-muted); opacity: .6; font-size: 12px; }
#lbx-root .lbx-hfm-tools { display: flex; align-items: center; gap: 5px; flex-wrap: wrap; min-width: 0; }
#lbx-root .lbx-hfm-tools .lbx-btn { padding: 4px 8px !important; }
#lbx-root .lbx-hfm-btn-on { color: #0F766E !important; border-color: rgba(13, 148, 136, .5) !important; background: rgba(13, 148, 136, .10) !important; }
#lbx-root .lbx-hfm-clip { display: inline-flex; align-items: center; padding: 3px 8px; border-radius: 999px; background: rgba(13, 148, 136, .10); border: 1px solid rgba(13, 148, 136, .3); color: #0F766E; font-size: 11px; font-weight: 700; white-space: nowrap; }
#lbx-root .lbx-hfm-clip[hidden] { display: none !important; }
#lbx-root .lbx-hfm-warn { padding: 8px 11px; border-radius: 10px; background: rgba(245, 158, 11, .12); border: 1px solid rgba(245, 158, 11, .38); color: #92400E; font-size: 12px; line-height: 1.6; }
#lbx-root .lbx-hfm-warn[hidden], #lbx-root .lbx-hfm-up[hidden], #lbx-root .lbx-hfm-selbar[hidden], #lbx-root .lbx-hfm-clip[hidden], #lbx-root .lbx-hfm-selacts .lbx-btn[hidden], #lbx-root .lbx-hfm-tools .lbx-btn[hidden] { display: none !important; }
#lbx-root .lbx-hfm-up { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; padding: 7px 10px; border-radius: 10px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); font-size: 12px; }
#lbx-root .lbx-hfm-upname { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 700; color: var(--lbx-ink); }
#lbx-root .lbx-hfm-uppct { font-size: 11.5px; font-weight: 800; color: #0F766E; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-hfm-upbar { flex: 1 1 100%; height: 5px; border-radius: 999px; background: var(--lbx-border); overflow: hidden; }
#lbx-root .lbx-hfm-upbar i { display: block; height: 100%; border-radius: 999px; background: var(--lbx-grad); transition: width .15s linear; }
#lbx-root .lbx-hfm-status { display: grid; align-items: center; min-width: 0; height: 44px; flex: 0 0 44px; }
#lbx-root .lbx-hfm-status > * { grid-area: 1 / 1; min-width: 0; }
#lbx-root .lbx-hfm-info { font-size: 11.5px; line-height: 1.5; color: var(--lbx-muted); overflow-wrap: anywhere; }
#lbx-root .lbx-hfm-info[hidden] { display: none !important; }
#lbx-root .lbx-hfm-selbar { display: flex; align-items: center; justify-content: space-between; gap: 6px 10px; flex-wrap: nowrap; min-height: 36px; box-sizing: border-box; overflow: hidden; padding: 5px 9px; border-radius: 10px; background: rgba(13, 148, 136, .08); border: 1px solid rgba(13, 148, 136, .28); }
#lbx-root .lbx-hfm-selinfo { flex: 0 0 auto; font-size: 12px; font-weight: 800; color: #0F766E; white-space: nowrap; }
#lbx-root .lbx-hfm-selacts { display: flex; align-items: center; gap: 5px; flex-wrap: nowrap; min-width: 0; overflow-x: auto; scrollbar-width: none; }
#lbx-root .lbx-hfm-selacts::-webkit-scrollbar { display: none; }
#lbx-root .lbx-hfm-selacts .lbx-btn { flex: 0 0 auto; }
#lbx-root .lbx-hfm-list { display: flex; flex-direction: column; gap: 4px; min-width: 0; min-height: 120px; border-radius: 12px; transition: box-shadow .15s ease, background-color .15s ease; }
#lbx-root .lbx-hfm-drag { box-shadow: inset 0 0 0 2px rgba(13, 148, 136, .55); background: rgba(13, 148, 136, .04) !important; }
#lbx-root .lbx-hfm-row { display: grid; grid-template-columns: 26px minmax(0, 1fr) 82px 128px 116px 30px; align-items: center; gap: 6px; padding: 4px 8px; border: 1px solid transparent; border-radius: 9px; background: transparent; color: var(--lbx-ink); font-size: 12.5px; cursor: default; min-width: 0; box-sizing: border-box; transition: background-color .12s ease, border-color .12s ease; }
#lbx-root .lbx-hfm-row:hover { background: var(--lbx-subtle); }
#lbx-root .lbx-hfm-row.lbx-hfm-on { background: rgba(13, 148, 136, .10); border-color: rgba(13, 148, 136, .35); }
#lbx-root .lbx-hfm-row.lbx-hfm-cut { opacity: .5; }
#lbx-root .lbx-hfm-head { font-size: 11px; font-weight: 800; letter-spacing: .3px; color: var(--lbx-muted); background: var(--lbx-subtle); border-bottom: 1px solid var(--lbx-border); border-radius: 9px; cursor: default; padding: 5px 8px; }
#lbx-root .lbx-hfm-head:hover { background: var(--lbx-subtle); }
#lbx-root .lbx-hfm-cw { display: inline-flex; align-items: center; justify-content: center; }
#lbx-root .lbx-hfm-ck { width: 15px; height: 15px; margin: 0; accent-color: #0D9488; cursor: pointer; }
#lbx-root .lbx-hfm-namecell { display: flex; align-items: center; gap: 6px; min-width: 0; }
#lbx-root .lbx-hfm-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 700; min-width: 0; }
#lbx-root .lbx-hfm-fi { flex: 0 0 auto; display: inline-flex; align-items: center; justify-content: center; width: 18px; height: 18px; color: var(--lbx-muted); }
#lbx-root .lbx-hfm-fi-dir { color: #D97706; }
#lbx-root .lbx-hfm-fi-image { color: #0EA5E9; }
#lbx-root .lbx-hfm-fi-video { color: #8B5CF6; }
#lbx-root .lbx-hfm-fi-audio { color: #EC4899; }
#lbx-root .lbx-hfm-fi-pdf, #lbx-root .lbx-hfm-fi-text { color: #0D9488; }
#lbx-root .lbx-hfm-fi-archive, #lbx-root .lbx-hfm-fi-pkg { color: #16A34A; }
#lbx-root .lbx-hfm-fi-link { color: #64748B; }
#lbx-root .lbx-hfm-tag { flex: 0 0 auto; font-size: 10px; font-weight: 800; padding: 1px 6px; border-radius: 999px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-muted); white-space: nowrap; line-height: 1.5; }
#lbx-root .lbx-hfm-tag-lock { background: var(--lbx-danger-bg); border-color: rgba(220, 38, 38, .25); color: var(--lbx-danger); }
#lbx-root .lbx-hfm-tag-sys { background: rgba(245, 158, 11, .12); border-color: rgba(245, 158, 11, .32); color: #B45309; }
#lbx-root .lbx-hfm-tag-pkg { background: rgba(22, 163, 74, .12); border-color: rgba(22, 163, 74, .3); color: #15803D; }
#lbx-root .lbx-hfm-size, #lbx-root .lbx-hfm-time, #lbx-root .lbx-hfm-perm { font-size: 11.5px; color: var(--lbx-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-variant-numeric: tabular-nums; }
#lbx-root .lbx-hfm-size { text-align: right; padding-right: 4px; }
#lbx-root .lbx-hfm-more { display: inline-flex; align-items: center; justify-content: center; width: 26px; height: 26px; padding: 0; border: 0; border-radius: 7px; background: transparent; color: var(--lbx-muted); cursor: pointer; }
#lbx-root .lbx-hfm-more:hover { background: var(--lbx-border); color: var(--lbx-ink); }
#lbx-root .lbx-hfm-note { padding: 6px 10px; border-radius: 9px; background: rgba(245, 158, 11, .10); border: 1px solid rgba(245, 158, 11, .3); color: #92400E; font-size: 11.5px; line-height: 1.5; }
#lbx-root .lbx-hfm-gwrap { display: grid; grid-template-columns: repeat(auto-fill, minmax(112px, 1fr)); gap: 8px; }
#lbx-root .lbx-hfm-tile { position: relative; display: flex; flex-direction: column; align-items: center; gap: 5px; padding: 12px 8px 9px; border: 1px solid var(--lbx-border); border-radius: 12px; background: var(--lbx-card); text-align: center; min-width: 0; cursor: default; transition: border-color .15s ease, background-color .15s ease; }
#lbx-root .lbx-hfm-tile:hover { border-color: rgba(13, 148, 136, .45); }
#lbx-root .lbx-hfm-tile.lbx-hfm-on { border-color: rgba(13, 148, 136, .65); background: rgba(13, 148, 136, .08); }
#lbx-root .lbx-hfm-tile.lbx-hfm-cut { opacity: .5; }
#lbx-root .lbx-hfm-tile-ck { position: absolute; top: 7px; left: 7px; }
#lbx-root .lbx-hfm-tile-ico { display: inline-flex; align-items: center; justify-content: center; width: 44px; height: 44px; }
#lbx-root .lbx-hfm-tile-ico svg { width: 34px; height: 34px; }
#lbx-root .lbx-hfm-tile-name { width: 100%; font-size: 12px; font-weight: 700; color: var(--lbx-ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
#lbx-root .lbx-hfm-tile-meta { font-size: 10.5px; color: var(--lbx-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; }
#lbx-root .lbx-hfm-tile-more { position: absolute; top: 4px; right: 4px; width: 22px; height: 22px; }
#lbx-root .lbx-hfm-menu { position: fixed; z-index: 9997; min-width: 178px; max-width: min(260px, calc(100vw - 16px)); padding: 5px; border-radius: 12px; background: var(--lbx-card); border: 1px solid var(--lbx-border); box-shadow: 0 18px 44px -16px rgba(15, 23, 42, .45); display: flex; flex-direction: column; gap: 1px; box-sizing: border-box; }
#lbx-root .lbx-hfm-mi { display: flex; align-items: center; gap: 8px; width: 100%; padding: 7px 9px; border: 0; border-radius: 8px; background: transparent; color: var(--lbx-ink); font-size: 12.5px; font-weight: 600; text-align: left; cursor: pointer; white-space: nowrap; }
#lbx-root .lbx-hfm-mi:hover { background: var(--lbx-subtle); color: #0F766E; }
#lbx-root .lbx-hfm-mi-danger { color: var(--lbx-danger); }
#lbx-root .lbx-hfm-mi-danger:hover { background: var(--lbx-danger-bg); color: var(--lbx-danger); }
#lbx-root .lbx-hfm-mico { display: inline-flex; align-items: center; justify-content: center; width: 15px; height: 15px; flex: 0 0 auto; }

/* 文件管理弹窗（编辑器 / 十六进制 / 预览 / 属性 / 任务） */
#lbx-root .lbx-modal-card.lbx-hfm-modal { width: min(680px, calc(100vw - 24px)); }
#lbx-root .lbx-modal-card.lbx-hfm-modal-wide { width: min(880px, calc(100vw - 24px)); }
#lbx-root .lbx-hfm-editmeta, #lbx-root .lbx-hfm-editnote, #lbx-root .lbx-hfm-prevmeta { font-size: 11.5px; line-height: 1.6; color: var(--lbx-muted); overflow-wrap: anywhere; }
#lbx-root .lbx-hfm-editnote { margin-top: 5px; }
#lbx-root .lbx-hfm-editor { width: 100%; box-sizing: border-box; min-height: 320px; max-height: 52vh; margin-top: 8px; padding: 10px 12px; border: 1px solid var(--lbx-border); border-radius: 10px; background: var(--lbx-subtle); color: var(--lbx-ink); font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12.5px; line-height: 1.55; resize: vertical; white-space: pre; overflow: auto; tab-size: 4; }
#lbx-root .lbx-hfm-mfoot { display: flex; align-items: center; justify-content: flex-end; gap: 6px; flex-wrap: wrap; margin-top: 12px; }
#lbx-root .lbx-hfm-hexlog { margin: 8px 0 0; padding: 10px 12px; max-height: 46vh; overflow: auto; border-radius: 10px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); color: var(--lbx-ink); font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; line-height: 1.55; white-space: pre; }
#lbx-root .lbx-hfm-hexbar, #lbx-root .lbx-hfm-modrow { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-top: 10px; }
#lbx-root .lbx-hfm-hexlab, #lbx-root .lbx-hfm-modlab { font-size: 11.5px; font-weight: 800; color: var(--lbx-muted); }
#lbx-root .lbx-hfm-hexoff { width: 110px; min-height: 30px; padding: 4px 8px; font-size: 12px; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
#lbx-root .lbx-hfm-modein { width: 86px; min-height: 30px; padding: 4px 8px; font-size: 12px; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
#lbx-root .lbx-hfm-spacer { flex: 1 1 auto; }
#lbx-root .lbx-hfm-prevbox { display: flex; align-items: center; justify-content: center; min-height: 160px; max-height: 60vh; overflow: auto; border-radius: 12px; background: var(--lbx-subtle); border: 1px solid var(--lbx-border); padding: 8px; box-sizing: border-box; }
#lbx-root .lbx-hfm-previmg { display: block; max-width: 100%; max-height: 58vh; border-radius: 8px; }
#lbx-root .lbx-hfm-prevvideo { display: block; max-width: 100%; max-height: 58vh; border-radius: 10px; background: #000; }
#lbx-root .lbx-hfm-prevaudio { width: min(460px, 100%); }
#lbx-root .lbx-hfm-prevpdf { padding: 0; height: 62vh; max-height: 62vh; }
#lbx-root .lbx-hfm-prevframe { width: 100%; height: 100%; border: 0; border-radius: 12px; background: #ffffff; }
#lbx-root .lbx-hfm-prevmeta { margin-top: 7px; }
#lbx-root .lbx-hfm-prow { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; padding: 6px 0; border-bottom: 1px dashed var(--lbx-border); font-size: 12.5px; }
#lbx-root .lbx-hfm-prow span { flex: 0 0 auto; color: var(--lbx-muted); }
#lbx-root .lbx-hfm-prow b { min-width: 0; text-align: right; font-weight: 700; overflow-wrap: anywhere; }
#lbx-root .lbx-hfm-taskhead { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; font-size: 13.5px; }
#lbx-root .lbx-hfm-tasksub { margin-top: 3px; font-size: 12px; line-height: 1.55; color: var(--lbx-muted); overflow-wrap: anywhere; }
#lbx-root .lbx-hfm-taskchip { flex: 0 0 auto; display: inline-flex; align-items: center; padding: 2px 9px; border-radius: 999px; font-size: 11px; font-weight: 800; border: 1px solid transparent; white-space: nowrap; }
#lbx-root .lbx-hfm-run { background: rgba(245, 158, 11, .14); color: #B45309; border-color: rgba(245, 158, 11, .38); animation: lbxJbPulse 1.2s ease-in-out infinite; }
#lbx-root .lbx-hfm-ok { background: rgba(16, 185, 129, .14); color: #047857; border-color: rgba(16, 185, 129, .32); }
#lbx-root .lbx-hfm-err { background: var(--lbx-danger-bg); color: var(--lbx-danger); border-color: rgba(220, 38, 38, .28); }
#lbx-root .lbx-hfm-tasklog { margin-top: 8px; max-height: 300px; }
#lbx-root .lbx-hfm-modal .lbx-st-field .lbx-input, #lbx-root .lbx-hfm-modal .lbx-st-field .lbx-select { min-height: 34px; padding: 6px 10px; }
#lbx-root .lbx-hfm-modal .lbx-hfm-set-sys { border-color: rgba(245, 158, 11, .42); background: rgba(245, 158, 11, .08); }
#lbx-root .lbx-hfm-modal .lbx-hfm-set-sys input { accent-color: #D97706; }

/* ---- 文件管理深色 ---- */
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-side { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-snav { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-snav:hover { background: rgba(148, 163, 184, .12); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-snav.lbx-hfm-snav-on { background: rgba(45, 212, 191, .14); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-disk { background: rgba(15, 23, 42, .55); border-color: rgba(148, 163, 184, .18); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-diskbar { background: rgba(148, 163, 184, .2); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-ico-btn { background: rgba(15, 23, 42, .55); border-color: rgba(148, 163, 184, .2); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-ico-btn:hover:not(:disabled) { color: #5eead4; border-color: rgba(45, 212, 191, .5); background: rgba(45, 212, 191, .1); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-crumbs { background: rgba(2, 6, 23, .4); border-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-crumb { color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-crumb:hover { color: #5eead4; background: rgba(148, 163, 184, .12); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-crumb-cur { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-btn-on { color: #5eead4 !important; border-color: rgba(45, 212, 191, .45) !important; background: rgba(45, 212, 191, .1) !important; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-clip { background: rgba(45, 212, 191, .1); border-color: rgba(45, 212, 191, .32); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-warn { background: rgba(245, 158, 11, .1); border-color: rgba(245, 158, 11, .3); color: #fcd34d; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-note { background: rgba(245, 158, 11, .1); border-color: rgba(245, 158, 11, .28); color: #fcd34d; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-up, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-hexlog, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-editor, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-prevbox { background: rgba(2, 6, 23, .45); border-color: rgba(148, 163, 184, .18); color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-upname, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-name, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tile-name, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-prow b { color: #F8FAFC; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-uppct, html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-selinfo { color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-row { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-row:hover { background: rgba(148, 163, 184, .08); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-row.lbx-hfm-on { background: rgba(45, 212, 191, .12); border-color: rgba(45, 212, 191, .35); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-head { background: rgba(2, 6, 23, .45); border-bottom-color: rgba(148, 163, 184, .16); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tile { background: rgba(15, 23, 42, .5); border-color: rgba(148, 163, 184, .18); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tile.lbx-hfm-on { border-color: rgba(45, 212, 191, .55); background: rgba(45, 212, 191, .1); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-selbar { background: rgba(45, 212, 191, .08); border-color: rgba(45, 212, 191, .28); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-menu { background: #131c2e; border-color: rgba(148, 163, 184, .2); box-shadow: 0 18px 44px -14px rgba(0, 0, 0, .6); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-mi { color: #E2E8F0; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-mi:hover { background: rgba(148, 163, 184, .12); color: #5eead4; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-mi-danger { color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-mi-danger:hover { background: rgba(220, 38, 38, .16); color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tag { background: rgba(148, 163, 184, .1); border-color: rgba(148, 163, 184, .18); color: #94A3B8; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tag-lock { background: rgba(220, 38, 38, .14); border-color: rgba(220, 38, 38, .3); color: #fca5a5; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tag-sys { background: rgba(245, 158, 11, .12); border-color: rgba(245, 158, 11, .3); color: #fcd34d; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-tag-pkg { background: rgba(34, 197, 94, .12); border-color: rgba(34, 197, 94, .3); color: #86efac; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-run { background: rgba(245, 158, 11, .14); color: #fbbf24; border-color: rgba(245, 158, 11, .35); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-ok { background: rgba(16, 185, 129, .14); color: #6ee7b7; border-color: rgba(16, 185, 129, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-err { background: rgba(220, 38, 38, .14); color: #fca5a5; border-color: rgba(220, 38, 38, .3); }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-prevframe { background: #0f172a; }
html.lbx-page[data-lbx-theme="dark"] #lbx-root .lbx-hfm-modal .lbx-hfm-set-sys { background: rgba(245, 158, 11, .1); border-color: rgba(245, 158, 11, .35); color: #fcd34d; }

@media (max-width: 900px) {
	#lbx-root .lbx-hfm-main { flex-direction: column; align-items: stretch; }
	#lbx-root .lbx-hfm-side { flex: 0 0 auto; width: 100%; flex-direction: row; flex-wrap: wrap; align-items: flex-start; gap: 8px; padding: 8px; }
	#lbx-root .lbx-hfm-sgroup { flex: 1 1 150px; min-width: 0; }
	#lbx-root .lbx-hfm-sitems { flex-direction: row; flex-wrap: wrap; }
	#lbx-root .lbx-hfm-snav { width: auto; flex: 0 1 auto; }
	#lbx-root .lbx-hfm-disk { flex: 1 1 150px; }
}
@media (max-width: 720px) {
	#lbx-root .lbx-hfm-card { padding: 12px 10px 12px; }
	#lbx-root .lbx-hfm-row { grid-template-columns: 24px minmax(0, 1fr) 60px 28px; gap: 5px; padding: 5px 5px; }
	#lbx-root .lbx-hfm-row .lbx-hfm-time, #lbx-root .lbx-hfm-row .lbx-hfm-perm { display: none; }
	#lbx-root .lbx-hfm-tools { width: 100%; }
	#lbx-root .lbx-hfm-tools .lbx-btn { flex: 1 1 auto; }
	#lbx-root .lbx-hfm-bar { gap: 4px; }
	#lbx-root .lbx-hfm-ico-btn { width: 30px; height: 30px; }
	#lbx-root .lbx-hfm-go { padding: 4px 9px !important; }
	#lbx-root .lbx-hfm-editor { min-height: 240px; }
	#lbx-root .lbx-hfm-gwrap { grid-template-columns: repeat(auto-fill, minmax(92px, 1fr)); }
	#lbx-root .lbx-hfm-side { padding: 7px; }
	#lbx-root .lbx-hfm-snav { font-size: 12px; padding: 5px 7px; }
	#lbx-root .lbx-hfm-prevpdf { height: 56vh; max-height: 56vh; }
	#lbx-root .lbx-hfm-hexlog { font-size: 10.5px; }
	#lbx-root .lbx-hfm-tag { font-size: 9.5px; padding: 0 5px; }
}
@media (prefers-reduced-motion: reduce) {
	#lbx-root *, #lbx-root *::before, #lbx-root *::after { animation-duration: .01ms !important; animation-iteration-count: 1 !important; transition-duration: .01ms !important; scroll-behavior: auto !important; }
	.lbx-switch-veil, .lbx-switch-veil-spin { animation-duration: .01ms !important; transition-duration: .01ms !important; }
}
`;
	}
});
