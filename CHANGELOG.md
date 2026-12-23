# Changelog

## v0.9.0 (2026-12-23)

- **新增「文件管理」标签页（顶部第六个导航，`#tab=files`，位于「定时任务」之后）**：移植 [Harbor File](https://github.com/destan19/luci-app-harbor-file) 的主机文件管理能力，直接浏览与管理 OpenWrt **宿主全盘文件**（非子系统内部），x86 / ARM 通用；所有操作以 root 权限执行，系统目录默认只读保护
  - **浏览**：左侧「快速访问」（主目录 / 下载 / 文档 / 图片 / 音乐 / 视频 / 配置 / 临时 / 挂载点 / 网页等，仅列出实际存在的目录）与磁盘 / 分区占用（已用 / 可用 / 总量 / 百分比）；路径直达、面包屑、后退 / 前进 / 上一级 / 主目录；列表视图（文件夹优先，显示大小 / 修改时间 / 权限 / 属主与只读 / 系统 / 链接 / 压缩包 / 软件包徽章）与图标视图切换；隐藏文件显示 / 隐藏；超过 2000 项截断提示
  - **在线编辑与十六进制**：≤ 512KB 的 UTF-8 文本在线编辑，`Ctrl+S` 或按钮保存，原子写入（临时文件 + `os.replace`）并保留原权限；超大文件只读查看前 512KB；二进制文件自动转十六进制查看（每块 16KB 分页、上一块 / 下一块、按偏移跳转支持 `0x`、可下载）；`/etc/passwd` 等关键文件与系统目录内文件在默认设置下只读
  - **预览与下载**：图片（png / jpg / jpeg / gif / bmp / webp / svg / ico / avif）、PDF（iframe）、视频（mp4 / webm / ogv / mov / m4v / mkv / avi）、音频（mp3 / flac / wav / m4a / aac / opus）在弹窗内直接预览；下载带 RFC 5987 编码文件名（中文文件名正常）；`raw` 支持 `range` 参数分块（206 / 416）
  - **上传**：选择文件（多选）或拖拽上传，XHR 流式上传并实时显示进度；单文件最大 1GB，预留 5% 空间余量；同名冲突逐个弹窗「覆盖 / 跳过」，跳过继续后续文件；内部临时文件 `.lbx-fm-up-*.tmp` 不在列表显示，异常中断后 5 分钟自动清理
  - **文件操作**：新建文件夹、新建空白文件（创建后直接进入编辑器）、重命名、复制 / 剪切 / 粘贴（冲突弹窗确认覆盖同名文件，文件夹不覆盖）、属性弹窗（类型 / 大小 / 权限 / 属主 / 修改时间 / 链接目标 / 保护状态）并可修改八进制权限（3–4 位，如 644 / 755 / 0600）、删除二次确认（文件夹递归删除）；行尾 `⋯` 与右键完整菜单，`Enter` / `F2` / `Delete` 快捷键，表头全选、Ctrl 多选、Shift 范围选择
  - **压缩 / 解压与软件包**：选中项压缩为 `.tar.gz`；解压 zip / tar / tar.gz / tgz / tar.bz2 / tar.xz / gz / bz2 / xz 到同名文件夹（单文件 gz / bz2 / xz 解压为同名文件），拒绝 `../`、绝对路径与越界链接（zip-slip 防护）并清理半成品；`.apk` 用 `apk add --allow-untrusted`、`.ipk` 用 `opkg install` 后台安装并显示日志；压缩 / 解压 / 安装共用单任务槽（并发返回 409），任务弹窗轮询状态、退出码与日志（末尾 32KB），完成后自动刷新列表
  - **安全保护**：同源校验（`Origin` / `Referer` 与 `Host` 不符返回 403）；访问令牌由 LuCI 会话内 `linuxbox fm token [ttl]` 签发（默认 12 小时；不带 ttl 时复用仍有效的令牌，带 ttl 时重新签发，前端默认不带 ttl），前端以 `Authorization: Bearer` 传递（兼容 `X-Lbx-Fm-Token` 头；`raw` / `download` 支持 `token` 查询参数），未授权 401；系统目录（`/bin` `/sbin` `/usr/bin` `/usr/lib` `/lib` `/proc` `/sys` `/dev` `/overlay` `/rom` 等）默认只读，需在「设置」显式开启「允许操作系统目录」（`fm_allow_system`）；关键目录（`/` `/bin` `/etc` `/usr` `/www` `/tmp` `/root` `/mnt` 等）始终禁止删除 / 重命名 / 移动 / 改权限；`/etc` 下的普通配置文件默认可在线编辑（与原 Harbor File 一致，方便改 OpenWrt 配置），`/etc/passwd`、`/etc/shadow`、SSH 主机密钥等关键文件任何情况下只读；禁止操作挂载点及包含挂载点的目录
  - **设置**：默认主目录（须为已存在的绝对路径，不能为 `/`）、默认视图、显示隐藏文件、允许操作系统目录，保存至 `/etc/config/linuxbox` 的 `linuxbox.main`（`fm_home` / `fm_view` / `fm_hidden` / `fm_allow_system`）
  - **后端**：`src/payload/usr/libexec/linuxbox/filemgr.py`（CLI + CGI + 后台任务子进程，仅依赖 python3 标准库）；CGI `/www/linuxbox-filemgr-cgi`（软链 `/www/cgi-bin/lbx-fm`）；主脚本新增 `linuxbox fm token|verify-token|nav|list|read|prefs`（`fm` 在 `python3` 缺失时给出明确提示），`term-setup-cgi` 自动建 `lbx-fm` 软链，`uninstall` 清理令牌 / 任务状态 / 日志；安装 / 卸载脚本（postinst、postrm、build-istore.sh、build-apk.sh）与 ACL 描述同步接入
  - **前端**：`main.js` 新增全局图标集与 `_hfm*` 方法块（同时提供独立图标函数与旧子系统文件管理器隔离），顶部导航扩为六列等宽（子系统 / 运行环境 / 沙箱 / 存储 / 定时任务 / 文件管理），`#lbx-tab-files` 面板、`#tab=files` 记忆与深链（无顶部 Hero 概览，直接展示文件浏览卡片）、左侧栏、路径与工具栏、面包屑、保护提示、上传进度、选择条、列表 / 图标网格，以及编辑 / 十六进制 / 预览 / 属性 / 设置 / 任务弹窗；浅色 / 深色主题与 390px 移动端适配
  - **开发期修复**：`#lbx-hfm-up` 同时用于「上一级」按钮与上传进度条导致 id 重复、上一级按钮失效（上传进度条改为 `#lbx-hfm-upprog`）；首次 `nav` 加载较慢时其响应会把用户已进入的目录重置回主目录，现仅当用户尚未导航（路径 / 历史未变化）时才应用主目录；uhttpd 仅向 CGI 透传白名单请求头（不含自定义 `X-` 头），认证头改为 `Authorization: Bearer`；uhttpd 不透传 `Range` 头，后端同时支持 `range` 查询参数；选中文件后顶部选择操作条插入信息行上方导致列表整体下移约 40px，双击时第二下落到表头或其他行（双击无法进入目录、可能误开文件）→ 信息行与选择条改为同一固定高度状态区叠放切换（选中时操作条替换信息行，窄屏按钮不换行、横向滚动），列表位置保持不变；`fm token` 改为复用有效令牌，避免新开标签页把其他标签页令牌顶掉引发 401 与重试；去掉文件管理页顶部 Hero 概览卡（标题 / 简介 / 能力标签），进入标签页即见文件浏览卡片；左侧「磁盘空间」分区图标被当作文本显示成 SVG 源码，改为按 HTML 插入图标
- 版本 0.8.0 → 0.9.0

## v0.8.0 (2026-12-22)

- **新增「定时任务」标签页（顶部第五个导航，`#tab=jobs`）**：让路由器按计划自动完成子系统启停、备份、清理与自定义命令，x86 / ARM 通用
  - **调度方式**：每天 / 每周（周几）/ 每月（1–31 日，超过当月天数取月末）/ 固定间隔（1–1440 分钟或 1–168 小时）/ 开机后（系统启动约 1 分钟后触发一次）
  - **执行动作（10 种）**：启动 / 停止 / 重启子系统；备份子系统（与页面「立即备份」一致，成功后可按 N 份清理该子系统旧备份，0 = 不清理）；清理旧备份（保留最近 N 份 / 删除 N 天前）；清理包管理器缓存（指定或全部子系统）；清理沙箱基础环境缓存；清理已结束沙箱日志；执行自定义命令（宿主 OpenWrt 或指定子系统内，单行 ≤ 512 字节，root 身份经 `/bin/sh`）
  - **触发机制**：存在启用任务时在 `/etc/crontabs/root` 末尾维护标记块 `# BEGIN LINUXBOX JOBS … # END LINUXBOX JOBS`（每分钟调用 `/usr/sbin/linuxbox job tick`），用户原有 crontab 行与顺序保持不变；没有启用任务时自动移除该块；文件变化才重载 cron，`crond` 未运行时页面提示并尝试启动
  - **防重与容错**：`tick` 自身与每个任务均使用 `mkdir` 原子锁（记录 pid；死进程锁立即清理，无有效 pid 且超过 10 秒的残留锁清理）；错过计划超过 1 小时的任务只重排不补执行，避免开机瞬间集中触发；开机任务用 `/proc/sys/kernel/random/boot_id` 识别同一次启动，仅执行一次（等待系统就绪约 60 秒）
  - **运行结果与日志**：每个任务记录上次运行时间、成功 / 失败、耗时（秒）、结果消息与累计次数；页面每条显示「下次运行时间」与上次结果并支持查看运行日志（约 16KB 滚动截断）；执行中的任务显示「运行中」并禁止重复运行 / 删除
  - **页面**：任务列表（新建任务 / 编辑 / 停用·启用 / 立即运行 / 日志 / 删除二次确认）；新建 / 编辑弹窗按「何时执行」「执行什么」动态显示字段（时 / 分 / 星期 / 日期 / 每 N 分钟·小时、目标子系统、保留份数、执行位置、命令内容）并给出即时说明；子系统被删除时，指向它的任务自动停用（配置与日志保留，可改绑其他子系统后重新启用）
  - **后端**：`src/payload/usr/libexec/linuxbox/jobs.sh`（`linuxbox job list|add|set|rm|run|log|tick|apply`，`set` 支持部分字段更新）；CGI `/cgi-bin/lbx-jobs`（`action=list|log` GET、`add|set|rm|run` POST；同源校验、id / 调度 / 动作 / 数字参数白名单、参数走 argv 不经 shell）；主脚本 `linuxbox` 接入 `job` 子命令、`term-setup-cgi` 自动建 `lbx-jobs` 软链、`remove` 时自动停用指向被删子系统的任务、`uninstall` 清理 crontab 标记块与全部文件；安装 / 卸载与构建脚本同步接入
  - **存储位置**：配置 `/etc/config/linuxbox` 的 `config job 'job_xxxxxx'` 段；运行状态 `<数据根>/jobs/state/<id>`；日志 `<数据根>/jobs/logs/<id>.log`；运行锁 `/tmp/run/linuxbox/job-<id>.lock` 与 `job-tick.lock`
- **修复含换行符参数被拆分的问题**：主脚本按行重建参数时，参数内部的换行符会被当作参数分隔符（例如 `linuxbox exec -n <子系统>` 传多行命令会被截断为第一条）；现先把参数内换行编码为 RS(0x1e) 再在重建后还原，多行命令可完整传递，任务自定义命令仍强制单行
- **前端**：顶部切换栏扩为五列（子系统 / 运行环境 / 沙箱 / 存储 / 定时任务）；定时任务页含 Hero 概览、任务列表卡与运行说明卡；浅色 / 深色主题与移动端（390px 无横向溢出）适配
- **文案调整**：顶部导航标签与页面标题由「运行环境安装器」改名为「运行环境」（5 列窄屏不再需要拆行显示），安装器后端脚本与配置不变
- 版本 0.7.0 → 0.8.0

<details>
<summary>历史版本更新说明（v0.7.0 及更早，点击展开）</summary>

## v0.7.0 (2026-12-21)

- **新增「存储」标签页（顶部第四个导航，`#tab=storage`）**：数据卷（bind mount）+ 容量清理，x86 / ARM 通用
  - **数据卷**：把宿主数据盘 / USB / NAS 目录 `bind mount` 进子系统（目标路径如 `/mnt/share/<名称>`），支持 `rw` 读写与 `ro` 只读（`remount,ro,bind`）、单/多子系统共享或「全部子系统（包括以后新增的）」；子系统启动自动挂载、停止自动卸载，运行中新建/编辑/启停/删除立即同步到运行中的子系统
  - **安全校验**：源目录仅允许 `/mnt`、`/media`、`/srv`、`/opt`、`/usr/local`、`/data`、`/share` 等数据目录或真实挂载盘（禁止 `/tmp`、`/etc`、`/var` 等系统目录，不存在时在允许范围内自动创建）；目标路径仅允许 `/mnt`、`/media`、`/srv`、`/data`、`/home`、`/share`、`/workspace`、`/opt` 子路径，禁止 `..` 与特殊字符；同名数据卷或同目标路径且子系统有交集时拒绝；删除数据卷只卸载并移除配置，不删源文件
  - **容量清理**：容量概览（数据盘总量/已用/可用、`/tmp`、各子系统 rootfs / 备份 / 包管理器缓存 / 已挂载数据卷、备份列表、沙箱基础缓存与日志）；旧备份按每个子系统保留最新 N 份（1/2/3/5/10）或按天数清理；包管理器缓存逐子系统或一键清理 apt / apk / dnf / libdnf5 / yum / pacman / zypper / xbps；沙箱基础环境缓存与已结束沙箱日志清理（运行中沙箱日志保留）；所有清理按钮先显示预计释放空间并二次确认，完成后提示删除项与释放空间并自动刷新
  - **后端**：`src/payload/usr/libexec/linuxbox/storage.sh`（`linuxbox volume list|add|set|rm|apply`、`linuxbox storage overview|clean …`），挂载点记录在 `<子系统状态目录>/vol.mounts`，`mount_rootfs` / `unmount_rootfs` 自动挂载与卸载；CGI `/cgi-bin/lbx-storage`（同源校验、id 白名单、参数走 argv）；安装/卸载/升级与构建脚本同步接入 `lbx-storage` 软链
  - **修复**：主脚本参数重构时关闭 glob（`set -f`），`--subs *` 等含 `*` 的参数不再被展开为当前目录文件名；`volume set` 支持部分字段更新（未传字段沿用现有值）；`enabled` 支持 `0/1/true/false/no/off`
  - **前端**：顶部切换栏扩为四列（子系统 / 运行环境安装器 / 沙箱 / 存储），存储页含概览 Hero、容量概览卡、数据卷卡（列表徽章 + 新建/编辑/停用启用/删除弹窗）、容量清理卡；浅色/深色主题与移动端适配（表单说明长路径自动换行）
  - **删除子系统**：子系统页「打开终端」右侧新增「删除子系统」按钮（危险色）；点击弹出二次确认，确认后自动先停止（若运行中）再永久删除当前子系统的 rootfs、数据目录、配置与独立网络，随后自动切换到剩余子系统；阻止删除唯一子系统；删除时同步清理数据卷配置中对它的引用（仅指向它的卷配置被移除、源目录保留）与专属运行时状态目录；浅色/深色与移动端（390px 换行无溢出）适配
  - **修复**：存储页「沙箱缓存与日志」两行补上与包缓存一致的 7px 行间距（此前紧贴）
  - **安全**：移除「高级设置 → 电源与网络」中的「卸载 LinuxBox」危险按钮（含危险区与弹窗逻辑），避免误触一键卸载自身；仍可通过 `linuxbox uninstall`、iStore 卡片或软件包管理卸载
  - **修复**：页面「立即备份」/「从备份恢复」因 LuCI RPC 默认 20 秒超时而报「XHR request timed out」（大 rootfs 压缩需 20 秒以上）；备份/恢复调用期间临时把 RPC 超时放宽到 600 秒，完成后还原
- 版本 0.6.0 → 0.7.0

## v0.6.0 (2026-12-21)

- **新增「沙箱」标签页（顶部第三个导航）**：在 OpenWrt 上一次性隔离运行脚本或二进制，全部基于 LinuxBox 底层能力（netns / veth / chroot / cgroup v2 / rootfs 下载与校验），不依赖商店应用
  - 输入：粘贴脚本、上传文件（脚本或 ELF 二进制，最大 12 MB）、http(s) URL 由宿主下载；自动识别 shebang（`#!/bin/sh`、`#!/usr/bin/env python3` 等）与 ELF
  - 网络模式三选：`none` 完全断网（仅 lo）、`net` 仅出网（nft 阻断局域网/路由器管理页/私网网段）、`lan` 接入 br-lan 走 DHCP
  - 资源限制：内存 32–4096 MB（OOM 识别）、CPU 1%–800%（相对单核）、超时 1–3600 秒；cgroup v2 `memory.max/swap.max=0/cpu.max/oom.group` + `cgroup.kill`
  - 实时观测：输出日志约 1 秒自动刷新、退出码/耗时/峰值内存/CPU 时间/网络收发/IP、网络访问记录（netns conntrack 采样）、文件变更（新增/修改/删除，对比基础 rootfs 快照）
  - 退出即销毁（rootfs、netns、veth、挂载、cgroup 全部清理）；勾选「退出后保留环境」后可一键「保留为子系统」（默认关闭开机自启，写入 alpine 3.22.8 配置，可在子系统页启动/终端/SSH），或直接跳转到新子系统
  - 基础环境 Alpine 3.22.8 minirootfs 首次运行自动下载并 SHA256 校验，缓存复用；同时最多运行 4 个沙箱
  - 后端 `src/payload/usr/libexec/linuxbox/sandbox.sh`（`linuxbox sandbox run|list|status|stop|keep|rm`，worker 后台执行、独立状态 JSON 与日志）；CGI `/cgi-bin/lbx-sandbox`（同源校验，参数走 argv）；安装/卸载/清理与构建脚本同步接入 `lbx-sandbox` 软链
  - 前端：顶部切换栏扩为三列（子系统 / 运行环境安装器 / 沙箱），`#tab=sandbox` 可直达；表单卡 + 运行记录 + 详情面板（统计、输出、网络访问、文件变更），浅色/深色主题与移动端适配
- 版本 0.5.12 → 0.6.0

## v0.5.12 (2026-12-21)

- **仪表盘**：CPU 实时与磁盘空间卡片互换位置（顺序：CPU 实时、内存、磁盘空间、子系统 rootfs）；卡片配色改为按类型绑定，换序后圆环/图标/进度条/折线颜色保持不变
- **顶部导航重构**：将「子系统 / 运行环境安装器」从品牌标题栏拆出，改为独立的全宽导航栏；品牌标题栏只保留 LinuxBox 标题与主题切换按钮
- **修复吸顶遮挡**：独立导航栏与子系统切换栏合并进同一吸顶停靠区（`.lbx-topdock`），不再依赖固定 `top` 偏移量，任意宽度、换行与深浅色主题下都不会互相遮挡
- **修复安装完成后状态不更新**：安装任务完成时刷新子系统列表并即时合并最新状态，子系统切换栏的「未安装 / 版本号 / 运行状态」立即变为已安装，无需刷新页面；兼容轮询间隙内快速完成的安装任务；启停、换系统后芯片状态同步更新
- 移动端：子系统芯片改为单行横向滚动，避免吸顶区占用过高
- 版本 0.5.11 → 0.5.12

## v0.5.11 (2026-12-21)

- **优化「实时仪表盘」四个数据卡片的视觉与可用性**：
  - 修复 `.lbx-tile` 基础规则的花括号写错导致卡片 `padding` 丢失、内容贴边被裁切的问题（磁盘占用环被切、footer 文字贴边截断）
  - 四个卡片统一采用「左对齐图标标题 + 环形/折线主体 + 底部说明」结构；修复标题原先居中、与内容错位的问题
  - 每张卡片配色与顶部色条对应：磁盘青、内存蓝、CPU 绿、rootfs 橙；图标底色、圆环、进度条、折线、选中态全部使用当前卡片主题色；深色主题同步适配
  - CPU 卡片重做：大号百分比 + 右侧「核心 4 核」信息 + 全宽平滑折线面积图；折线改为按实际样本数铺满整宽并做平滑处理，解决刚打开页面时折线挤在最右侧一小段的问题
  - 圆角、字号、间距微调，卡片悬停增加轻微上浮与阴影；页脚文本补充 `title` 悬浮显示完整内容
  - **修复页面首次打开后轮询未启动的问题**：`render()` 返回时 `#lbx-root` 尚未插入文档，`startPoll()` 被守卫提前 return，导致状态、CPU 历史与折线长时间不更新；改为下一宏任务启动轮询，仪表盘现在每 2 秒实时刷新，CPU 折线会持续累积 36 个采样点
  - 构建脚本自动把页面内 `LBX_UI_VERSION` 同步为当前版本，修复此前常量停留在 0.5.7 导致升级后误报「页面脚本版本不一致」提示条的问题
- 版本 0.5.10 → 0.5.11

## v0.5.10 (2026-12-21)

- **修复「确认安装」弹窗里「新建子系统 / 重装当前子系统」两个单选项挤在同一行、无边框背景、文字相互叠压的问题**：
  - 根因：安装方式选项的 CSS 规则被误写进 `@media (max-width: 720px)` 块内且该媒体查询缺少闭合花括号，导致桌面端整段样式（含子系统切换动画、遮罩层等）全部失效
  - 重构选项为独立卡片：左侧单选圆点 + 加粗标题 + 灰色说明两行排版，选中项以主题色描边高亮，浅色/深色主题均有独立配色
  - 顺带补回此前被吞掉的子系统无刷新切换过渡、切换遮罩与「减弱动画」偏好规则的正常作用域
- 版本 0.5.9 → 0.5.10

## v0.5.9 (2026-12-21)

- **页面精简 + 高级设置弹窗**：将安装日志下方的「root 密码」「电源与网络」「高级设置」「网络模式」「启动自启项」「子系统文件」「子系统日志」全部从主页面隐藏，主页面更简洁
- 顶部独立 IP 卡片在「复制 SSH 命令」与「打开终端」之间新增「高级设置」按钮，点击弹出宽屏弹窗集中展示上述全部模块
- 弹窗顶部提供分区导航（root 密码 / 电源与网络 / 高级设置 / 网络模式 / 启动自启项 / 子系统文件 / 子系统日志），点击平滑定位到对应卡片；支持 Esc、点击遮罩、右上角关闭，带焦点陷阱与焦点还原，适配浅色/深色主题与移动端
- 弹窗内的确认/输入对话框仍正常叠加在最上层，原模块全部交互、校验与后台刷新逻辑保持不变
- 版本 0.5.8 → 0.5.9

## v0.5.8 (2026-12-21)

- **修复 Ubuntu / Debian 子系统安装组件时 apt 403 Forbidden / 证书校验失败**：
  - 根因一：精简 rootfs 不含 `ca-certificates`，直接走 HTTPS 源会证书校验失败（`certificate verify failed`）
  - 根因二：清华源对部分网络的 HTTP apt 请求触发 WAF 拦截（"您访问使用的软件带有非常用软件特征"），返回 403
- 修复方式：先走 HTTP 镜像（apt 仍有 GPG 签名校验）并按候选源轮换安装 openssh-server 等组件——中科大 → 阿里云 → 南大 → 清华；`ca-certificates` 装好后自动把软件源升级为同一镜像的 HTTPS（失败则保留 HTTP）
- 日志中记录实际生效的软件源地址，便于排查
- 版本 0.5.7 → 0.5.8

## v0.5.7 (2026-12-21)

- **修复打开页面先正常、随后跳到「状态读取失败 / 返回内容不是有效 JSON」**：旧版页面脚本（v0.3.x 蓝白主题）在长期打开的 Argon SPA 标签页中被缓存复用，升级后仍执行旧逻辑，并在瞬时读取失败时整页替换成错误页
- 页面脚本改为按版本命名 `main_v057.js` 并通过 menu.d 指向新文件，升级后不再命中旧 `main.js?v=...` 缓存；安装/升级时自动清理旧 `main*.js`、旧版独立「运行环境安装器」页面与菜单（侧栏不再出现重复入口）
- 页面脚本与后台版本不一致时显示顶部提示条并一键刷新，长期打开的 SPA 标签页也能感知升级
- `load()` / 子系统切换加固：`catalog` 增加 `catalog file` 文件兜底与重试；`info` 重试次数提高；任何瞬时读取失败优先沿用上一次可用快照而不展示错误页；记住的子系统已被删除时自动回退默认子系统
- 状态读取失败页在首次出现时自动重试最多 3 次，成功渲染后清零计数
- 版本 0.5.6 → 0.5.7

## v0.5.6 (2026-12-21)

- **修复页面偶尔突然跳回「状态读取失败 / 返回内容不是有效 JSON」**：v0.5.5 的 `info` 文件兜底读取 `/tmp/run/linuxbox/info.*.json` 被 rpcd ACL 拒绝（`Access denied`）——既缺 `ubus.file` 的 `read` 方法授权，也缺状态 JSON 路径的 read 权限；stdout 一旦被 LuCI json.field 截断就再也读不到状态。现已补齐两项授权
- `load()` 与子系统切换读取增加有限次重试，rpcd/ubus 瞬时抖动不再直接把页面替换成错误页
- 版本 0.5.5 → 0.5.6

## v0.5.5 (2026-12-21)

- **修复偶发「状态读取失败：返回内容不是有效 JSON」**：`load()` 初次加载用裸 `execJSON(['info'])`，当 LuCI json.field 上限截断 stdout 时无兜底直接报错；改用带 file 兜底的 `_fetchInfo()`，并强化文件读取失败时的二次重试
- 版本 0.5.4 → 0.5.5

## v0.5.4 (2026-12-21)

- **修复选外置盘却提示空间不足**：空密码参数在 `lbx_parse_n` 按换行重构时被吞掉，导致后续硬盘 ID 参数左移丢失，安装落回 `/opt` 小分区（26 MB）。改用哨兵占位保留空参数，硬盘 ID 正确传到安装脚本
- **修复卸载重装后页面报「状态读取失败 / 返回内容不是有效 JSON」**：`/tmp/run/linuxbox` 目录在卸载后被删除，命令参数解析依赖该目录写临时文件，失败后退化成打印帮助文本。脚本启动时自动创建状态目录
- 版本 0.5.3 → 0.5.4

## v0.5.3 (2026-12-21)

- **新建子系统不再弹名称输入框**：在安装弹窗选「新建子系统」后，直接用「系统名 + 版本号」命名（如 `Ubuntu 26.04.1`、`Alpine 3.22.8`）并自动创建、无刷新切换、启动安装；重名自动加 `-2` / `-3` 后缀
- 安装弹窗的单选项文案直接显示将要创建的子系统名称
- 版本 0.5.2 → 0.5.3

## v0.5.2 (2026-12-21)

- **新建子系统入口合并到安装流程**：移除顶部「+ 新建子系统」按钮；安装按钮统一为「确认安装」
- 当前子系统已安装系统时，点「确认安装」弹出选择：新建子系统并在其中安装（默认，当前子系统保持不变）或重装当前子系统（清空 rootfs）
- 新建后自动无刷新切到新子系统并启动安装，安装任务落在正确子系统（`/tmp/run/linuxbox/<id>/job`）
- 子系统切换芯片改为上方系统名、下方版本号（未安装时显示子系统名 + 未安装），鼠标悬停仍可看到完整信息与 IP
- **修复**：安装、启停/重启、root 密码、资源限制、主机名、日志、备份/恢复、服务控制等命令此前未带 `-n`，会误操作默认子系统；现已全部按当前子系统定位
- 版本 0.5.1 → 0.5.2

## v0.5.1 (2026-12-21)

- **子系统切换改为无刷新动画过渡**：点击顶部子系统芯片不再整页重载（`location.reload`），改为即时高亮目标芯片 + 轻量加载遮罩，随后用新子系统数据重建页面并交叉淡入，浏览器不导航、不白屏
- 切换只拉取目标子系统的 `info`，目录 / catalog / 运行环境安装器数据复用当前页面已有结果，实测约 1 秒内完成（此前重跑整份 `load()` 需数秒）
- 新建子系统后自动切过去也走同一套无刷新动画；运行环境安装器 DOM 跨切换保留，安装进度不丢失
- 切换期间保存的页面快照自动清除，避免切回时命中旧子系统状态
- 版本 0.5.0 → 0.5.1

## v0.5.0 (2026-12-21)

- **多子系统并行运行（核心新功能）**：可同时安装并运行多个相互隔离的 Linux 子系统
  - 每个子系统独立：配置段（`linuxbox.sub_<id>`）、数据目录（`/opt/linuxbox/<id>` 或外置盘 `<mnt>/linuxbox/<id>`）、netns（`lbx-<id>`）、veth 与独立 MAC、独立 IP、独立 hostname/UTS、cgroup、日志与自启项
  - 默认子系统沿用 `linuxbox`（旧配置 `linuxbox.main` 完全兼容，可用 `linuxbox migrate` 迁移为命名子系统）
  - CLI 全局 `-n <id|名称>` 选择子系统：`linuxbox -n s7 start|stop|status|shell|exec|info|network|autostart…`；`linuxbox list` 列出全部；`linuxbox add <名称>` / `rename` / `remove` 管理生命周期
  - 开机自启：init.d 遍历所有 `enabled=1` 的子系统；`stop-all` 一次停止全部
- **切换更方便（页面）**：顶部出现「子系统」芯片栏，点击芯片即切换（整页重载，确保所有状态/终端/资源统计都指向新子系统），「+ 新建子系统」弹窗一步创建并自动切过去；支持 URL 深链 `?lbxsub=<id>` 与 localStorage 记忆；切到「运行环境安装器」时自动隐藏芯片栏
- **网络三模式（每子系统独立）**：DHCP / 静态 IP（`ip/prefix` + 网关 + DNS）/ 仅网关模式；页面「网络模式」卡片可视化配置，命令行 `linuxbox network set dhcp|static|gateway …`
- **启动自启项（每子系统独立）**：页面「启动自启项」卡片可添加/删除/立即执行/查看日志；支持依赖 `lan/gateway/sshd` 与端口 LISTEN 等待、常驻（退出后 3 秒自动重启）；独立进程承载常驻项，避免 LuCI/SSH 调用被后台 fd 阻塞
- **修复**：`restart` 不再固定等待 60 秒（TAB 分隔的空字段被 `read` 折叠导致 `port=0` 误判）；常驻项 fd 不再继承调用方管道；`fs.exec` 输出过大时 `info`/`list` 走文件兜底
- 版本 0.4.0 → 0.5.0

## v0.4.0 (2026-12-20)

- **子系统主机名（独立 UTS + 可自定义）**：新增 `linuxbox hostname [名称]`，页面「高级设置 → 主机名」可改，默认 `linuxbox`
  - 子系统内 sshd / 网页终端 / `linuxbox shell` / `linuxbox exec` 均通过子系统内 `unshare -u` 进入独立 UTS 命名空间并 `sethostname`：`hostname`、提示符 `\h` 显示子系统主机名，**宿主 OpenWrt 主机名不变**；修改后写入 `/etc/hostname` 与 `/etc/hosts`（127.0.1.1），重启 sshd 生效；DHCP 上报的 hostname 同步使用该名
- **服务控制支持 systemd 发行版**：`systemctl` 风格发行版（openEuler / Ubuntu / Fedora / Rocky / Anolis / openSUSE）不再显示「未发现服务」
  - 枚举 systemd 单元（`/etc/systemd/system`、`/usr/lib/systemd/system`…，带 Description），按 `/etc/systemd/system/*.wants/` 软链判定「已设自启」
  - 「设自启 / 取消自启」通过写/删 wants 软链（等价 `systemctl enable/disable`）；`sshd.service` 可启停；其余服务因 PID1 为 OpenWrt procd 不运行 systemd，按钮置灰并提示
  - Void (runit) 同样支持服务列表与 `/var/service` 自启软链
- **新增发行版 Void Linux（xbps / runit）与 Gentoo（portage / emerge）**：`catalog` 11 个系统
  - Void：官方 ROOTFS（`void-<arch>-ROOTFS-20250202.tar.xz`）+ 清华镜像 xbps 源；安装时先 `xbps-install -Sy xbps` 自我更新再装 curl / iproute2
  - Gentoo：stage3 openrc（amd64 / arm64）+ 清华 portage 快照解压到 `/var/db/repos/gentoo`，`emerge net-misc/openssh` 编译安装；页面新增 Void / Gentoo 图标
- **子系统日志查看**：新增「子系统日志」卡片与 `linuxbox logs [源] [行数]`，可查看 LinuxBox 宿主日志（`logread -e linuxbox`）、内核 dmesg 以及子系统 `/var/log/` 下的文本日志（如 dnf.log、dnf.log…）
- **ARM 实机（aarch64，ImmortalWrt 25.12）实测**：openEuler 24.03、Void、Gentoo、Alpine 3.22.8、Ubuntu 26.04.1 均完成安装 / SSH 登录 / 主机名 / stop-start（详见 README 实测记录）
- 版本 0.3.1 → 0.4.0

## v0.3.1 (2026-12-20)

- 顶部导航栏第一个标签由「LinuxBox」改为「子系统」，与「运行环境安装器」更对应（品牌名与页面内文案保持 LinuxBox）
- 修复：运行环境安装器里 **Rust 安装失败**
  - 根因：rustup-init 是滚动更新的二进制（官方随 rustup 发版更新），`versions.conf` 里写死的 `RUSTUP_SHA_aarch64/x86_64` 过时（旧值 `956deacd…` / `1552169a…`），下载后 SHA256 校验不符 → 所有源都被判失败
  - 修复：`install_rust` 优先从官方 `rustup-init.sha256`（static.rust-lang.org，失败回退 rsproxy）读取当前校验值；读不到才回退 `versions.conf` 常量；常量同步更新为当前官方值（aarch64 `d1a89ace…`、x86_64 `a397e77f…`）
- 运行环境安装器（原 HWYWL/runtime-env 仓库）**并入 LinuxBox**：`/usr/libexec/runtime-installer/*.sh`、`versions.conf`、`lib/`、`assets/` 与 `/etc/config/runtime_installer` 随 luci-app-linuxbox 一起发布；原 runtime-env 仓库已归档并指向本仓库
  - 新装 LinuxBox 即自带运行环境安装器后端，不再依赖单独安装 runtime-installer 包
- **界面重构（浅色默认 · Mist Teal + Aurora Glass 深色）**：依据 UI/UX Pro Max 配色库（Productivity Tool teal #0D9488 / Trust blue #0F172A）重做视觉
  - **默认浅色主题**：`#F8FAFC` 底 / `#FFFFFF` 卡 / `#0F172A` 文字 / `#0D9488` teal 主色 / `#E2E8F0` 边；hero 淡青极光 + 白底玻璃；按钮主色 teal→green 渐变；IP 等宽渐变文字；圆环/进度条渐变；发行版/版本卡选中 teal 描边 + 光晕
  - **深色主题（Aurora Glass，原 Developer Tool 暗色）**：改为 `html.lbx-page[data-lbx-theme="dark"]` 作用域，可切换
  - **覆盖 LuCI 主题的蓝白外层**：本页给 `html` 加 `lbx-page` class，顶部蓝条 `header.bg-primary`（含 `::after` 蓝色带）改浅色玻璃条 / 深色条、页面底换雾青渐变、左侧菜单高亮改 teal；离开页面自动清理
  - **主题切换按钮**：顶部切换栏右侧月亮/太阳按钮，切换浅色 ↔ 深色，选择存 localStorage（默认浅色）
  - 内嵌的运行环境安装器（`#re-root`）随主题浅/深同步配色
- 进一步调整：本页隐藏 LuCI 顶栏（含「收件箱」指示器；移动端保留侧栏开关 ☰）；顶部「子系统 / 运行环境安装器」两个切换方块改为等宽（grid 两列）且文字在按钮内水平居中；仪表盘 4 张瓦片的图标 + 标题行改为居中；浅色下两处低对比文字加深
- 版本 0.3.0 → 0.3.1

## v0.3.0 (2026-12-20)

- 「LinuxBox 子系统」更名为 **LinuxBox**（LuCI 菜单、iStore 元数据标题 title / META_TITLE 同步改名）
- **顶部切换栏**：LinuxBox 页面顶部新增导航（LinuxBox / 运行环境安装器），在子系统和运行环境安装器之间一键切换
  - 切换栏带滑动指示条（transform/width 250ms `cubic-bezier(.77,0,.175,1)`），支持键盘 ←/→ 切换，当前页写入 `#tab=runtime` 刷新后保持
  - 切到运行环境安装器时暂停 LinuxBox 的状态轮询与终端会话，切回自动恢复；反之亦然
  - 「运行环境安装器」界面内嵌进同一页面（不再作为独立菜单项出现），指令与数据仍走原有 `/usr/libexec/runtime-installer/*.sh` 与 `/usr/libexec/istorea` 钩子
  - 权限：`luci-app-linuxbox` 的 ACL 合并了 `runtime-installer` 的全部脚本 exec 与 `runtime_installer` uci 权限
- **全量交互动画**（按 emilkowalski/skills 的动画原则实现）：
  - 统一曲线 token：`--lbx-ease-out: cubic-bezier(.23,1,.32,1)`、`--lbx-ease-in-out: cubic-bezier(.77,0,.175,1)`
  - 所有按钮/卡片/芯片按压 `:active { transform: scale(.97) }`（160ms ease-out），过渡只针对具体属性
  - 模态框：backdrop 240ms ease-out 淡入 + 卡片 `translateY(10px) scale(.96)` → `translateY(0) scale(1)`（240ms ease-out，居中 origin），退出同路径
  - Toast：`translateY(14px) scale(.985)` → 0，400ms `ease`（Sonner 风格）
  - 运行环境安装器：`re-btn` 按压缩放、卡片/行 hover 过渡、进度条 350ms `linear`（进度不该缓动）、日志框出现 260ms ease-out、消息提示 240ms 弹出
  - 系统卡片（9 个 OS）进入时 40ms 步进 stagger（首次渲染一次，不阻塞交互）
  - 工具提示 150ms 淡入、hover 延迟 350ms；`prefers-reduced-motion: reduce` 下降级为 0.01ms 的保留式动画（不全部删掉）
  - 文件列表项 hover 背景过渡与按压反馈
- 修复：内嵌的运行环境安装器里「移除本应用」按钮隐藏（避免误删集成用的 runtime 脚本）；同时保留其原有版本选择/安装/卸载/日志等功能
- 修复：深链 `#tab=runtime` 首次打开时运行环境安装器面板为空白（`_tabApply` 在 render 期间用 `document.getElementById` 取不到未挂载节点）

## v0.2.22 (2026-12-19)

- 修复子系统内 `df -h` 看不到数据盘容量（只显示一行 `tmpfs 16M /dev`）：
  - 根因：LinuxBox 用 `chroot` 进入数据盘上的 `rootfs` 目录，rootfs 本身不是挂载点；对于 chroot 进普通目录的进程，内核挂载表（`/proc/self/mountinfo`）不会包含其父挂载（数据盘 `/dev/mmcblk0p6`），而 `df` 只列挂载点 → 只剩 `proc/sys/dev/devpts` 中唯一有容量的 `/dev` 那行
  - 修复：`mount_rootfs()` 先对 `rootfs` 做一次自 bind（`mount --bind $ROOTFS $ROOTFS`），使之成为独立挂载点，再挂 `proc/sys/dev/devpts`（必须在 bind 之后，子挂载才会归属新 `/`）；`unmount_rootfs()` 逆序卸载并在 `$STATE_DIR/rootfs.bind` 标记存在时才卸载自 bind，避免误卸外部挂载
  - 效果：子系统内 `df -h` 正常显示 `/dev/mmcblk0p6 112G ... /`（与宿主数据盘容量一致），并保留 `/dev 16M` 行
  - 实测（ImmortalWrt 25.12-SNAPSHOT aarch64，数据盘 /dev/mmcblk0p6 111.7G，Ubuntu 26.04.1）：改后 `df -h` 显示 `/dev/mmcblk0p6 112G 2.2G 104G 3% /`；`fstab`/`/proc/self/mountinfo` 挂载顺序为 `/`(bind) → `/proc` → `/sys` → `/dev` → `/dev/pts`

## v0.2.21 (2026-12-17)

- 资源限制真正落到进程（cgroup v2 迁移）：
  - `lbx_cg_migrate`：`linuxbox limits` / `start` / 网页终端启动后，把子系统相关进程（网络命名空间内 udhcpc、sshd 及其子进程、lb-linux 网卡上的 udhcpc、网页终端后端）写入 `/sys/fs/cgroup/linuxbox/limits/cgroup.procs`，之后新 fork 的子进程（sshd 会话、chroot 内 shell/服务）自动继承该分组
  - 写入新限额前先把 `memory.max`/`cpu.max` 放开为 max，避免已在组的进程被新限额误触发 OOM
  - `linuxbox info` 的 `limits` 新增 `procs`（当前分组内进程数）；页面资源限制区新增「立即生效」按钮，提示行显示「已迁移 N 个进程」；终端后端 Python 启动时自行加入分组
- 备份管理完善：
  - 「下载」：`/cgi-bin/lbx-backup?name=<备份>`（Python CGI，校验同源 Referer 与文件名白名单，仅允许 `backups/` 下 `*.tar.gz`/`*.tgz`，流式二进制 + Content-Disposition）→ 前端 fetch blob 触发保存
  - 「重命名」：带输入框弹窗（`modalPrompt`，自动保留扩展名），后端 `linuxbox backup-rename <旧名> <新名>`（只能重命名备份文件、拒绝覆盖已有文件、文件名白名单）
  - 备份下拉项显示「名称 · 大小 · 时间」（`fmtBytes` 自适应 B/KB/MB/GB）；恢复/下载/重命名/删除四个按钮统一可用态同步；无备份时全部置灰
- 新增「子系统文件」卡片（页面底部，免 SSH 管理子系统 rootfs）：
  - 浏览 `/etc`、`/root`、`/tmp`、`/opt`、`/var`、`/home`（目录在前按名排序，显示类型、大小与修改时间），支持路径栏输入、进入子目录、上一级、刷新
  - 编辑文本文件（≤1MB）：点击文件或「编辑」打开内置编辑器，保存即写入 rootfs；可删除文件/空目录（二次确认）
  - 后端命令：`linuxbox files-list/files-read/files-write/files-delete`；CGI `/cgi-bin/lbx-files`（Python，同源校验只转发参数）
  - 安全：路径规范化（丢弃 `..`）+ 顶层白名单 + 逐级解析符号链接确认解析结果仍在 rootfs 与白名单内，`/tmp` 下指向 `/etc/shadow` 的符号链接无法读写删；`/etc/passwd`、`/etc/shadow`、`/etc/gshadow`、`/etc/sudoers`、`/etc/ssh/sshd_config`、`/etc/ssh/ssh_host_*` 页面内只读（列表标「只读」、编辑按钮为「查看」且保存禁用、后端写/删直接拒绝）
  - 安装包/卸载脚本注册新 CGI（`lbx-files`、`lbx-backup` 软链）并更新权限
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium，Ubuntu 26.04.1 子系统）：`limits 512 50` 后 `cgroup.procs` 含 2 个进程、`info.limits.procs=2`、页面提示「已迁移 2 个进程」，复位 0/0 正常；备份下载（50.6MB 实际下载）、重命名（自动补扩展名）成功并恢复原名；文件管理浏览 `/etc` 92 项、进入 `/etc/apt` 与返回上一级、编辑 `/etc/hostname` 保存生效、删除测试文件成功；`/etc/passwd` 只读查看 + 写入被拒、`/etc/../etc/passwd` 与 `/usr` 遍历被拒、`/tmp` 符号链接指向 `/etc/shadow` 读写均被拒；1440×950 与 390×844 无横向溢出，无页面 JS 报错
- 终端粘贴修复：不再用「navigator.clipboard.readText 不可用就报浏览器不支持读取剪贴板」的旧逻辑，右键菜单「粘贴」改为：
  - 安全上下文（HTTPS / localhost）：直接 `navigator.clipboard.readText()` 读取并写入 PTY
  - HTTP 非安全上下文（没有 `navigator.clipboard`）：尝试 `document.execCommand('paste')` 兜底；仍失败才给一次温和提示「无法读取剪贴板，请改用 HTTPS 页面或手动 Ctrl+Shift+V 粘贴」，不再误报浏览器不支持
  - 写入前统一 `\r` → `\r\n`；带 `__pasteSeq` 取消机制，成功插入后不再弹提示、不与原生 paste 事件重复发送
  - Ctrl+Shift+V / Shift+Insert 不再被自定义处理器拦截，交由浏览器默认粘贴；原生 `paste` 事件带出内容时静默通过，浏览器允许事件但不给数据时只提示一次
  - 右键菜单项在 `mousedown` 阻止焦点/选区塌缩、`click` 保留默认行为并同步聚焦终端，菜单自身不拦截 paste 冒泡
- 备份删除：高级设置「快照与备份」新增「删除备份」按钮（与「从此备份恢复」同排），选中备份 → 二次确认（危险样式）→ 删除并刷新列表与计数；无备份时置灰
  - 后端新增 `linuxbox backup-rm <备份文件名...>`：仅允许 `backups/` 下 `*.tar.gz`/`*.tgz`，拒绝路径分隔符/`..`/非备份后缀，不存在报错；`usage` 已补充
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium）：HTTPS 下右键菜单粘贴与 Ctrl+Shift+V 均只写入一次 PTY；HTTP 下右键粘贴不再出现「浏览器不支持」字样，改为提示改用 HTTPS/Ctrl+Shift+V，且不会重复输入；`backup-rm` 正确拒绝 `../etc/passwd`、`/etc/passwd`、`foo.txt` 与不存在文件，页面删除确认/取消与计数刷新正确；无页面 JS 报错

## v0.2.19 (2026-12-17)

- 修复「高级设置 → 资源限制与配额」布局错位：内存上限 / CPU 上限改为等宽两列网格（`minmax(0,1fr)`），单位 MB / % 内嵌在输入框右侧（`padding-right` 预留），去掉原生数字框上下箭头，占位文案精简为「0 = 不限」；「保存限制」按钮独占整行通栏，不再与输入框挤在一起，输入框与按钮均不再互相遮挡；「服务控制」标题行内的服务计数与「刷新服务」按钮改为同一行两端对齐（`justify-content: space-between`），不再用负 `margin-top` 叠放
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium，1440×950 与 390×844）：两输入框 158px / 137px 等宽、占位文字无截断、按钮完整位于卡片内、无横向溢出；填写 300 MB / 50% 保存后提示「内存已生效 300 MB · CPU 已生效 50%」，复位 0/0 恢复不限，无页面 JS 报错

## v0.2.18 (2026-12-17)

- 终端交互增强：
  - 鼠标/触摸选区松开后自动复制到剪贴板，并在终端底部弹出「已复制」标签，2 秒后自动消失（非安全上下文自动降级 `execCommand('copy')`）
  - 右键终端弹出菜单：复制 / 粘贴 / 全选 / 清屏；粘贴读取剪贴板并写入 PTY；键盘支持 Ctrl+Shift+C 复制、Ctrl+Shift+V 粘贴、Ctrl+Shift+A 全选、Ctrl/Shift+Insert
  - 终端底部新增快捷键条：Esc / Tab / Ctrl+C / Ctrl+D / Ctrl+L / ↑ / ↓，点击后直接发送对应控制序列并保持终端焦点
- 新增「高级设置」卡片（页面底部）：
  - 资源限制与配额：内存上限（MB）/ CPU 上限（%），`linuxbox limits [mem cpu]` 写入 uci `linuxbox.main.mem_limit_mb/cpu_limit_pct` 与 cgroup v2 `memory.max`/`cpu.max`，`linuxbox info` 增加 `limits` 字段（含生效值）；0 表示不限
  - 快照与备份：`linuxbox backup <文件>`（rootfs tar.gz，排除 /proc /sys /dev /run /tmp 与包缓存，输出到数据目录 `backups/`）、`linuxbox restore <文件> [--force]`（校验 tar、原子替换并支持回滚，运行中需停止或 `--force` 自动停启）、`linuxbox backups`（JSON 列表）；页面可一键备份、选择备份恢复（二次确认，自动停止→恢复→启动）
  - 服务控制：`linuxbox services` / `linuxbox service <start|stop|restart|enable|disable> <服务>`；自动探测 systemd / OpenRC / `/etc/init.d`，页面列出服务状态（运行中 / 已设自启）并可启动/停止/切换自启；修复 sshd 由 linuxbox 启动导致子系统内 `start-stop-daemon --exec` 路径不匹配的停服问题（改用 pid 文件信号）
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium，Alpine 3.22.8）：选区自动复制 + 2 秒「已复制」标签消失、右键菜单四项、粘贴执行、快捷键条 ↑/Ctrl+C 生效；限制保存后 `linuxbox info` 显示 300 MB / 100% 且 cgroup 文件写入；备份生成 48 MB tar.gz 并出现在列表；ssh 服务停止（进程消失）/启动（重新拉起）/设自启与取消自启状态正确刷新；390px 无横向溢出，全程无页面 JS 报错

## v0.2.17 (2026-12-17)

- 终端弹窗标题栏补全「最大化 / 还原」窗口尺寸按钮（位于关闭按钮左侧）：
  - 点击后卡片铺满整个视口（`lbx-modal-ssh-max` + 容器 `lbx-modal-maxed`，圆角随尺寸自适应），再点恢复原来的 880×620 居中窗口
  - 按钮图标与无障碍属性随状态切换：最大化（方框四角箭头）/ 还原（重叠方框），`aria-label` / `title` / `aria-pressed` 同步，可键盘 Tab 聚焦 + Enter 触发
  - 切换尺寸后自动重新 `fit` xterm 行列数并把新 cols/rows 同步给 PTY（实测普通 28×120 → 最大化 47×199 → 还原 28×120，`stty size` 一致）
  - 最大化状态下仍遵守「只能点右上角关闭按钮」：点遮罩 / 按 Esc 不关闭；关闭后重开默认普通尺寸
  - 修复首次点击无效：`headButtons` 的 `onClick` 与 `onOpen` 里各自绑定了一次点击监听导致切换两次（加→删→还原），现只在 `openModal` 头部按钮统一绑定一处
- 移动端（390×844）：最大化时铺满整屏、无横向溢出；恢复后回到 350×640 卡片
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium，Alpine 3.22.8）：普通/最大化/还原三态尺寸、终端内输入 `stty size` 行列数同步、最大化下点遮罩与 Esc 保持打开、关闭后端口与后端进程回收、重开尺寸复位

## v0.2.16 (2026-12-17)

- 终端弹窗改为真正的终端界面：内置 xterm.js（离线打包 `xterm.js` / `xterm.css` / `addon-fit.js`，无第三方网络依赖），直接把键盘输入写入子系统 PTY、把 PTY 输出原样回显——不再是「输入框 + 文本输出」，支持 Tab 补全、命令历史、作业控制（`jobs`）、Ctrl+C/Ctrl+D、全屏程序（vim/htop/top 等 ANSI 终端的正常渲染）、窗口自适应行数列数
- 修复终端弹窗顶部 3px 蓝色装饰条：`.lbx-modal-ssh-card::before` 显式关闭（此前被通用弹窗卡片样式覆盖）
- 后端改为真实 PTY WebSocket（纯 Python3 标准库零依赖：`/usr/libexec/linuxbox/lbx-term-py.py`）：
  - `linuxbox term-serve <请求ID>` 按需启动后端（随机端口、随机令牌，文件权限 600），每次打开轮换令牌；`term-status` / `term-stop` / `term-setup-cgi`
  - 在子系统 rootfs 挂载时把 `/dev/pts` 与宿主 devpts 共享（bind），并修正 devpts 实例不一致导致的 `not a tty`；进入 netns + chroot 后以交互登录 shell（`-l -i`）启动，起始目录 `/root`
  - 后端支持 `wss`（HTTPS 页面）与 `ws`（HTTP 页面）同一端口：HTTPS 页面优先 wss，自签证书校验失败自动回退 ws；空闲 120s 或最后一个终端关闭 10s 后自动退出清理
- 前端连接方式：`/cgi-bin/lbx-term?id=<随机ID>&t=…` CGI 只返回 `{port, token, tls}`（不传密码、不暴露 root 凭据），浏览器直连后端 WebSocket；uhttpd CGI 无法透传 WebSocket upgrade 头的问题因此绕开
- 系统停止 / 重启 / 安装 / 卸载时 `term-stop` 一并清理终端后端与 PTY 子进程
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium，Alpine 3.22.8）：`echo`/变量/引号、`cd` 与变量持久化、`clear`、Ctrl+C 中断 `sleep 30`、`jobs` 作业控制、退出重连、点击遮罩与 Esc 不关闭、仅右上角关闭后进程与端口回收、390px 移动端，全程无页面 JS 报错

## v0.2.15 (2026-12-17)

- 顶部「复制 SSH 命令」旁新增「打开终端」按钮：子系统运行且 SSH 服务就绪时可用，停止 / 状态过期 / 其他操作进行中自动禁用
- 点击弹出常驻 SSH 终端弹窗：自动登录子系统 root（提示符 `root@<系统>:<目录>#`，`cd` 后目录实时更新），可直接输入普通命令回车执行，输出增量显示并自动贴底
- 终端弹窗为持久模式：无底部确认/取消按钮，忽略 Esc 与点击遮罩/外部区域，只能点击右上角关闭按钮；关闭时自动结束后端会话、释放进程并把焦点归还「打开终端」按钮
- 交互细节：命令历史 ↑/↓、Ctrl+C 中断运行中的命令（后端向子进程发送 SIGTERM）、Ctrl+L 或 `clear` 清屏；执行中锁定输入并显示「执行中…」，完成后恢复「已连接」；`exit` 后显示已断开与「重新连接」入口
- 后端 `linuxbox` 新增 `term-start / term-send / term-read / term-kill / term-stop`：子系统内常驻 `/bin/sh` 会话经 FIFO 写入命令、输出追加到 `/tmp/run/linuxbox/term/out`，页面每 250ms 增量读取；完成标记携带 `$PWD`；300s 空闲看门狗自动回收；停止 / 重启 / 安装 / 卸载时清理会话
- 视觉：覆盖 LuCI 主题对输入框的 34px 高度 / 圆角 / 焦点阴影，终端固定暗色配色、等宽 13px（移动端 16px 防止缩放）、390px 无横向溢出；顶部按钮与已有「复制 SSH 命令」同款样式并排
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium，Alpine 3.22.8）：自动连接、echo/变量/引号、`cd` 与变量跨命令持久化、清屏、历史、长命令中断、点遮罩与 Esc 不关闭、`exit` 断线与重连、仅右上角关闭并清理后端会话与归还焦点、系统停止后按钮禁用/启动后恢复、浅色/深色/390px 截图，全程无页面 JS 报错

## v0.2.14 (2026-12-17)

- 安装 / 切换系统区：9 个发行版卡片全部平铺展示，移除「展开全部 N 个系统 / 收起」折叠按钮（`osExpanded`、`OS_LIMIT` 及相关按钮/样式一并删除）
- 每张卡片始终显示完整详情（发行版说明、特性标签、版本数、已安装版本、选择提示），不再需要先点击选中才展开详情；选中仅切换高亮边框与「已选择」标记
- 卡片按行等高对齐（`align-items: stretch`，底部信息栏 `margin-top: auto` 贴底），浅色 / 深色主题与 ≤720px 响应式单列布局同步适配
- 实测（OpenWrt 24.10.8 x86_64 + Edge/Chromium）：初始即渲染 9 张卡片、每张 desc/tags/foot 可见、无折叠按钮；选中切换、版本切换、页面安装 Alpine 3.22.8 到 `/dev/sdb` 全流程、深色模式、390px 移动端、卸载欢迎卡均正常，无页面 JS 报错

## v0.2.13 (2026-12-17)

LuCI 管理页面交互与可靠性重写（仅前端 `main.js`，保留原有功能与视觉风格，按「交互精度 / 响应速度 / 状态连续性 / 可靠性 / 认知与无障碍」检查项逐条落实）：

- **状态机与竞态**：统一 `busy` 状态机（启动 / 停止 / 重启 / 安装 / 改密 / 取消 / 卸载互斥）+ 请求序号 `refreshSeq / appliedSeq` 丢弃迟到响应；`inflight` 去重；`setBusy` 时使操作前已发出的状态请求失效，避免旧数据覆盖乐观状态
- **乐观更新与结果确认**：按钮点击瞬间切换为「正在启动… / 正在停止… / 正在重启… / 正在修改密码…」并加 `aria-busy`，随后轮询确认目标状态（运行且有 IP / 已停止 / 任务已创建）再提示成功，超时提示点击刷新
- **离线与过期状态**：刷新失败指数退避（2s→30s，上限 30s）；连续 2 次失败显示过期提示条（每秒刷新「上次更新于 N 秒前」），禁用启动/停止/重启/改密/安装/卸载，仅保留「刷新」；刷新成功后自动清除
- **中断与恢复**：`visibilitychange` 隐藏时暂停轮询、恢复后立即刷新；`pagehide` 保存快照；15 秒内 `sessionStorage` 快照在刷新后秒开；系统/版本/硬盘选择以草稿持久化（`lbx:draft:v1`），刷新后恢复，并提供「清除草稿选择」，安装完成或卸载后自动清除
- **渐进披露**：系统卡片默认展示常用 6 个（Ubuntu / Debian / Alpine / Fedora / Rocky / openEuler），选中靠后系统时自动展开；「展开全部 9 个系统 / 收起」带 `aria-expanded`；未选中卡片压缩为图标 + 名称 + 简介，选中后展示说明、特性标签与「已安装 x.y」徽章（v0.2.14 已取消折叠，改为 9 个系统全部平铺、详情常显）
- **粘性安装栏**：主按钮与目标摘要（系统版本 / 硬盘 / 预计占用）吸附在视口底部，root 密码输入独立成行；≤720px 自动竖排、按钮全宽；安装按钮在无硬盘、任务运行、状态过期、操作忙碌时禁用并给出原因
- **安装任务面板**：日志节点不重建（新日志为旧日志前缀时仅追加文本节点），贴底跟踪，上滑后显示「↓ 回到底部」；取消任务二次确认并显示「正在取消…」；完成 / 失败 / 已取消三态标题与提示语；完成后 900s 自动隐藏待机
- **卸载可靠性**：卸载会删除页面文件并重载 rpcd，`fs.exec` 响应可能中途丢失；改为同时以页面文件探活（HEAD 探针）判定完成，成功即渲染「LinuxBox 已卸载」欢迎卡与「返回管理首页」按钮，不再卡在「正在卸载…」
- **弹窗无障碍**：`role=dialog` / `aria-modal` / `aria-labelledby` / `aria-describedby`；危险与警告弹窗初始焦点落在「取消」，Tab 焦点陷阱，Esc 关闭，关闭后焦点归还触发按钮；关闭延迟可取消并防重开竞态；遮罩仅在 pointerdown 与 pointerup 都位于遮罩时关闭
- **提示与图标**：`[data-tip]` 聚焦立即显示、悬停延迟 0.35s；`:focus-visible` 轮廓；眼睛 / 关闭 / 复制 / 警告 / 欢迎图标全部改为内联 SVG 并补 `aria-label`、`aria-pressed`、`aria-hidden`
- **视觉与动效**：颜色统一走 CSS 变量，暗色模式下去掉硬编码半透明白并把 Toast / 提示气泡反转为浅底；数字使用 `tabular-nums`；hover 效果限定在 `@media (hover: hover)`；`(pointer: coarse)` 下按钮最小 44px、眼睛按钮 42px；`prefers-reduced-motion` 关闭过渡与滚动动画；动效时长收紧（环形图 1s→0.26s、进度条 0.7s→0.18s）
- **空态与错误态**：状态读取失败、系统目录为空、未安装均提供可操作 CTA（重试 / 选择系统 / 重新加载）
- **实测**（OpenWrt 24.10.8 x86_64 + Chromium/Edge，`192.168.101.1`）：空态与展开/收起、草稿刷新恢复与清除、弹窗 ARIA / 初始焦点 / Tab 陷阱 / Esc 焦点归还 / 遮罩防误关、页面安装 Alpine 3.22.8 到 `/dev/sdb`（乐观占位→进度→日志节点保持→回到底部→完成并自动刷新 IP 与状态）、启停 / 重启乐观反馈、改密显隐 / 校验 / 复制、离线过期与恢复、`visibilitychange` 暂停、`prefers-reduced-motion`、取消安装任务、深色模式、390px 移动端、卸载欢迎卡；全程无页面 JS 报错

## v0.2.12 (2026-12-16)

- LuCI 页面新增「开源地址 ↗」入口（顶部状态徽章区与页脚各一处），点击新窗口打开项目仓库 `https://github.com/HWYWL/LinuxBox`，浅色/深色主题均已适配
- iStore 应用清单的 `website` 字段指向 `https://github.com/HWYWL/LinuxBox`（iStore 卡片「官网」按钮跳转开源仓库）；ipk / apk / .run 安装包同步重建
- 发布 GitHub Releases：附带 `linuxbox-<ver>.run`、校验和与全部 iStore 安装包（ipk / apk 压缩包）
- README 新增「界面预览」章节：附 4 张实测截图（未安装 / 已安装运行 × 浅色 / 深色），存放于 `docs/screenshots/`，并补充项目结构说明

## v0.2.11 (2026-12-16)

修复 `.run` 安装后在 iStore 卡片点击「卸载」失败的问题（`is-opkg remove` 报 `No such package`）：

- 原因：此前 `.run` 直接解包文件，不写包管理器数据库，iStore 卸载调用 `opkg remove` / `apk del` 找不到 `luci-app-linuxbox` / `app-meta-linuxbox`
- 改为包管理安装：`.run` 载荷内嵌标准 ipk（opkg/iStoreOS）与 apk（OpenWrt 25.12+），头部按 `/etc/apk/arch` 自动识别宿主并执行 `opkg install` / `apk add --allow-untrusted`，两个软件包登记进包数据库；iStore 卡片「卸载」「升级」、页面「卸载」与 `linuxbox uninstall` 均可正常工作
- 卸载清理补齐：ipk `prerm`/`postrm` 与 apk `pre-deinstall`/`post-deinstall` 在卸载时停止安装任务与子系统、清理 netns/veth、删除数据目录（并恢复自动挂载的数据盘）、移除配置与启动项；升级时不清理数据目录
- 元数据包安装后自动把 `/tmp/run/istore-meta` 指向宿主 meta 目录并清 iStore 缓存，保证 iStore「已安装」立即出现卡片
- `build.sh` 改为收集 `dist/istore/` 的 ipk/apk 打包（构建顺序：`build-istore.sh` → `build-apk.sh` → `build.sh`）；README 同步更新
- 实测（OpenWrt 24.10.8 x86_64）：`.run` 安装后 `opkg list-installed` 可见两个 0.2.11-1 包；`opkg --autoremove --force-removal-of-dependent-packages remove luci-app-linuxbox app-meta-linuxbox`（iStore 同款命令）卸载成功且无残留；含 Alpine 子系统运行时卸载会清理 netns/veth 与 `/opt/linuxbox`；apk 包在 Alpine 3.23 chroot（apk-tools 3.0.9）安装/卸载通过

## v0.2.10 (2026-12-16)

页面细节修正：

- LinuxBox 页面底部不再显示 LuCI 默认的「保存并应用 / 保存 / 重置」操作栏（本页没有 uci 表单，按钮无实际作用）：在 `main.js` 的 view 中置空 `handleSave` / `handleSaveApply` / `handleReset`
- 实测（OpenWrt 24.10.8）：页面无 JS 报错，`.cbi-page-actions` 不再渲染，其余布局与功能不变

## v0.2.9 (2026-12-16)

安装程序不再自动下载 Linux 系统（避免未选硬盘/空间不足时直接开始安装）：

- `install.sh`：未指定 `--os/--ver` 且尚无系统时，只创建默认配置、启用服务并提示用户进入 LuCI 页面选择系统/版本/硬盘后安装，不再默认自动安装 Ubuntu 26.04.1；已存在 rootfs 时行为不变（仅升级/修复程序与配置，保留系统）
- `.run` / `ipk` / `apk` 同步至 v0.2.9；README 与 `--help` 说明同步更新

## v0.2.8 (2026-12-16)

新增 openEuler 26.09 创新版（当前共 9 个系统、21 个版本）：

- `catalog.sh`：openEuler 增加 26.09 创新版（`openEuler-26.09`，datetime 2026-09-30 构建），x86_64（48,326,032 字节，SHA256 `875c691f749c2a7d6f08b0b90285196212bd8fe0694a7f0f401249945ee7d0ea`）/ aarch64（45,310,480 字节，SHA256 `818f51218e547f88e884b1cd4a6a90a378c427e15f202655470a6230928852c6`）；25.09 标签由“最新版”改为“创新版”（不再是 latest）
- 新增 `IMG_REPO` 字段：openEuler 镜像仓库根按版本指定；26.09 阿里云镜像站尚未同步，改用清华 `openEuler-26.09`，下载备用源为华为云 / 南京大学
- `install.sh`：openEuler 仓库配置改用 `${IMG_REPO}`（`24.03/22.03/25.09` 仍为阿里云，`26.09` 为清华）
- 实测（OpenWrt 24.10.8 x86_64，IP 192.168.101.200）：
  - openEuler 26.09 CLI 安装成功：下载 46.1 MB 校验通过，rootfs 270 MB，`linuxbox info` 为 `openeuler/26.09`、`family=dnf`，`dnf install jq` 可用（`jq-1.8.2-1.oe2609`），SSH 正常
  - 页面从 Alpine 3.22.8 切换到 openEuler 26.09 端到端安装成功，无页面报错
  - 页面巡检：9 个系统卡片 + 21 个版本卡，openEuler 显示 24.03 / 22.03 / 26.09 / 25.09，浅色 / 深色、16px 间距、无渐变正常
  - aarch64 镜像仅校验官方 SHA256 与大小、确认结构同构，未在 ARM 实机安装
- 新增 iStore 软件商店安装包（`dist/istore/`，版本仍为 0.2.8）：
  - `build-istore.sh`：生成 iStore 规范的一组包——主包 `luci-app-linuxbox_0.2.8-1_all.ipk`（LuCI 页面、CLI、配置与维护脚本）与元数据包 `app-meta-linuxbox_0.2.8-1_all.ipk`（`/usr/lib/opkg/meta/linuxbox.json` 应用清单 + 256×256 应用图标），每个 ipk 为 gzip tar 外层封装 `debian-binary` / `control.tar.gz` / `data.tar.gz`；同时输出 `SHA256SUMS`
  - `build-apk.sh`：借助 Alpine minirootfs 的 apk-tools 3.x（`apk mkpkg`）生成 OpenWrt 25.12+ 的 ADB 容器包 `luci-app-linuxbox-0.2.8-r1.apk` / `app-meta-linuxbox-0.2.8-r1.apk`（未签名），包含 `/lib/apk/packages/*.list` / `.conffiles` / `.conffiles_static` 与 OpenWrt 约定的 `post-install` / `post-upgrade` / `pre-deinstall` / `post-deinstall` 脚本，元数据 JSON 位于 `/lib/apk/meta/linuxbox.json`（与 apk 版 iStore 的 `META_DIR=/lib/apk` 一致）
  - `linuxbox uninstall` 新增 apk 宿主识别（存在 `/lib/apk/packages/luci-app-linuxbox.list` 时调用 `apk del` 移除元数据包与主包），opkg 宿主行为不变；两种宿主下页面卸载均保持包数据库一致
  - 实测：OpenWrt 24.10.8（opkg）纯 `opkg install` 两个 ipk 后 `linuxbox version` 为 0.2.8、`linuxbox uninstall` 清理干净无残留（此前已验证页面端到端安装 Alpine、meta JSON 内容正确、`linuxbox` 页面加载无报错）；生成的 apk 包在 Alpine 3.23 chroot 的 apk-tools 3.0.9 中用 `apk add --allow-untrusted` 安装、`apk info -R` 校验依赖、`apk del -r` 与 `linuxbox uninstall` 卸载均正常；apk 包未在 OpenWrt 25.12 实机（无可用设备）直接安装验证
- `.run` 也支持 iStore 应用卡片（单文件通吃 24/25）：
  - `build.sh` 构建时自动把 `src/istore/app-meta-linuxbox/linuxbox.json`（版本号同步为当前版本）写入 payload 的 `/usr/lib/opkg/meta/linuxbox.json`（24.x）与 `/lib/apk/meta/linuxbox.json`（25.x），并放入 256×256 图标 `/www/luci-static/resources/app-icons/linuxbox.png`
  - `src/header.sh` 解包后按 `/etc/apk/arch` 自动判断宿主 meta 目录，规范化两份 meta 的版本号/权限，把 `/tmp/run/istore-meta` 软链指到宿主对应目录并清 iStore 已安装缓存；iStore「已安装」因此直接出现 LinuxBox 卡片，与「运行环境安装器」机制相同
  - `linuxbox uninstall` 会同时清理两处 meta JSON、PNG 图标与 iStore 缓存（包管理安装分支同样兜底清理）；实测 OpenWrt 24.10.8 上 `.run` 安装后两处 meta 与图标齐全、`/tmp/run/istore-meta → /usr/lib/opkg`，卸载后全部移除无残留
  - 离线 `.run` 不写系统包数据库，iStore 卡片上的「卸载」按钮无法调用本应用清理脚本，请使用页面「卸载」按钮或 `linuxbox uninstall`；若需从 iStore 卡片直接卸载/升级，请使用商店或 ipk/apk 方式安装

## v0.2.7 (2026-12-16)

修复页面控件被主题固定高度裁切的问题：

- 安装硬盘下拉框（`.lbx-select`）：Maofan 主题 / LuCI 样式将 `select` 高度固定为 34px，而自定义样式设置了 11px 上下内边距，导致文字下半部被裁切、只露出上半截。显式设置 `height: auto; min-height: 44px`（并补充 `line-height: 1.4`），下拉框恢复完整显示
- root 密码输入框（`.lbx-input`）：主题对 `input[type=password]` 同样固定 34px 高度，一并设置 `height: auto; min-height: 42px`，避免占位文字与输入内容被裁切
- 浅色 / 深色模式均实测通过，下拉框与密码框高度分别为 44px / 42px，文字完整显示

## v0.2.6 (2026-12-16)

新增 openSUSE 与 Arch Linux 支持（LTS 版本优先：openSUSE Leap 16.0 LTS 为推荐版本；Arch 无 LTS，仅提供滚动版）。

- 镜像目录扩展到 9 个系统、20 个版本（`catalog.sh`）：
  - **openSUSE**：新增 Leap 16.0 LTS（推荐，支持至 2034）、Leap 16.1（2026-11 发布的最新稳定版）与 Tumbleweed（滚动版），使用 LXC 镜像站 `rootfs.tar.xz`（清华 / 北外 / 官方），支持 amd64 / arm64；安装时解析最新时间戳目录并读取 `SHA256SUMS` 校验
  - **Arch Linux**：新增 `rolling`（Arch 官方无 LTS 版本，只有滚动更新），LXC 镜像站 `rootfs.tar.xz`，支持 x86_64 / aarch64（arm64 镜像为 Arch Linux ARM，`ID=archarm`）
  - 页面新增 openSUSE（绿色变色龙）与 Arch（蓝色 A）图标与卡片；移除“更多系统”占位卡，9 个系统卡片正好 3×3 排列
  - 实测调整预计占用：openSUSE ~380 MB、Arch Linux ~850 MB
- 安装器适配：
  - 新增 `zypper` 与 `pacman` 包管理分支：openSUSE 用 zypper 安装 `openssh-server iproute2`，Arch 先初始化 pacman 密钥环再安装 `openssh iproute2`
  - openSUSE 软件源：删除镜像内 libzypp 服务（`services.d/openSUSE.service`，避免刷新时覆盖配置），使用清华 `opensuse/distribution/leap/<ver>/repo/oss/$basearch`（Leap 16 无独立 update 仓库）；Tumbleweed 使用 `opensuse/tumbleweed/repo/oss/`（元数据在根目录，不带 `$basearch`）
  - Arch 软件源与配置：x86_64 使用清华 / 阿里云 `archlinux/$repo/os/$arch`；arm64 使用 `archlinuxarm/$arch/$repo`，导入 `archlinux` + `archlinuxarm` 密钥环；关闭 pacman 7 的 Landlock 沙箱（`DisableSandboxFilesystem` / `DisableSandboxSyscalls`）与 `CheckSpace`，解决 OpenWrt 内核不支持 Landlock、chroot 下切换 `alpm` 用户失败、缓存目录挂载点无法识别的问题
  - `lbx_infer_installed` 识别 `opensuse-leap` / `opensuse-tumbleweed`（映射为 `opensuse/16.0|16.1|tumbleweed`）与 `arch` / `archarm`（映射为 `arch/rolling`）
  - `linuxbox info` 的 `family` 新增 `zypper` 与 `pacman`
- 修复记录：
  - openSUSE Leap 16 配置了不存在的 update 仓库导致 `zypper refresh` 404；Tumbleweed baseurl 带 `$basearch` 导致仓库类型无法识别
  - zypper 1.14.101 不支持 `install --no-recommends`
  - Arch pacman 报 Landlock 不支持 / sandbox 用户切换失败，以及 `CheckSpace` 无法确定 cachedir 挂载点
- 实测（OpenWrt 24.10.8 x86_64，IP 192.168.101.200）：
  - openSUSE Leap 16.0 LTS：CLI 安装成功，rootfs 353 MB，`zypper install jq` 可用，SSH 正常，`info.family=zypper`
  - openSUSE Leap 16.1：CLI 安装成功，SSH 与 zypper 正常
  - openSUSE Tumbleweed：CLI 安装成功，`zypper install jq` 可用，SSH 正常
  - Arch Linux rolling：CLI + 页面安装成功，rootfs 813 MB，`pacman -S jq` 可用，SSH 正常，`info.family=pacman`
  - 页面巡检：9 个系统卡片（3×3）+ 20 个版本卡显示正常，浅色 / 深色、16px 间距、无渐变、无页面报错
  - `dist/linuxbox-0.2.6.run` 在测试机升级安装成功
  - arm64 的 openSUSE 与 Arch Linux ARM 仅核对镜像结构、`os-release` 与软件源可用性，未在 ARM 实机安装

## v0.2.5 (2026-12-16)

为后加入的发行版补充长期支持（LTS）版本：Rocky Linux 9 / 8、openEuler 22.03 LTS SP4、Anolis OS 8.10 LTS。

- 镜像目录扩展到 7 个系统、17 个版本（`catalog.sh`）：
  - **Rocky Linux**：新增 9（9.9 Blue Onyx，支持至 2032）与 8（8.10 Green Obsidian，支持至 2029）；与 10 一起构成完整 LTS 系列。9 使用官方 OCI 容器镜像（`Rocky-9-Container-Base-9.9-*.oci.tar.xz`），8 使用 `.tar.xz` rootfs 归档
  - **openEuler**：新增 22.03 LTS SP4（经典 LTS）；与 24.03 LTS SP4 同为长期支持版本，25.09 保留为创新版
  - **Anolis OS**：新增 8.10 LTS（兼容 RHEL 8，长期支持）；23.5 保留为稳定版
  - 页面版本卡自动显示：Rocky 10 / 9 / 8，openEuler 24.03 / 22.03 / 25.09，Anolis 8.10 / 23.5；实测调整各版本预计占用（Rocky 8 ~500MB、Rocky 9 ~300MB、openEuler ~350MB、Anolis 8.10 ~400MB）
- 安装器适配：
  - `extract_docker` 自动识别归档压缩方式（xz / gzip / 未压缩 tar）：openEuler 外层为 xz，Anolis 8.10 为未压缩 docker save tar
  - 修复 Rocky 9 安装失败：容器镜像自带 `curl-minimal`，与 `curl` 包冲突；dnf/microdnf 安装列表改为检测 `$ROOTFS/usr/bin/curl` 已存在则不再显式安装 `curl`
  - 修复 Anolis 8.10 软件源：8.x 使用 `anolis/8.10/BaseOS` + `AppStream`（原 23.5 为 `os` / `updates`），gpgkey 仍使用镜像内 `RPM-GPG-KEY-ANOLIS`
  - Rocky gpg key 候选路径扩展（`RPM-GPG-KEY-Rocky-<ver>`、`RPM-GPG-KEY-rockyofficial` 等），兼容 Rocky 8
  - 下载 `curl` 增加 `--speed-limit 2048 --speed-time 30 --retry 2 --retry-delay 2`：镜像连接卡住时自动中断并切换下一源（修复 Rocky 8 从某镜像下载停滞会无限等待的问题）
  - 为 Rocky 10 / 9 / 8、Anolis 8.10 增加南京大学镜像源，Rocky 8 增加 SJTUG 镜像源
- 实测（OpenWrt 24.10.8 x86_64，IP 192.168.101.200）：
  - openEuler 22.03 LTS SP4：CLI + 页面安装成功，rootfs 274 MB，`dnf install jq` 可用，SSH 正常，`info.family=dnf`
  - Anolis OS 8.10 LTS：CLI 安装成功，rootfs 375 MB，`dnf install jq` 可用，SSH 正常，`info.family=dnf`
  - Rocky Linux 9：CLI 安装成功，rootfs 266 MB，`dnf install jq` 可用，SSH 正常
  - Rocky Linux 8：CLI 安装成功，rootfs 468 MB，`dnf install jq` 可用，SSH 正常
  - 页面巡检：7 个系统卡片 + 17 个版本卡全部显示正常，浅色 / 深色、16px 间距、无渐变、无页面报错；页面从 Rocky 8 切换到 openEuler 22.03 成功，IP 保持不变
  - `dist/linuxbox-0.2.5.run` 在测试机升级安装成功

## v0.2.4 (2026-12-16)

新增国产 Linux 发行版：开放欧拉（openEuler）与龙蜥（Anolis OS）。

- 镜像目录扩展到 7 个系统、13 个版本（`catalog.sh`）：
  - **openEuler**：新增 24.03 LTS SP4（长期支持）与 25.09（创新版），官方 `docker_img`（docker save 归档，外层 xz），SHA256 内置，支持 x86_64 / aarch64
  - **Anolis OS**：新增 23.5（龙蜥社区，100% 兼容 CentOS 生态），官方容器基础镜像（阿里云 OSS 上的纯 rootfs tar，约 317 MB / ARM64 约 407 MB），SHA256 内置，支持 amd64 / arm64
  - 页面新增 openEuler（蓝色六边形）与 Anolis OS（绿色龙蜥）卡片与图标；“更多系统”占位卡更新为 openSUSE / Arch / Void
- 安装器新增两种镜像格式：
  - `docker`：解压外层 xz 后读取 `manifest.json` 的 `Layers` 顺序逐层解包（openEuler）
  - `tar`：纯 rootfs tar 直接解包（Anolis OS）
  - 下载进度百分比改为 KB 级计算，避免 300MB+ 镜像在 32 位宿主上乘法溢出；失败/取消时同步清理临时 `.docker` 目录
- 软件源与包管理：
  - openEuler → 阿里云 `openeuler/openEuler-<版本>/OS` 与 `everything` 仓库，gpgkey 使用镜像内 `RPM-GPG-KEY-openEuler`（替换官方 repo 与 metalink 避免境外访问）
  - Anolis OS → 阿里云 `anolis/23.5/os|updates/<arch>/os` 仓库，gpgkey 使用镜像内 `RPM-GPG-KEY-ANOLIS`
  - dnf / dnf5 / microdnf 自动探测修正：镜像只有 `dnf5` 时正确选用 `dnf5`；`linuxbox info` 的 `family` 对 openEuler / Anolis 归一为 `dnf`
  - `lbx_infer_installed` 支持从 os-release 的 `ID=openEuler` / `ID=anolis` 识别系统
- 修复：openEuler 归档 `manifest.json` 的 `Layers` 解析曾把键名 `"Layers"` 当作层文件名；改为只提取 `*.tar`
- 实测（OpenWrt 24.10.8 x86_64，IP 192.168.101.200）：openEuler 24.03 LTS SP4（rootfs 302 MB，CLI + 页面安装）、openEuler 25.09（279 MB）、Anolis OS 23.5（398 MB）全部安装成功，SSH 登录正常，`dnf install jq` 可用，`info.family=dnf`；页面 7 个系统卡片 + 更多系统卡片显示正常，图标/浅色深色/16px 间距/无渐变检查通过

## v0.2.3 (2026-12-15)

新增更多 Linux 发行版与 Ubuntu 26.04 LTS。

- 镜像目录扩展到 5 个系统、10 个版本（`catalog.sh`）：
  - **Ubuntu**：新增 26.04.1 LTS（最新 LTS，页面默认推荐并作为全新安装默认系统）；保留 24.04.5 / 22.04.5
  - **Debian**：新增 13 (trixie) 稳定版、12 (bookworm) LTS（apt 系，页面新增 Debian 卡片/图标）
  - **Fedora**：新增 45（dnf 系，页面新增 Fedora 卡片/图标）
  - **Rocky Linux**：新增 10（dnf / microdnf 系，页面新增 Rocky 卡片/图标）
  - **Alpine**：保留 3.22.8 / 3.20.9；页面“更多系统”改为 openSUSE / Arch / Void 占位说明
- 新增镜像格式支持：`tar.gz`（Ubuntu / Alpine）、`tar.xz`（Debian，LXC 镜像站）、`oci`（Fedora / Rocky 容器最小镜像）
  - Debian：安装时解析 LXC 目录最新时间戳并读取 `SHA256SUMS` 校验 `rootfs.tar.xz`
  - Fedora / Rocky：解压 `.oci.tar.xz`，取最大 blob 为 rootfs 层，按魔数识别并解包 gzip / xz / zstd / 裸 tar
  - 宿主缺少 `xz` 时安装器自动 `opkg/apk` 安装 `xz-utils` / `xz`
- 软件源与包管理按发行版分支处理：
  - Ubuntu → 清华 apt（同前）；Debian → `deb.debian.org` / `security.debian.org` 替换为清华；但两者统一走 `apt-get update` + `apt-get install --no-install-recommends`
  - Alpine → 阿里云 apk（同前）；Fedora → 清华 `releases/<ver>/Everything` + `updates`；Rocky → 阿里云 `BaseOS` / `AppStream`，gpgcheck 按镜像内 key 自动判定
  - Fedora / Rocky 自动选择包管理器：`dnf` → `dnf5` → `microdnf`（Rocky 10 容器镜像仅有 `microdnf`）；额外装入 `procps-ng`、`hostname`
  - `linuxbox info` 的 `family` 探测同步支持 `dnf`/`dnf5`/`microdnf`，系统名称去掉 ` (Container Image)` 后缀，`lbx_infer_installed` 支持从 os-release 识别 debian / fedora / rocky
- 修复从 LuCI 页面安装时 apt 报 `Temporary failure resolving`：rpcd 启动的安装器继承 `umask 077`，使 udhcpc 写出的 `/etc/resolv.conf` 权限为 600，apt 的 `_apt` 沙箱用户无法读取（curl / getent 以 root 运行不受影响）。修复：udhcpc 回调写入 `resolv.conf` 后显式 `chmod 644`；`linuxbox` 与 `install.sh` 统一 `umask 022`；新增包管理阶段失败自动重试（apt 将 update 与 install 合并为一次尝试，整体重试最多 3 次）
- 修复 Fedora 45 镜像文件名（`Minimal-45-1.4.x86_64.oci.tar.xz`，架构前为点号）及非 Alpine 系统误入 apt 分支的问题
- 实测（OpenWrt 24.10.8 x86_64）：Ubuntu 26.04.1、Debian 13/12、Fedora 45、Rocky Linux 10 均完成 CLI 与页面安装、SSH 登录、软件包安装验证；页面依次切换 Fedora 45 → Debian 13 → Rocky 10 → Fedora 45 → Ubuntu 26.04.1 全部成功，IP 保持 192.168.101.200；浅色/深色截图与 16px 间距、无渐变检查通过

## v0.2.2 (2026-12-15)

自动识别硬盘 + 下拉选择安装硬盘。

- 新增 `disks.sh`（`/usr/libexec/linuxbox/disks.sh`）：不依赖 `lsblk` / `blkid` / `block-mount`，通过 `/sys/class/block`、`/proc/self/mountinfo`、`df` 与文件系统魔数识别
  - 内置存储（`/opt` 所在文件系统；overlay 根取 `/overlay` 上层分区）
  - 已挂载的外置/数据分区（`mnt:<挂载点>`）
  - 未挂载的磁盘/分区（`dev:<设备>`，含整盘直接格式化；<32MB 分区与 swap 自动忽略）
  - 识别 `ext2/3/4`、`f2fs`、`btrfs`、`xfs`、`vfat`、`exfat`、`ntfs`、`swap`；不支持的会标出原因并置灰
  - 读取 ext 分区 UUID，用于开机盘符漂移时按 UUID 找回设备
- 新增命令 `linuxbox disks`（JSON）；`linuxbox info` 增加 `disks` 数组（每块盘的设备、文件系统、型号、容量、可用空间、挂载点、安装目录、是否当前、是否可选、不可选原因）
- LuCI 页面新增「安装硬盘」下拉框：实时列出自动识别到的硬盘（含内置存储/外置存储/未挂载硬盘），显示可用空间与安装位置；空间不足或文件系统不支持的选项自动置灰；切换硬盘时提示将清理原位置；确认弹窗展示安装硬盘与目标目录
- `linuxbox install <os> <ver> [密码] [force] [硬盘ID]` 与安装器 `install.sh --disk <ID>`：可指定安装到任意识别到的硬盘
  - 未挂载分区安装时自动挂载到 `/mnt/lbx-<设备>`（缺少 `kmod-fs-*` 时自动补装后重试）
  - 切换硬盘采用“先在新盘解压，成功后原子切换配置并启动，最后清理原位置”；切换前取消/失败不影响旧系统
  - 原位置的旧 rootfs / 数据目录在新系统启动成功后清理；由 LinuxBox 自动挂载的旧数据盘同时卸载
  - 数据盘配置持久化到 UCI（`disk_dev/disk_mnt/disk_fs/disk_uuid/disk_managed`），`linuxbox start`（含开机 S99）自动挂载；盘符变化时按 UUID 纠正设备名并回写配置
  - `linuxbox uninstall` 清理数据目录并卸载 LinuxBox 自建挂载点（用户自行挂载的目录保持不动）
- 修复切换过程中页面轮询导致下拉选中项从 `dev:/dev/sdb` 跳回内置盘的问题（按安装目录保持选中，挂载后自动映射到 `mnt:/mnt/lbx-sdb`）

## v0.2.1 (2026-12-15)

支持 OpenWrt 24.x / 25.x（opkg / apk）与 x86_64 / ARM 多架构。

- 宿主兼容：自动识别 OpenWrt 24.x（opkg）与 25.x（apk-tools 3），安装器/页面/CLI 均按宿主包管理器处理依赖；25.12 下自动补齐 `ca-bundle`、先移除冲突的 `ip-tiny` 再装 `ip-full`
- 架构支持：`x86_64`（amd64/x86_64）、`aarch64`（arm64/aarch64）、`armv7`（Ubuntu armhf + Alpine armv7）、`armv6`（仅 Alpine armhf）、32 位 `x86`（仅 Alpine x86）；未知架构明确报错
- 镜像目录为每个架构补充真实 SHA256 与文件大小（Ubuntu 24.04.5 / 22.04.5 armhf，Alpine 3.22.8 / 3.20.9 的 armv7 / armhf / x86）
- 页面：页脚显示宿主架构；仅 Alpine 可用时只展示 Alpine 并提示原因；`info` JSON 增加 `arch_label` 与 `host.pkgmgr`
- 验证：OpenWrt 24.10.8 x86_64 全新重装 Ubuntu 24.04.5 成功；OpenWrt 25.12.4 chroot（apk 3.0.5）完整安装 Alpine 3.22.8 并通过 SSH 登录

## v0.2.0 (2026-12-15)

LuCI 可视化管理页面 + 多系统安装。

- 新增 LuCI 页面 `服务 → LinuxBox 子系统`（view `linuxbox/main`，ACL `luci-app-linuxbox`）：
  - Hero 状态区：运行状态、当前系统、独立 IP、`ssh root@IP`、网关、运行时长、SSH 状态
  - 4 个实时仪表：磁盘圆环、内存圆环、CPU 实时折线、rootfs 占用圆环
  - 系统卡片（Ubuntu / Alpine，预留 Debian / Arch）+ 版本卡片
  - 选完确认即后台安装：百分比、步骤条、终端日志、取消任务，页面自动轮询刷新
  - root 密码修改（显示切换 + 强度条）、启动/停止/重启/刷新/卸载
  - 视觉：模块间距统一 16px；全页面纯色扁平配色（无渐变、无光晕），支持 Maofan 浅色/深色模式
- 新增镜像目录 `catalog.sh` 与镜像元数据：Ubuntu 24.04.5 / 22.04.5、Alpine 3.22.8 / 3.20.9（amd64/arm64 或 x86_64/aarch64，内置 SHA256 与备用镜像）
- `linuxbox` 新增命令：`catalog`、`info`（JSON）、`install`、`install-stop`、`passwd`
- `install.sh` 支持 `--os` / `--ver` / `--reinstall` / `--password-file`：任意系统/版本切换与同系统重装；后台任务状态写入 `/tmp/run/linuxbox/job` 与 `job.log`
- 子系统 `/dev` 改为独立 `tmpfs` + `mknod` 设备节点（null/zero/full/random/urandom/tty/console + fd/std* 软链），`/dev/pts` 独立 `devpts`（`ptmxmode=666`），不再 bind 宿主精简 `/dev`
- 挂载改为“先清理再重建”并自检设备节点与 `/proc` 可见性，避免旧版本残留挂载（如 512k noexec 的 `/dev`）被沿用；`unmount_rootfs` 循环卸载重复挂载点
- 修复 Alpine 软件源地址缺少 `v` 前缀导致镜像 404（apk 将 404 报为 `No such file or directory`）的问题；Alpine 源改用阿里云 HTTPS
- 修复下载进度在文件尚未创建时的 `wc -c` 报错
- LuCI 页面挂在 `admin/services/linuxbox`，解包安装后自动清理 LuCI 缓存并重载 rpcd
- LuCI 页面配色统一为 Maofan 主题色板：强调色 `#18a3ba` 青色、主色 `#2c2f34` 深灰、橙/绿/红状态色，卡片与文字沿用 `--mf-*` 变量；浅色模式下顶部 Hero、安装进度面板与终端日志均为浅色卡片，深色模式（`html[data-darkmode="true"]`）自动切回深色样式

## v0.1.0 (2026-12-15)

首个可用版本。

- 新增 `linuxbox` 管理命令：`start / stop / restart / status / ip / shell / exec / uninstall`
- 通过独立 network namespace + veth（接入 `br-lan`）为子系统获取同网段 DHCP 独立 IP，端口空间与 OpenWrt 隔离
- 自动安装依赖 `ip-full`、`kmod-veth`、`curl`；按架构下载并 SHA256 校验 Ubuntu Base 24.04.5（amd64 / arm64）
- 在子系统内自动配置清华 apt 源，安装 `openssh-server`、`iproute2`、`curl`、`ca-certificates`、`iputils-ping`
- 自动同步 OpenWrt root 密码哈希到 Ubuntu，支持直接 `ssh root@<IP>`
- 内置 `udhcpc` 回调脚本，获取地址后自动写入子系统 `/etc/resolv.conf`
- 卸载时完整清理进程、挂载点、netns、veth 与文件；重复安装保留 rootfs 并清理重建网络
- 开机自启 `/etc/init.d/linuxbox`（S99）
- 在 OpenWrt 24.10.8 x86_64 虚拟机完成安装、SSH、端口隔离、卸载重装、整机重启验证

</details>
