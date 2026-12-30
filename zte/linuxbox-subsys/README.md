# linuxbox-subsys — LinuxBox 子系统 ZTEPlus RPKG 插件（Go 版 v0.1.0）

把原版 LinuxBox（`main` 分支）的「子系统」能力——`usr/sbin/linuxbox` + `usr/libexec/linuxbox/install.sh` + LuCI 子系统页面——按 ZTEPlus 插件生态重写：**纯 Go 标准库零第三方依赖**的后端负责发行版下载校验、解压切换 rootfs、`netns + veth + udhcpc` 独立 IP、SSH/密码/主机名、cgroup v2 资源限制、开机自启项、快照备份与多子系统管理，内嵌原生前端（无外部资源、无内联脚本），打成 RPKG 插件包。**不依赖 LuCI / uci / opkg（同时兼容 apk 与 opkg）**。在统一插件 `linuxbox` 中作为第六个标签「子系统」（key = `subsys`）运行，也可独立安装。

> 状态：Go 单测（`go test ./...` **31 项**，Windows 跳过 Linux 专属 1 项）与 OpenWrt aarch64 测试机设备 E2E（192/192）、存储空间下限设备验证（5/5）、统一插件（v1.3.0 单进程）E2E（91/91）与 Playwright UI 冒烟（92/92）均已通过；并已在中兴星云 MAX（ZXSLC SR1010，aarch64 内核 5.4.196，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000）真实宿主上验证**宿主环境一键修复**（ip-full / veth / udhcpc / cgroup2）、cgroup v1 回退资源限制、`br0` 网桥自动适配以及 Alpine 3.22.8 子系统安装与启动；并修正宿主 root 账户被改名时留空密码同步失败的问题（按 UID 0 账户取哈希，同步失败日志明确提示）。

## 功能一览

| 能力 | 说明 |
|---|---|
| 发行版安装 | 11 个发行版 / 23 个镜像（arm64 与 amd64 各一套）：Ubuntu 26.04.1·24.04.5·22.04.5、Debian 13·12、Alpine 3.22.8·3.20.9、Fedora 45、Rocky 10·9·8、openEuler 24.03·22.03·26.09·25.09、Anolis 8.10·23.5、openSUSE 16.0·16.1·tumbleweed、Arch / Void / Gentoo rolling；支持 `tar.gz / tar.xz / tar / oci / docker` 五种形态 |
| 发行版 Logo | 安装卡 11 个发行版卡片与选中详情头部显示各自品牌 Logo（`web/logos/<id>.svg` 内置矢量/内嵌位图，随二进制内嵌、离线可用、反代前缀下按 `BASE` 解析；加载失败回退品牌色圆点） |
| 存储空间下限 | 安装前校验目标存储（数据根 / 所选磁盘 / 默认选盘）可用空间须大于 1G：不足时 `POST /api/install` 直接返回 400「存储空间小于 1G，不能安装（当前可用 N MB）。请插入 U 盘等存储介质扩容，或更换安装位置后重试。」不创建任务；任务内 `checkSpace` 同样先以 1G 为下限（未挂载分区按总容量判断），大于 1G 但不足预计占用时仍报「磁盘空间不足：至少需要 X MB 可用，当前仅 Y MB」 |
| 13 步安装 | 准备 → 依赖（ip-full/veth/udhcpc/xz）→ 磁盘 → 下载（多镜像回退 + 自定义源优先 + 流式进度）→ SHA256 校验 → 解压（拒绝路径穿越/设备文件）→ 切换 rootfs（原子替换，失败回滚）→ 发布基础配置（主机名/软件源）→ 虚拟网络（netns + veth + udhcpc 独立 IP）→ 安装 `openssh-server` 等基础包 → SSH 配置（Include 置顶 + 10-linuxbox.conf + `ssh-keygen -A`）→ root 密码（自定义或同步宿主 `/etc/shadow` 哈希）→ 启动并可选覆盖重装 |
| 独立网络 | 每个子系统一个网络命名空间（`lbs-` 前缀）+ 一对 veth（宿主侧 `<ns>-h` 接入 `lan_if` 网桥）；`dhcp` 由 udhcpc 获取独立 IP，`static` 立即切换静态 IP/网关/DNS，`gateway` 仅配置默认网关；租约写入 `run/<id>/lease`（`IP/ROUTER/DNS/PREFIX/MAC`） |
| SSH 与账号 | 命名空间内启动 `sshd`（22 端口，root 登录）；页面可改 root 密码（`chpasswd`，不落明文）与主机名（写 `/etc/hostname`、`/etc/hosts`，宿主有 `unshare` 时在线切换 UTS） |
| 宿主环境一键修复 | 「宿主环境」卡片新增**修复宿主环境**按钮：`POST /api/hostfix` 从 Alpine v3.25 仓库（清华 / 官方 CDN / 阿里云依次回退，目录页取最新修订号）下载 7 个 apk 并校验 SHA256（`iproute2-minimal / libcap2 / libmnl / libelf / zlib / zstd-libs / busybox-static`），解包到 `<状态目录>/hostfix`：内嵌 `ld-musl-<arch>.so.1` 加载器 + `lib/*.so.*`，`bin/ip` 为包装脚本（`ld-musl --library-path lib libexec/ip`），`bin/udhcpc → ../libexec/busybox`；安装后立即前置 `PATH`、挂载 cgroup2 到 `/sys/fs/cgroup/unified` 并刷新能力探测，**不写只读根目录、无需重启**。进度条 + 阶段文字（`prepare → download → extract → apply → done/fail`）由前端 600 ms 轮询 `/api/hostfix` 驱动；模块重启时 `initHostFix` 按 `installed.json` 自动恢复 PATH 与 cgroup2 挂载。仅在 root 下可用，安装任务进行中返回 `409 busy` |
| cgroup 资源限制（v2 优先，v1 回退） | 内存上限（MB）与 CPU 上限（百分比），`0` 表示取消限制。优先 cgroup v2（`memory.max` / `cpu.max "<pct*1000> 100000"`）；当宿主把 `memory`/`cpu` 控制器绑定在 cgroup v1 上（如中兴原厂固件，cgroup2 只剩 `pids`）时自动回退 v1：`/sys/fs/cgroup/memory/linuxbox[/<id>]/memory.limit_in_bytes` 与 `/sys/fs/cgroup/cpu/linuxbox[/<id>]/{cpu.cfs_quota_us,cpu.cfs_period_us}`，并把 netns 内进程与子系统 udhcpc 迁入分组；生效值 `*_eff_*` 与实际进程数来自对应 cgroup 文件 |
| 宿主网桥自动适配 | `lan_if` 默认 `br-lan` 在宿主不存在时，优先采用环境变量 `RPKG_LAN_BRIDGE`（合法且真实存在），其次按 `RPKG_LAN_IP` 反查承载该 IP 的接口（真机得到 `br0`），无需手工改配置 |
| 开机自启项 | 每子系统可配置多条自启命令：普通项顺序执行、`keepalive` 项后台常驻并自动重启（最大重启次数 0=不限）；可等待依赖（`lan` / `gateway` / `sshd` 与端口 LISTEN），默认等待超时 60s（5–1800s 可调）；日志 `autostart.log` 与状态 `autostart.state`（`RESULT=RUNNING/OK`） |
| 快照备份 | 运行中对 rootfs 执行 `tar -czf -X <excludes> ./`（排除 `proc/sys/dev/run/tmp/var/cache` 与包管理器索引），落盘 `<数据目录>/backups/<name>.tar.gz`（权限 600）；恢复先解包到 `rootfs.lbxnew` 并校验 `/bin/sh` 再原子替换（失败回滚），运行中恢复需 `force` 且自动重启；支持重命名（允许空格）、批量删除与名称白名单校验 |
| 多子系统 | 首次自动创建默认子系统 `linuxbox`（数据目录即数据根，命名空间 `lbs-linuxbox`）；`POST /api/sub` 新增（中文名生成 `sub_<hash>` ID，独立数据目录 `<data_root>/<id>` 与命名空间）；重命名、删除（可 `keep_data` 仅删配置；唯一子系统不可删） |
| 模块生命周期 | `autostart` 配置开启时模块启动会拉起已启用自启项的子系统（已在运行则只触发自启项）；读取上次安装结果 `job.json` 与 `subsystems.json`；**模块 SIGTERM 退出不停止正在运行的子系统**（netns 与 SSH 独立存活），再次启动自动识别已运行实例 |
| 任务取消 | 安装任务可在切换 rootfs 之前任意阶段取消：杀进程组、清理 `rootfs.new` / 工作目录 / 下载镜像，任务状态 `phase=cancelled` 且日志含 `[已取消]`；切换后忽略取消信号保证新系统完成配置 |

## 目录结构

```
zte/linuxbox-subsys/
├── manifest.json           # id=linuxbox-subsys，version=0.1.0，memory_mb=32，entry=bin/linuxbox-subsys
├── ui-schema.json          # 宿主配置表单：lan_if / data_root / mirror / dhcp_timeout / autostart
├── assets/icon.svg         # 图标（两行矩形 + 状态点）
├── assets/udhcpc.script    # 内置 udhcpc 回调脚本（写入子系统 run 目录后使用）
├── assets/ld-musl-*.so.1.gz # 内嵌 musl 动态加载器（aarch64 / x86_64，宿主修复解到 hostfix/lib/ld-musl-<arch>.so.1）
├── tools/                  # gen_catalog.py + 原版 catalog.sh 提取的镜像目录数据与生成脚本
├── catalog.go / catalog_data.go  # 11 个发行版 × 2 架构（arm64/amd64）23 个镜像元数据、默认系统、镜像候选
├── config.go               # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json
├── store.go                # 状态目录：subsystems.json 注册表、run/<id>/{state,lease,*.pid,udhcpc.script,autostart.*}、job.json/job.log
├── disks.go                # /proc/mounts 解析与候选磁盘筛选（同原版 detect 规则），安装目标目录推导
├── extract.go              # tar/tar.gz/tar.xz 解压（安全路径、权限、软/硬链、防路径穿越）、Docker/OCI 分层解包与 whiteout
├── network.go              # netns/veth/udhcpc、DHCP/静态/仅网关、sshd 启动、挂载/卸载 rootfs、命名空间内命令执行
├── engine.go               # 核心：能力探测、状态视图、子系统视图、配置/任务持久化入口
├── install.go              # 13 步安装流程、各发行版基础配置与包管理、SSH/密码/主机名、取消清理
├── ops.go                  # 启动/停止/重启、增删改子系统、网络、密码/主机名、日志读取、备份/恢复/删除/重命名
├── autostart.go            # 自启项增删改查、依赖等待、顺序执行与常驻守护循环、自启日志
├── limits.go               # cgroup 资源限制（v2 优先，控制器被 v1 占用时回退 cgroup v1）创建与生效值读取
├── hostfix.go              # 宿主环境一键修复：Alpine apk 下载/SHA256/目录页回退、双 gzip 流解包、ELF 校验、PATH 前置、cgroup2 挂载、installed.json
├── hostfix_test.go         # 宿主修复单测（10 项：目录校验、apk 版本挑选、两流解包、PATH 前置、ELF 校验、v1 回退、API、标记恢复、能力报告、成员正则）
├── job.go                  # 安装任务状态机、日志与持久化（job.json / job.log）
├── run.go                  # Serve(ctx, getenv)：加载配置 → HTTP 服务 → 开机自启 → ctx 取消时停任务并退出（独立插件与单进程共用）
├── cmd/linuxbox-subsys/main.go  # 独立插件薄入口（package main：日志前缀、信号后调用 subsys.Serve）
├── server.go               # API 路由、参数校验、静态资源（内嵌 web）
├── fs_space_linux.go / fs_space_other.go  # Statfs：fsSpaceKB（总容量/可用）与 fsAvailKB（沿父目录探测可用空间）
├── storage.go              # 存储空间下限（1G）校验、目标位置可用空间估算与「插入 U 盘扩容」提示文案
├── server_test.go          # Go 单测（20 项，含发行版 Logo 资源与存储下限校验）
├── web/                    # 内嵌前端：index.html / style.css / app.js（无 innerHTML、无内联脚本）+ logos/ 各发行版矢量 Logo
└── build.py                # 交叉编译 → xz(dict=2MiB, CRC32) → 未压缩 USTAR tar .rpkg
```

## 与 ZTEPlus 宿主的契约

- 清单：`kind: service`、`arch: arm64`、`entry: bin/linuxbox-subsys`、`entry_mode: xz_runtime`、`web_ui.auto_port: true`、`web_ui.title: 子系统`、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 32`；**无 `requires.storage`**（子系统数据放在 `data_root` 指向的数据盘目录，插件本体只把注册表/日志写进 `RPKG_DATA_DIR`）。
- 宿主依赖（运行时检测并展示在状态页）：`root`、支持 netns 的 `ip-full`、内核 `veth`（`kmod-veth`）、`udhcpc`、`xz`、`tar`、`gzip`、cgroup v2（`cpu`/`memory` 控制器）。
- 环境变量：读取 `RPKG_ADMIN_PORT / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / PKG_DIR / VERSION / HOST_VERSION / LAN_IP / HW_TIER / STORAGE_TIER`；本地联调可用 `LBX_LISTEN`（默认 `127.0.0.1:19170`）、`LBX_SUBSYS_STATE_DIR`（状态/日志目录，默认 `RPKG_DATA_DIR`）、`LBX_SUBSYS_DATA_ROOT`、`LBX_SUBSYS_MIRROR`。
- 前端：加载宿主 `theme.css` 与 `bridge.js`，`ZTEPlusSDK.syncHeight / toast` 可用时自动调用；无内联脚本/事件/样式（通过宿主 `default-src 'self'` CSP），无 `innerHTML`。接口地址由 `BASE` 推导并去掉 path 前导斜杠，兼容 `/api/v1/rpkg-ui/linuxbox-subsys/` 与统一插件 `/api/v1/rpkg-ui/linuxbox/subsys/` 反代前缀。

## 配置

宿主表单（`${RPKG_CONFIG_DIR}/main.json`，统一插件中由根配置 `subsys_*` 字段映射而来）：

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `lan_if` | string | `br-lan` | 子系统 veth 接入的局域网网桥（非法/超长回落 `br-lan`；若该网桥在宿主不存在则自动采用 `RPKG_LAN_BRIDGE` 或按 `RPKG_LAN_IP` 反查到的接口，真机为 `br0`） |
| `data_root` | string | 空 | 子系统数据根目录（绝对路径）；留空时默认子系统用 `/opt/linuxbox`，安装到其它磁盘时按所选磁盘推导 `<mount>/linuxbox`；设置后默认子系统即用该目录，其它子系统为 `<data_root>/<id>` |
| `mirror` | string | 空 | 自定义镜像源根地址（优先尝试，失败逐个回退内置候选）；末尾斜杠自动去除 |
| `dhcp_timeout` | integer | 25 | udhcpc 获取地址超时秒数（钳制到 5–120） |
| `autostart` | bool | true | 模块启动时是否自动拉起已启用自启项的子系统 |

运行状态（注册表 `subsystems.json`、每子系统网络模式/MAC/限制/自启项/自定义密码标记等）保存在 `${状态目录}`，随模块重启恢复。

## HTTP API（独立运行时为 `/api/*`；统一插件下为 `/subsys/api/*`）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,name,version,pluginVersion,arch,uptimeS,running}`（`arch` 为 Go 架构名 `arm64`） |
| GET | `/api/meta` | 版本、`goos/goarch/arch/arch_label`、pid/uid/root、stateDir/lanIf/dataRoot/mirror/dhcpTimeout/autostart、configDir/dataDir/pkgDir 与宿主环境 |
| GET | `/api/catalog` | `{ok,arch(arm64/amd64),arch_label,arch_raw,ubuntu_supported,default{os,ver},systems[11],mirror,version}` |
| GET | `/api/disks` | `{ok,data_root,default,disks[{id,mount,dev,fs,size_kb,free_kb,selectable,reason,data_dir,current}]}` |
| GET | `/api/list` | `{ok,items[{id,name,installed,running,ip,os,ver,namespace,current}]}` |
| GET | `/api/status` | `{ok,version,pluginVersion,arch(uname -m),arch_raw,arch_label,now,host,capabilities,hostfix,lan_if,data_root,mirror,state_dir,current,running,job,subsystems[]}`；`capabilities` 含 `root/ip_full/veth/udhcpc/xz/tar/gzip/cgroup2/cg_controllers`；`hostfix` 含 `installed/can_fix/dir/arch/line/installed_at/running/stage/pct/message/error/result{ok,fixed[],message,bytes,elapsed_ms}` |
| GET | `/api/hostfix` | `{ok,hostfix}`：查询宿主修复状态（不要求已有任务，供轮询进度与结果） |
| POST | `/api/hostfix` | 体 `{}`；启动一键修复（非 root `400`、安装任务进行中或修复进行中 `409 busy`），立即返回 `{ok,message,hostfix}`，结果经 `GET /api/hostfix` 轮询；完成后 `result.message` 形如「宿主环境已就绪：ip-full / veth / udhcpc / cgroup2 全部可用」 |
| GET | `/api/info?sub=` | 单子系统详情：`{ok,sub,limits,network,autostart[],autostart_cfg{timeout_s,max_restart},autostart_state,subsystem_count}`；未知子系统 404 |
| GET | `/api/job?lines=` | `{ok,running,job,log}`；`job` 为 `JobState`（`id/os/ver/name/running/done/ok/phase/percent/message/started_at/updated_at/pid`），无任务时 `job=null` |
| GET | `/api/log?sub=&lines=` | 宿主系统日志中包含 `linuxbox` 的尾部片段 |
| GET | `/api/logs?sub=` | `{ok,sub,sources[{id,name,kind,size}]}`：`linuxbox` 宿主日志、`kernel` dmesg、子系统 rootfs `/var/log/*` 文件列表 |
| GET | `/api/logfile?sub=&src=&lines=` | 读取指定日志源尾部（`src` 拒绝 `../` 等穿越；`src=linuxbox` 读宿主日志，`src=<文件名>` 读子系统 `/var/log/<文件名>`） |
| GET | `/api/backups?sub=` | `{ok,sub,backups[{name,size,mtime,mod_time}]}`（按修改时间倒序，无备份返回空数组） |
| GET | `/api/autostart-log?sub=&lines=` | `{ok,sub,log}`：自启输出日志尾部 |
| POST | `/api/install` | 体 `{sub,os,ver,disk,password,reinstall}`；返回 `{ok,message,running}`；参数错 `400`、未知系统/磁盘 `400`、已有任务 `409 already_running` |
| POST | `/api/stop` | 取消安装任务（等待收尾）；无任务 `409 not_running` |
| POST | `/api/start` · `/api/stop-sub` · `/api/restart` | 体 `{sub}`；启动/停止/重启子系统（未安装启动返回 400，未知 404） |
| POST | `/api/sub` | 体 `{name}`；新增空子系统（重名/非法名 400），返回 `{ok,id,message,sub}` |
| POST | `/api/sub-rename` | 体 `{sub,name}`；重命名（主机名若等于旧默认名则跟随新名，否则保持或回落 ID） |
| POST | `/api/sub-remove` | 体 `{sub,keep_data}`；删除子系统；唯一子系统 400；运行中需先停止 |
| POST | `/api/network` | 体 `{sub,mode,ip,gw,dns}`；`mode=dhcp|static|gateway`；`ip` 需 `a.b.c.d/24` 或 `a.b.c.d`，`dns` 逗号或空格分隔多个合法 IPv4；非法 400 |
| POST | `/api/limits` | 体 `{sub,mem_mb,cpu_pct}`；`0` 取消限制，负值/超界 400 |
| POST | `/api/autostart` | 体 `{sub,name,cmd,net,port,keepalive}`；名称缺省 `autostart`、同名自动加 `-2`，`net` 仅 `lan/gateway/sshd` 组合，`port` 逗号分隔 1–65535；非法 400 |
| POST | `/api/autostart-del` | 体 `{sub,name}`；删除自启项并立即停止该常驻循环（不存在 400） |
| POST | `/api/autostart-cfg` | 体 `{sub,timeout_s,max_restart}`；超时 5–1800、最大重启 0–100 |
| POST | `/api/autostart-run` | 体 `{sub,name}`；立即执行全部或指定自启项（未运行/无自启项 400） |
| POST | `/api/autostart-log-clear` | 体 `{sub}`；清空自启输出日志 |
| POST | `/api/passwd` | 体 `{sub,password}`；修改子系统 root 密码（过短/含冒号 400，未安装 400），标记 `custom_password=true` |
| POST | `/api/hostname` | 体 `{sub,hostname}`；修改主机名并写 `/etc/hostname`、`/etc/hosts` |
| POST | `/api/backup` | 体 `{sub,name}`；创建快照（缺省 `backup-YYYYMMDD-HHMMSS.tar.gz`，自动补 `.tar.gz`；名称白名单：字母数字 `. _ -` 与空格；重复 400；未安装/未运行 400） |
| POST | `/api/backup-restore` | 体 `{sub,name,force}`；恢复快照（运行中需 `force=true`，恢复后自动重启并触发自启项）；不存在 404 |
| POST | `/api/backup-delete` | 体 `{sub,names[]}`；批量删除（非法名 400，不存在 404） |
| POST | `/api/backup-rename` | 体 `{sub,old|name,new}`；重命名（允许空格；目标存在 400，源不存在 404） |
| GET | `/`、`/style.css`、`/app.js` | 内嵌前端（`no-cache`、`nosniff`）；未知 `/api/*` 返回 `404 {"error":"not_found"}` |

- 所有 POST 接口对 GET 返回 `405` + `Allow: POST`；统一 JSON 错误体 `{"ok":false,"error":"...","message":"..."}`，错误码 `bad_request(400) / not_found(404) / already_running(409) / not_running(409) / busy(409) / internal_error(500)`。
- 响应统一 `Cache-Control: no-store` 与 `X-Content-Type-Options: nosniff`。

## 命名与隔离约定

| 项 | 规则 |
|---|---|
| 子系统 ID | 默认 `linuxbox`；新增时 ASCII 名称直接作 ID（非法/中文名生成 `sub_<md5 前 6 位>`），长度受限 |
| 网络命名空间 | `lbs-<id>`（清理非法字符并截断至 13 字符；冲突时追加数字）；默认 `lbs-linuxbox` |
| veth 网卡 | 宿主侧 `lbs-xxxx-h`、命名空间内 `lbs-xxxx-g`（均 ≤15 字符） |
| MAC | `02:4c:42:<网桥 MAC 前三段>`（默认子系统）；其它子系统 `02:4c:<hash>/:<后三段>`，避免与宿主冲突 |
| rootfs 挂载 | 启动时 bind rootfs 自身并挂载 `proc / sys / dev / devpts`（仅命名空间内进程可见），停止时按挂载逆序卸载 |
| 模块探测 MAC | 能力探测使用带 PID 的临时 veth 名 `lbck<pid>0/1` 并在成功后删除，不受遗留 `lbchk0/lbchk1` 等网卡影响 |

## 安装阶段与取消语义（与原版 `install.sh` 对齐，但全部在 Go 内完成）

阶段（`job.phase`）：`prepare → deps → disk → download → verify → extract → switch → net → packages → config → password → start → done`（失败 `fail`，取消 `cancelled`）。

- 存储下限（1G）：`StartInstall` 在启动任务前按与 `resolveTarget` 相同的选盘规则估算目标可用空间（`data_root` → 所选磁盘 → 已绑定磁盘 → 子模块自定义数据目录 → `bestDisk`；已挂载/内置盘取实时剩余空间，未挂载分区取总容量），小于 1G 直接返回 400 与扩容文案；任务内 `checkSpace` 在计算 `need` 前再次校验，避免启动后空间才被写满。非 Linux 平台无法读取 Statfs 时跳过该校验。
- 下载：候选地址 = `mirror`（若配置）+ 内置镜像列表（清华、阿里云、官方等），逐个尝试；流式写 `.part` 并更新百分比，全部失败报错。校验：镜像元数据带 SHA256 时逐字节校验，不符换下一个源；LXC/OCI 类镜像从 `SHA256SUMS` 解析校验值。
- 解压：先在 `<数据目录>/.install` 工作目录解出 `rootfs.new`，拒绝绝对路径、`..`、软链父目录穿越与设备节点；Docker/OCI 镜像按 `manifest.json` 层顺序叠加并处理 `.wh.*` whiteout。
- 切换：`rootfs → rootfs.lbxold`、`rootfs.new → rootfs`，失败则回滚旧 rootfs；之后重建子系统配置（OS/版本/家庭/数据目录/磁盘信息）。
- 取消：在 `switch` 之前响应 `context.Cancel`（杀子进程组），清理半成品（`rootfs.new`、`.install` 工作目录、下载的镜像包，按需卸载临时挂载）；切换之后忽略取消信号完成剩余配置。
- 完成：`job.message = "安装完成，SSH 登录：ssh root@<ip>"`，日志 `[100%] 安装完成...`、`数据目录：...`、`SSH 登录：ssh root@...`；有自定义密码时记录「已设置自定义 root 密码」。
- 覆盖重装（`reinstall=true`）：沿用已保存的主机名与数据目录，清空 `rootfs` 后全新安装，完成后自动触发自启项。

## 与原版（LuCI + shell）的差异

- **配置持久化**：uci `linuxbox` 的各子系统配置 → `${状态目录}/subsystems.json`（模块私有 JSON 注册表，不读写 uci）；原版 `/tmp/run/linuxbox/*` → `${状态目录}/run/<id>/*`；原版 `/opt/linuxbox` 仅作为默认数据目录候选保留。
- **命名空间前缀**：统一使用 `lbs-` 前缀（默认 `lbs-linuxbox`），避免与测试机遗留的 `linuxbox` / `lbx-*` 命名空间冲突；veth 同步改名。
- **CGI/命令 → JSON API**：原版 `/usr/sbin/linuxbox` 子命令与 `luci` 接口统一为上述 REST 风格 API；安装取消由信号/停止文件改为 `POST /api/stop` + 进程组终止 + 任务状态落盘。
- **镜像目录内置**：原版 `catalog.sh` 运行时拼装的镜像表编译期生成到 `catalog_data.go`（arm64 与 amd64 两套，11 个发行版 23 个镜像）；`mirror` 只做最高优先级候选，失败自动回退。
- **自启常驻守护**：删除常驻自启项会立即向该名称的守护循环发送停止信号并终止其命令进程组，不影响其它自启项。
- **宿主依赖一键修复**（原版要求用户先手动装 `ip-full`/`udhcpc`）：状态页检测到缺失时显示「修复宿主环境」按钮，直接从 Alpine 仓库下载静态 busybox 与 iproute2-minimal（自带 musl 加载器）到插件可写的 `<状态目录>/hostfix`，前置 `PATH` 并挂载 cgroup2，不改只读根目录、无需重启；权限不足或安装任务占用时给出明确提示。
- **模块退出语义**：模块进程 `SIGTERM` 只停止自身 HTTP 服务，不停止运行中的子系统（netns/veth/sshd 由内核维持），下次启动自动识别；`autostart=true` 时会拉起已启用自启项的未运行子系统。
- **未移植项**（属于原版其它模块，不在本插件范围）：文件管理、Web 终端、定时任务、运行环境安装器、插件商店/沙箱、`services` 服务管理；如需可通过统一插件其它标签使用对应模块。

## 构建

```bash
cd zte/linuxbox-subsys
python build.py              # 默认 arm64 → dist/linuxbox-subsys-arm64.rpkg
python build.py --arch amd64 # 交叉编译 linux/amd64（仅用于本地/容器联调）
```

流程：`CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w -X github.com/HWYWL/LinuxBox/zte/linuxbox-subsys.buildVersion=<version>" ./cmd/linuxbox-subsys` → xz（`--lzma2=dict=2MiB --check=crc32`）→ 未压缩 USTAR tar 打入 `manifest.json / ui-schema.json / assets/icon.svg / bin/linuxbox-subsys.xz`。

### 当前产物（arm64）

| 项 | 大小 |
|---|---|
| 原始二进制（内嵌前端、11 个发行版 Logo、图标、udhcpc 脚本、镜像目录与 musl 加载器） | 8,847,520 B |
| xz 压缩后 | 3,235,164 B（36.6%） |
| `linuxbox-subsys-arm64.rpkg` | **3,246,080 B**，sha256 `dcd4eabba776ae61335f3ffb0df36c8ffab6e8759e305bf781690502efa20139` |
| `linuxbox-subsys-amd64.rpkg` | 3,676,160 B（原始 9,474,208 B，xz 3,665,740 B 38.7%），sha256 `91147295d5588ac179de60b4ccb451008d62f1929e0d96d62ea0baef9ae7155f`，仅用于本地/容器联调（x86_64 musl 加载器随包内嵌） |

## 测试与验证

- **Go 单测**（`go test ./...`，**31 项**（`TestHTTPJobRunningConflict` 为 Linux 专属，Windows 上自动跳过，其余 30 项 PASS），`go vet`、`GOOS=linux GOARCH=arm64 go vet` 与 `GOOS=linux GOARCH=mipsle go build` 均干净）：镜像目录完整性（11 系统 / 23 镜像 / 默认系统 / 架构映射）、命名规则（子系统 ID/名称/主机名/命名空间 `lbs-` 冲突截断/veth 名 ≤15/主机名校验）、网络辅助（IPv4 校验、静态 IP 解析、DNS 列表、MAC 派生正则、resolv.conf 写入）、状态存储（注册表读写清洗/损坏容错/原子写/租约与状态文件/深拷贝）、配置加载（环境变量覆盖、main.json 覆盖、网桥回落、超时钳制）、解压安全（路径穿越/软链父目录攻击/魔数识别）、Docker/OCI 分层与 whiteout、`os-release` 解析与系统检测、SSH 配置（Include 置顶去重、10-linuxbox.conf、密钥目录、root 哈希同步、apt 镜像替换）、任务状态机（阶段持久化、日志尾部、异常退出收尾）、HTTP 全路由矩阵（405/404/409/参数校验、备份名白名单、日志源路径穿越拒绝、中文名转 ID、自启项规范化与非法矩阵、网络/限制/密码/主机名校验、并发安装冲突、前端 CSP 约束与静态资源）、发行版 Logo（11 个系统均返回 200 `image/svg+xml` 且为有效 SVG，未知 ID 返回 404）、存储空间下限（<1G 拒绝并按 `bad_request` 映射 400，文案含「存储空间小于 1G / 不能安装 / 当前可用 N MB / U 盘 / 扩容」且无错误码前缀；恰好 1G 与 >1G 放行，无法获取空间时放行；`diskAvailKB` 未挂载取总容量、已挂载取剩余、nil 安全）、`vethOK` 探测命名与清理；**宿主修复 10 项**：`TestHostFixCatalog`（7 个 apk 名/成员规则/架构/SHA256 齐全）、`TestPickLatestAPKName`（目录页选最新 `r` 修订号）、`TestExtractAPKMembers`（构造双 gzip 流 apk 验证控制流软链名被跳过、数据流真实文件被解出）、`TestPrependPathEntry`（PATH 前置去重与空值）、`TestHostFixCheckELF`（手工拼 64 位 ELF 头 + `PT_INTERP`：`needMusl`/`static`/`any` 判定与架构不符拒绝）、`TestCgroupV1LimitsInfo`（覆盖 `cgroupV1Base` 到临时目录读回限值）、`TestHostFixAPI`（非 root 400 / 安装中 409 busy / 成功结果与 `status.hostfix` 字段）、`TestHostFixMarkerAndInit`（`installed.json` 标记读写与重启恢复）、`TestHostFixCapReport`（缺失项报告）、`TestHostFixMemberPatterns`（真实文件名匹配，`libmnl.so.0` 等软链名不匹配）；**密码同步 1 项**：`TestHostRootShadowHash`（宿主 root 被改名为 `Z500_w9bZ` 时按 `/etc/passwd` 中 UID 0 账户取 `/etc/shadow` 哈希、锁定哈希 `!`/`*` 跳过、回退 `root` 行、缺失返回空）。
- **真机验证（中兴星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0）**：修复前能力 `ip_full=false / udhcpc=false / cgroup2` 仅 `pids`；`POST /api/hostfix` 实测约 **2.9 s** 完成，`result={ok:true, fixed:[ip-full,veth,udhcpc,cgroup2], bytes:1840450}`，`hostfix/` 落盘约 1.8 MB（`bin/ip` 包装脚本、`bin/udhcpc→../libexec/busybox`、`lib/ld-musl-aarch64.so.1` 723,408 B、5 个 `.so`、`libexec/{ip,busybox}`、`installed.json`）；修复后终端 `PATH` 含 `hostfix/bin`，`ip -V`→`iproute2-7.3.0`，`ip netns add` / `ip link add type veth` / `ip netns exec ... ip -o link` 全部成功，`udhcpc --help`→BusyBox v1.38.0，`/proc/mounts` 出现 `none /sys/fs/cgroup/unified cgroup2`；模块重载后能力与 `hostfix.installed=true` 自动恢复。资源限制回退 v1 实测：`mem 256 / cpu 30` → `/sys/fs/cgroup/memory/linuxbox/memory.limit_in_bytes=268435456`、`cpu.cfs_quota_us=30000`、`cpu.cfs_period_us=100000`，子系统 udhcpc 已迁入分组；`lan_if` 自动取 `br0`，`POST /api/install` 安装 Alpine 3.22.8 并 `POST /api/start` 成功获取 `192.168.5.3/24`；Playwright 截图验证「已就绪 / 缺失可点 / 修复中 46% 进度条 / 完成结果」四态与移动端布局，控制台无报错。
- **设备 E2E**（`Temp/lbx_subsys_e2e.py`，ImmortalWrt 25.12 aarch64 内核 6.12.116，隔离目录 `/mnt/mmcblk0p6/lbx-subsys-e2e`、状态目录独立、端口 19170，**192/192 PASS**，耗时约 **2 分 11 秒**；测试不改动测试机遗留的 `linuxbox/lbx-*` 命名空间、`/mnt/mmcblk0p6/linuxbox`、`/tmp/run/linuxbox`、`/opt/linuxbox` 与 uci 配置，结束后全部核对恢复）：

| 范围 | 实测内容 |
|---|---|
| RPKG 契约与接口 | rpkg 成员与 `xz -t`；manifest 字段（`memory_mb=32`、`auto_port`、`healthcheck`、`mcp.expose_status`、无 `requires`）；`ui-schema` 5 键；`/api/health`/`meta`/`catalog`/`disks`/`status`/`info`/未知接口 404、GET 访问 POST 路由 405、无任务 `stop` 409；静态页无内联脚本；前端 app.js 无 `innerHTML` |
| 宿主能力 | `root/ip_full/veth/udhcpc/xz/cgroup2` 全部就绪；cgroup 控制器含 `cpu/memory`；宿主信息（ImmortalWrt / 6.x / 核心 / 内存）读取正确；探测不再受遗留 `lbchk0/1` 网卡影响 |
| 真实安装 Alpine 3.22.8 | 自定义镜像源（关闭端口）不可达告警后回退官方源成功，耗时约 41 s；并发安装 409；阶段依次推进到 done/100%；日志含 `[100%] 安装完成`、`数据目录：`、`已设置自定义 root 密码`、`校验通过`；任务消息含 `SSH 登录：ssh root@192.168.1.x`；`.linuxbox-image`、`/etc/apk/repositories`（阿里云 v3.22 main+community）、`policy-rc.d`、`/etc/hostname`+`hosts`、`10-linuxbox.conf`、`sshd_config` 首行 `Include`、ed25519 主机密钥、`/etc/shadow` `root:$`、rootfs 内 `sshd/chpasswd` 全部核验；`rootfs.new` 已清理 |
| 独立网络与 SSH | netns `lbs-linuxbox` 建立；宿主侧 `lbs-linuxbox-h` 桥接到 `br-lan`；命名空间内 `lbs-linuxbox-g` 通过 DHCP 获得 `192.168.1.x/24`；租约文件 `IP/ROUTER/DNS/PREFIX=24`；rootfs 挂载 bind+proc+sysfs+dev+devpts；命名空间 `/proc/net/tcp` 监听 `:0016`；**paramiko 真实 SSH 登录**验证 Alpine Linux v3.22 / uid 0 / aarch64 |
| 密码 / 主机名 | 修改密码后旧密码被拒、新密码可登录且 `custom_password=true`；改主机名写入文件（无 `unshare` 时跳过在线 UTS 校验并说明） |
| 网络模式 | `static` 立即生效（地址替换、默认路由 via 网关、租约与 `resolv.conf` 写入、状态视图同步、新静态 IP 可 SSH）；5 类非法参数 400；`gateway` 模式默认路由生效且保持运行；`dhcp` 恢复获取地址并清空静态 IP |
| 启停与 cgroup | 停止后 netns/veth 清理、rootfs 卸载、运行状态文件清理、`running=false`；启动恢复 IP/sshd/SSH；`mem 256/cpu 50` → `memory.max=268435456`、`cpu.max="50000 100000"`、`cgroup.procs≥1`、视图生效值正确；`0/0` 取消限制；3 类非法参数 400 |
| 自启项 | 添加/规范化（`net=lan,sshd`、`port=22,80`）、同名自动 `-2`、4 类非法 400；`autostart-cfg` 超时/最大重启保存；立即执行后 `/root/as.txt=hi`、常驻项 `daemon.log` 持续写入；`autostart.log` 含 `name (rc=0)` 与命令输出、`autostart.state` 含 `RESULT=OK`；删除常驻项后其守护进程被终止（日志不再增长）；日志清空接口 |
| 多子系统 | 中文名生成 `sub_xxx` 与独立 netns/数据目录；同名与 `a/b` 400；未安装启动失败；重命名（主机名回落 ID）与重名 400；`keep_data` 删除保留数据目录、彻底删除清理目录；唯一子系统不可删 |
| 快照备份 | 运行中创建 `e2e-before.tar.gz`（权限 600、大小 > 500 KB、列表含大小/时间）；`../evil.tar.gz` 400、同名 400；修改文件后 `restore force=true` 恢复：rootfs 内容回到备份时点、无 `.lbxnew/.lbxold` 残留、自动重启且 SSH 可登；重命名到含空格名称成功、重名 400；批量删除与不存在 404 |
| 日志 | 子系统 `/var/log/e2e-test.log` 出现在 `/api/logs`；`/api/logfile lines=2` 精确返回末两行；`src=linuxbox` 可读；路径穿越 400 |
| 取消 / 重装 | 新子系统安装 Ubuntu 26.04.1 后 0.8 s 取消：`phase=cancelled/ok=false`、日志 `[已取消]`、`rootfs.new`/`.install`/镜像包清理、仍为未安装；覆盖重装 Alpine 成功、日志含「覆盖重装」、新密码可登、主机名沿用 `lbx-alpine`、自启项自动执行 |
| 模块重启与自启 | `SIGTERM` 后日志含「已停止」且 rootfs 数据保留；以 `autostart=true` 重启后 35 s 内自动拉起子系统、IP 可用、自启项执行、日志含「开机自启：拉起子系统 linuxbox」、`job.json` 恢复 `done/ok`；再次 `SIGTERM` 后子系统独立存活（netns 与 SSH 仍可用）；第三次启动识别到运行中实例并跳过重复启动 |
| 清理核对 | 测试后 netns 列表、uci 校验和、原版目录与 `/opt/linuxbox` 列表与快照一致；无残留 `linuxbox-subsys` 进程与 `lbs-*` veth；测试目录已删除；cgroup 限制已全部取消 |

- **统一插件**：`zte/linuxbox` v1.3.0 将本模块作为第六个标签「子系统」以库包方式链接进单进程集成（`linuxbox/README.md` 记录统一插件 E2E 91/91、UI 冒烟 92/92，整进程 RSS 约 17.1 MB）。独立运行 VmRSS 实测约 9.5 MB（`memory_mb: 32` 为上限预算）。
- **存储空间下限设备验证**（`Temp/lbx_subsys_1g_check.py`，arm64 测试机，端口 19171）：`LBX_SUBSYS_DATA_ROOT` 指向 `/tmp`（tmpfs，可用约 950 MB）时 `POST /api/install` 返回 400、文案含「存储空间小于 1G / 不能安装 / U 盘 / 扩容」，未创建数据目录、无安装任务、未写 `job.log`；数据根改到 `/mnt/mmcblk0p6`（100+ GB 可用）后同一请求 200 并启动任务；共 **5/5 PASS**。
- **amd64 产物**：`python build.py --arch amd64` 构建通过（9,474,208 B → xz 3,665,740 B → rpkg 3,676,160 B），未在 amd64 设备实机联调。

## 已知限制

- 需要 root 权限与宿主 `ip-full`（支持 netns 的 `iproute2`）、内核 `veth`（`kmod-veth`）、`udhcpc`、`xz`；缺失时状态页会提示，可点击「修复宿主环境」一键安装，安装/启动接口在缺失时直接返回明确错误（宿主内置 veth 但缺 `ip-full`/`udhcpc` 时可修复；内核根本没有 veth 时不加载模块/无法修复）。
- 静态 IP 需与 `lan_if` 网段一致并自行确认未被占用；「仅网关」模式仅写默认路由，不配置地址（适用于需手工/上层分配地址的场景）。
- 运行时安装的 Alpine 等最小系统默认 **不含 `unshare`**：主机名写入 `/etc/hostname` 与 `/etc/hosts` 立即生效，但当前运行中的 UTS 宿主名在线切换依赖宿主提供 `unshare`；重启子系统后生效。
- `zstd` 压缩镜像需要宿主有 `zstd` 命令（内置 23 个镜像均不使用 zstd）。
- 宿主无 `tar` 的 `--xattrs/--posix` 支持不保证保留扩展属性；备份排除 `proc/sys/dev/run/tmp` 与包管理器缓存索引。
- 删除子系统会强制停止其进程并卸载 rootfs；运行中备份要求系统处于运行状态以保证一致性；恢复会覆盖当前 rootfs（先校验 `/bin/sh`，失败自动回滚）。
- 与 `lan_if` 同网段的其它设备可能通过 DHCP 池分配到子系统地址之外的地址；请勿把同一静态 IP 分配给多个子系统。
- 留空 root 密码时安装任务按宿主 `/etc/passwd` 中 **UID 0 账户** 的 `/etc/shadow` 哈希同步（原厂固件 root 已被改名为 `Z500_w9bZ`，不存在 `root` 行）；仅支持 `$1$/$5$/$6$/$y$/$2a$/$2b$/$2y$` 格式，同步失败（如宿主 UID 0 账户被锁定）时安装日志明确提示「未同步宿主 root 密码…请在子系统卡片『root 密码与主机名』中设置后再 SSH 登录」，此时 root 处于未设密码状态无法 SSH 登录。
- 未在真实中兴原厂固件的 ZTEPlus 宿主内联调；未创建 tag / Release。
