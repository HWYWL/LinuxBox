# LinuxBox — OpenWrt 上的完整 Linux 子系统（独立 IP + LuCI 面板）

在 OpenWrt / iStoreOS 上一键安装一个**带独立局域网 IP 的完整 Linux 用户态**，并提供 LuCI 可视化管理页面：选择系统 → 确认 → 自动安装 → 直接 SSH。

它共享 OpenWrt 内核，但拥有独立的网络命名空间、端口空间和根文件系统，可以直接 `apt` / `apk` 安装主流 Linux 软件，不再受 OpenWrt 精简生态的限制。

## 文件管理（v0.9.0）

页面顶部导航在「定时任务」之后新增第 6 个标签页「文件管理」（`#tab=files`），移植 [Harbor File](https://github.com/destan19/luci-app-harbor-file) 的主机文件管理能力：直接浏览与管理 OpenWrt **宿主（路由器）全盘文件**（非子系统内部文件），x86 / ARM 通用。所有操作以 root 权限执行，系统目录默认只读保护。

| 能力 | 说明 |
|---|---|
| 浏览与导航 | 左侧「快速访问」按主目录 / 下载 / 文档 / 图片 / 音乐 / 视频 / 配置 / 临时 / 挂载点 / 网页等分组列出实际存在的目录，并显示各磁盘 / 分区的已用、可用、总量与百分比；右侧路径栏可输入绝对路径直达（Enter），面包屑逐级点击，后退 / 前进 / 上一级 / 主目录按钮；列表视图（文件夹优先排序，显示大小、修改时间、权限与属主，附只读 / 系统 / 链接 / 压缩包 / 软件包徽章）与图标视图一键切换；隐藏文件（`.` 开头）可一键显示 / 隐藏（记忆为偏好）；目录超过 2000 项时截断并提示 |
| 选择与操作 | 单击选中、复选、表头全选、Ctrl 多选、Shift 范围选择、`取消选择`；选中条提供编辑 / 复制 / 剪切 / 压缩 / 属性 / 删除；行尾 `⋯` 或右键弹出完整菜单（打开、编辑、十六进制查看、预览、下载、解压、安装软件包、粘贴到此处、复制、剪切、压缩、重命名、删除、属性）；键盘 `Enter` 打开、`F2` 重命名、`Delete` 删除；双击打开文件夹；拖拽文件到列表区域即可上传 |
| 文本编辑 | 双击文本文件（或菜单「编辑」）打开编辑器：≤ 512KB 的 UTF-8 文本可直接修改，`Ctrl+S` 或「保存」原子写入（临时文件 + 替换，保留原权限）；只读文件 / 截断的超大文件禁止保存；二进制文件自动转为十六进制查看；可查看大小、权限与修改时间，亦可下载或转十六进制 |
| 十六进制查看 | 任意文件分块查看（每块 16KB），每行显示偏移、十六进制字节与 ASCII；「上一块 / 下一块」翻页，「偏移」输入框跳转（支持 `0x` 前缀），可随时下载原文件 |
| 预览与下载 | 图片（png / jpg / jpeg / gif / bmp / webp / svg / ico / avif）、PDF（内嵌 iframe）、视频（mp4 / webm / ogv / mov / m4v / mkv / avi）、音频（mp3 / flac / wav / m4a / aac / opus）在弹窗内直接预览；其他类型提示下载后查看；下载以 `attachment` 返回并带 RFC 5987 编码文件名（支持中文）；`raw` 支持 `range=bytes=a-b` 查询参数分块（uhttpd 不向 CGI 透传 `Range` 头，浏览器媒体进度条拖动时会退回 200 整文件传输） |
| 上传 | 「上传」按钮选择文件（可多选）或拖拽上传；XHR 流式上传并实时显示文件名与进度；单文件最大 1GB；预留 5% 空间余量，空间不足直接拒绝；同名文件逐个弹窗确认「覆盖 / 跳过」；上传中的内部临时文件（`.lbx-fm-up-*.tmp`）不显示，异常中断后 5 分钟自动清理 |
| 文件管理操作 | 新建文件夹、新建空白文本文件（创建后直接进入编辑器）、重命名（不移动位置）、复制 / 剪切 / 粘贴（同名冲突时弹窗确认覆盖同名文件，同名文件夹不覆盖）、属性弹窗（名称、完整路径、类型、大小、权限、属主 / 组、修改时间、链接目标、保护状态）并可直接修改八进制权限（3–4 位，如 644 / 755 / 0600）、永久删除（二次确认，文件夹连同内容递归删除） |
| 压缩 / 解压 | 选中一项或多项压缩为 `.tar.gz`（同名自动补后缀，后台执行并展示日志）；解压 `.zip` / `.tar` / `.tar.gz` / `.tgz` / `.tar.bz2` / `.tar.xz` / `.gz` / `.bz2` / `.xz` 到当前目录的同名文件夹（单文件 gz / bz2 / xz 解压为同名文件）；拒绝 `../`、绝对路径与越界符号 / 硬链接（zip-slip 防护），失败自动清理半成品；目标已存在时返回 409 |
| 软件包安装 | `.apk` 使用 `apk add --allow-untrusted`，`.ipk` 使用 `opkg install`（宿主缺少对应包管理器时提示），确认后作为后台任务安装并实时显示输出日志；仅接受 `.ipk` / `.apk` |
| 后台任务 | 压缩、解压、软件包安装共用单任务槽（同时只允许一个后台任务，重复提交返回 409）；任务状态保存在 `/tmp/run/linuxbox/fm-task.json`，日志写入 `fm-task.log`，弹窗轮询显示状态、退出码与末尾 32KB 日志；完成后自动刷新文件列表 |
| 安全保护 | ① 同源校验：`Origin` / `Referer` 与请求 `Host` 不同源返回 403；② 访问令牌：由 LuCI 会话内 `linuxbox fm token [有效期秒]` 签发（默认 12 小时，写入 `/tmp/run/linuxbox/fm-token.json`，权限 0600；不带有效期时复用仍有效的令牌，多标签页不会互相顶掉；指定有效期时重新签发），前端经 `Authorization: Bearer <令牌>` 传递（兼容 `X-Lbx-Fm-Token` 头；`raw` / `download` 也允许 `token` 查询参数），未授权返回 401；③ 系统目录默认只读（`/bin` `/sbin` `/usr/bin` `/usr/lib` `/lib` `/proc` `/sys` `/dev` `/overlay` `/rom` 等的写入 / 重命名 / 删除 / 移动 / 改权限 / 上传 / 解压 / 安装被拒绝），需在「设置」中显式开启「允许操作系统目录」；④ 即使开启，仍始终禁止删除 / 重命名 / 移动 / 改权限根目录与关键目录（`/bin` `/etc` `/usr` `/www` `/tmp` `/root` `/mnt` 等）；`/etc` 下的普通配置文件默认可在线编辑（与原 Harbor File 一致），`/etc/passwd`、`/etc/shadow`、SSH 主机密钥等关键文件任何情况下只读；禁止操作挂载点及包含挂载点的目录；⑤ 写入优先原子替换并保留权限 |
| 设置 | 「设置」弹窗修改：默认主目录（已存在的绝对路径，不能为 `/`）、默认视图（列表 / 图标）、显示隐藏文件、允许操作系统目录；保存到 `/etc/config/linuxbox` 的 `linuxbox.main`（`fm_home` / `fm_view` / `fm_hidden` / `fm_allow_system`）；非法主目录会被拒绝 |
| 命令行 | `linuxbox fm token [有效期秒]`（输出 `{"ok":true,"token":"…","exp":…,"ttl":…}`；不带有效期复用有效令牌，指定则重新签发）、`linuxbox fm verify-token <令牌>`、`linuxbox fm nav`、`linuxbox fm list <路径> [hidden]`、`linuxbox fm read <路径>`、`linuxbox fm prefs [--home 路径] [--view list\|grid] [--hidden 0\|1] [--allow-system 0\|1]` |
| CGI | `/cgi-bin/lbx-fm`（`/www/cgi-bin/lbx-fm` → `/www/linuxbox-filemgr-cgi`，导入 `/usr/libexec/linuxbox/filemgr.py`）：GET `nav` / `list` / `read` / `hex` / `raw` / `download` / `prefs` / `task`；POST `save` / `upload` / `mkdir` / `touch` / `rename` / `delete` / `chmod` / `copy` / `move` / `compress` / `extract` / `pkg`；流式上传下载，不把大文件整体读入内存 |
| 页面 | 顶部导航扩为六列等宽（子系统 / 运行环境 / 沙箱 / 存储 / 定时任务 / 文件管理），带滑动指示条、`#tab=files` 记忆与深链；文件管理页直接展示文件浏览卡片（无顶部 Hero 概览）、左侧快速访问 / 磁盘栏、路径与工具栏、面包屑、保护提示条、上传进度条、选择操作条、文件列表 / 图标网格；弹窗含编辑器、十六进制、预览、属性、设置、后台任务；浅色 / 深色主题与 390px 移动端适配（无横向溢出） |

> 以下为历史版本的特性说明，点击标题展开查看：

<details>
<summary>定时任务（v0.8.0）· 周期调度子系统启停 / 备份 / 清理 / 自定义命令</summary>

页面顶部导航新增「定时任务」标签页（第五个导航，`#tab=jobs`），按计划自动完成子系统启停、备份、清理与自定义命令，x86 / ARM 通用：

| 能力 | 说明 |
|---|---|
| 调度方式 | 每天 / 每周（周几）/ 每月（1–31 日，超过当月天数时取当月最后一天）/ 固定间隔（1–1440 分钟或 1–168 小时）/ 开机后（系统启动约 1 分钟后触发一次） |
| 执行动作 | 启动 / 停止 / 重启子系统；备份子系统（与页面「立即备份」一致，成功后可按 N 份清理该子系统的旧备份，0 = 不清理）；清理旧备份（保留最近 N 份，或删除 N 天前的备份）；清理包管理器缓存（指定子系统或全部）；清理沙箱基础环境缓存；清理已结束沙箱的日志；执行自定义命令（宿主 OpenWrt 或指定子系统内，单行 ≤ 512 字节，以 root 身份经 `/bin/sh` 执行） |
| 触发机制 | 存在启用任务时在 `/etc/crontabs/root` 末尾维护标记块 `# BEGIN LINUXBOX JOBS … # END LINUXBOX JOBS`（每分钟调用 `/usr/sbin/linuxbox job tick`），用户原有 crontab 行与顺序保持不变；没有启用任务时自动移除该块；`crond` 未运行时页面提示并尝试启动 |
| 防重与容错 | 调度检查与每个任务均使用 `mkdir` 原子锁（记录 pid，陈旧锁自动清理）；设备关机或长时间未运行导致错过计划超过 1 小时的任务只重排、不补执行；开机任务用 `/proc/sys/kernel/random/boot_id` 识别同一次启动，仅执行一次 |
| 运行结果 | 每个任务记录上次运行时间、成功 / 失败、耗时（秒）、结果消息与累计次数；页面显示「下次运行时间」，支持查看单任务运行日志（约 16KB 滚动截断）；执行中的任务显示「运行中」并禁止重复运行 / 删除 |
| 页面 | 任务列表（新建任务 / 编辑 / 停用·启用 / 立即运行 / 日志 / 删除二次确认）；新建 / 编辑弹窗按「何时执行」「执行什么」动态显示字段并给出说明；子系统被删除时，指向它的任务自动停用（配置与日志保留），可改绑其他子系统后重新启用 |
| 命令行 | `linuxbox job list`（JSON：任务、调度 / 动作描述、下次运行、上次结果、子系统列表与 cron 状态）、`linuxbox job add --name N --sched daily\|weekly\|monthly\|interval\|boot [--hour 0-23] [--minute 0-59] [--weekday 0-6] [--day 1-31] [--every N --unit minute\|hour] --action 动作 [--sub ID\|*] [--arg 参数] [--where host\|sub] [--enabled 0\|1]`、`linuxbox job set <id> [字段...]`（部分更新）、`linuxbox job rm <id>`、`linuxbox job run <id>`、`linuxbox job log <id>`、`linuxbox job tick`、`linuxbox job apply` |
| CGI | `/cgi-bin/lbx-jobs`（`action=list` / `log` 用 GET，`action=add` / `set` / `rm` / `run` 用 POST；同源校验、id / 调度 / 动作 / 数字参数白名单、参数走 argv 不经 shell） |
| 存储位置 | 配置在 `/etc/config/linuxbox` 的 `config job 'job_xxxxxx'` 段；运行状态 `<数据根>/jobs/state/<id>`；日志 `<数据根>/jobs/logs/<id>.log`；运行锁 `/tmp/run/linuxbox/job-<id>.lock` 与 `job-tick.lock` |

</details>

<details>
<summary>沙箱（v0.7.0）· 一次性隔离运行脚本 / 二进制（netns + chroot + cgroup v2）</summary>

页面顶部导航新增「沙箱」标签页：在路由器上**一次性隔离运行**脚本或二进制，全部基于 LinuxBox 底层能力（独立 netns / veth / chroot / cgroup v2 / rootfs 下载与 SHA256 校验）：

- **三种输入方式**：粘贴脚本 / 上传文件（脚本或静态 ELF 二进制，最大 12 MB）/ 填写 http(s) URL 由宿主下载后送入沙箱
- **三种网络模式**：
  - `none` 完全断网：仅 `lo` 回环，无网卡、无默认路由
  - `net` 仅出网：可经网关 DNS 解析并访问公网，nft 规则阻断访问局域网、路由器管理页与私网网段
  - `lan` 可访问局域网：veth 接入 `br-lan`，DHCP 获取地址，可访问路由器与局域网设备
- **资源限制**：内存上限（32–4096 MB，OOM 即时终止并识别）、CPU 上限（相对单核 1%–800%）、超时（1–3600 秒，到时 cgroup.kill）
- **实时观测**：输出日志（约 1 秒自动刷新）、退出码、耗时、峰值内存、CPU 时间、网络收发字节、IP、网络访问记录（采样 netns conntrack）、文件变更（新增/修改/删除对比基础 rootfs）
- **退出即销毁**：默认运行结束立即销毁 rootfs、network namespace、veth、挂载与 cgroup，不留残留进程与文件；勾选「退出后保留环境」后可一键**保留为子系统**（默认关闭开机自启，可在「子系统」页启动、进入终端或 SSH）
- **基础环境**：Alpine 3.22.8 minirootfs（约 4 MB），首次运行自动下载并校验 SHA256 后缓存于 `/tmp/run/linuxbox/sandbox/base`；同时最多运行 4 个沙箱
- **命令行**：`linuxbox sandbox run --net net --mem 256 --cpu 50 --timeout 30 --name demo --keep --url https://...`（默认从 stdin 读取内容）、`linuxbox sandbox list|status|stop|keep|rm`
- **CGI**：`/cgi-bin/lbx-sandbox`（`action=run|list|status|log|stop|keep|rm`，同源校验，参数走 argv 不经 shell）

</details>

<details>
<summary>存储（v0.7.0）· 数据卷（bind mount）与容量清理</summary>

页面顶部导航新增「存储」标签页（第四个导航，`#tab=storage`），包含**数据卷**与**容量清理**两块，x86 / ARM 通用（基于内核 `mount --bind` 与常规文件统计，不依赖特定架构）：

### 数据卷（bind mount）

把宿主数据盘、USB 或 NAS 上的目录挂进子系统，文件始终保存在宿主目录中：

| 能力 | 说明 |
|---|---|
| 挂载方式 | 宿主目录 `bind mount` 到子系统内目标路径（如 `/mnt/share/data`）；`rw` 读写 / `ro` 只读（`remount,ro,bind`） |
| 多子系统共享 | 可指定一个或多个子系统，或选「全部子系统（包括以后新增的）」；同一源目录可同时挂给多个子系统共享同一份文件 |
| 生命周期 | 子系统启动（`mount_rootfs`）自动挂载、停止（`unmount_rootfs`）自动卸载；运行中新建/编辑/启停/删除立即同步到运行中的子系统，无需重启 |
| 安全校验 | 源目录仅允许 `/mnt`、`/media`、`/srv`、`/opt`、`/usr/local`、`/data`、`/share` 等数据目录或真实挂载盘（禁止 `/tmp`、`/etc`、`/var` 等系统目录）；目标路径仅允许 `/mnt`、`/media`、`/srv`、`/data`、`/home`、`/share`、`/workspace`、`/opt` 下的子路径，禁止 `..` 与特殊字符；同名数据卷、同目标路径且子系统有交集时拒绝 |
| 数据安全 | 删除数据卷仅移除配置并从运行中的子系统卸载，**不会删除源目录与其中的文件** |
| 页面 | 「数据卷」卡片：列表显示读写/只读、已停用、源目录不存在徽章与已挂载子系统；「新建数据卷 / 编辑 / 停用·启用 / 删除（二次确认）」，弹窗内可勾选全部或指定子系统、默认目标路径 `/mnt/share/<名称>` |
| 命令行 | `linuxbox volume list`、`linuxbox volume add --name N --src S [--dst D] [--mode rw\|ro] [--subs *\|a,b] [--enabled 0\|1]`、`linuxbox volume set <ID> [字段...]`（支持部分更新）、`linuxbox volume rm <ID>`、`linuxbox volume apply` |

### 容量清理

- **容量看板**：数据盘总量/已用/可用（`df`）、`/tmp`（内存盘）、各子系统 rootfs / 备份 / 包管理器缓存 / 已挂载数据卷占用、备份列表（最多显示最新 60 条）、沙箱基础环境缓存与日志大小
- **旧备份清理**：按每个子系统保留最新 N 份（1/2/3/5/10），或删除早于指定天数的备份
- **包管理器缓存清理**：逐子系统或一键清理全部 `apt`（`/var/cache/apt/archives`、`/var/lib/apt/lists`）、`apk`、`dnf` / `libdnf5`、`yum`、`pacman`、`zypper` / `zypp`、`xbps` 缓存，运行中的子系统也可安全清理（下次安装软件自动重新下载）
- **沙箱缓存与日志**：删除 `/tmp/run/linuxbox/sandbox/base`（Alpine minirootfs，下次运行重新下载校验）；清理已结束沙箱的日志（运行中沙箱的日志保留）
- **二次确认**：所有清理按钮先弹出确认框显示预计释放空间，确认后执行并提示删除项数与释放空间；仅清理可再生成的缓存与备份，子系统文件、数据卷源目录与已安装运行环境不受影响
- **命令行**：`linuxbox storage overview`（JSON）、`linuxbox storage clean backups-keep <N> [子系统ID]`、`linuxbox storage clean backups-older <天数> [子系统ID]`、`linuxbox storage clean caches [子系统ID]`、`linuxbox storage clean sandbox-cache`、`linuxbox storage clean sandbox-logs`
- **CGI**：`/cgi-bin/lbx-storage`（`action=overview`；`vol-add` / `vol-set` / `vol-rm`；`clean&target=backups-keep|backups-older|caches|sandbox-cache|sandbox-logs`；同源校验、id 白名单、参数走 argv 不经 shell）
- 数据卷配置保存在 `/etc/config/linuxbox` 的 `config volume 'vol_xxxxxx'` 段（`name / src / dst / mode / subs / enabled`）；各子系统运行中已挂载项记录在 `/tmp/run/linuxbox/<子系统>/vol.mounts`，停止时按此卸载

</details>

<details>
<summary>多子系统（v0.5.12）· 多个子系统独立网络与 rootfs</summary>

可以同时运行多个 Linux 子系统，每个子系统都有独立的 netns / veth / IP / MAC / hostname / rootfs / 数据目录 / 配置与自启项，互不干扰。

| 操作 | 方式 |
|---|---|
| 页面切换 | 顶部「子系统」芯片栏点击目标子系统（上方系统名、下方版本号）；安装按钮统一为「确认安装」，已有子系统时弹窗可选「新建子系统」或「重装当前子系统」 |
| 深链/记忆 | `?lbxsub=<id>` 直达指定子系统；选择会记到 localStorage，下次自动恢复 |
| 命令行 | `linuxbox list` 查看；`linuxbox -n <id|名称> start\|stop\|status\|shell\|exec\|info` |
| 新建/删除 | `linuxbox add <名称>`；`linuxbox remove <id> [--keep-data]` |
| 页面删除 | 子系统页顶部「打开终端」右侧的「**删除子系统**」按钮：二次确认后自动停止（若运行中）并永久删除当前子系统的 rootfs、数据目录、配置与独立网络（唯一子系统不可删除，可在软件包管理或 iStore 中卸载 LinuxBox）；同时清理数据卷中对该子系统的引用（仅指向它的卷会被移除，源目录保留）；`--keep-data` 仅删配置保留数据目录 |
| 旧配置迁移 | `linuxbox migrate`（把 `linuxbox.main` 迁成 `sub_linuxbox`） |

每个子系统可单独配置网络（DHCP / 静态 IP / 仅网关）与启动自启项（支持依赖、端口等待、常驻守护）；页面「网络模式」「启动自启项」两张卡片直接管理，命令行对应 `linuxbox network set …` 与 `linuxbox autostart add|del|run|log`。

> 安装包：`dist/linuxbox-0.8.0.run`（自解压，安装后即可 SSH 登录，全程无需手工配置网络）
>
> 开源地址：<https://github.com/HWYWL/LinuxBox> · 下载发布页：<https://github.com/HWYWL/LinuxBox/releases>

</details>

## 界面预览

| 未安装（选择系统与安装硬盘）· 浅色 | 未安装 · 深色 |
|---|---|
| ![未安装 · 浅色](docs/screenshots/main-light.png) | ![未安装 · 深色](docs/screenshots/main-dark.png) |
| **已安装运行（独立 IP + 实时仪表盘）· 浅色** | **已安装运行 · 深色** |
| ![已安装运行 · 浅色](docs/screenshots/installed-light.png) | ![已安装运行 · 深色](docs/screenshots/installed-dark.png) |
| **SSH 终端弹窗（自动登录子系统）· 桌面** | **SSH 终端弹窗 · 390px 移动端** |
| ![SSH 终端 · 桌面](docs/screenshots/terminal-desktop.png) | ![SSH 终端 · 移动端](docs/screenshots/terminal-mobile.png) |
| **SSH 终端弹窗 · 最大化** | **SSH 终端弹窗 · 还原** |
| ![SSH 终端 · 最大化](docs/screenshots/terminal-desktop-max.png) | 点击标题栏右侧「还原」按钮回到普通尺寸 |

> 截图来自 OpenWrt 24.10.8（x86_64）实测环境，页面为 `服务 → LinuxBox 子系统`：顶部显示运行状态、独立 IP、SSH 命令、「打开终端」按钮与「开源地址」入口，中部为 CPU / 内存 / 磁盘 / rootfs 实时仪表盘与 9 个发行版卡片（全部平铺展示，说明 / 特性标签 / 版本数 / 已安装版本直接可见），下方可选择版本、安装硬盘与 root 密码，并管理电源与网络。
>
> 页面交互（v0.2.21 重写）：操作乐观反馈 + 结果确认、安装任务日志贴底跟随与取消、状态读取失败时的过期提示与危险操作保护、草稿选择与页面快照恢复、粘性安装栏（移动端自适应）、顶部「打开终端」弹窗（内嵌 xterm.js 真终端 + 子系统 PTY，自动登录子系统的交互式 shell，可直接在其中输入命令、Tab 补全、历史、作业控制与 Ctrl+C，只能点右上角按钮关闭，标题栏带最大化/还原按钮）、完整键盘与读屏无障碍（弹窗焦点陷阱、Esc 归还焦点、提示气泡）、浅色 / 深色主题与 `prefers-reduced-motion` 支持。
>
> 高级设置（v0.2.18+）：资源限制（内存/CPU，cgroup v2 迁移子系统进程到 `/sys/fs/cgroup/linuxbox/limits`，可点「立即生效」）、快照备份（立即备份 / 下载 / 重命名 / 从此备份恢复 / 删除备份）、服务控制（启动/停止/重启与启停自启）；下方「子系统文件」卡片可在页面内浏览 `/etc` `/root` `/tmp` `/opt` `/var` `/home`、编辑或新建文本文件、删除文件或空目录（关键系统文件只读），无需 SSH。

## 支持的宿主环境

| 宿主 | 包管理 | 说明 |
|---|---|---|
| OpenWrt 24.x（24.10 实测） / iStoreOS | `opkg` | 自动安装 `ip-full`、`kmod-veth`、`curl` 等依赖 |
| OpenWrt 25.x（25.12.4 实测） | `apk`（apk-tools 3） | 自动识别 apk 宿主，处理 `ip-full` 与 `ip-tiny` 的替代关系，补齐 `ca-bundle` / `ca-certificates` |

| 宿主架构（`uname -m`） | 可选子系统 |
|---|---|
| `x86_64` / `amd64` | Ubuntu 26.04 / 24.04 / 22.04、Debian 13 / 12、Alpine 3.22 / 3.20、Fedora 45、Rocky Linux 10 / 9 / 8、openEuler 24.03 / 22.03 / 26.09 / 25.09、Anolis OS 8.10 / 23.5、openSUSE 16.0 / 16.1 / Tumbleweed、Arch Linux rolling |
| `aarch64` / `arm64` | Ubuntu 26.04 / 24.04 / 22.04、Debian 13 / 12、Alpine 3.22 / 3.20、Fedora 45、Rocky Linux 10 / 9 / 8、openEuler 24.03 / 22.03 / 26.09 / 25.09、Anolis OS 8.10 / 23.5、openSUSE 16.0 / 16.1 / Tumbleweed、Arch Linux rolling（Arch Linux ARM） |
| `armv7l` / `armv7` | Ubuntu 26.04 / 24.04 / 22.04、Debian 13 / 12、Alpine 3.22（armv7） |
| `armv6l` / `armv6` | Alpine 3.22 / 3.20（armhf）——Ubuntu / Debian 的 armhf 镜像要求 ARMv7 指令集，Fedora / Rocky / openEuler / Anolis / openSUSE / Arch 无 32 位镜像 |
| `i686` / `i386` | Alpine 3.22 / 3.20（x86）——Ubuntu / Debian / Fedora / Rocky / openEuler / Anolis / openSUSE / Arch 无 32 位镜像 |

> 说明：Debian / Ubuntu 需要镜像站提供 `armhf` 架构（页面按目录存在性判定）；Fedora / Rocky / openEuler / Anolis / openSUSE / Arch 仅提供 64 位（x86_64 / aarch64 或 amd64 / arm64）镜像，ARMv7 设备只显示 Ubuntu / Debian / Alpine。

## 支持的系统

| 系统 | 版本 | 包管理 | 架构 | 体积（下载 / 安装后） |
|---|---|---|---|---|
| Ubuntu 26.04 LTS | 26.04.1 | apt | amd64 / arm64 / armhf | ~34 MB / ~430 MB |
| Ubuntu 24.04 LTS | 24.04.5 | apt | amd64 / arm64 / armhf | ~27–29 MB / ~430 MB |
| Ubuntu 22.04 LTS | 22.04.5 | apt | amd64 / arm64 / armhf | ~26–28 MB / ~360 MB |
| Debian GNU/Linux | 13 (trixie) | apt | amd64 / arm64 / armhf | ~89–91 MB / ~470 MB |
| Debian GNU/Linux | 12 (bookworm) | apt | amd64 / arm64 / armhf | ~79–99 MB / ~470 MB |
| Alpine Linux | 3.22.8 | apk | x86_64 / aarch64 / armv7 / armhf / x86 | ~3.0–3.8 MB / ~30 MB |
| Alpine Linux | 3.20.9 (LTS) | apk | x86_64 / aarch64 / armv7 / armhf / x86 | ~2.9–3.8 MB / ~28 MB |
| Fedora Linux | 45 | dnf | x86_64 / aarch64 | ~54–58 MB / ~230–360 MB |
| Rocky Linux | 10 (Red Quartz) | dnf / microdnf | x86_64 / aarch64 | ~42–44 MB / ~160–230 MB |
| Rocky Linux | 9 (Blue Onyx) | dnf | x86_64 / aarch64 | ~63–65 MB / ~270–300 MB |
| Rocky Linux | 8 (Green Obsidian) | dnf | x86_64 / aarch64 | ~41–44 MB / ~470–500 MB |
| openEuler（欧拉） | 24.03 LTS SP4 | dnf | x86_64 / aarch64 | ~44–45 MB / ~300 MB |
| openEuler（欧拉） | 22.03 LTS SP4 | dnf | x86_64 / aarch64 | ~38–41 MB / ~270–300 MB |
| openEuler（欧拉） | 26.09（创新版） | dnf | x86_64 / aarch64 | ~43–46 MB / ~280 MB |
| openEuler（欧拉） | 25.09（创新版） | dnf | x86_64 / aarch64 | ~48–50 MB / ~280 MB |
| Anolis OS（龙蜥） | 8.10 LTS | dnf | x86_64 / aarch64 | ~211–237 MB / ~375–400 MB |
| Anolis OS（龙蜥） | 23.5 | dnf | amd64 / arm64 | ~317–407 MB / ~400 MB |
| openSUSE Leap | 16.0 LTS | zypper | amd64 / arm64 | ~39–42 MB / ~380 MB |
| openSUSE Leap | 16.1 | zypper | amd64 / arm64 | ~37–39 MB / ~380 MB |
| openSUSE Tumbleweed | 滚动版 | zypper | amd64 / arm64 | ~41–46 MB / ~380 MB |
| Arch Linux | rolling（无 LTS） | pacman | x86_64 / aarch64 | ~171–179 MB / ~850 MB |
| Void Linux | rolling（无 LTS） | xbps | x86_64 / aarch64 | ~44–47 MB / ~330 MB |
| Gentoo Linux | rolling（stage3 openrc） | portage / emerge | x86_64 / aarch64 | ~235–265 MB / ~1.2 GB |

镜像类型与校验：
- **Ubuntu / Alpine**：`tar.gz`（Ubuntu Base 官方镜像 / Alpine minirootfs），SHA256 内置于 `catalog.sh`。
- **Debian**：LXC 镜像站（清华 / 北外）的最新时间戳目录 `rootfs.tar.xz`，安装时解析目录取最新构建并读取同目录 `SHA256SUMS` 校验。
- **Fedora / Rocky 10 / Rocky 9**：官方容器镜像（OCI 布局 `.oci.tar.xz`），解压 OCI 层、按魔数识别 rootfs 压缩格式后解包；**Rocky 8** 为 `.tar.xz` 形式的 rootfs 归档直接解包；SHA256 内置。
- **openEuler**：官方 `docker_img`（docker save 归档，外层 xz，内含 `manifest.json` 与 rootfs 层 tar），安装器读取 `manifest.json` 的 `Layers` 顺序逐层解包；SHA256 内置。
- **Anolis OS**：8.10 为 docker save 归档（未压缩 tar，`manifest.json` + 两层 rootfs tar），安装器按 `Layers` 顺序逐层解包；23.5 为纯 rootfs tar（约 317 MB / ARM64 约 407 MB），直接解包；SHA256 内置。
- **openSUSE / Arch**：LXC 镜像站（清华 / 北外）的最新时间戳目录 `rootfs.tar.xz`，与 Debian 相同（安装时解析目录取最新构建并读取同目录 `SHA256SUMS` 校验）；x86_64 为官方源，arm64 的 Arch 镜像为 Arch Linux ARM（`ID=archarm`）。
- 下载源失败自动切换备用镜像（清华 / 阿里云 / 官方）；不在支持列表的架构（如 `riscv64`）会直接提示不支持，不会下载错误镜像。
- Debian / openSUSE / Arch / Fedora / Rocky / openEuler / Anolis 镜像为 xz 压缩，宿主缺少 `xz` 时安装器会自动 `opkg/apk` 安装 `xz-utils`/`xz`。

## 特性

- **LuCI 页面**（`服务 → LinuxBox 子系统`）：实时仪表盘（CPU 折线、内存/磁盘/rootfs 占用环）、系统与版本卡片、安装进度与终端日志、顶部「打开终端」内嵌 xterm.js 的子系统 SSH 终端弹窗（自动登录交互式 shell，支持 Tab 补全 / 历史 / 作业控制 / Ctrl+C / 全屏程序，鼠标选区自动复制并提示「已复制」、右键菜单复制/粘贴/全选/清屏、Ctrl+Shift+C/V、底部快捷键条）、root 密码修改、启动/停止/重启。
- **顶部导航切换「子系统 / 运行环境 / 沙箱 / 存储 / 定时任务 / 文件管理」**：同一页面顶部切换栏切换六个界面（带滑动指示条、键盘 ←/→、`#tab=runtime` / `#tab=sandbox` / `#tab=storage` / `#tab=jobs` / `#tab=files` 记忆与深链）；「运行环境」一键把 Python / Node.js / Go / Rust / Zig / Java / Deno / Bun / LuaJIT / PHP 安装到数据盘（原独立 runtime-env 应用已并入本仓库，随 LinuxBox 一并发布）；「沙箱」一次性隔离运行脚本/二进制；「存储」管理数据卷（bind mount）与容量清理；「定时任务」按每天 / 每周 / 每月 / 固定间隔 / 开机后周期调度子系统启停、备份（成功后保留最近 N 份）、清理旧备份与包管理器/沙箱缓存及日志、在宿主或子系统内执行自定义命令（系统 cron 每分钟检查，`/etc/crontabs/root` 标记块，原有行保留；详见「定时任务（v0.8.0）」）；「文件管理」直接浏览与管理宿主 OpenWrt 全盘文件：列表 / 图标视图、在线编辑与十六进制查看、图片 / PDF / 音视频预览、上传下载、复制移动、属性与 chmod、压缩解压、`.ipk` / `.apk` 软件包安装，系统目录默认只读保护（移植 Harbor File；详见「文件管理（v0.9.0）」）
- **自动识别硬盘、下拉选择安装位置**：自动扫描内置存储（OpenWrt 系统盘）与已插入的硬盘/分区，页面下拉框直接选择装在哪块盘；未挂载的 ext4 / f2fs 分区会在安装时自动挂载并配置开机自动挂载，切换硬盘成功后自动清理原硬盘上的 LinuxBox 数据。
- **选完即装**：选择系统与版本 → 确认 → 后台立即开始安装，页面实时显示百分比、步骤条与日志，可随时取消。
- **可换系统、可重装**：换系统 / 换版本 / 同系统重装都走同一套自动流程（停止旧实例 → 清理挂载 → 重新下载解压 → 重建网络 → 安装 SSH → 启动）。
- **独立 IP**：通过 DHCP 从局域网获取与 OpenWrt 同网段的独立 IPv4 地址，无需 NAT、无需端口映射。
- **端口完全隔离**：子系统内的 22/80/443/53 与 OpenWrt 宿主的同号端口互不冲突（例如子系统跑 nginx:80，宿主 LuCI 仍然正常）。
- **与局域网双向互通**：OpenWrt 宿主、其他电脑/手机都能直接访问子系统 IP；子系统也能访问外网。
- **root 密码**：安装后同步 OpenWrt root 密码；之后可在页面或 CLI 单独修改子系统 root 密码（不影响 OpenWrt）。
- **卸载干净、重装不冲突**：卸载时结束命名空间内进程、卸载挂载点、删除 netns 与 veth、移除页面与文件；重装时先清理残留再重建，MAC 固定不会抢占其他设备地址。
- **开机自启**：`/etc/init.d/linuxbox`（S99）在 `br-lan` 就绪后自动恢复网络与 sshd。
- **升级不丢系统**：重复运行安装包默认只升级程序与修复配置，不会覆盖已有 rootfs；`--reinstall` 才会清空重装。
- **高级设置**（页面底部）：cgroup v2 资源限制（内存 MB / CPU %，保存到 uci 并在重启后生效）、rootfs 快照备份与恢复（`linuxbox backup/restore/backups`，保存到数据目录 `backups/`）、子系统服务控制（自动探测 systemd / OpenRC `/etc/init.d`，支持启动/停止/设自启）
- **子系统主机名**：独立 UTS 命名空间，默认 `linuxbox`；页面「高级设置 → 主机名」或 `linuxbox hostname <名称>` 自定义，子系统内 `hostname` / 提示符 / 网页终端显示子系统主机名，宿主 OpenWrt 主机名不受影响
- **服务控制**：OpenRC / init.d 系统可启停与设自启；systemd 发行版（openEuler / Ubuntu / Fedora / Rocky / Anolis / openSUSE）列出 systemd 单元并可离线「设自启」（写/删 wants 软链，`sshd` 可启停）；Void (runit) 支持 `/var/service` 自启软链
- **子系统日志**：页面「子系统日志」卡片 / `linuxbox logs [源] [行数]`，查看 LinuxBox 宿主日志（`logread -e linuxbox`）、内核 dmesg 及子系统 `/var/log/` 下文本日志

## 快速使用

```sh
# 安装 / 升级程序与 LuCI 页面（在 OpenWrt 上以 root 运行；全新设备不会自动装系统，随后打开页面选系统与硬盘）
sh linuxbox-0.9.0.run

# 安装或切换到指定系统（命令行）
sh linuxbox-0.9.0.run --os alpine --ver 3.22.8
sh linuxbox-0.9.0.run --os ubuntu --ver 22.04.5 --reinstall
sh linuxbox-0.9.0.run --os openeuler --ver 24.03     # openEuler 24.03 LTS SP4
sh linuxbox-0.9.0.run --os openeuler --ver 22.03     # openEuler 22.03 LTS SP4（经典 LTS）
sh linuxbox-0.9.0.run --os openeuler --ver 26.09     # openEuler 26.09 创新版（最新）
sh linuxbox-0.9.0.run --os anolis --ver 8.10         # Anolis OS 8.10 LTS（兼容 RHEL 8）
sh linuxbox-0.9.0.run --os anolis --ver 23.5         # Anolis OS 23.5
sh linuxbox-0.9.0.run --os rocky --ver 9             # Rocky Linux 9 LTS（10 / 8 同理）
sh linuxbox-0.9.0.run --os opensuse --ver 16.0       # openSUSE Leap 16.0 LTS（16.1 / tumbleweed 同理）
sh linuxbox-0.9.0.run --os arch --ver rolling        # Arch Linux（滚动更新，无 LTS）

# 查看自动识别到的硬盘（JSON，含容量/可用空间/是否已挂载/是否当前使用）
linuxbox disks

# 安装到指定硬盘（硬盘 ID 来自 linuxbox disks，也可以是页面下拉选择）
linuxbox install alpine 3.22.8 '' 1 'dev:/dev/sdb'
sh linuxbox-0.9.0.run --os ubuntu --ver 24.04.5 --disk 'mnt:/mnt/sdb1'

# 查看状态与 IP
linuxbox status
linuxbox ip

# 直接 SSH 登录（密码与 OpenWrt root 相同，之后可在页面单独修改）
ssh root@<子系统IP>

# 进入终端 / 执行命令
linuxbox shell
linuxbox exec "apt-get update && apt-get install -y nginx"
linuxbox exec "nginx"

# 修改子系统 root 密码
linuxbox passwd 'NewPassword'

# 后台安装 / 重装（与页面使用同一入口）
linuxbox install ubuntu 22.04.5 '' 1
linuxbox install-stop

# 停止 / 启动 / 重启（停止不会删除 rootfs）
linuxbox stop
linuxbox start
linuxbox restart

# 文件管理（宿主文件：签发访问令牌、浏览、偏好设置）
linuxbox fm token 43200                    # 签发 12 小时有效的 CGI 访问令牌（JSON）
linuxbox fm nav                            # 快速访问 / 磁盘概览（JSON）
linuxbox fm list /etc/config               # 列目录
linuxbox fm prefs --view list --hidden 0   # 默认视图 / 是否显示隐藏文件 / 允许系统目录等
# 数据卷（宿主目录 bind mount 进子系统；* 表示全部子系统）
linuxbox volume add --name share --src /mnt/mmcblk0p6/share --dst /mnt/share/share --mode rw --subs '*'
linuxbox volume list
linuxbox volume set vol_ab12cd --mode ro          # 运行中立即切换只读
linuxbox volume rm vol_ab12cd                     # 仅卸载并移除配置，不删源文件

# 容量总览与清理（JSON；清理前会显示可释放空间）
linuxbox storage overview
linuxbox storage clean backups-keep 3             # 每个子系统保留最新 3 份备份
linuxbox storage clean backups-older 30           # 删除 30 天前的备份
linuxbox storage clean caches alpine3228          # 清理指定子系统的包管理器缓存（省略 ID 为全部）
linuxbox storage clean sandbox-cache              # 清理沙箱基础环境缓存
linuxbox storage clean sandbox-logs               # 清理已结束沙箱的日志

# 卸载并清理虚拟网络与数据目录
sh linuxbox-0.9.0.run --uninstall
# 或
linuxbox uninstall            # 加 --keep-data 保留 /opt/linuxbox
```

LuCI 页面位于 **服务 → LinuxBox 子系统**（`/cgi-bin/luci/admin/services/linuxbox`）。安装/升级后首次访问需重新登录 LuCI 以刷新菜单与 ACL。

## iStore 软件商店与 .run 安装包

### 一个 `.run` 搞定 24 / 25 与 iStore 卡片

`dist/linuxbox-0.9.0.run` 是**通用自解压包**：同一份文件同时支持 OpenWrt 24.x（opkg）与 25.x（apk），安装器按 `/etc/apk/arch` 自动识别宿主包管理器，不需要分不同版本、不同架构的包。`.run` 载荷内嵌标准软件包，安装时直接调用宿主包管理器安装（24.x 用 `opkg install` 安装 ipk，25.x 用 `apk add --allow-untrusted` 安装 apk）：

- 软件包登记进系统包数据库（`opkg list-installed` / `apk info` 可见 `luci-app-linuxbox` 与 `app-meta-linuxbox`）；
- iStore 应用清单与会图标随 `app-meta-linuxbox` 包安装，并自动把 `/tmp/run/istore-meta` 软链指向宿主 meta 目录、清 iStore 已安装缓存。

因此装完后 **iStore → 已安装** 会直接出现「LinuxBox 子系统」卡片，点「打开」进入 LuCI 页面；卡片上的「卸载」也可以正常使用（会先停止子系统并清理虚拟网络与数据目录，再移除两个软件包）；命令行 `linuxbox uninstall` 同样可用（页面内不再提供卸载按钮，避免误触）。

### 软件包（上架 iStore 官方商店用）

除 `.run` 外，仓库同时提供标准 iStore 应用包（`dist/istore/`），供 iStore 服务器分发与上架官方商店使用：

| 文件 | 适用宿主 | 安装方式 |
|---|---|---|
| `luci-app-linuxbox_0.9.0-1_all.ipk` | OpenWrt 24.x / iStoreOS（opkg） | `opkg install` 或 iStore 手动安装 |
| `app-meta-linuxbox_0.9.0-1_all.ipk` | 同上 | 元数据包（使 LinuxBox 出现在 iStore“已安装应用”列表） |
| `luci-app-linuxbox_0.9.0-r1.apk` | OpenWrt 25.12+（apk-tools 3） / apk 版 iStoreOS | `apk add --allow-untrusted` 或 iStore 手动安装 |
| `app-meta-linuxbox_0.9.0-r1.apk` | 同上 | 元数据包 |

`SHA256SUMS` 包含以上 4 个文件的校验值。

**iStore 本地手动安装**：

- **最简单**：iStore → 手动安装 → 直接上传 `linuxbox-0.9.0.run`（一个文件通吃 24/25，并带卡片）。上传后只安装程序与 LuCI 页面，**不会自动下载/安装任何 Linux 系统**（避免默认落到空间不足的硬盘）：打开 LinuxBox 页面选择系统、版本和安装硬盘后再点「开始安装」；已装系统的设备重复运行只升级程序与页面、保留原有 rootfs。如需命令行一键直装，用 `sh linuxbox-0.9.0.run --os alpine --ver 3.22.8 [--disk dev:/dev/sdb1]`。
- **从商店方式（ipk/apk）**：按顺序上传主包 `luci-app-linuxbox_...ipk`（apk 宿主为 `...apk`）再上传元数据包 `app-meta-linuxbox_...ipk`（或 `.apk`）；与 `.run` 效果相同（`.run` 本身就是这两个包的打包封装），都支持 iStore 卡片上的「卸载」「升级」。

> 说明：
> - 主包仅依赖 `luci-base`（系统已装 LuCI 时即满足），其余运行依赖（`ip-full`、`kmod-veth`、`curl`、`xz-utils` 等）仍由安装器在首次安装子系统时自动补齐。
> - `.apk` 为未签名包，适用于 iStore 手动安装（iStore 使用 `apk add --allow-untrusted`）或手动 `apk add --allow-untrusted`；正式上架需由 iStore 仓库统一签名。
> - `.run`、`.ipk`、`.apk` 都是包管理安装；无论从命令行 `linuxbox uninstall` 还是 iStore 卡片「卸载」，都会停止子系统、清理 netns/veth 与数据目录，再移除软件包（升级时不会清理数据目录）。

**上架到 iStore 官方商店**（已完成，可复用本仓库文件）：

- `istoreos/istore-repo`：`luci-app-linuxbox` 已上架（0.2.21，ipk + apk，`all`），见 PR #878；
- `istoreos/openwrt-app-meta`：`app-meta-linuxbox` 元数据已合并（#765 新增、#767 更新到 0.2.21），见 `applications/app-meta-linuxbox/`；本仓库 `src/istore/app-meta-linuxbox/` 为源文件，其中 `Makefile` 的 `PKG_RELEASE` 以平台仓库为准（上架后已提升为 `2`）。应用清单内容见 `src/istore/app-meta-linuxbox/linuxbox.json`。

> 注意：`openwrt-app-meta` 的平台 CI（`include/scan.mk`）用 `grep 'call (Build/DefaultTargets|BuildPackage|KernelPackage)'` 筛选 `Makefile`，`src/istore/app-meta-linuxbox/Makefile` 末尾已保留 `# $(eval $(call BuildPackage,$(PKG_NAME)))` 注释行，勿删，否则 feeds 扫描会跳过该目录、元数据包不会进入 APK 索引。

## 工作原理

```
                 局域网 192.168.x.0/24
                          │
                 ┌────────┴────────┐
                 │    br-lan 网桥   │  OpenWrt 192.168.x.1
                 └────────┬────────┘
                          │ lb-host（仅作桥成员，不配 IP）
                    veth 虚拟网线
                          │ lb-linux（netns: linuxbox，MAC 02:4c:42:xx:xx:xx）
                 ┌────────┴────────┐
                 │  独立 netns      │
                 │  Ubuntu / Alpine │  192.168.x.y（DHCP 获取）
                 │  sshd / nginx…   │  /opt/linuxbox/rootfs
                 └─────────────────┘
```

- `ip netns add linuxbox` 创建独立网络命名空间（独立网卡、IP、路由表、socket 端口空间）。
- 一对 veth 虚拟网线：宿主端 `lb-host` 加入 `br-lan`，对端 `lb-linux` 放入 netns。
- netns 内运行 `udhcpc`（使用项目自带的 `udhcpc.script`），从 OpenWrt 的 dnsmasq 获取局域网 IP、网关和 DNS，并写入子系统 `/etc/resolv.conf`。
- chroot 运行 rootfs。**每次启动都先清理再强制重建挂载**：`/proc`、`/sys` 为 proc/sysfs；`/dev` 为独立 `tmpfs` 并 `mknod` 出完整设备节点（`null/zero/full/random/urandom/tty/console` 及 `fd/std*` 软链），不 bind 宿主精简 `/dev`；`/dev/pts` 为独立 `devpts`（`ptmxmode=0666`）。挂载后会自检设备节点与 `/proc` 是否真实可见，否则回滚报错。
- 子系统内安装 `openssh-server`、`iproute2`、`curl` 等基础包并启动 `sshd`：
  - Ubuntu / Debian：清华 apt 源（`ubuntu` / `debian`、`debian-security` 路径自动替换）；
  - Alpine：阿里云 HTTPS 源（路径必须带 `v` 前缀，如 `alpine/v3.22/main`）；
  - Fedora：清华 `fedora/releases/<ver>/Everything` + `updates` 仓库，gpgkey 指向镜像内自带 key；
  - Rocky：阿里云 `rockylinux/<ver>/BaseOS|AppStream` 仓库（10 / 9 / 8 同一结构）；Rocky 10 容器镜像只带 `microdnf`，安装器自动识别（`dnf` → `dnf5` → `microdnf`）；
  - openEuler：`openeuler/openEuler-<版本>/OS|everything` 仓库（替换官方 repo 与 metalink），24.03 / 22.03 / 25.09 使用阿里云，26.09 因阿里云尚未同步使用清华（`IMG_REPO` 可切换），gpgkey 指向镜像内自带 key；
  - Anolis OS：8.10 使用 `anolis/8.10/BaseOS|AppStream/<arch>/os` 仓库（RHEL 8 兼容结构），23.5 使用 `anolis/<ver>/os|updates/<arch>/os` 仓库；gpgkey 指向镜像内自带 `RPM-GPG-KEY-ANOLIS`；
  - openSUSE：删除镜像内 libzypp 服务（`services.d/openSUSE.service`，否则刷新时会覆盖仓库配置），改为清华 `opensuse/distribution/leap/<ver>/repo/oss/$basearch`（16.x 维护更新合并在该仓库）；Tumbleweed 使用 `opensuse/tumbleweed/repo/oss/`（元数据在仓库根目录，不带 `$basearch`）；
  - Arch：清华 / 阿里云 `archlinux/$repo/os/$arch` 镜像（arm64 的 Arch Linux ARM 使用 `archlinuxarm/$arch/$repo`）；关闭 pacman 7 的 Landlock 沙箱与 `CheckSpace`（OpenWrt 内核未开启 Landlock、chroot 内切换 `alpm` 用户会失败，且缓存目录挂载点检测不可用），并执行 `pacman-key --init --populate archlinux`（arm64 同时导入 `archlinuxarm` 密钥环）。
- 基础镜像自带 `curl-minimal`（与 `curl` 包冲突）时（如 Rocky 9），安装器检测到 `/usr/bin/curl` 已存在便不再显式安装 `curl` 包。
- 刚获取 DHCP 租约时 DNS 可能尚未就绪：包管理阶段失败自动重试（最多 3 次）；`resolv.conf` 由 udhcpc 回调以 `644` 权限写入（apt 的 `_apt` 沙箱用户需要可读，否则会出现 `Temporary failure resolving`），安装器与 `linuxbox` 统一 `umask 022` 避免从 LuCI 启动时继承受限 umask。
- root 密码：安装时从 OpenWrt `/etc/shadow` 同步哈希；之后由 `linuxbox passwd` 或页面通过子系统内 `chpasswd` 单独设置。

### 安装硬盘（自动识别与选择）

页面「安装硬盘」下拉框与 `linuxbox disks` 使用同一套扫描逻辑（`/sys/class/block` + `/proc/self/mountinfo` + 文件系统魔数识别），不依赖 `lsblk` / `blkid` / `block-mount`：

| 类型 | 识别对象 | 数据目录 | 说明 |
|---|---|---|---|
| `internal` | 内置存储：`/opt` 所在文件系统（overlay 根取 `/overlay` 所在分区） | `/opt/linuxbox` | 默认，显示物理盘符、文件系统与剩余空间 |
| `mnt:<挂载点>` | 已挂载的外置/数据分区（如 `/mnt/sdb1`） | `<挂载点>/linuxbox` | 直接使用现有挂载点，不改变原挂载方式 |
| `dev:<设备>` | 存在但未挂载的分区（或整盘直接格式化的盘） | `/mnt/lbx-<设备名>/linuxbox` | 选中安装时自动挂载，并写入配置实现开机自动挂载 |
| `cur:<目录>` | 手工配置的其他 `data_dir` | 原目录 | 兼容已有自定义目录 |

- 支持直接安装的文件系统：`ext2/ext3/ext4`、`f2fs`、`xfs`、`btrfs`；`vfat/exfat/ntfs` 会列出但置灰并提示需格式化为 `ext4/f2fs`（Linux rootfs 需要符号链接与权限位）；未格式化的盘、<32MB 的引导/保留分区、swap 分区不显示。
- 页面下拉框实时显示每块盘的型号、盘符、文件系统、容量与可用空间；空间不足（按所选系统预计占用 + 100MB 计）或文件系统不支持的选项自动置灰并标注原因。
- **切换硬盘**：选择另一块盘安装时，新系统先下载解压到目标盘，旧系统在切换前继续运行；安装成功后配置原子切换到新 `data_dir`，清理原位置（旧 rootfs / 数据目录）并把旧数据盘恢复为未挂载；原硬盘上的其他文件不受影响。
- **开机自动挂载**：外部数据盘信息记录在 `/etc/config/linuxbox`（`disk_dev` / `disk_mnt` / `disk_fs` / `disk_uuid` / `disk_managed`）。`linuxbox start` 会在开机时检查并挂载数据盘；ext 分区附带 UUID，盘符发生变化（如 `sdb` 变 `sdc`）时按 UUID 找回并自动修正 `disk_dev`。
- 安装期间取消或失败（切换配置之前）：只清理目标盘上的半成品 `rootfs.new` 与临时挂载，旧系统与数据保持原样。
- 卸载（`linuxbox uninstall`）：删除当前数据目录；若数据盘由 LinuxBox 自动挂载到 `/mnt/lbx-*`，同时卸载该挂载点。用户自己挂载的目录（如 `/mnt/sdb1`）保持原样。

### 卸载重装不冲突的机制

| 风险点 | 处理方式 |
|---|---|
| 残留 netns / veth 导致创建失败 | `start` 前先 `cleanup_net`：结束 netns 内进程 → 删 `lb-host`/veth → `ip netns del` → 清理 `/var/run/netns` 残留 |
| 进程占用挂载点 | 先 `kill -TERM` → 超时 `kill -KILL` netns 内全部进程；再循环 `umount`（失败时 lazy umount）直到 `/proc/mounts` 干净 |
| 旧版本挂载残留（如 512k noexec 的 `/dev`） | 不再用“已挂载就跳过”，启动时强制卸载并重建，且挂载后做可见性自检 |
| DHCP 地址冲突 | MAC 由 `br-lan` MAC 确定性派生并保存在 UCI 配置中（`02:4c:42:xx:xx:xx`，本地管理地址）；同一设备重装仍是同一 MAC，DHCP 只会分配给它自己的租约；卸载后网卡消失，不会占用地址或产生 ARP 冲突 |
| 端口与 OpenWrt 冲突 | netns 拥有独立协议栈；OpenWrt 的 22/80/443/53 与子系统内的同号端口互不影响 |
| 与宿主/局域网互通 | veth 桥接到 `br-lan`，二层直通；不使用 macvlan，因此没有“宿主无法访问容器 IP”的问题 |
| 开机后未恢复 | init 脚本注册 S99，在 network/dnsmasq 之后执行 `linuxbox start`；即使 boot 时 DHCP 慢，等几秒也会拿到地址 |

### 新增 ARM 实机实测（v0.5.12，ImmortalWrt 25.12 aarch64 `192.168.1.1`，2GB 内存，数据盘 111.7GB ext4）

| 测试项 | 结果 |
|---|---|
| 主机名（UTS 隔离） | `linuxbox hostname mybox` → 子系统 `hostname` / SSH 登录 / 网页终端（`root@mybox:~#`）显示 `mybox`；宿主 `/proc/sys/kernel/hostname` 仍为 `ImmortalWrt`；ssh 进程在独立 UTS（`/proc/<pid>/ns/uts` 与宿主不同） |
| 服务控制 · systemd（openEuler 24.03） | `linuxbox services` 列出 19 个 systemd 单元（含 sshd.service 运行中/已设自启）；`service disable/enable sshd.service` 写删 `multi-user.target.wants` 软链生效；非 sshd 服务启停提示不可用 |
| 服务控制 · runit（Void） | `linuxbox services` 列出 22 个 `/etc/sv` 服务（manager=runit）；`service enable/disable` 写删 `/var/service` 软链 |
| 安装 Void Linux（xbps，aarch64） | 下载 45.8MB ROOTFS 校验通过 → 解压 → xbps 源改清华镜像 → `xbps-install -Sy xbps` 自我更新（0.59.2→0.60.7）→ 安装 curl/iproute2 → SSH 登录正常，`curl --version` 可用，主机名 `mybox` |
| 安装 Gentoo（portage，aarch64） | stage3 openrc 246MB 下载校验 → 解压 → portage 快照解压到 `/var/db/repos/gentoo` → `emerge net-misc/openssh` 编译安装（约 4–5 分钟）→ SSH 登录成功，`/etc/os-release` Gentoo Linux，服务列表 26 个 OpenRC 服务 |
| 安装 Alpine 3.22.8（aarch64） | 下载 4MB → apk 安装 openssh-server 等 → SSH 正常，hostname `mybox` |
| 安装 Ubuntu 26.04.1（aarch64） | apt 清华源安装成功，SSH 正常，hostname `mybox`；`linuxbox services` 26 个 systemd 单元（ssh.service / sshd.service 运行中） |
| stop/start 与 init.d 重启 | Gentoo 停启后 IP 不变（192.168.1.139）、hostname 保持 `mybox`、SSH 恢复；`/etc/init.d/linuxbox restart` 后宿主 hostname 仍 `ImmortalWrt` |
| 子系统日志 | `linuxbox logs` 列出源（linuxbox / kernel / /var/log/dnf.log 等）；页面「子系统日志」卡片可切换源并查看尾部 |

## 实测记录

### OpenWrt 24.10.8 x86_64 虚拟机（`192.168.101.1`，opkg，2GB 内存，8.5GB 磁盘）

| 测试项 | 结果 |
|---|---|
| 全新安装 Ubuntu 24.04.5 | 自动装依赖、下载校验、建网、装 SSH 全部成功，约 45s；获得 `192.168.101.200/24` |
| 全新安装 Alpine 3.22.8 | 下载 3.6MB 校验通过，`apk update` + 装 openssh-server/iproute2/curl 成功，SSH 正常 |
| 全新安装 Ubuntu 22.04.5（从 Alpine 切换） | 成功切换，`/etc/os-release` 为 Ubuntu 22.04.5 LTS，apt 可用，SSH 密码同步为 OpenWrt root 密码 |
| 同系统强制重装（Ubuntu 22.04.5） | 清空重装成功，IP 不变，SSH 正常 |
| 修改 root 密码 | `linuxbox passwd` 后用新密码 SSH 登录成功，OpenWrt 侧密码不受影响 |
| 停止 / 启动 | 停止后 netns、veth、全部挂载点清理干净；启动后拿到同一 IP，SSH 恢复 |
| 卸载后全新安装 | `linuxbox uninstall` 删除文件、配置、页面、netns、veth；重新安装成功，无网络冲突 |
| 端口隔离 | OpenWrt `.1:22` 为 Dropbear，子系统 `.200:22` 为 OpenSSH；子系统内 nginx:80 不影响宿主 LuCI |
| 多系统实测（v0.2.3） | 见下表：Ubuntu 26.04.1 / Debian 13 / Debian 12 / Fedora 45 / Rocky Linux 10 均通过 CLI 与页面完成安装、SSH 登录与软件包安装验证 |
| 国产发行版实测（v0.2.4） | 见下表：openEuler 24.03 LTS SP4 / 25.09、Anolis OS 23.5 均完成安装、SSH 登录与 `dnf install` 验证 |
| LTS 版本实测（v0.2.5） | 见下表：Rocky Linux 9 / 8、openEuler 22.03 LTS SP4、Anolis OS 8.10 LTS 均完成安装、SSH 登录与 `dnf install jq` 验证 |
| openSUSE / Arch 实测（v0.2.6） | 见下表：openSUSE Leap 16.0 / 16.1、Tumbleweed 与 Arch Linux rolling 均完成安装、SSH 登录与 `zypper / pacman install jq` 验证 |
| 整机重启 | 开机约 20s 后 `S99linuxbox` 自动启动并拉起 sshd，SSH 恢复 |
| 硬盘自动识别 | 挂载 2GB 测试盘：未格式化时列出并置灰提示“未格式化”；`mkfs.ext4` 后自动识别为 ext4、显示容量与 UUID，页面下拉框、`linuxbox disks` 与 `info.disks` 一致 |
| 选择外置盘安装 | 页面下拉选择 `dev:/dev/sdb`（未挂载）→ 确认弹窗显示安装位置 → 自动挂载到 `/mnt/lbx-sdb` 并完成 Alpine 3.22.8 安装，SSH 正常；安装过程中选中项不跳回内置盘 |
| 切换硬盘与清理 | 外置盘 → 内置盘重装 Ubuntu 24.04.5：成功后 `/mnt/lbx-sdb/linuxbox` 被删除并自动卸载、原 `/opt/linuxbox` 被清理；再切回外置盘同样成功 |
| 已挂载外置盘重装 | 对当前 `mnt:/mnt/lbx-sdb` 再次重装 Alpine 3.22.8 成功，挂载归属标记保持正确 |
| 开机自动挂载 / 盘符漂移 | 停止并卸载数据盘，把配置中的 `disk_dev` 改为不存在的 `/dev/sdz` 后 `linuxbox start`：按 UUID 找回到 `/dev/sdb`、自动挂载 `/mnt/lbx-sdb` 并启动成功，同时回写 `disk_dev=/dev/sdb` |
| 卸载外置盘 | `linuxbox uninstall` 删除 `/mnt/lbx-sdb/linuxbox`、卸载并移除 `/mnt/lbx-sdb`，netns/veth/配置/页面全部清理 |
| 页面交互回归（v0.2.13–v0.2.21） | Chromium/Edge 自动化：9 个系统全部平铺展开且详情常显、选中切换、草稿恢复/清除、弹窗 ARIA/焦点/Esc/遮罩防误关、页面安装 Alpine 3.22.8（占位→进度→日志节点不重建→回到底部→完成）、启停/重启乐观反馈与确认、改密显隐/校验/复制、离线过期提示与恢复、`visibilitychange` 暂停、`prefers-reduced-motion`、取消安装任务、深色模式、390px 移动端、卸载欢迎卡；SSH 终端弹窗自动连接、xterm.js 内直接输入（无输入框）与 `tty`=/dev/pts/N、echo/变量/引号/`cd` 持久化、清屏、`jobs` 作业控制、Ctrl+C 中断长命令、点遮罩与 Esc 不关闭、`exit` 断线重连、仅右上角关闭并清理会话与后端端口、停止后按钮禁用/启动后恢复；全程无页面 JS 报错 |

#### 多发行版实测（v0.2.3，同一台 OpenWrt 24.10.8 x86_64 测试机）

| 系统 | 安装方式 | 结果 |
|---|---|---|
| Ubuntu 26.04.1 LTS | 页面选择安装 / CLI | 下载 34.1 MB 校验通过，`apt-get update` + 安装 openssh-server/iproute2/curl 成功；`/etc/os-release` 为 `Ubuntu 26.04.1 LTS`，apt 3.2.0，rootfs 427 MB，SSH 登录正常，`info.family=apt` |
| Debian 13 (trixie) | 页面选择安装 / CLI | LXC 目录解析最新时间戳 + `SHA256SUMS` 校验通过，下载 ~91 MB，解压 `rootfs.tar.xz` 成功，apt 3.0.4，rootfs 519 MB，SSH 登录正常，`info.family=apt` |
| Debian 12 (bookworm) | CLI | 安装成功，rootfs 516 MB，SSH 正常 |
| Fedora 45 | 页面选择安装 / CLI | OCI 镜像（Minimal 45-1.4）下载 55.2 MB 校验通过，解压取 rootfs 层成功；清华仓库 `dnf makecache` + `dnf install` 53 个包成功，rootfs 363 MB，`dnf install jq` 可用，SSH 登录正常，`info.family=dnf` |
| Rocky Linux 10 | 页面选择安装 / CLI | OCI 镜像下载 42.9 MB 校验通过，自动识别 `microdnf` 并完成 `makecache` / 安装 26 个包，rootfs 159 MB，`microdnf install jq` 可用，SSH 登录正常，`info.family=dnf` |
| 页面切换顺序 | Fedora 45 → Debian 13 → Rocky Linux 10 → Fedora 45 → Ubuntu 26.04.1 | 每次切换均成功，IP 保持 `192.168.101.200`，旧系统清理干净，页面卡片/版本卡/图标与浅色深色模式正常，卡片间距 16px、无渐变 |
| 回归 | 卸载重装、密码同步、`info` / `catalog` / `disks` | 均正常；`catalog` 输出 5 个系统（Ubuntu / Debian / Alpine / Fedora / Rocky）及各自版本与大小 |

> 排查记录：页面安装 Debian 13 时曾稳定出现 apt `Temporary failure resolving`，而同时间 `curl` / `getent` 正常、SSH 命令行安装正常。定位为从 LuCI(rpcd) 启动的安装器继承了 `umask 077`，udhcpc 回调写出的 `/etc/resolv.conf` 为 `600`，apt 的 `_apt` 沙箱用户无法读取；修复为 `resolv.conf` 显式 `chmod 644`，并在 `linuxbox` / `install.sh` 统一 `umask 022`，同时安装阶段失败自动重试。修复后页面安装 Debian 13 一次通过。

#### 国产发行版实测（v0.2.4，同一台 OpenWrt 24.10.8 x86_64 测试机）

| 系统 | 安装方式 | 结果 |
|---|---|---|
| openEuler 24.03 LTS SP4 | 页面选择安装 / CLI | 下载 43.7 MB 校验通过，按 `manifest.json` 解压 docker save 层成功；阿里云 OS + everything 仓库 `dnf makecache` + 安装 openssh-server/iproute/curl/iputils/procps-ng/hostname 成功，rootfs 302 MB，`dnf install jq` 可用，SSH 登录正常，`/etc/os-release` 为 `openEuler 24.03 (LTS-SP4)`，`info.family=dnf` |
| openEuler 25.09 | CLI | 下载 47.9 MB 校验通过，dnf 安装与 SSH 正常，rootfs 279 MB，`dnf install jq` 可用，`info` 为 `openeuler/25.09`、`family=dnf` |
| Anolis OS 23.5 | CLI | 下载 316.9 MB 校验通过，纯 rootfs tar 直接解包；阿里云 os + updates 仓库 `dnf makecache` + 安装 openssh-server 等成功，rootfs 398 MB，`dnf install jq` 可用，SSH 登录正常，`/etc/os-release` 为 `Anolis OS 23.5`，`info.family=dnf` |
| 页面巡检 | 7 个系统卡片 + “更多系统”占位卡 | openEuler / Anolis 卡片与图标正常显示，openEuler 显示 24.03 LTS SP4 / 25.09 两个版本，Anolis 显示 23.5；卡片间距 16px、无渐变、无页面报错，浅色 / 深色截图正常 |
| 回归 | `catalog` / `info` / 切换安装 | `catalog` 输出 7 个系统（Ubuntu / Debian / Alpine / Fedora / Rocky / openEuler / Anolis）；页面安装 openEuler 24.03 成功，IP 保持 `192.168.101.200` |

> 排查记录：openEuler `docker_img` 的 `manifest.json` 中 `Layers` 为文件名数组，最初用 `grep -o '"[^"]*"'` 提取时把键名 `"Layers"` 也当作一层导致解压失败；改为只匹配 `"\.tar"` 文件名后一次通过。

#### 新增 LTS 版本实测（v0.2.5，同一台 OpenWrt 24.10.8 x86_64 测试机）

| 系统 | 安装方式 | 结果 |
|---|---|---|
| openEuler 22.03 LTS SP4 | CLI + 页面选择安装 | 下载 40.7 MB 校验通过（docker save 归档），阿里云 OS + everything 仓库安装成功，rootfs 274 MB，`dnf install jq` 可用，SSH 正常，`info` 为 `openeuler/22.03`、`family=dnf` |
| Anolis OS 8.10 LTS | CLI | 下载 210.6 MB 校验通过（docker save 归档，两层 tar），按 `manifest.json` 解包；`BaseOS` + `AppStream` 仓库安装成功，rootfs 375 MB，`dnf install jq` 可用，SSH 正常，`info` 为 `anolis/8.10`、`family=dnf` |
| Rocky Linux 9 (9.9 Blue Onyx) | CLI | OCI 镜像下载 64.5 MB 校验通过，rootfs 266 MB；自动跳过与 `curl-minimal` 冲突的 `curl` 包后安装成功，`dnf install jq` 可用，SSH 正常，`info` 为 `rocky/9`、`family=dnf` |
| Rocky Linux 8 (8.10 Green Obsidian) | CLI | 下载 `.tar.xz` 镜像 44.1 MB 校验通过并解包成功，rootfs 468 MB；`BaseOS` + `AppStream` 仓库安装成功，`dnf install jq` 可用，SSH 正常，`info` 为 `rocky/8`、`family=dnf` |
| 页面巡检 | 7 个系统卡片 + “更多系统” + 17 个版本卡 | Rocky 显示 10 / 9 / 8 三个 LTS 版本，openEuler 显示 24.03 / 22.03 / 25.09，Anolis 显示 8.10 / 23.5；无页面报错、图标正常、卡片间距 16px、无渐变，浅色 / 深色截图正常 |
| 回归 | 最终安装包升级 / 页面切换 | 页面从 Rocky 8 切换到 openEuler 22.03 成功，IP 保持 `192.168.101.200`；`dist/linuxbox-0.2.5.run` 升级安装成功，`linuxbox version` 为 0.2.5，`catalog` 输出 7 系统 17 版本 |

> 排查记录 1：Rocky 9 容器镜像自带 `curl-minimal`，直接 `dnf install curl` 报包冲突（`curl-minimal conflicts with curl`）。修复为安装包列表动态判断：`/usr/bin/curl` 已存在时不再显式安装 `curl` 包。

> 排查记录 2：Rocky 8 镜像从阿里云下载时连接在 32MB 处停滞，安装器原下载命令无速度检测会一直等待。修复为 `curl` 增加 `--speed-limit 2048 --speed-time 30 --retry 2`，低速卡住时自动中断并切换备用源；同时为 Rocky（10 / 9 / 8）与 Anolis 8.10 增加南京大学镜像源（`mirrors.nju.edu.cn`）、Rocky 8 增加 SJTUG 镜像源。

#### 新增 openSUSE / Arch 实测（v0.2.6，同一台 OpenWrt 24.10.8 x86_64 测试机）

| 系统 | 安装方式 | 结果 |
|---|---|---|
| openSUSE Leap 16.0 LTS | CLI | 下载 42.4 MB 校验通过，zypper 从清华源刷新并安装 openssh-server / iproute2，rootfs 353 MB，`zypper install jq` 可用，SSH 正常，`info` 为 `opensuse/16.0`、`family=zypper` |
| openSUSE Leap 16.1 | CLI | 下载 39.4 MB 校验通过，安装成功，SSH 与 zypper 正常；`info` 为 `opensuse/16.1` |
| openSUSE Tumbleweed | CLI | 下载 45.8 MB 校验通过（zstd 压缩元数据的仓库），安装成功，`zypper install jq` 可用，SSH 正常，`info` 为 `opensuse/tumbleweed`、`family=zypper` |
| Arch Linux rolling | CLI + 页面选择安装 | 下载 179.1 MB 校验通过，pacman 密钥环初始化、同步源与安装 openssh / iproute2 成功，rootfs 813 MB，`pacman -S jq` 可用，SSH 正常，`info` 为 `arch/rolling`、`family=pacman` |
| 页面巡检 | 9 个系统卡片（3×3）+ 20 个版本卡 | openSUSE 显示 16.0 / 16.1 / tumbleweed，Arch 显示 rolling；图标、浅色 / 深色、16px 间距、无渐变、无页面报错均通过（原“更多系统”占位卡已移除，正好 3×3 排列） |
| 回归 | 最终安装包升级 | `dist/linuxbox-0.2.6.run` 升级安装成功，`linuxbox version` 为 0.2.6，`catalog` 输出 9 系统 20 版本 |

> 排查记录 1：openSUSE Leap 16 没有独立的 `update/leap/16.0` 仓库（镜像站只到 15.6），维护更新合并发布在 `repo/oss` 中；最初配置的 update 仓库返回 404 导致 `zypper refresh` 失败，去掉后正常。Tumbleweed 的 `repo/oss` 元数据位于仓库根目录，baseurl 不能带 `$basearch`。

> 排查记录 2：openSUSE 16 的 zypper 1.14.101 不支持 `install --no-recommends`（报 `The flag --no-recommends is not known.`），移除该参数后安装成功。

> 排查记录 3：Arch 的 LXC 镜像未初始化 pacman 密钥环，需先 `pacman-key --init` 并 `pacman-key --populate archlinux`；pacman 7 默认启用 Landlock 沙箱并切换到 `alpm` 用户下载，在 OpenWrt 内核 / chroot 下报 `restricting filesystem access failed because Landlock is not supported by the kernel!` 与 `switching to sandbox user 'alpm' failed!`，在 `pacman.conf` 中取消注释 `DisableSandboxFilesystem` / `DisableSandboxSyscalls` 后解决。

> 排查记录 4：pacman 开启 `CheckSpace` 时报 `could not determine cachedir mount point /var/cache/pacman/pkg`（子系统 chroot 下缓存目录挂载点检测失败），将 `pacman.conf` 中 `CheckSpace` 注释后安装正常；另外 arm64 的 Arch 镜像实际为 Arch Linux ARM（`ID=archarm`），使用 `archlinuxarm` 仓库并需导入 `archlinuxarm` 密钥环。

#### 新增 openEuler 26.09 创新版实测（v0.2.12，同一台 OpenWrt 24.10.8 x86_64 测试机）

| 项目 | 结果 |
|---|---|
| 镜像 | 官方 `docker_img/openEuler-docker.x86_64.tar.xz`（48,326,032 字节，SHA256 `875c691f…d0ea`，ARM64 为 `818f5121…52c6`）；与 24.03 / 25.09 同构（docker save 归档，单层 rootfs tar），安装器现有分支直接兼容 |
| CLI 安装 | 下载 46.1 MB 校验通过，按 `manifest.json` 解包成功；清华 `openEuler-26.09/OS|everything` 仓库 `dnf` 安装 openssh-server / iproute / curl 等成功，rootfs 270 MB，启动子系统后 `linuxbox info` 为 `openeuler/26.09`、`family=dnf`，IP `192.168.101.200` |
| 软件源与扩展 | `/etc/yum.repos.d/linuxbox-openeuler.repo` 指向清华 `openEuler-26.09`（阿里云暂无 26.09 目录，已增加 `IMG_REPO` 按版本切换）；`dnf install jq` 成功（`jq-1.8.2-1.oe2609`） |
| SSH | `ssh root@192.168.101.200` 正常登录，`/etc/os-release` 为 `openEuler 26.09` |
| 页面端到端安装 | 从 Alpine 3.22.8 切换：页面选择 openEuler → 26.09 创新版 → 确认，进度 25%/80%/100% 正常，最终 `openEuler 26.09 创新版` 安装成功，无页面报错 |
| 页面巡检 | 9 个系统卡片 + 21 个版本卡；openEuler 显示 24.03 / 22.03 / 26.09 / 25.09 四个版本（26.09 标记“当前系统”，25.09 标签改为“25.09 创新版”）；浅色 / 深色、16px 间距、无渐变、无报错通过 |
| ARM64 | 26.09 aarch64 镜像已核对目录、官方 `sha256sum`（`818f51218e547f88e884b1cd4a6a90a378c427e15f202655470a6230928852c6`）与大小（45,310,480 字节），结构同 x86_64，未在 ARM 实机安装 |

> 说明：在 Hyper-V 测试环境中，需要为虚拟机接入 `OWRT-LAN` 的网卡开启 **MAC 地址欺骗**，否则 Hyper-V 交换机会丢弃子系统独立 MAC 的帧。物理 OpenWrt 设备无此限制。

### OpenWrt 25.12.4 兼容性验证（`apk` 3.0.5 / apk-tools 3）

用官方 `openwrt-25.12.4-x86-64-rootfs.tar.gz` 在同一台测试机上建立 chroot 环境验证（完整使用 25.12 的 apk、ip-full、curl、busybox 与 uci）：

| 测试项 | 结果 |
|---|---|
| 包管理器识别 | 安装器识别为 `apk` 宿主（`pkgmgr=apk`），`apk update/add` 正常，自动补齐 `ca-bundle` |
| 依赖安装 | `apk add ip-full` 成功（25.12 中 `ip-tiny` 与 `ip-full` 冲突时先移除，失败再回退） |
| 在 25.12 环境安装 Alpine 3.22.8 | 下载校验、解压、建 netns/veth、DHCP 获取 `192.168.101.200/24`、`apk add openssh-server iproute2 curl ca-certificates`、root 密码设置全部成功 |
| SSH 登录 | 用 25.12 环境下的 `linuxbox passwd` 改密码后，`ssh root@192.168.101.200` 登录 Alpine 3.22.8 成功 |

### ARM / 32 位支持验证

- 内置目录在 `x86_64` / `aarch64` / `armv7l` / `armv6l` / `i686` 下逐一生成并校验 JSON；`riscv64` 等未知架构正确返回不支持。
- 各架构镜像（Ubuntu 24.04/22.04 armhf、Alpine 3.22/3.20 的 armv7/armhf/x86）均已从实际使用的清华 / 阿里云镜像站下载并核对内置 SHA256 与文件大小，ELF 架构与 `os-release` 校验一致。
- openSUSE（16.0 / 16.1 / Tumbleweed）的 arm64 镜像与 Arch Linux ARM（arm64）镜像已核对目录结构、`os-release` 与软件源可用性（openSUSE arm64 仓库、`archlinuxarm/aarch64` 的 `core.db` / `extra.db` 均返回 200），未在 ARM 实机安装。
- 页面在“仅 Alpine 架构”（如 armv6）下自动只展示 Alpine、默认选中 Alpine，并显示不支持 Ubuntu 的原因提示。
- 未在 ARM 实体路由器上做整机实测；架构相关代码路径通过镜像内容、目录映射与安装器逻辑验证。

## 系统要求

- OpenWrt 24.x（opkg）或 25.x（apk）/ iStoreOS；需要 `br-lan` 网桥和 dnsmasq DHCP 服务器
- 架构：`x86_64` / `aarch64`（Ubuntu / Debian / Alpine / Fedora / Rocky / openEuler / Anolis / openSUSE / Arch）、`armv7`（Ubuntu / Debian / Alpine）、`armv6` / 32 位 `x86`（仅 Alpine）
- 内核：支持 network namespace 与 veth（`kmod-veth` 可由安装器自动安装）
- 存储：数据目录默认 `/opt/linuxbox`（内置存储），也可在页面/CLI 选择已插入的外置硬盘；所选盘建议 ≥ 1GB 可用（Alpine 约 250MB、Ubuntu / Debian / openSUSE 约 600MB、Fedora / Rocky 约 450MB、openEuler 约 550MB、Anolis OS 约 650MB、Arch Linux 约 1GB），需要的数据盘文件系统为 `ext4` / `f2fs` / `xfs` / `btrfs`
- 内存：建议 ≥ 1GB
- 镜像源：Ubuntu（清华 / 官方）、Debian（清华 / 北外 LXC）、Alpine（清华 / 阿里云 / 官方）、Fedora（清华）、Rocky（阿里云 / 南京大学 / SJTUG / 官方）、openEuler（阿里云 / 清华）、Anolis OS（阿里云 / 南京大学 / 官方 OSS 或 openanolis）、openSUSE（清华 LXC / 官方 LXC）、Arch（清华 LXC / 官方 LXC；软件包用清华 / 阿里云），下载卡顿或校验失败自动切换下一源

## 构建

```sh
# 按顺序构建（.run 载荷内嵌 ipk 与 apk 软件包，所以先出包再打 .run）
sh build-istore.sh   # dist/istore/luci-app-linuxbox_<VER>-1_all.ipk、app-meta-linuxbox_<VER>-1_all.ipk
sh build-apk.sh      # dist/istore/luci-app-linuxbox_<VER>-r1.apk、app-meta-linuxbox_<VER>-r1.apk
sh build.sh          # dist/linuxbox-<VER>.run 与对应 .sha256（通吃 24 opkg / 25 apk）

# build-apk.sh 需在 Linux（WSL 也可）以 root 运行，脚本自带 Alpine minirootfs 提供 apk-tools 3.x 的 apk mkpkg；
# 若本机已有 apk 3.x 可设 APK_ROOT 跳过下载。生成的是未签名包（iStore 手动安装 / apk add --allow-untrusted 可用）。
# build.sh 发现 ipk 缺失会自动运行 build-istore.sh；apk 缺失时会提示先运行 build-apk.sh。
```

版本号在 `src/header.sh` 的 `VER=`，构建时自动同步到组件的 `VERSION=` 与 iStore 元数据版本号；每次构建会刷新 `dist/istore/SHA256SUMS`（同时包含 ipk 与 apk）。

## 项目结构

```
src/
  header.sh                          # .run 自解压头（安装 / --uninstall）
  payload/
    etc/init.d/linuxbox              # 开机自启（S99）
    usr/sbin/linuxbox                # 主命令：start/stop/exec/passwd/install/info/catalog/disks/uninstall
    usr/libexec/linuxbox/
      install.sh                     # 依赖、目标硬盘挂载、下载校验、解压、装 sshd、密码、进度任务
      catalog.sh                     # 镜像目录（系统 / 版本 / 镜像地址 / SHA256 / 大小）
      disks.sh                       # 硬盘自动识别、文件系统识别、UUID 查找
      sandbox.sh                     # 沙箱：netns/chroot/cgroup v2 一次性隔离运行脚本或二进制
      storage.sh                     # 存储：数据卷（bind mount）与容量统计 / 清理
      jobs.sh                        # 定时任务：周期调度、运行锁、状态与日志、crontab 标记块同步
      filemgr.py                     # 文件管理后端（CLI + CGI + 后台任务子进程）：浏览/读写/上传下载/压缩解压/软件包安装
      udhcpc.script                  # netns 内 DHCP 回调：配 IP/路由/DNS
      config.default                 # UCI 默认配置（data_dir、接口名、MAC、os/ver 等）
    usr/share/luci/menu.d/luci-app-linuxbox.json     # 菜单注册
    usr/share/rpcd/acl.d/luci-app-linuxbox.json      # ACL 授权
    www/luci-static/resources/view/linuxbox/main.js  # LuCI 页面
    www/linuxbox-storage-cgi                         # 存储 CGI（/cgi-bin/lbx-storage）
    www/linuxbox-jobs-cgi                            # 定时任务 CGI（/cgi-bin/lbx-jobs）
    www/linuxbox-filemgr-cgi                         # 文件管理 CGI（/cgi-bin/lbx-fm，导入 filemgr.py）
    www/linuxbox-sandbox-cgi                         # 沙箱 CGI（/cgi-bin/lbx-sandbox）
    www/luci-static/resources/app-icons/linuxbox.svg # 图标
  istore/
    app-meta-linuxbox/               # iStore 元数据包内容：linuxbox.json、logo.png、Makefile（上架 openwrt-app-meta 用，保留 BuildPackage 注释行）
    control/                         # ipk 包维护脚本（postinst / prerm / postrm）
build.sh                             # 构建 .run 自解压包（内嵌 ipk + apk 软件包，按宿主包管理器安装）
build-istore.sh                      # 构建 ipk 包（主包 + 元数据包）并刷新 SHA256SUMS
build-apk.sh                         # 构建 apk 包（OpenWrt 25.12+，未签名）
docs/screenshots/                    # README 界面预览截图（浅色 / 深色 × 未安装 / 已安装）
dist/                                # 构建产物
  linuxbox-<VER>.run / .sha256
  istore/                            # iStore 安装包（ipk ×2、apk ×2、SHA256SUMS）
```

## 配置项（`/etc/config/linuxbox`）

| 选项 | 默认值 | 说明 |
|---|---|---|
| `data_dir` | `/opt/linuxbox` | 数据目录（rootfs 位于 `$data_dir/rootfs`） |
| `namespace` | `linuxbox` | 网络命名空间名称 |
| `host_if` | `lb-host` | 宿主侧 veth 名称 |
| `guest_if` | `lb-linux` | netns 内 veth 名称 |
| `lan_if` | `br-lan` | 接入的局域网网桥 |
| `mac` | 自动派生 | 子系统 MAC（`02:4c:42:` + br-lan MAC 后三段） |
| `dhcp_timeout` | `25` | DHCP 等待秒数 |
| `os` / `ver` / `family` | 自动记录 | 当前已装系统及版本（页面据此展示“已安装”） |
| `custom_password` | `0` / `1` | 是否已单独设置过子系统 root 密码 |
| `disk_dev` | 空 | 所选外置数据盘设备（如 `/dev/sdb1`；内置存储时为空） |
| `disk_mnt` | 空 | 数据盘挂载点（如 `/mnt/sdb1` 或 `/mnt/lbx-sdb1`；内置存储时为空） |
| `disk_fs` | 空 | 数据盘文件系统（如 `ext4`） |
| `disk_uuid` | 空 | 数据盘 ext 分区 UUID（盘符变化时用于找回） |
| `disk_managed` | `0` | 挂载点是否由 LinuxBox 自动创建并负责卸载（`/mnt/lbx-*` 为 `1`） |
| `fm_home` | `/root` | 文件管理默认打开的主目录（必须是已存在的绝对路径，不能为 `/`；不存在时回退 `/`） |
| `fm_view` | `list` | 文件管理默认视图：`list` 列表 / `grid` 图标 |
| `fm_hidden` | `0` | 文件管理是否显示隐藏文件（`.` 开头） |
| `fm_allow_system` | `0` | 是否允许对系统目录（`/bin` `/usr/bin` `/usr/lib` 等）执行写操作（高风险；关键目录与关键文件始终受保护） |

修改后执行 `linuxbox restart` 生效。

## 已知限制与后续计划

- 共享 OpenWrt 内核：不能在子系统内加载内核模块或换内核；`uname -r` 显示 OpenWrt 内核版本。UTS 主机名已通过 `unshare -u` 隔离（默认 `linuxbox`，可自定义，v0.5.8 起）。
- 仅自动启动 `sshd`；其他服务可通过 `linuxbox exec` 手动启动（后续可加 supervisor / rc 脚本机制）。
- 仅 IPv4 DHCP 状态展示。
- 尚未在 ARM 实体路由器上整机实测（镜像校验、架构映射与目录/逻辑已验证）；v0.2.3 - v0.2.21 新增系统的 OpenWrt 25（apk）路径未单独复测（沿用 0.2.2 已验证的 apk 宿主逻辑与通用安装流程）；openEuler / Anolis / Rocky 的 ARM64 镜像仅校验了 SHA256（Rocky 来自官方 CHECKSUM，Anolis 8.10 ARM64 实算，openEuler 26.09 aarch64 来自官方 sha256sum）与文件结构，openSUSE arm64 与 Arch Linux ARM（arm64）仅核对目录结构、`os-release` 与仓库可用性，均未在 ARM 实机安装。
- 已支持 Ubuntu / Debian / Alpine / Fedora / Rocky / openEuler / Anolis OS / openSUSE / Arch Linux / Void Linux / Gentoo（11 个系统、23 个版本）；NixOS 需要 systemd 作为 init，不适合 chroot 方案，暂不支持。
- Fedora / Rocky / openEuler / Anolis 为容器基础镜像，默认不含 systemd 运行环境与部分常用工具；子系统内需要时可用 `dnf` / `microdnf` 自行安装（`ps`、`hostname`、`iputils`、`procps-ng` 已随安装器装入）。
- Anolis OS 镜像为完整基础 rootfs，下载体积较大（8.10 约 211 MB / ARM64 约 237 MB；23.5 约 317 MB / ARM64 约 407 MB），建议在带宽充足时安装；页面与 CLI 会按“下载体积”显示大小。
- Fedora 官方采用约 13 个月滚动支持，不提供 LTS 版本，因此 Fedora 仅提供 45；需要长期支持时可选 Rocky Linux、openEuler、openSUSE Leap 或 Debian / Ubuntu LTS。
- Arch Linux 本身没有 LTS 版本，只有滚动更新（rolling），因此 Arch 仅提供 `rolling` 一个版本；滚动更新后软件包较新，但也可能出现上游破坏性变更。Arm64 设备上的 Arch 实际为 Arch Linux ARM（`ID=archarm`），软件源与 x86_64 官方源不同。
- openSUSE Leap 16.0 支持至 2034 年、16.1 为 2026-11 发布的最新稳定版（24 个月支持）；Tumbleweed 为滚动版。openSUSE / Arch 与 Fedora / Rocky 类似为容器基础镜像，默认不含 systemd 运行环境，软件需用 `zypper` / `pacman` 自行安装。
- Arch 镜像体积较大（下载约 179 MB，安装后约 850 MB），建议预留 1GB 以上空间。
- 数据卷基于宿主 `bind mount`：源目录需宿主已可访问（NFS / CIFS 等网络文件系统请先在宿主挂载）；只读通过 `mount -o remount,ro,bind` 实现；若子系统内仍有进程占用已停用/删除的挂载点，卸载会退化为懒卸载（`umount -l`），进程退出后释放。
- 容量统计用 `du` 按目录块大小估算（rootfs 跳过其下挂载点），硬链接与块取整会带来少量偏差；包管理器缓存按常见目录（`var/cache/apt/archives`、`var/lib/apt/lists`、`apk`、`dnf`/`libdnf5`、`yum`、`pacman`、`zypper`/`zypp`、`xbps`）统计。
- 定时任务依赖系统 cron（`/etc/crontabs/root` 中的 LinuxBox 标记块，每分钟调用一次 `linuxbox job tick`）与设备本地时间：设备关机或 crond 未运行期间不会执行；错过计划超过 1 小时的任务会跳过并重排，不会集中补跑；备份动作与页面「立即备份」一致，仅对运行中的子系统生效；自定义命令为单行（≤ 512 字节）且以 root 身份执行，请确认命令来源可靠。
- 文件管理面向宿主 OpenWrt 而非子系统内部（子系统文件请在终端内操作）；需要宿主存在 `python3`（与定时任务相同）。在线编辑仅支持 ≤ 512KB 的 UTF-8 文本，超出时只读展示前 512KB；上传单文件上限 1GB 且需预留 5% 磁盘空间；压缩 / 解压 / 安装软件包共用单个后台任务槽，同一时间只执行一个。uhttpd 不向 CGI 透传 `Range` 请求头：`raw` 的 `range=bytes=a-b` 查询参数与后端 206 / 416 逻辑已实现，但浏览器 `<video>` / `<audio>` 拖动进度条时会退回 200 整文件传输（中小媒体文件不受影响）。系统目录保护与「允许操作系统目录」为宿主 root 级操作，开启前请确认风险；`/etc/passwd`、`/etc/shadow`、SSH 主机密钥等关键文件即使开启也始终只读，关键目录始终禁止删除 / 重命名 / 移动 / 改权限；`/etc` 下的普通配置文件默认可在线编辑，请谨慎修改。

## License

MIT
