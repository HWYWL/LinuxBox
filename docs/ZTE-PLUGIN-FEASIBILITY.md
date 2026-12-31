# LinuxBox 适配 ZTEPlus 插件生态可行性评估（`zte` 分支）

> 评估日期：2026-12-29　目标仓库：[MiohalationM/zteplus](https://github.com/MiohalationM/zteplus)（`main`，v2.4.0 开发线）
> 评估设备：ImmortalWrt 25.12-SNAPSHOT aarch64（mediatek/filogic，Cortex-A53，python3 3.13.18，uhttpd，apk，无 `/Plugin`）

## 一、结论

| 路线 | 说明 | 可行性 |
|---|---|---|
| A. 把 LinuxBox 面板本身跑在**中兴原厂固件**上 | 依赖 LuCI/uhttpd/rpcd/uci/procd/opkg/apk/cgroup v2/netns/veth/python3，与 ZTE 原厂环境（BusyBox、iptables 1.4.13、cgroup v1、`/Plugin` 约 22 MiB 可用、无 nft/ipset、无 RTC、只读 rootfs、无 python3）冲突 | **不可行**（≈重写一个新产品，且存储/内核能力受限） |
| B. 在 OpenWrt/iStoreOS 的 LinuxBox 中新增「ZTE 插件」标签，实现 **RPKG 宿主契约**（安装 / 验签 / 启停 / 配置 / 反代 / 日志 / 卸载回滚） | 官方插件是静态 Go 二进制或薄壳脚本，实测在 aarch64 OpenWrt 上脱离 ZTEPlus 也能直接启动并出界面；缺的是宿主侧协议层 | **可行**，但只在 **ARM64 OpenWrt 宿主**上有完整价值；属于中等偏大工程（MVP 约 1.5–2.5 周，完整 v1.2 约 4–6 周） |
| C. 仅做「插件包上传 / 下载 + 手动解包运行」的轻量版 | 不做验签、不做反代/配置表单/host_api，只把插件当普通服务跑 | **可行且便宜**（数天级），但只能覆盖脚本/静态页/极简服务，官方带 Web UI 的插件体验差 |

**建议**：按路线 B 分三期落地（先「本地导入 + 官方 9 插件兼容 + 启停/日志/反代」，再补验签/市场/配置表单，最后按需补网络钩子与 host_api 桥）。路线 A 不建议投入。

## 二、ZTEPlus 插件生态要点

### 2.1 包格式（RPKG v1 / v1.1 / v1.2）

- 归档：支持 `.tar` / `.tar.gz` / `.tar.xz`，根目录必须有 `manifest.json`；可选 `signature.sig`、`ui-schema.json`、`templates/`、`defaults/`、`bin/`、`scripts/`、静态资源。
  - 实测 GitHub Release 的 `.rpkg` 是**未压缩 tar（ustar）**，BusyBox `tar -xf` 可直接解包（`lan-speed-1.1.2-arm64.rpkg` 2,176,000 B，成员：`manifest.json`、`signature.sig`、`README.md`、`bin/lan-speed.xz`、`bin/run.sh`、`scripts/probe.sh`）。
- 安全边界：只允许普通文件/目录，拒绝符号链接、硬链接、设备节点、绝对路径与 `..`；包体上限 32 MiB / 展开 64 MiB（USB 128/256 MiB，Lite 4/8 MiB）。
- 签名：Ed25519，签名消息为 `rpkg-v1\n` + `manifest.json` 原始字节，64 字节裸签名写入 `signature.sig`；`manifest.publisher` 为公钥 SHA-256 十六进制；公钥文件格式 `rpkg-v1-public <64hex>`；状态分 `verified` / `signed_unverified` / `unsigned`，允许本地未签名包但须标注来源。
- 热加载免重启：安装/更新/配置/启停/卸载都不重启路由器或面板。

### 2.2 `manifest.json` 主要字段

`format`、`id`（`^[a-z0-9][a-z0-9-]{1,31}$`）、`name`、`version`、`revision`、`description`、`icon`、`author`、`homepage`、`arch`（`arm64` / `armv5` / `any`）、`kind`（`service` / `task` / `page` / `runtime`）、`entry`、`args`、`entry_mode`（`extract` / `xz_runtime`）、`restart`、`memory_mb`、`privileged`、`cpu_affinity`（`auto` / `non_cpu0` / 核号）、`stop`、`config_files`、`network{ dns_port / auto_dns_port / redirect_tcp_port / redirect_udp_port / redirect_cidrs / lan_ports / net_up / net_down }`、`web_ui{ port / auto_port / unix_socket / static_dir / path / mount / title / device_action }`、`actions[]`、`schedule`、`reload`、`healthcheck`、`host_api[]`、`min_host_version`、`requires_pkg{ id, min_version, repo, optional }`、`requires{ min_ram_mb, capabilities, storage }`、`mcp.expose_status`。

### 2.3 宿主需注入的环境变量

`RPKG_ID / INSTANCE / VERSION / PKG_DIR / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / LAN_IP / LAN_BRIDGE / DNS_PORT / UPSTREAM_DNS / NOTIFY_URL / NOTIFY_TOKEN / HOST_API / HOST_TOKEN / HOST_VENDOR / HW_TIER / STORAGE_TIER / USB_DIR / USB_DATA_DIR / BUILTIN_BOX / DEP_DIR / DEP_BIN / ADMIN_PORT / ADMIN_SOCKET / PLUGIN_DNS_PORT / REDIRECT_TCP_PORT / REDIRECT_UDP_PORT`。

### 2.4 宿主能力面

- 进程生命周期：独立进程组、停止钩子（5s）、健康检查失败重启、重启退避、cgroup 内存限额（ZTE 为 cgroup v1 `memory.limit_in_bytes`）、`cpu_affinity` 绑核、64 KiB 内存日志环。
- 配置：`ui-schema.json` 表单（text/number/integer/bool/select/secret/textarea/address/port/device/devices/interface/usb_path）→ `${RPKG_CONFIG_DIR}/main.json`；`templates/` 极简模板语法；`config_files` 原始文件编辑；升级保留用户配置。
- 界面：`web_ui.static_dir` 静态托管，或 `port` / `auto_port` / `unix_socket` 由宿主在 `/api/v1/rpkg-ui/<id>/` 下反向代理（同源 iframe，剥离 Cookie/Set-Cookie，CSP `script-src 'self'`，透传 SSE/WebSocket）；SDK `/api/v1/rpkg-sdk/{theme.css,bridge.js,context}`。
- 网络：`network.dns_port`（宿主 DNS 接管，异常毫秒回落）、`redirect_tcp_port` / `redirect_udp_port`（iptables nat 专属链 `ZTEPLUS_PLUG_<ID>`）、`privileged + net_up/net_down`。
- 宿主能力桥（`RPKG_HOST_API`，Bearer 鉴权）：`/notify`、`/v1/devices`、`/v1/network`、`/v1/events`（SSE）、`/v1/summary`、`/v1/plugins`、`/v1/traffic/*`、`/v1/dns/stats`、`/v1/system/health`，按 `manifest.host_api` 权限逐接口 403。
- 市场：GitHub Topic `zteplus-plugin` + `zteplus-cat-*`（7 类）+ Release 资产；按架构/空间/已装运行时选变体（`-arm64` / `-arm64-slim` / `-arm64-shared` / `-armv5` / `-any`），`revision` 严格递增触发更新。
- 其他：`actions[]` 动作用户触发、`kind: task` + `schedule`（cron/@every）、只读 MCP `plugin_status_<id>`、Lite 单槽子集。

### 2.5 官方插件与底座

| 插件 | 形态 | 体积（轻量/完整） | 关键宿主能力 |
|---|---|---|---|
| `zteplus-box`（runtime） | 9 合 1 官方 + 社区底座（含 Lua 5.1 沙箱与 `httpd/fetch/json/kv/notify`） | 3.37 MiB rpkg | `entry_mode: xz_runtime` |
| `zteplus-runtime`（runtime） | 仅社区通用能力 | 2.27 MiB | 同上 |
| lan-speed | arm64，`bin/run.sh` + `bin/lan-speed.xz` | 14.8 KiB / 2.18 MB | `web_ui.port`、`actions`、`cpu_affinity`、`requires_pkg(optional)` |
| home-dns | arm64 | 14.8 KiB / 2.13 MB | `network.dns_port` |
| wireguard / tailscale | arm64，`privileged` | 30 KiB / 3.8 MB；3.65 MiB / 19.4 MB | `net_up/net_down`、`web_ui.port` |
| ddns / net-capture / smart-qos / ssh-tunnel / mcast-relay | arm64 | 9–20 KiB | `lan_ports` / `host_api` / `plugins:read` 等 |

### 2.6 中兴原厂环境硬约束（来自 ZTEPlus 文档，4B8/7B4 固件族）

- CPU：2×Cortex-A53（ZX279133），无 AES-CE；RAM 512 MiB（无 swap）；`/Plugin` 为 30 MiB JFFS2（4B8 初始可用约 22 MiB，硬底线 `≥ 2.5 MiB`），无 RTC。
- 网络：`iptables 1.4.13`（filter/nat/mangle，**无 nftables / ipset / TPROXY**），`ip_forward=0` + FFE 硬件转发保留；`cgroup v1`（`CONFIG_MEMCG=y`）。
- 系统：BusyBox 1.35（390+ applet，含 `xzcat/taskset/tc/flock`），无 uci/ubus/rpcd/LuCI、无 opkg/apk、无 python3；rootfs 只读。
- 已覆盖 12 款原厂机型（ARM64 为主，E2631 为 ARMv5 走 Lite 单槽）。

## 三、LinuxBox 现状与差距

- 定位：OpenWrt 24.x/25.x / iStoreOS 的 LuCI 应用（`luci-app-linuxbox`，ipk + apk，MIT）；页面为 LuCI view（`main.js` ~11.9k 行，现有 6 个标签：子系统 / 运行环境 / 沙箱 / 存储 / 定时任务 / 文件管理），后端为 `/usr/sbin/linuxbox`（ash，~3.2k 行）+ Python 3 辅助（`filemgr.py` ~1.9k 行、`lbx-term-py.py`）+ `/www/cgi-bin/lbx-*` CGI。
- 宿主强依赖：`uci`（~159 处）、`procd`、`rpcd/ubus`、`uhttpd`、`apk/opkg`、`cgroup v2`、`ip netns/veth`、`nft/iptables`、宿主 `python3`。
- LinuxBox 目前**没有**：反向代理、MCP 服务、通知中心、在线设备表/SSE 事件、GitHub 市场客户端、Ed25519 验签代码。
- 因此：LinuxBox 直接放到中兴原厂固件上跑（路线 A）需要替换 LuCI→自建 Web、uci→自建配置、opkg/apk→无包管理、procd→自建、cgroup v2→v1、netns/veth→未知/缺失、文件管理去 python3 化，还要在 22 MiB 闪存里放面板与子系统，实际等于重写且核心「Linux 子系统」卖点无法成立。

### 3.1 差距对照表（路线 B）

| RPKG 能力 | OpenWrt / LinuxBox 现状 | 适配方式 | 难度 |
|---|---|---|---|
| tar/tar.gz/tar.xz 解包（拒绝链接/穿越） | Python `tarfile` 可用 | 新增 `pluginmgr.py`（或独立守护）实现校验、清单解析 | 低 |
| Ed25519 验签（`rpkg-v1\n`+manifest） | 无现成代码 | 纯 Python RFC 8032 验签或编译小工具；信任库/来源状态 UI | 中 |
| 安装目录 / 注册表 / 升级保留配置 / 回滚备份 | LinuxBox 有数据盘与状态目录 | 选用持久目录（如数据盘 `plugins/` 或 `/opt/linuxbox/rpkg`），注意官方包体积（tailscale 19 MB） | 中 |
| 进程启停 / 退避重启 / 停止钩子 / 开机自启 | `procd` 可用 | 每插件生成 procd 实例或自建 supervisor；`RPKG_*` 环境变量注入 | 中 |
| 内存限额 / 绑核 | cgroup v2 + `taskset` | 映射为 cgroup v2 `memory.max`；`non_cpu0` → `taskset -c 1` | 低 |
| 日志环 64 KiB + 实时查看 | 无 | 重定向 stdout/stderr 到环形缓冲文件，页面轮询 | 低 |
| 配置表单（ui-schema）/ 模板 / config_files | 无 | 前端动态渲染表单 + 后端模板引擎（极简语法） | 中 |
| `web_ui` 静态页 / 端口反代 / unix socket + SSE/WS + CSP + SDK | uhttpd 无内置反代，CGI 不适合长连接 | 需要独立反代（推荐随包一个小型 Go 反代二进制；Python asyncio 可行但 WS/SSE 较脆）；`/api/v1/rpkg-sdk/*` 需自实现 | 中高 |
| `actions[]` / `healthcheck` / `reload` | 无 | 后端触发动作、HTTP 探活、SIGHUP/脚本重载 | 中 |
| `requires_pkg` 运行时与 `xz_runtime` 缓存 | 无 | 安装时校验依赖、解压 `.xz` 到 tmpfs 缓存、注入 `RPKG_DEP_BIN` | 中 |
| 网络钩子：`dns_port` / `redirect_tcp|udp_port` / `lan_ports` / `net_up,down` | OpenWrt 为 fw4/nft + dnsmasq；ZTE 为 iptables 1.4.13 + 自有 dnsguard | 语义不同：需用 nft/iptables 自建转发链并接 dnsmasq（或插件直连端口）；`privileged` 需用户确认 | 高 |
| 宿主能力桥（notify / devices / network / events SSE / summary / plugins / traffic / dns / system） | 无通知中心、无设备表 API、无 SSE、无 MCP | 需新增：设备表读 `/tmp/dhcp.leases`/ubus、网络快照、SSE 事件、事件中心；插件缺桥时须确认可优雅降级 | 中高 |
| 市场（GitHub Topic/Release 变体选择、`revision` 更新） | 无 | 后端调 GitHub API；MVP 可只做「粘贴仓库/本地包」 | 中 |
| 只读 MCP `plugin_status_<id>` | LinuxBox 无 MCP | 可选，后置 | 中 |
| 架构限制 | 官方插件仅 `arm64` | **x86_64 OpenWrt 只能跑 `arch:any` 的 Lua/脚本/静态页插件**；ARM64 OpenWrt 才能跑官方 Go 插件 | 约束 |

## 四、实测证据（2026-12-29，ImmortalWrt 25.12 aarch64）

| 测试 | 步骤 | 结果 |
|---|---|---|
| 官方完整版插件 `lan-speed-1.1.2-arm64.rpkg`（2.18 MB，未压缩 tar） | `tar -xf` 解包；设置 `RPKG_ID/PKG_DIR/CONFIG_DIR/DATA_DIR/RUNTIME_DIR/ADMIN_PORT=19110/LAN_IP/LAN_BRIDGE` 后 `sh bin/run.sh` | **PASS**：自动 `xzcat` 出 7.08 MB 二进制到运行时目录 → 监听 `127.0.0.1:19110` → `curl /` 返回插件完整 HTML（`<title>内网测速与链路监控</title>`），stdout 日志正常；`kill` 后退出 |
| 官方轻量版 `lan-speed-1.1.2-arm64-shared.rpkg`（14.8 KB） | 解包 `zteplus-box-2.5.1-arm64.rpkg` 取 `bin/zteplus-box.xz`，`xzcat` 得 11.5 MB 静态二进制；`RPKG_DEP_BIN` 指向它后运行 `bin/run.sh` | **PASS**：`--has lua` / `--has lan-speed` 返回 0，`--list` 列出 `ddns/fetch/home-dns/httpd/json/kv/lan-speed/lua/mcast-relay/net-capture/notify/runtime`；共享版在 `127.0.0.1:19111` 正常起服务并返回界面 |
| 宿主环境核对 | `uname -m`、工具与路径检查 | aarch64、python3 3.13.18、uhttpd、procd、rpcd、apk、taskset、tc、iptables、nft 均在；**无 `/Plugin`**、`/overlay` 仅剩 25.8 MB |

结论：**插件二进制与薄壳运行时本身与 OpenWrt aarch64 兼容**，ZTE 原厂专属的是宿主契约（环境变量、反代、配置、权限与网络接管）而不是插件本体。

## 五、建议方案（路线 B，分三期）

### 一期（MVP，约 1.5–2.5 周）：能装、能跑、能看
1. 顶部导航新增第 7 个标签「插件」（`#tab=plugins`；窄屏 7 列改用可横向滚动）。
2. 后端 `pluginmgr.py` + CGI：上传/导入 `.rpkg`（tar/tar.gz/tar.xz）、安全解包（拒绝链接/`..`/绝对路径）、`manifest` 校验、安装到持久目录、生成 procd 实例（或自建 supervisor）、注入 `RPKG_*`、日志环形缓冲、卸载（保留/清除配置与数据可选）。
3. 反代：小型同源反代（优先 Go 单文件；或 Python asyncio）把 `/api/v1/rpkg-ui/<id>/` 转到 `127.0.0.1:<admin_port>`，支持 SSE/WS，剥离 Cookie；或先以「新窗口直连插件端口」过渡。
4. 页面：插件卡片（名称/版本/状态/端口/启动时间）、启动/停止/重启、日志弹窗、卸载。
5. 兼容验证清单：`lan-speed`、`home-dns`（DNS 端口仅本机监听，接入 dnsmasq 放二期）、`ddns`、`wireguard`、`net-capture` 等逐个冒烟。

### 二期（约 1.5–2 周）：体验与来源可信
1. Ed25519 验签（`publisher` 匹配、`verified/signed_unverified/unsigned` 标识、信任公钥管理）。
2. `ui-schema.json` 表单 + `templates/` 渲染 + `config_files` 编辑器；`actions[]`；健康检查与 `reload`。
3. 升级（`revision` 比较、保留配置、上一版回滚）、`requires_pkg` 依赖提示与一键安装 `zteplus-box`。
4. 市场：GitHub Topic 检索 + Release 资产变体选择（按 arm64/空间/已装运行时）；离线导入与 URL 导入。
5. cgroup v2 内存限额、`cpu_affinity` 绑核、`kind: task` + `schedule`（复用 LinuxBox 的 cron 标记块机制）。

### 三期（按需，约 2 周+）：深度集成
1. `network.dns_port` 接 dnsmasq 上游/分流；`redirect_*`（nft/iptables 专属链）与 `lan_ports` 放行；`privileged` 安装前醒目确认。
2. 宿主能力桥：`notify`（转 LinuxBox/LuCI 通知或日志）、`/v1/network`、`/v1/devices`（读 DHCP 租约/ubus）、`/v1/summary`、`/v1/events` SSE、`/v1/plugins`。
3. SDK（`theme.css`/`bridge.js`/`context`）与 iframe 画布统一；MCP 状态暴露（如后续给 LinuxBox 加 MCP）。

### 路线 A 复评要点
若坚持「面板跑在中兴原厂固件」，需同时解决：无 LuCI/uhttpd/rpcd/uci、无 opkg/apk、无 python3、cgroup v1、无 nft/ipset、22 MiB 闪存、无 RTC、内核 netns/veth/overlay 模块未知、文件管理后端需重写。结论：**不建议**；若确需在中兴设备上提供类似能力，更现实的是把功能做成 ZTEPlus 的 `.rpkg` 插件（复用其宿主、权限与签名体系）。

## 六、风险与注意

1. **许可**：ZTEPlus 核心为 GPL-3.0（官方插件与底座为 MIT），LinuxBox 为 MIT。宿主契约应以公开文档为准做独立实现，不要直接拷贝 GPL 源码（如 `verify_rpkg.py`、宿主 Go 代码）进 LinuxBox 仓库。
2. **架构**：官方 9 插件均 `arch: arm64`；x86_64 OpenWrt 只能跑 `arch:any` 插件（Lua/脚本/静态页），需在 UI 明示。
3. **安全**：插件以 root 运行、可申请 `privileged`/网络接管/宿主桥权限；必须保留验签与来源标注、安装前权限预览、卸载与回滚、日志可审计。
4. **`/Plugin` 假设**：实测环境无 `/Plugin`；`zteplus-box` 的 Lua 沙箱与 `kv`/`fs` 空间底线可能假设该路径存在，需继续验证或在 OpenWrt 上建立兼容目录/绑定。
5. **契约演进**：RPKG 在两个月内从 v1 → v1.2（v2.1→v2.2），字段持续增加；建议只承诺 v1.1/v1.2 子集并在 UI 标注「兼容 ZTEPlus v2.2+ 插件」。
6. **uhttpd 限制**：CGI 不适合 SSE/WS 长连接与流式反代，反代需独立进程（Go 单文件最稳），构建脚本要增加 arm64/amd64 交叉编译。

## 七、待确认

1. 目标是「在 OpenWrt 的 LinuxBox 里管理 ZTE 插件」（路线 B），还是「让 LinuxBox 跑在中兴原厂固件上」（路线 A）？
2. 若走 B：优先做本地导入 + 官方插件兼容（MVP），还是先做在线市场？
3. 目标宿主是否以 ARM64 OpenWrt 为主（官方插件只有 arm64）？
4. 是否接受「随包附带一个小型 Go 反代/验签辅助二进制」（否则全 Python 实现，WS/SSE 与验签更复杂）？

## 八、重写评估：ARM-only、按 ZTEPlus 插件生态重写 LinuxBox（2026-12-29 追加）

> 前提：不做 x86，只面向中兴原厂固件（ARM64 为主，少量 ARMv5*Lite*）。「重写」指放弃 LuCI/Python 技术栈，用 Go 静态二进制 + 内嵌前端，按 RPKG 插件生态重构。

### 8.1 结论

| 重写口径 | 可行性 | 说明 |
|---|---|---|
| **① LinuxBox 功能做成 ZTEPlus 的 RPKG 插件**（文件管理 / 定时任务 / 终端等） | **可行，推荐** | 安装、验签、启停守护、反向代理、`ui-schema` 配置表单、`host_api`、开机自启全部由 ZTEPlus 宿主提供；LinuxBox 只需用 Go 重写后端并复用前端交互，工作量 2–4 周/插件 |
| **② 独立重写一个完整的 ZTEPlus 级宿主 + 面板**（自带插件市场与 RPKG 宿主契约） | **技术可行，但成本高、差异化弱** | ZTEPlus 宿主本体约 **18.9 万行 Go（384 个 `.go` 文件）** + 2.76 万行前端源码，压缩后 `zteplus.xz` 仅 3.73 MB；做到同等兼容需 4–6 个月，且与 ZTEPlus 正面重叠 |
| **③ 连「子系统 / 沙箱 / 运行环境 / 存储」一起搬到中兴原厂固件** | **不可行** | 512 MiB 内存（MemTotal 413 MiB、无 swap）、`/Plugin` 30 MiB JFFS2（可用约 22 MiB，硬底线 2.5 MiB）、rootfs 只读、无 cgroup v2、无 overlay/netns 保障、无 apk/opkg/python3；装不下也跑不动 Ubuntu/Debian rootfs |

**一句话**：硬件和固件环境本身够跑「重写后的 LinuxBox」（ZTEPlus 已在 12 款机型上证明），但重写的正确姿势是 **①做成 ZTEPlus 的插件**，而不是 ②另起一个宿主，更不是 ③把子系统容器搬过去。

### 8.2 中兴原厂约束基线（来自 ZTEPlus v2.4.0 文档，未在本机真机复测）

| 维度 | 约束 |
|---|---|
| CPU / 内存 | `ZX279133` 2×Cortex-A53 @1.0 GHz（无 AES-CE）；512 MiB RAM / 413 MiB MemTotal、无 swap；`SR7011` 仅 256 MiB（compact 档） |
| 持久化 | `/Plugin` 30 MiB JFFS2（4B8 初始可用约 22 MiB，硬守 ≥2.5 MiB；星云 MAX 为 40 MiB）；无物理 USB 口的部分机型（如 256 MiB 内存的 SR6110 仅 5 MiB 可用闪存）；带 USB 机型可由 ZTEPlus USB 外置存储托管（见 8.6）；rootfs 只读；OTA 不保证保留 `/Plugin` |
| 网络 | `iptables 1.4.13`（filter/nat/mangle，**无 nftables/ipset/TPROXY/TUN/TAP**）；`ip_forward=0` + FFE/NPU 硬件转发；出向 NAT 为 ZTE `FULLCONENAT` |
| 内核隔离 | **仅 cgroup v1（memcg）**，无 cgroup v2；namespaces / overlayfs 未在文档中验证；无 RTC |
| 用户态 | BusyBox 1.35（390+ applet，含 `xzcat/taskset/tc/flock`）；**无** uci/ubus/rpcd/LuCI、无 opkg/apk、无 python3 |
| 宿主形态 | 纯 Go 标准库零第三方依赖，`GOMEMLIMIT` 24–64 MiB；`xz (dict=4M, CRC32)` 落盘、运行期解压到 tmpfs（或 compact 档 Direct-ELF）；前端 Preact 内嵌、gzip ≤250 KiB；控制台 `:9099` |
| 安装机制 | 不刷机：冷备 `config.bin` → 临时 Telnet → 固化 Ed25519 SSH → 插件区落盘；开机自启走 `PluginInfo`（4B8+）、`QDCfg`（SR7011）、`owdpts` 文本挂钩（Lite）三套布局 |

### 8.3 LinuxBox 六大标签在中兴固件的存活矩阵

| 现有标签 | 依赖 | 中兴原厂能否保留 | 重写建议 |
|---|---|---|---|
| 子系统（Ubuntu/Debian rootfs 沙箱） | chroot/netns/overlay、cgroup v2、数百 MB 存储 | **否**（22 MiB 存储 + 413 MiB 内存 + 只读 rootfs）；**带 USB 机型存储不再否决**，见 8.6 | 无 USB 机型放弃；带 USB 机型可探索 Alpine minirootfs chroot（待真机内核验证） |
| 运行环境 | opkg/apk/python3 安装器 | **否** | 放弃 |
| 沙箱 | 隔离原语 + 存储 | **否 / 未知** | 放弃 |
| 存储（数据卷 bind mount） | mount 命名空间 / fstab | **有限**（可 `mount --bind`，但 22 MiB 下价值低，且无 cgroup v2 限额） | 不做或仅做 USB 挂载/共享管理 |
| 定时任务 | cron / 调度器 | **是**（BusyBox `crond`，或自研调度器） | 可做（Go 重写，`kind: task` + `schedule` 模式） |
| 文件管理 | 纯文件操作 + HTTP 后端 | **是**（不依赖 LuCI，但 Python 后端必须重写为 Go，前端适配自有 API） | **首发首选**（Go 重写 `filemgr` + 复用现有文件管理前端交互） |
| （新增）终端 / 网络工具 / 插件市场 | PTY、iptables、GitHub | **是** | 终端可做；网络工具与 ZTEPlus 重叠 |

结论：**真正可移植的核心资产只有「文件管理 + 定时任务 + 终端 + 前端设计」，而不是「Linux 子系统」**。重写后的 LinuxBox 在 ZTE 上实际是一个「文件/任务/工具面板」。

### 8.4 三条路径的工作量与风险

| 路径 | 内容 | 预估工作量 | 风险 |
|---|---|---|---|
| **① 插件化（推荐）** | 先做「文件管理」RPKG 插件：Go 静态二进制 + 内嵌前端，经 `web_ui.port` 或 `unix_socket` 由 ZTEPlus 反代到 `/api/v1/rpkg-ui/<id>/`；配置/数据落 `RPKG_CONFIG_DIR`/`RPKG_DATA_DIR`；再补「定时任务」插件 | 文件管理 2–4 周；定时任务 1–2 周；首个插件 < 3 MB 压缩 | 依赖用户已装 ZTEPlus；插件运行于宿主内存池（16–96 MiB 档）；前端需适配同源 iframe（CSP `script-src 'self'`、剥离 Cookie） |
| **② 独立宿主重写** | 重写 RPKG 宿主契约（安装/验签、守护、反代 SSE/WS、`ui-schema`、`network` 钩子、`host_api`、MCP、三套固件布局）、自带面板与插件市场 | MVP 8–12 周；可发布版 4–6 个月；对齐 ZTEPlus 6–9 个月 | 需多型号真机（4B8+ 系、SR7011 256M、Lite）；OTA 后自启/恢复；恢复与救砖路径；与 ZTEPlus 占同一 22 MiB 空间；差异化弱 |
| **③ 子系统迁移** | 在 ZTE 上跑容器/沙箱 | — | **不可行**，不建议投入 |

### 8.5 推荐路线与验证清单

**推荐：路径 ①**——把 LinuxBox 的「文件管理」重写为 ZTEPlus RPKG 插件，先在 OpenWrt/ImmortalWrt aarch64 的 ZTEPlus 宿主里跑通，再上真机。理由：复用 ZTEPlus 已验证的安装链路（免刷机、SSH、PluginInfo/QDCfg/owdpts 三套自启）、验签与反代，避免重造 19 万行宿主；LinuxBox 只需维护自己的业务代码（MIT，不触碰 GPL-3.0 宿主源码）。

上真机前需确认：
1. 目标机型与固件（`PluginInfo` 4B8+ / `QDCfg` SR7011 / `owdpts` Lite）以及 `/Plugin` 实测可用空间；
2. ZTEPlus 版本（≥ v2.2 支持 RPKG v1.2 的 `web_ui.unix_socket`/`port` 与 `ui-schema`）；
3. 是否接受「LinuxBox 以插件形态进入 ZTEPlus 市场（GitHub topic `zteplus-plugin`）」而非独立面板；
4. 若坚持独立宿主（路径 ②），是否具备 4B8+ / 256M / Lite 三类真机用于验证与回滚测试。


### 8.6 带 USB 机型的约束重估（「有些型号能插 USB」）

> 依据：ZTEPlus v2.1+ USB 外置存储托管（Beta）文档（`docs/design/RPKG-V1.md`、`docs/PLUGIN-BETA.md`、`skills/zteplus-plugin-adapt/SKILL.md`、`docs/ROADMAP.md`）。结论均为纸面推演，未经中兴真机复测。

**ZTEPlus 侧的 USB 能力（Beta）**：只读解析 `/proc/mounts` 发现可移动卷，绝不 `umount`、不改原厂挂载；绑定只在卷根建隔离 `.zteplus/` + 随机 `volume-id`，插件包与 `data/` 落在 `.zteplus/plugins/<id>/`。USB 目标下包体上限 128 MiB / 展开 256 MiB / 卷保留 ≥64 MiB；`manifest.requires.storage` 三档 `any` / `usb_preferred` / `usb_required`；注入 `RPKG_USB_DIR`、`RPKG_USB_DATA_DIR`；FAT32/exFAT/NTFS 或 `noexec` 卷由宿主把入口二进制按 SHA-256 暂存到 tmpfs `.exec-cache/` 执行；热拔出/安全弹出 → `waiting_usb` / `usb_detached`（不触发崩溃退避）；市场按 `zteplus-usb` / `zteplus-cat-storage` 标注「需 USB 存储」。已知带 USB 机型：星云 MAX（SR1010，USB 3.0，`/Plugin` 40 MiB）、问天 BE7200 系列；无 USB 的 256 MiB 机型：巡天 AX3000 Pro+（SR6110，5 MiB 可用闪存）。

**USB 对三条路径的重估**

| 路径 | USB 前瓶颈 | USB 后变化 | 结论是否改变 |
|---|---|---|---|
| ① 插件化（文件管理/定时任务） | 内存 16–96 MiB 档、同源 iframe CSP、宿主 Beta 契约；存储不紧（首包 <3 MB，22 MiB 装得下） | 数据目录、上传/解压临时区、归档与日志可落 `RPKG_USB_DATA_DIR`；manifest 标 `usb_preferred` 即「有 USB 落 USB、无 USB 回退 /Plugin」 | **不变，仍推荐** |
| ② 独立宿主重写 | 4–6 个月工作量、与 ZTEPlus 正面重叠、宿主 3.73 MB 压缩包本已放得下 | 无变化（USB 解决的不是它的瓶颈） | **不变，仍不推荐** |
| ③ 子系统 / 沙箱迁移 | 22 MiB 存储直接否决 | **存储不再否决**：Alpine minirootfs（压缩约 8 MB / 展开约 50 MB）可放 USB（256 MiB 展开上限、64 MiB 底线内） | **由「不可行」→「带 USB 机型的窄场景待验证」** |

**USB 解不掉的限制**（决定 ③ 仍然只是可选探索，不是主线）

| 限制 | 说明 |
|---|---|
| 内存 | 413 MiB MemTotal、无 swap，RAM 与宿主/插件共享；chroot 常驻 + python3 约 30–60 MiB，须用 cgroup v1 `memory.limit_in_bytes` 兜底。U 盘做 swap 不推荐（USB 2.0 随机 IO 差 + 写寿命） |
| 内核能力 | `chroot` / `mount --bind` 有 root 即可；`netns` / `veth` / `overlayfs` / `TUN` 取决于原厂内核编译项，且**无 kmod 加载链路**，Alpine 自带模块与中兴内核不匹配，「网络命名空间隔离」大概率仍不可得 |
| CPU | 2×A53 @1.0 GHz、无 AES-CE；prebuilt 可跑，编译须在 PC 交叉 |
| 机型覆盖 | 无 USB 的 256 MiB 机型（SR6110 / SR7011）覆盖不到；若做 ③ 必须 `requires.storage: "usb_required"`，市场会标「需 USB 存储」，不能作为全系卖点 |
| USB 托管仍是 Beta | 绑定/迁移/弹出/日志归档是宿主行为；插件须处理 `waiting_usb` / `usb_detached` / `SIGTERM`、`noexec`、自解压走 `${RPKG_RUNTIME_DIR}`，且冷启动 U 盘未接入时不能报 failed |

**若推进 ③，真机先验清单（每项 1 条命令，成本极低）**

1. `cat /proc/filesystems | grep -E 'overlay|fuse'`；`zcat /proc/config.gz | grep -E 'CONFIG_(USER_NS|NET_NS|OVERLAY_FS|TUN|VETH|SWAP)'`（无 `config.gz` 则查 `/proc/kallsyms` 符号）
2. `unshare -m -p -n true`、`mount --bind /tmp /mnt`、`chroot /mnt/usb/<rootfs> /bin/sh` 三条逐一试跑
3. `cat /sys/fs/cgroup/memory/memory.limit_in_bytes` 可写；`free -m` 实测余量
4. U 盘顺序读速（区分 USB 2.0 机型与星云 MAX 的 USB 3.0）

**修订后的建议**

- **主线不变**：先做 ①「文件管理」RPKG 插件，不依赖 USB、全系可装；manifest 用 `requires.storage: "usb_preferred"`，`RPKG_USB_DATA_DIR` 判空后再用，无 USB 自动回退 `/Plugin`。
- **可选第二曲线（仅带 USB 机型）**：插件内做「USB 工作区」——USB 上的 Alpine minirootfs + 目录挂载 + 文档/下载/备份，把 LinuxBox 的「子系统」标签以 USB 外设形态保留下来，且不占 22 MiB 闪存。**前置条件是真机内核清单全部通过**，未通过则不做。
- ②（独立宿主重写）结论不变：不推荐。

### 8.7 骨架落地记录（2026-12-29，路径 ①）

已在 `zte` 分支新增 **`zte/linuxbox-filemgr/`**（`v0.1.0`）：Go 标准库零依赖后端 + `go:embed` 内嵌前端 + `build.py` 打 RPKG（`entry_mode: xz_runtime`、`web_ui.auto_port`、`requires.storage: usb_preferred`、`healthcheck: /api/health`、`ui-schema.json` 4 项配置）。

| 项目 | 结果 |
|---|---|
| 包体 | `linuxbox-filemgr-arm64.rpkg` **1,976,320 B**（未压缩 tar；原始二进制 6.42 MB → xz dict=2 MiB 后 1.96 MB，30.5%） |
| 依赖 | 纯 Go 标准库（`CGO_ENABLED=0`，linux/arm64 静态），无 python3 / uci / opkg；`/Plugin` 22 MiB 可用空间下占 1.9 MB |
| 运行内存 | 空载 VmRSS ≈ **7.8 MB**（`memory_mb: 24`，落在插件内存池最小档内） |
| 接口 | list / read / write（原子写入、保留权限位）/ download / mkdir / rename / delete（逐项结果 207）/ upload（多文件、同名 207 可确认覆盖、文件名穿越清洗）/ meta / health |
| 保护 | `/proc` `/sys` `/dev` `/Plugin` `/status` 子树禁改；系统顶层目录禁删改；`RPKG_PKG_DIR` 保护；`readonly` 模式；`/etc` 普通文件可编辑 |
| 验证 | `go test ./...` 通过；OpenWrt aarch64 测试机按 RPKG 环境变量独立运行 **55/55 PASS**（含 `tar -xf` 解包、`xz -t`、`main.json` 生效）；Playwright 经 `/api/v1/rpkg-ui/linuxbox-filemgr/` 反代前缀 + 宿主 `theme.css`/`bridge.js` **53/53 PASS**（亮/暗主题、上传、编辑、批量删除等） |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/反代/热拔出联调；签名与 Release；搜索/压缩解压/图片预览；Lite(armv5) 变体 |

说明见 `zte/linuxbox-filemgr/README.md`；下一步按 8.5 清单在带 USB 的中兴真机上装 ZTEPlus 宿主（≥ v2.2）后安装本包联调。

### 8.8 迭代记录：搜索 / 批量下载 / 压缩解压（2026-12-29，v0.2.0）

在 `zte/linuxbox-filemgr/` 骨架基础上补齐三项能力，仍为纯 Go 标准库零依赖（无新增第三方模块），包体 **2,099,200 B**（原始二进制 6,815,904 B，xz 后 2,089,484 B，30.7%），带全部接口压测后 VmRSS ≈ **11.5 MB**。

| 能力 | 接口 | 实现要点 |
|---|---|---|
| 递归搜索 | `GET /api/search?path=&q=&show_hidden=&limit=` | 不区分大小写子串，含 `* ? [` 转通配符；不跟随符号链接、跳过 `/proc` `/sys` `/dev`；上限 50000 次扫描 / 8 s / 默认 200 条（最大 1000），返回 `scanned/truncated/timedOut/rel`；UI 新增搜索框、搜索信息条与「返回目录」，结果行显示相对路径并支持选中/删除/下载 |
| 批量下载 | `POST /api/download-archive` | 多选流式 ZIP（`format` 可 `tar.gz`），不落盘；单文件 `名称.zip`、多项 `files.zip`；符号链接与虚拟文件系统跳过/拒绝 |
| 压缩 / 解压 | `POST /api/archive`、`POST /api/extract` | 压缩支持 zip / tar.gz，写临时文件后原子 rename、同名 409 可 `overwrite`、排除目标自身与临时文件、已压缩扩展名 Store 其余 Deflate/BestSpeed；解压按魔数识别 ZIP / tar.gz / tar，默认解到同名目录，拒绝绝对路径/盘符/`..` 穿越，跳过符号链接与设备文件，上限 5000 条目 / 单文件 256 MiB / 总量 512 MiB，失败回滚已写文件；UI 行内「解压」按钮与选择条「打包下载」「压缩」按钮 |

验证：`go test ./...` 通过（新增搜索与压缩/解压/批量下载用例，含恶意 zip 穿越用例）；OpenWrt aarch64 测试机 E2E **82/82 PASS**；Playwright UI 冒烟 **77/77 PASS**（新增截图 `ui-preview/zte-fm-search.png`）。说明见 `zte/linuxbox-filemgr/README.md`。

### 8.9 迭代记录：chmod / 图片预览 / 7z 与 RAR 解压（2026-12-29，v0.3.0）

在 v0.2.0 基础上补齐三项高频能力。为支持 7z 与 RAR，后端首次引入第三方纯 Go 解码库（`github.com/bodgit/sevenzip v1.6.7`、`github.com/nwaples/rardecode/v2 v2.4.7`），`go.mod` 升至 `go 1.26.0`，仍保持 `CGO_ENABLED=0` 静态单文件。包体 **2,519,040 B**（原始二进制 8,192,160 B，xz 后 2,509,436 B，30.6%；比 v0.2.0 的 2.10 MB 增加约 0.42 MB），全量接口压测后 VmRSS ≈ **14.0 MB**（`memory_mb` 由 24 调至 32）。

| 能力 | 接口 / UI | 实现要点 |
|---|---|---|
| 权限修改 | `POST /api/chmod {path, mode}`；行内「权限」按钮 + 弹窗 | `mode` 接受 3–4 位八进制字符串或整数（支持 setuid/setgid/sticky，`0–0o7777`），非法返回 400 `bad_mode`；弹窗 3×3 读/写/执行复选框与八进制输入双向联动，实时预览 `-rw-r--r--`，保存后回读实际权限并刷新；经 `checkMutation`：系统顶层受保护目录 403，符号链接 400 `unsupported`，只读模式 403；`/api/list` 条目新增 `modeNum`（4 位八进制） |
| 图片预览 | `GET /api/preview?path=`；点击图片行或行内「预览」 | 扩展名白名单 png/jpg/jpeg/gif/webp/bmp/svg/ico/avif；响应 `Content-Disposition: inline`、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox`、`Cache-Control: no-store`，`http.ServeContent` 支持 Range；上限 64 MiB（413），非图片 415，目录 400；弹窗 onload 显示 `宽×高` 并可下载，Esc/遮罩/按钮关闭；只读模式与下载仍可用 |
| 7z / RAR 解压 | `POST /api/extract`（按魔数识别 `7z` `37 7A BC AF 27 1C`、`RAR` `Rar!\x1a\x07`） | 7z：`sevenzip.OpenReader`，目录条目保留，跳过符号链接与非常规条目；RAR：`rardecode.OpenReader`（`MaxDictionarySize(32 MiB)`）支持 RAR4 与 RAR5，保留空目录，跳过链接条目；沿用既有目标目录、409/`overwrite`、路径穿越过滤、条目/大小上限与失败回滚；加密包（7z 加密数据/加密头、RAR 加密头/加密文件）统一返回 415 `encrypted`，损坏包或 RAR 多卷不完整返回 415 `bad_archive` |

验证：`go test ./...` 全部通过（新增 chmod 解析/往返/接口与保护、预览白名单/头/超大、7z 与 RAR4/RAR5/加密/损坏/只读用例，样本位于 `zte/linuxbox-filemgr/testdata/`，由 RARLab 官方 `rar` 6.24 与 py7zr 生成）；OpenWrt aarch64 测试机 E2E **104/104 PASS**；Playwright UI 冒烟 **102/102 PASS**（新增截图 `ui-preview/zte-fm-chmod.png`、`ui-preview/zte-fm-preview.png`）。限制：不支持密码解压与 7z 分卷，RAR 字典上限 32 MiB。说明见 `zte/linuxbox-filemgr/README.md`。

### 8.10 第二条插件线：定时任务 linuxbox-jobs v0.1.0（2026-12-29）

按 §8.3 矩阵，定时任务是原六大标签中除文件管理外唯一可直接移植的模块。已在 `zte` 分支新增 **`zte/linuxbox-jobs/`**（`v0.1.0`）：Go 标准库零第三方依赖 + 进程内调度器（不依赖 cron/uci/python3）+ `go:embed` 前端，RPKG 契约与 `linuxbox-filemgr` 一致（`entry_mode: xz_runtime`、`web_ui.auto_port`、`requires.storage: usb_preferred`、`healthcheck: /api/health`、`memory_mb: 16`）。

| 项目 | 结果 |
|---|---|
| 包体 / 内存 | `linuxbox-jobs-arm64.rpkg` **2,048,000 B**（原始二进制 6,684,832 B，xz 后 2,038,264 B，30.5%）；全量接口压测后 VmRSS ≈ **10.3 MB**（`memory_mb: 16`） |
| 依赖 | 纯 Go 标准库（`CGO_ENABLED=0`，linux/arm64 静态），无 cron / uci / opkg / python3；`go.mod` 要求 `go 1.24` |
| 调度 | `interval`（1–10080 分钟，对齐分钟）/ `daily` / `weekly`（多选星期）/ `monthly`（多日，超出当月天数按月末）/ `boot`（启动后延迟，每次进程启动只触发一次）/ `cron`（5 段标准表达式，支持 `* , - /`、英文月周缩写、日与周同时限定时取「或」）；到点先推进 `nextRunAt` 再执行，停机错过不补跑 |
| 动作 | `cmd`（`/bin/sh -c`，5–600 秒超时，独立进程组整组 SIGKILL，合并输出截断 8 KiB，注入 `LBX_JOB_*` 环境变量）；`backup`（源文件/目录 → `tar.gz`，默认 `USB_DATA_DIR/backups`，`keep` 只清同前缀旧备份，自包含目标目录自动跳过，上限 20000 条目 / 512 MiB）；`cleanup`（通配符 + `olderDays`，可递归 / 演练，拒绝 `/` `/etc` `/usr` `/bin` `/sbin` `/lib*` `/proc` `/sys` `/dev` `/overlay` `/rom` `/boot` `/www` `/Plugin` `/status` 及其子树，插件自身数据/USB/备份目录例外） |
| 接口 | `GET /api/health`、`GET /api/meta`、`GET/POST /api/jobs`、`PUT/DELETE /api/jobs/{id}`、`POST /api/jobs/{id}/run`（202；运行中 409 `running`）、`GET /api/runs?job=&limit=` |
| 持久化 | `${RPKG_DATA_DIR}/jobs.json`（定义 + 最近运行状态 + `nextRunAt`）、`runs.json`（最近 100 条，输出截断 2048 字符），临时文件 + 原子 rename；损坏的 `jobs.json` 回退为空并另存 `.corrupt` |
| 配置 | `ui-schema.json`：`enabled`（关闭=仅手动运行）、`default_timeout_s`（5–600，默认 60）、`backup_dir`（留空=自动按 USB 数据目录/数据目录推导） |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/反代/自启联调；签名与 Release；任务导入导出与预设模板；命令降权白名单；`armv5` Lite 变体 |

验证：`go test ./...` 全部通过（12 组单测/接口测试，Linux 专属用例在 Windows 上自动跳过）；OpenWrt aarch64 测试机 E2E **96/96 PASS**（含 5 秒超时整组终止、boot 任务由调度器自动触发一次、409 并发冲突、重启恢复、`main.json` 生效、损坏文件回退、优雅退出）；Playwright UI 冒烟 **81/81 PASS**（新增截图 `ui-preview/zte-jobs-list.png`、`zte-jobs-logs.png`、`zte-jobs-form.png`、`zte-jobs-dark.png`、`zte-jobs-dark-form.png`）。说明见 `zte/linuxbox-jobs/README.md`；下一条插件线建议为终端 `linuxbox-terminal`（需先验证宿主反代 WebSocket 与 `/dev/ptmx`）。

### 8.11 第三条插件线：Web 终端 linuxbox-terminal v0.1.0（2026-12-29）

终端的两个前置条件已先行核实：① 反代 WebSocket —— 读 `zteplus-ref` 的 `internal/rpkghost/webui.go` 确认 `ServeUI` 使用 `httputil.ReverseProxy`（`FlushInterval: -1`、`http.NewResponseController(w).SetWriteDeadline(time.Time{})`，注释明示允许 SSE 与 WebSocket 升级）并由反代自身劫持 Upgrade，且 `Director` 会把 `Origin` 重写为后端自身地址、`Host` 设为 `target.Host`（`/api/v1/rpkg-ui/<id>/<rest>` → `<rest>`）；② PTY —— 测试机 `/dev/ptmx` + `/dev/pts` 可用，探针验证纯 Go ioctl（`TIOCSPTLCK`/`TIOCGPTN`/`TIOCSWINSZ`）+ `Setsid/Setctty` 启动 `/bin/sh -l` 可正常读写、退出与改尺寸。据此在 `zte` 分支新增 **`zte/linuxbox-terminal/`**（`v0.1.0`）：纯 Go 标准库（`CGO_ENABLED=0`）+ 自实现 RFC 6455 服务端子集 + `go:embed` 前端（xterm.js 5.5.0 / addon-fit 0.10.0，MIT，vendor 内嵌），RPKG 契约沿用前两个插件（`entry_mode: xz_runtime`、`web_ui.auto_port`、`healthcheck: /api/health`、`memory_mb: 24`，无 `requires.storage`）。

| 项目 | 结果 |
|---|---|
| 包体 / 内存 | `linuxbox-terminal-arm64.rpkg` **2,037,760 B**（原始二进制 6,684,832 B，xz 后 2,024,460 B，30.3%）；3 个并发会话时插件进程 VmRSS ≈ **9.5 MB**（`memory_mb: 24`） |
| 依赖 | 纯 Go 标准库（`go 1.23`，零第三方模块），不依赖 LuCI / Python / ttyd / sshd / cgo；xterm.js 与 addon-fit 以 UMD 文件内嵌（无 source map） |
| PTY | `/dev/ptmx` → `TIOCSPTLCK` 解锁 → `TIOCGPTN` → 打开 `/dev/pts/N`；`TIOCSWINSZ` 改尺寸；子进程 `Setsid + Setctty(Ctty=0)` 成会话首进程，`<shell> -l` 登录 Shell；`cmd.Wait` → `128+signal / SIGxxx` |
| 会话 | 每会话 = 1 WS + 1 PTY + 1 Shell；首条文本消息 `session{id,seq,shell,pid,cols,rows}`；二进制帧为双向终端字节流，文本帧为控制 JSON（`resize`、`ping↔pong`）；`exit{code,signal}` 后 close 1000 `exited`；`closed{reason,message}` + close 4001 空闲 / 4002 管理员终止 / 1001 插件停止；30s 服务端 Ping、75s 读超时、10s 写超时、单消息上限 4 MiB（1009） |
| 退出检测（本轮新发现） | 交互式 Shell 退出后，后台作业（如 `sleep 100 &`）仍持有从端，master 读取**不会返回 EOF**，仅靠 PTY EOF 会漏掉 `exit` 事件并遗留后台进程。修正：`cmd.Wait` 返回后等 300ms 排空输出即由 `waitLoop` 主动走 `finishExited()`（`exitOnce` 保证 `exit` 只发一次），随后 shutdown 以 `SIGKILL` 清理进程组与 `/proc/<pid>/stat` 中同 session 的残留进程。另确认交互式 bash/ash 均忽略 `SIGTERM`（POSIX），E2E 改用 `exec sh -c 'kill -TERM $$'` 验证 143/SIGTERM |
| 清理 | shutdown 幂等：发通知 → 关 master 挂断（SIGHUP）→ 等 1.5s → `kill(-pid, SIGKILL)` + 扫描 `/proc/*/stat` 杀同会话进程 → 等 0.8s → close 帧 → 注销；SIGTERM 时 `CloseAll` 4s 总超时 |
| Shell / 环境 | 候选表 10 个常见路径（只取绝对路径 + 普通文件 + 可执行位，去重保序）+ 配置 `default_shell`；`?shell=` 支持绝对路径或 basename，非法 400 `bad_shell`、无可用 503 `no_shell`；环境覆盖 `TERM=xterm-256color`、`COLORTERM=truecolor`、注入 `LBX_TERM_SESSION/LBX_TERM_PLUGIN`、保留 `LANG`（否则 `C.UTF-8`）；cwd 为 `$HOME` |
| 入口校验 | 停用 503 `disabled` → 同源 403 `bad_origin`（`Origin` 主机须等于 `Host`；反代重写后天然一致，无 Origin 放行）→ 平台 501 `unsupported` → Shell 400/503 → 并发 429 `too_many` → 升级（非 GET 405；缺头 400；版本非 13 返回 426 + `Sec-WebSocket-Version: 13`） |
| 并发 / 空闲 / 停用 | `max_sessions` 1–8（默认 3）、`idle_timeout_s` 0 或 5–86400（每秒巡检，无键盘输入计时，二进制输入重置）、`font_size` 12–20、`scrollback` 200–10000；`main.json` 越界夹紧、无效 `default_shell` 忽略并记日志、损坏回退；`enabled: false` 时静态页与 health/meta 仍可用、`/api/ws` 503 |
| 接口 | `GET /api/health`、`GET /api/meta`、`GET /api/sessions`、`DELETE /api/sessions/{id}`（`closed/killed` + 4002，404 `not_found`）、`GET /api/ws?shell=&cols=&rows=`、静态前端（`/api/` 未匹配 404，静态资源 `nosniff` + `no-cache`） |
| 前端 | 无内联脚本（适配宿主 CSP）；标题/副标题/`root@主机` 徽标与权限提示、Shell 选择器、新建终端、多标签切换与关闭、`A−/A+` 字号（`localStorage['lbxTerm.fontSize']`）、辅助键（Esc/Tab/^C/^D/^Z/^L/↑↓←→）、状态栏（连接态/Shell/PID/列×行/退出文案）+ 重新连接、FitAddon 自适应并同步 `resize`、亮/暗终端配色跟随 `data-theme`、空态/停用/无 PTY 文案、iframe 嵌入高度适配 |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/反代/自启联调；断线后保留会话（无 tmux 语义，重连即新 Shell）；SFTP/ZMODEM 文件传输；permessage-deflate；签名与 Release；`armv5` Lite 变体 |

验证：`go test ./...` 全部通过（17 项 PASS：WS 握手/帧/分片/ping-pong/close/协议错误、配置与夹紧、Shell 匹配、环境构造、`Origin` 同源、尺寸夹紧、health/meta/sessions、静态资源与路径穿越、WS 拒绝码、退出码解析；真实 PTY 与 `net.Pipe` 会话集成用例在 Windows 上自动跳过）；OpenWrt aarch64 测试机 E2E **100/100 PASS**（真实 `/dev/ptmx` + 真实 WebSocket，含 200 KB 大输出、1200 字符输入 + Ctrl-D、`exit 7`、`kill -9` 137/SIGKILL、`exec sh -c kill -TERM` 143/SIGTERM、交互式 ash 忽略 SIGTERM、带后台作业的 `exit 0` 退出检测与残留清理、3 会话并发上限与释放、`DELETE` 终止、空闲 5 秒 4001 与输入重置、`main.json` 生效/夹紧/无效回退/损坏回退、停用 503、SIGTERM 优雅退出 1001 且无残留进程）；Playwright UI 冒烟 **55/55 PASS**（本地代理模拟反代前缀 + 头重写 + WebSocket 字节透传 + 宿主 CSP，后端为测试机真实 arm64 插件；覆盖自动连接、输入与中文往返、`^C`、多标签、`resize` 同步、字号持久化、`exit 7` 与重连、并发上限、`↑` 历史、移动端 430×820、深色主题、无控制台错误）。截图：`ui-preview/zte-term-connected.png`、`zte-term-2tabs.png`、`zte-term-exited.png`、`zte-term-dark.png`、`zte-term-mobile.png`。说明见 `zte/linuxbox-terminal/README.md`；下一条建议把文件管理与终端做成互相跳转（或补 `linuxbox-dashboard` 概览页），并在真实 ZTEPlus 宿主内联调反代 WebSocket。

### 8.12 第四条插件线：概览页 linuxbox-dashboard v0.1.0（2026-12-29）

按 §8.11 末尾建议补齐概览页，在 `zte` 分支新增 **`zte/linuxbox-dashboard/`**（`v0.1.0`）：纯 Go 标准库（`CGO_ENABLED=0`，零第三方模块）+ `go:embed` 原生前端（无外部资源、无内联脚本），RPKG 契约沿用前三个插件（`entry_mode: xz_runtime`、`web_ui.auto_port`、`healthcheck: /api/health`、`mcp.expose_status: true`、`memory_mb: 16`、无 `requires.storage`，全程只读 `/proc`、`/sys` 与配置）。数据分两层：**本地指标**由后端直接采集；**宿主信息**由前端在宿主内以同源方式读取 `GET /api/v1/rpkg-sdk/context`、`GET /api/v1/rpkg`、`GET /api/v1/status`（经 `bridge.js` 的 `ZTEPlusSDK.api`，不可用时整体降级为「独立模式」）。

| 项目 | 结果 |
|---|---|
| 包体 / 内存 | `linuxbox-dashboard-arm64.rpkg` **1,945,600 B**（原始二进制 6,291,616 B，xz 后 1,934,184 B，30.7%）；测试机（ImmortalWrt 25.12、4 核、2 GB、约 150 进程）VmRSS **9,336 kB ≈ 9.1 MB**（`memory_mb: 16`） |
| 依赖 | 纯 Go 标准库（`go 1.23`，零第三方模块），不依赖 LuCI / Python / ttyd / collectd / netdata；前端为手写 `index.html/style.css/app.js`，复用宿主 `theme.css` 变量并带独立回退 |
| 采集 | `/proc/stat`（前 8 字段，guest 不计）区间 CPU 使用率 + `/proc/loadavg`；`/proc/meminfo`（`MemAvailable` 优先，老内核回退 `free+buffers+cached+sreclaimable−shmem`）；`statfs(2)` 磁盘；`/proc/net/dev` 除 `lo` 汇总与逐接口速率；`/sys/class/thermal/thermal_zone*/temp` 与 `/sys/class/hwmon/hwmon*/temp*_input`（`|v|≥1000` 视为毫摄氏度，合法 −50–200 °C）；`/proc/<pid>/stat`（`comm` 取最后一个 `)`，`Δ(utime+stime)/(dt×100)×100%`，校验 `starttime` 防 PID 复用，Top 10 按 CPU→RSS→PID）；`/etc/os-release`、`/proc/cpuinfo`、`/tmp/sysinfo/model`、`/proc/device-tree/model` |
| 挂载点筛选（本轮修正） | 初版对不存在的 `/mnt`、`/opt` 等候选目录直接 `statfs`，被内核回落到根文件系统，导致挂载列表出现 5 个重复项；改为以 `/proc/mounts` 为准：固定候选仅保留其中真实存在的挂载点（`/` 始终保留），另补充 `/mnt` **仅下一层**挂载（`rest` 不含 `/`，排除嵌套挂载），并用 `pseudoFSTypes` 过滤 proc/sysfs/devtmpfs/devpts/tmpfs/debugfs/tracefs/cgroup/cgroup2/pstore/bpf/autofs/mqueue/hugetlbfs/configfs/fusectl/nsfs/overlay/squashfs/rpc_pipefs/binfmt_misc/efivarfs；使用率按 `used/(used+avail)` |
| 采样与历史 | 启动先 250 ms 预热记录基线（首屏非 0）；按 `refresh_interval_s`（1–10，默认 2）采样；历史点 `{t,cpu,mem,temp,rx,tx}` 仅当距上一点 ≥ `0.8×interval` 时追加，上限 `history_points`（20–180，默认 60）；`OVERVIEW` 距上次采样超过间隔时即时补采；`POST /api/refresh` 立即采样且不挤密历史；历史仅存内存，重启清空 |
| 阈值 | `/api/meta.thresholds`：CPU 90 / 内存 85 / 磁盘 90 / 温度 `temp_warn_c`（50–110，默认 75）。前端分级：CPU ≥90 偏高、≥70 中高；内存 ≥85 偏高、≥70 中高；磁盘 ≥90 告急、≥75 偏高；温度 ≥warn 偏高、≥warn−10 微热（初版 warn−15 会把 61 °C 判成「微热」，已收紧为 warn−10） |
| 配置 | `ui-schema.json` → `${RPKG_CONFIG_DIR}/main.json`：`refresh_interval_s`、`history_points`、`temp_warn_c`、`show_all_plugins`；非正数保持默认、正数越界夹紧、无效/损坏 JSON 忽略并记日志 |
| 接口 | `GET /api/health`、`GET /api/meta`（含 `static` 与 `thresholds`）、`GET /api/overview?points=N`、`POST /api/refresh`（`GET` 返回 405 JSON + `Allow: POST`）、静态资源（`/api/` 未匹配 404 JSON，html/js/css/svg `no-cache`，`nosniff`，路径穿越防护）；JSON 统一 `Cache-Control: no-store`，切片为 `[]` 非 `null` |
| 前端 | 顶部标题/版本/平台徽标/更新时间/立即刷新；6 张指标磁贴（CPU、内存、根分区进度条、温度、网络吞吐、运行时长与进程数·插件运行比）各带胶囊、副标题与迷你趋势；双 Canvas 趋势图（系统 0–100 固定刻度、网络自动 nice 上限，DPR 缩放、`data-theme` 变化/resize 重绘）；系统信息 16 项（宿主版本/硬件档/存储档值精简为 `ZTEPlus 2.9.1 · high · flash`，完整说明放 `title`）；存储挂载与温度传感器列表；Top 10 进程表；**LinuxBox 套件**插件卡片（默认仅 `linuxbox-*`，固定按概览/文件管理/定时任务/终端排序，显示状态点+胶囊、当前标记、`id · 版本 · PID`、RSS、「打开 ↗」新标签页）；**宿主概览**（运行模式中文化 bypass/explicit/hybrid/tun_only、核心状态、WAN 接口与实时速率、在线设备、广告过滤、安全模式、告警按级别着色）；`show_all_plugins`、亮/暗主题、移动端 430×820、`visibilitychange` 暂停轮询、无内联脚本适配宿主 CSP |
| 宿主集成与降级（本轮修正） | `loadHostInfo()` 并发请求 context/rpkg/status，全部失败即进入独立模式（徽标「独立模式」、提示条说明、20 s 后每 10 s 重试）；补 `renderTiles()` 后运行时长副标题才出现「插件 4/4 运行」；`hybrid→混合模式` 映射；独立模式下不产生未处理异常且本地指标与 LAN 地址仍可用 |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/反代/自启联调；历史持久化（重启清空）；按接口/进程下钻；多核逐核曲线；签名与 Release；`armv5` Lite 变体 |

验证：`go test ./...` 全部通过（**20 项 PASS**：`/proc/stat` 与使用率、`meminfo` 老内核回退、`loadavg/uptime`、`net/dev`、`mounts` 转义与 ro、挂载点筛选含 `/mnt/usb1/sub` 嵌套排除、`pid/stat` 含括号 `comm`、温度换算与异常值、os-release/cpuinfo、排序助手、配置默认/生效/夹紧/损坏回退、历史容量/间隔节流/points 夹紧、首帧与 uptime、health/meta/overview、refresh 含 GET 405、静态资源与 404/路径穿越）；`GOOS=linux GOARCH=arm64 go vet ./...` 与 `gofmt -l` 干净；OpenWrt aarch64 测试机 E2E **51/51 PASS**（仅监听 `127.0.0.1:19150`、真实 `/proc`+`/sys`+`statfs` 的 CPU/内存/4 个挂载点/温度/20 接口/约 153 进程/Top 10、2 秒间隔历史增长与均值间隔 1200–3200 ms、`points=3`、`POST /api/refresh`、GET 405、12 并发、无内联脚本、路径穿越、VmRSS<30 MB、`main.json` 生效（1 s/20 点/88 °C/全部插件）与夹紧（10 s/20/110）、损坏回退+日志、SIGTERM 优雅退出「已停止」且无残留进程/端口关闭）；Playwright UI 冒烟 **85/85 PASS**（本地代理模拟反代前缀 + `Origin`/`Host` 重写 + 宿主 CSP，宿主三接口 mock，后端为测试机真实 arm64 插件；覆盖 6 磁贴与 Canvas 墨迹、趋势持续增长、16 项系统信息、挂载/传感器/进程行、插件 4 行顺序与当前标记/RSS/打开链接、宿主 6 项 kv 与 2 条告警、刷新按钮、overview 中断提示与自愈、深色主题与 Canvas 重绘、移动端 430×820、同源请求审计、宿主 401 独立模式降级、无控制台错误）。截图：`ui-preview/zte-dash-light.png`、`zte-dash-dark.png`、`zte-dash-mobile.png`、`zte-dash-standalone.png`。说明见 `zte/linuxbox-dashboard/README.md`；本轮截图审查修复挂载重复、Top 进程仅 8 条、温度误判微热、宿主字段截断、移动端头部挤压、运行比缺失、模式未中文化共 7 处。下一条建议：四个插件互相跳转与统一导航（文件管理 ↔ 终端 ↔ 定时任务 ↔ 概览），并在真实 ZTEPlus 宿主内联调安装、反代与自启。

### 8.13 统一入口：一体化插件 linuxbox v1.0.0（2026-12-29）

回应 §8.12 末尾「统一导航」建议，同时按用户要求把概览 / 文件管理 / 终端 / 定时任务收进**同一个完整插件**，交互与旧版 LinuxBox 的顶部导航栏切换一致：宿主菜单只装一个 **LinuxBox**，页面顶部是品牌 + 版本 + 四段式标签（概览 / 文件管理 / 终端 / 定时任务），点标签切换功能。实现上没有把四份 Go 代码硬合并，而是新增 **`zte/linuxbox/`** 作为统一插件：主进程内嵌四个子模块的静态二进制（gzip）与壳页前端，启动时流式解压到运行目录，以**独立子进程 + 回环随机端口**运行，主进程负责守护/自愈、配置拆分、同源反代（含 WebSocket）与健康聚合；壳页用同源 iframe 懒加载各子模块原界面，切走只隐藏不销毁。四个原插件目录保持独立可构建/可安装（作为子模块源码继续维护），统一包由 `zte/linuxbox/build.py` 一次产出。

| 项目 | 结果 |
|---|---|
| 包体 / 内存 | `linuxbox-arm64.rpkg` **13,424,640 B**（主进程原始 18,219,168 B，内含 gzip 后的四个子模块 2.57/3.35/2.68/2.71 MB 与壳页；xz 后 13,411,500 B，73.6%）。测试机 VmRSS：主进程 **22.1 MB** + 概览 10.2 + 文件管理 9.1 + 终端 8.6 + 定时任务 7.2，合计 ≈ **55.8 MB**（57,160 kB；清单 `memory_mb: 128`） |
| 进程模型 | 1 主进程 + 4 子进程；主进程仅监听 `RPKG_ADMIN_PORT`（默认 19100 回环），子模块各自 `127.0.0.1:<随机空闲口>`（`LBX_LISTEN` 注入），不对外暴露；子模块运行在独立进程组，主进程退出时整组清理 |
| 守护与自愈 | 子进程退出（含 `kill -9`）后按 0.5s→5s 指数退避重启，健康检查 100ms 轮询（15 s 未就绪也重启）；`/api/health.ready` 与 `/api/meta.modules[].restarts` 可观察；启动阶段模块网关最多等 12 s，未就绪 503、上游失败 502（均为 JSON `module_unavailable`） |
| 配置分发 | 宿主仍只保存一份 `main.json`；`ui-schema.json` 四组字段全部带前缀（`overview_*` / `fm_*` / `term_*` / `jobs_*`），主进程在启动子模块前映射写入 `${RPKG_CONFIG_DIR}/<key>/main.json`（删除的键会清掉旧子配置，根配置损坏则忽略并记日志、子模块按默认启动），并把 `CONFIG/DATA/RUNTIME/USB_DATA` 各分 `<key>` 子目录（任务数据在 `jobs/`、文件管理 USB 数据在 `files/` 等）；`RPKG_VERSION` 统一为 1.0.0，宿主环境变量透传 |
| 反代 | 按 `/overview/ /files/ /terminal/ /jobs/` 前缀 `StripPrefix` 转发；`FlushInterval:-1` 原生透传 WebSocket（终端 `/terminal/api/ws`）；与宿主同样重写 `Host`、`Origin`、`Referer` 为子模块自身地址（终端同源校验无需改动）；无斜杠路径手写**相对** `Location`（`files/`）避免宿主反代丢前缀 |
| 壳页前端 | 品牌行（图标 + `LinuxBox` + 版本徽标取自 `/api/meta`）+ 分段式导航（激活项宿主主色胶囊）；四标签顺序 概览/文件管理/终端/定时任务，`←/→/Home/End` 键盘切换；`#overview/#files/#terminal/#jobs` 哈希路由（首次自动写入）；iframe 懒加载+缓存，切走仅 `hidden`，回切派发 `resize` 触发 Canvas/xterm 重算；监听子模块 `zteplus-rpkg-height` 调整 iframe 高度并把整体高度经 `bridge.js` 上报宿主，`zteplus-rpkg-toast` 透传；无内联脚本/事件/样式；暗色主题由壳页 `data-theme` 传递给已加载 iframe；≤720px 导航换行+横滑，430px 无横向溢出 |
| 概览适配 | 概览的「LinuxBox 套件」卡片过滤条件扩展为 `id === 'linuxbox' || linuxbox-*`（统一插件标记「当前」，汇总 `1 个 · 1 运行 · 内存 56/128 MB`），排序表首位为 `linuxbox`；`ui-preview/suite-*.png` 已体现 |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/反代/自启联调；四个子进程合并为单进程（当前用 gzip 内嵌+子进程换取零改动与故障隔离）；子模块 iframe 内的 `position:fixed` 弹窗以 iframe 为视口；终端会话在子模块进程重启后丢失；历史趋势仍仅内存；签名与 Release；`armv5` Lite 变体 |

验证：`go test ./...` **8 项 PASS**（壳页静态/无内联脚本、壳 API 与 404/405、未就绪 503 与网关超时、反代剥离前缀/保留查询串/重写 Host·Origin·Referer/上游 502、相对 301、根配置→四模块映射与旧配置清理/损坏忽略、环境变量合并与子目录注入、行日志、端口分配）；`gofmt -l` 与 `GOOS=linux GOARCH=arm64 go vet` 干净；OpenWrt aarch64 测试机 E2E **59/59 PASS**（单包单入口契约、1 主进程 + 4 子进程与运行目录解包、19100 仅回环且新增 ≥5 回环监听、退出后端口回基线、壳健康/元数据、壳页无内联脚本、`/files` 相对 301、四模块真实接口（`/overview/api/overview` 真实 `/proc`、`/files/api/list` 真实根目录、`/jobs/api/meta·jobs·runs`、`/terminal/api/meta` PTY 可用）、终端 WebSocket 经反代升级并返回 `session` 首帧且伪造 `Host: router.example:8080` 被重写后放行、12 并发、根配置拆出四份子配置并在四个子模块生效、`kill -9` 概览子进程后自动重启恢复、SIGTERM 后子模块无残留且日志「已停止」）；Playwright UI 冒烟 **59/59 PASS**（本地代理模拟宿主前缀 + CSP + 宿主三接口 mock + WebSocket 透传，后端为测试机真实整套插件；覆盖四标签顺序/图标/ARIA、版本号、iframe 懒加载与高度撑开、概览 6 磁贴与历史累积 ≥8 点、统一插件卡片（当前/运行中/版本/PID/23.0 MB/打开链接/汇总）、文件管理真实目录、终端自动连接并在嵌套 iframe 内输入 `echo LBX$((40+2))` 得 `LBX42`、定时任务空态、切走回切保留终端内容与概览 Canvas 重绘、暗色主题传递到两个 iframe、`#jobs` 直达与键盘导航、430×820 无横向溢出/标签不出界/磁贴两列、请求同源审计、无 4xx/5xx 与控制台错误）。截图：`ui-preview/suite-overview-light.png`、`suite-overview-dark.png`、`suite-files-light.png`、`suite-terminal-light.png`、`suite-jobs-light.png`、`suite-mobile.png`。说明见 `zte/linuxbox/README.md`；原四个插件的 README 与 §8.9–§8.12 仍作为子模块文档有效。下一条建议：真实 ZTEPlus 宿主内安装联调（含宿主菜单标题、反代前缀下的 iframe 嵌套高度与主题联动、开机自启），以及把子模块标题行在壳页中折叠为面包屑式次级栏。

### 8.14 第五个模块：运行环境 linuxbox-runtime v0.1.0 并集成到统一插件 v1.1.0（2026-12-30）

按用户要求把 `main` 分支原版 LinuxBox 的「运行环境（原运行环境安装器）」移植到 ZTEPlus RPKG 体系：原版由 `usr/libexec/runtime-installer/*.sh`（install/uninstall/detect/status/runtime CGI 等约 20 个 shell 脚本）+ uci `runtime_installer` + LuCI `#re-root` 页面组成，依赖 uci、opkg/ash、外部下载 glibc 与 LuaJIT 包。本轮在 `zte` 分支新增 **`zte/linuxbox-runtime/`**（v0.1.0）：纯 Go 标准库（`CGO_ENABLED=0`，零第三方模块）+ `go:embed` 前端与内置二进制（glibc 兼容层、LuaJIT、x86_64 `libgcc_s.so.1`），不依赖 LuCI / Python / uci / opkg（xz 缺失时兼容 apk 与 opkg 安装），RPKG 契约沿用前四个插件（`entry_mode: xz_runtime`、`web_ui.auto_port`、`healthcheck: /api/health`、`mcp.expose_status: true`、`memory_mb: 24`、**无 `requires.storage`**）。以第五个标签（key=`env`，「运行环境」）集成进统一插件 `linuxbox`（v1.0.0 → **v1.1.0**），交互仍为同一插件顶部导航切换。

| 项目 | 结果 |
|---|---|
| 包体 / 内存 | `linuxbox-runtime-arm64.rpkg` **5,693,440 B**（原始二进制 10,879,136 B，内含 glibc 兼容层 aarch64/x86_64、LuaJIT aarch64/x86_64、前端与图标；xz 后 5,685,680 B，52.3%）；amd64 联调包 6,092,800 B。测试机 VmRSS **< 30 MB**（统一插件内作为第五子进程实测 **12.6 MB** / 12,916 kB；清单 `memory_mb: 24`）。**2026-12-30 优化**：按目标架构裁剪内嵌资源后 arm64 为 **3,788,800 B**（raw 8,847,520 B，xz 3,772,520 B）；amd64 为 4,556,800 B；统一插件内 VmRSS 12.4 MB（12,716 kB），详见 §8.16 |
| 依赖 | 纯 Go 标准库（零第三方模块），不依赖 LuCI / Python / uci / opkg；目标系统需有 `xz`（缺失时自动 apk/opkg 安装 `xz`/`xz-utils`）；运行时包全部从官方源/镜像下载（LuaJIT 与 Deno glibc 兼容层内嵌，离线可用） |
| 运行时清单（10） | Python 3.11–3.15（默认 3.13.18，python-build-standalone + pip 阿里源，修正含 `realpath` 的包装脚本）；Node.js 22/24/26（默认 v26.14.0，musl 原生 + npmmirror，缺 libstdc++ 自动补装）；Go 1.27.4（`go env -w` 6 项，goproxy.cn）；Rust（rustup + musl 工具链，rustfmt/clippy、cargo 配置、rust-lld 软链）；Zig 0.17.1（缓存落盘）；Java JDK 8/11/17/21/25（musl OpenJDK：Azul Zulu / Eclipse Temurin）；Deno 2.8.3/2.9.8（官方 glibc 构建 + 内嵌 glibc 兼容层包装脚本）；Bun v1.4.5（musl 原生 + bunx）；LuaJIT 2.1.0-beta3（内嵌二进制，无需下载）；PHP 8.2–8.5 静态 CLI（默认 8.5.8，写 `php.ini` + `PHPRC` 包装并 `php -r` 自检）+ 8.6（GitHub Release musl 构建） |
| 磁盘与目标 | 磁盘候选沿用原版 `detect.sh` 规则（解析 `/proc/mounts`，排除 `/`、`/rom`、`/overlay`、`/tmp` 等与虚拟文件系统，可用空间 ≥ 2048 MB，按剩余空间降序，推荐剩余最多者，默认目标 `<挂载点>/dev-env`）；`target_dir` 可自定义（须为挂载点下至少两段的绝对路径）并并入候选；`status` 给出 `target/free_mb/磁盘大小/文件系统` |
| 安装流程 | 每个组件：步骤标题 → 跳过/切换判断（同版本非覆盖 `skip`；版本不同仅记录「下载成功后才删旧目录」）→ 候选源逐个下载（流式进度、SHA256 校验失败/不可用自动换源）→ 清理旧目录（`overwrite` 或版本切换）→ 解压（tar.gz/tar.xz/zip，strip、权限、软硬链、拒绝路径穿越）→ 配置（pip.conf / npmrc / go env / rust 配置 / php.ini 与包装脚本）→ 自检 → 写 `.rtenv-version` 标记 → 建软链；收尾补齐软链（Rust 额外校验 `rust-lld`；`links=true` 且无 `cc` 时提供 `/usr/libexec/runtime-installer/cc` 垫片）并生成环境文件（PATH 顺序 zig → php → luajit → bun → deno → java → cargo → go-path → go → nodejs → python，另导出各 `*_HOME/缓存/PHPRC` 变量） |
| 任务语义 | 日志 `${状态目录}/install.log`（每任务截断），进度 `${状态目录}/progress.json`（原子重命名）：`{running,comp,stage,pct,bytes,detail,idx,total,overall,done,failed,list}`；阶段 `prep/download/verify/extract/config/toolchain/link/skip/done/fail/stop`；结束追加 `__RTENV_DONE__ rc=<0|1|130>`（0 全部完成、1 有失败或空间不足、130 手动停止且已完成组件保留）；开始前校验目标/组件/空间（不足直接 fail，不进入下载）；`POST /api/stop` = 取消 context + 杀进程组（含 `rustup-init`/`xz`）+ 删 `<target>/.rtdl` |
| 配置 | `ui-schema.json`：`target_dir`、`mirror`、`system_links`（默认 true；false 时软链放 `<target>/bin`、环境写 `<target>/env.sh`、pip.conf 写 `<target>/python/pip.conf`、不改 `/root/.cargo|.rustup`、不装 cc 垫片、不删系统文件，适合隔离/多版本共存）；界面选择（各组件版本、自定义镜像、上次目标、`skip/overwrite`）存 `${数据目录}/settings.json`（只写显式改动项，损坏忽略，重启重载；`mirror` 清除后删除该键） |
| 接口 | `GET /api/{health,meta,detect,status,log}`、`POST /api/{install,stop,uninstall,version,mirror}`、静态前端（`/api/*` 未匹配 404 JSON；POST 路由 GET 返回 405 + `Allow: POST`；参数错误 400、已有任务 409 `already_running`、无任务 409 `not_running`、运行中卸载 409 `busy`）；统一插件下位于 `/env/api/*` |
| 镜像与回退 | `mirror` 为最高优先候选（文件名与官方一致；Deno/Bun/PHP≤8.5 为 `mirror/deno/v<ver>/<file>` 等子路径，PHP 8.6 为 `mirror/<file>`）；随后官方源 / gh-proxy / rsproxy（Rust 镜像→rsproxy→官方；rustup-init 校验值优先读官方 `.sha256`，回退内置值）；校验失败或不可用逐个回退 |
| 统一插件集成 | `zte/linuxbox`：`moduleDefs` 增 `{Key:"env", ID:"linuxbox-runtime", Label:"运行环境", BinName:"linuxbox-runtime"}`；`moduleConfigMap["env"] = {env_target_dir→target_dir, env_mirror→mirror, env_system_links→system_links}`；`build.py` 增第五模块；`web/index.html` 导航增 `#lb-tab-env`（立方体 SVG + 运行环境）、`web/app.js` `TABS` 增 `{key:'env',label:'运行环境'}`；`ui-schema.json` 增「运行环境」三字段；`manifest.json`/`buildVersion` 升 1.1.0；dashboard `FAMILY_ORDER` 增 `linuxbox-runtime: 5`；子模块 `RPKG_VERSION` 统一 1.1.0 |
| 统一包体 / 内存 | `linuxbox-arm64.rpkg` **19,865,600 B**（五模块 gzip 2.57/3.35/2.68/2.71/6.44 MB，主进程原始 24,641,696 B，xz 19,853,116 B 80.6%）；测试机 VmRSS：主进程 **28.2 MB** + 概览 10.3 + 文件管理 8.9 + 终端 8.5 + 任务 7.0 + 运行环境 12.6，合计 ≈ **75.4 MB**（77,256 kB；清单 `memory_mb: 128`） |
| UI 缺陷修复（截图审查发现） | 宿主 `theme.css` 有全局 `label { display:inline-flex; flex-direction:column; gap:5px }`，本页运行时行与策略单选都用 `<label>`，导致嵌入/独立加载时行被纵向排版（每行 ~400px、复选框独占一行、iframe 被撑到 4675px）。修复：`.rt-row` / `.rt-radio` 显式 `flex-direction: row`；宿主 `input:not([type=cbox]):not([type=radio])` 权重 (0,3,1) 高于 `.rt-input`，用 `#rt-mirror` 固定 36px 高度与水平内边距。修复后 iframe 1864px、单行 ~130px；UI 冒烟新增 3 条布局回归断言（行横向/行高<150px、单选横排、输入框 36px、iframe 高度 700–2600px） |
| 与原版差异 | 不移植「移除本应用」（由宿主安装/卸载管理）；uci → `settings.json`；新增 `system_links` 开关；CGI → JSON API、`progress.stop` 文件 → `POST /api/stop` + 进程组终止；其余流程、日志文案、环境变量与软链规则对齐原版 |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/联调；Rust 工具链（约 400 MB）与 PHP 8.6 在无 rsproxy/GitHub 可达网络下可能耗时较长；极少数依赖系统 NSS/dlopen 的 Deno 场景；签名与 Release；`armv5` Lite 变体 |

验证：`zte/linuxbox-runtime` 的 `go test ./...` **19 项 PASS**（含 `go vet` 与 `GOOS=linux GOARCH=arm64 go vet` 干净）；OpenWrt aarch64 测试机设备 E2E（`Temp/lbx_rt_e2e.py`，隔离目录 `/mnt/mmcblk0p6/lbx-rt-e2e`）**168/168 PASS**、总耗时 **241.9 s**：RPKG 契约/接口校验矩阵/仅回环监听/静态页无内联脚本/405+Allow/404/SIGTERM「已停止」；自动识别原版遗留 `/mnt/mmcblk0p6/dev-env` 已装组件；`links=false` 隔离模式实装 LuaJIT 并运行 `luajit -e "print(6*7)"`=42、不改系统文件；真实下载并运行 PHP 8.5.8（10 s）、Python 3.13.18（32 s，修正 5 个包装脚本、pip.conf、4 软链）、Node v26.14.0（26 s）、Go 1.27.4（44 s，go env 6 项）、Java 8（镜像缺包回退 Azul 官方源，63 s，版本切换 match 联动）、Deno 2.9.8 / Bun 1.4.5（本地镜像 + 真实运行）、PHP 8.2.32（镜像包校验不符自动换源并完成 8.5.8→8.2.32 切换再切回）；`skip`/`overwrite`；卸载 php/bun/luajit 后目录/软链/env.sh 清理；Rust 进入 `toolchain` 阶段后 `POST /api/stop` → `rc=130`、`progress.stage=stop`、`rustup-init` 无残留、`.rtdl` 清理，并发 install 409 / uninstall 409；300 MB tmpfs 空间不足直接 `rc=1`「空间不足：需要 1562 MB」；`settings.json` 仅写显式改动项、清除镜像删除 `mirror` 键、重启重载选择与已装状态；`links=true` 写 `/etc/profile.d/runtime-installer.sh` 与 `/usr/bin` 软链并在卸载后重写；清理后 `/usr/bin`、`/etc/pip.conf`、`/etc/profile.d/runtime-installer.sh` 与快照一致、无残留进程。统一插件 `go test ./...` **9 项 PASS**，设备 E2E **73/73 PASS**（含 `/env/` 页面与 `/env/api/*`、五模块配置拆分、`env/main.json` 生效与自定义目标并入候选、五子模块全部退出），Playwright UI 冒烟 **78/78 PASS**（五标签顺序/图标/ARIA、`v1.1.0`、运行环境 iframe 真实页面与布局回归、键盘在五标签间移动与循环、430×820 导航内横滑可看到「运行环境」、暗色主题传递）。截图：`ui-preview/suite-*.png` 新增 `suite-env-light.png`、`suite-env-dark.png`。说明见 `zte/linuxbox-runtime/README.md` 与 `zte/linuxbox/README.md`；原 §8.9–§8.13 仍作为四个原子模块与统一插件 v1.0.0 的历史记录有效。

### 8.15 第六个模块：子系统 linuxbox-subsys v0.1.0 并集成到统一插件 v1.2.0（2026-12-30）

按用户要求把 `main` 分支原版 LinuxBox 的「子系统」能力移植到 ZTEPlus RPKG 体系：原版由 `usr/sbin/linuxbox`（约 1500 行 shell，负责增删改查子系统/安装/启停/网络/自启/备份）+ `usr/libexec/linuxbox/{install.sh,catalog.sh,…}` + uci `linuxbox` + `/tmp/run/linuxbox` 运行时文件 + LuCI 子系统页面组成，依赖 uci、opkg/ash、CGI 与固定命名空间/数据目录。本轮在 `zte` 分支新增 **`zte/linuxbox-subsys/`**（v0.1.0）：纯 Go 标准库（`CGO_ENABLED=0`，零第三方模块）+ `go:embed` 前端、图标、udhcpc 回调脚本与编译期内置镜像目录（11 发行版 × 2 架构 23 个镜像，含 `tar/tar.gz/tar.xz/oci/docker` 五种形态），不依赖 LuCI / uci / Python / opkg（兼容 apk 与 opkg），RPKG 契约沿用前五个插件（`entry_mode: xz_runtime`、`web_ui.auto_port`、`healthcheck: /api/health`、`mcp.expose_status: true`、`memory_mb: 32`、**无 `requires.storage`**）。以第六个标签（key=`subsys`，「子系统」）集成进统一插件 `linuxbox`（v1.1.0 → **v1.2.0**），交互仍为同一插件顶部导航切换。

| 项目 | 结果 |
|---|---|
| 包体 / 内存 | `linuxbox-subsys-arm64.rpkg` **2,344,960 B**（原始二进制 7,733,408 B，xz 2,338,000 B 30.2%）；amd64 联调包 2,764,800 B（原始 8,327,328 B → xz 2,753,352 B）。测试机独立运行 VmRSS ≈ **9.5 MB**（统一插件内第六子进程实测 9,504 kB；清单 `memory_mb: 32`） |
| 依赖 | 纯 Go 标准库（零第三方模块），不依赖 LuCI / uci / Python / opkg；运行时需 root、支持 netns 的 `ip-full`、内核 `veth`（`kmod-veth`）、`udhcpc`、`xz`、`tar`、`gzip` 与 cgroup v2（`cpu`/`memory`）；状态页实时探测并展示（缺失时提示且安装/启动直接报错） |
| 发行版目录 | 11 个发行版 / 23 个镜像（arm64 与 amd64 各一套）：Ubuntu 26.04.1·24.04.5·22.04.5、Debian 13·12、Alpine 3.22.8·3.20.9、Fedora 45、Rocky 10·9·8、openEuler 24.03·22.03·26.09·25.09、Anolis 8.10·23.5、openSUSE 16.0·16.1·tumbleweed、Arch/Void/Gentoo rolling；默认 Ubuntu 26.04.1；自定义 `mirror` 为最高优先候选，失败逐个回退内置源 |
| 安装流程 | 13 阶段 `prepare → deps → disk → download → verify → extract → switch → net → packages → config → password → start → done`：下载（流式进度 + 多源回退）→ SHA256 校验（LXC/OCI 从 `SHA256SUMS` 解析）→ 解压到 `.install/rootfs.new`（拒绝路径穿越/软链父目录攻击，Docker/OCI 按 `manifest.json` 层顺序叠加并处理 whiteout）→ 原子切换 rootfs（失败回滚，随后清理旧目录）→ `configureBase`（主机名、apk/apt/dnf/zypper/pacman/xbps/portage 软件源与 `policy-rc.d`）→ `netns + veth + udhcpc` 获取独立 IP → `installPackages`（各发行版装 `openssh-server` 与基础工具）→ SSH 配置（`10-linuxbox.conf` + 确保 `Include /etc/ssh/sshd_config.d/*.conf` 位于首行 + `ssh-keygen -A`）→ root 密码（自定义 chpasswd 或同步宿主 `/etc/shadow` 哈希）→ 重启子系统启动 sshd；`switch` 前可取消（杀进程组、清理半成品，`phase=cancelled`），`switch` 后忽略取消信号完成配置 |
| 独立网络与 SSH | 命名空间 `lbs-<id>`（默认 `lbs-linuxbox`，≤13 字符），veth `lbs-xxxx-h/-g`（≤15 字符），宿主侧桥接到 `lan_if`；默认子系统 MAC `02:4c:42:<网桥后三段>`，其它子系统按命名空间哈希派生；`dhcp` / `static`（立即替换地址、默认路由、租约与 `resolv.conf`，新 IP 可 SSH）/ `gateway`（仅默认路由）；租约文件 `run/<id>/lease`（`IP/ROUTER/DNS/PREFIX/MAC`）；rootfs 挂载 bind+proc+sysfs+dev+devpts，停止时卸载；sshd 在命名空间内监听 22 并支持 paramiko 真实登录 |
| cgroup v2 限制 | 内存 `memory.max`（MB）与 CPU `cpu.max`（`<pct*1000> 100000`），`0` 取消；限制目录默认 `/sys/fs/cgroup/linuxbox/limits`，其它子系统 `/sys/fs/cgroup/linuxbox/<id>/limits`；API 返回生效值与 `cgroup.procs` 进程数 |
| 开机自启项 | 每子系统多条：名称/命令/依赖（`lan`、`gateway`、`sshd`、端口 LISTEN 逗号列表）/`keepalive`；等待依赖超时 5–1800s（默认 60s），常驻最大重启 0–100；普通项顺序执行，常驻项后台循环（每 3s 重启）；`autostart.log` 记录 `[时间] name (rc=N)` 与输出、`autostart.state` 写 `RESULT=RUNNING/OK`；删除常驻项立即通过 per-item stop channel 终止其循环与命令进程组 |
| 快照备份 | `tar -czf -X <excludes> ./` 打包运行中 rootfs（排除 `proc/sys/dev/run/tmp/var/cache`、`var/lib/{apt/lists,dnf,pacman/sync}`），落盘 `<数据目录>/backups/<name>.tar.gz` 权限 600；名称白名单（字母数字 `. _ -` 与空格，≤128，必须以 `.tar.gz/.tgz` 结尾）；恢复先 `tar -tzf` 校验并解包到 `rootfs.lbxnew`、验证 `/bin/sh`，再原子替换（失败回滚），运行中恢复需 `force=true` 且自动重启并触发自启项；支持重命名与批量删除 |
| 多子系统与生命周期 | 默认子系统 `linuxbox` 自动创建；`POST /api/sub` 新增（中文名生成 `sub_<md5前6位>`，独立数据目录 `<data_root>/<id>` 与命名空间）；重命名（主机名回落 ID）、删除（`keep_data` 仅删配置；唯一子系统不可删）；模块启动 `autostart=true` 时拉起已配置自启项的子系统（已运行只触发自启项）；`SIGTERM` 只退出模块，netns/sshd 独立存活，重启模块识别运行中实例并跳过重复启动；读取 `job.json` 恢复上次安装结果 |
| 接口 | `GET /api/{health,meta,catalog,disks,list,status,info,job,log,logs,logfile,backups,autostart-log}`；`POST /api/{install,stop,start,stop-sub,restart,sub,sub-rename,sub-remove,network,limits,autostart,autostart-del,autostart-cfg,autostart-run,autostart-log-clear,passwd,hostname,backup,backup-restore,backup-delete,backup-rename}`；POST 路由 GET 返回 405 + `Allow: POST`；错误码 `400 bad_request / 404 not_found / 409 already_running|not_running|busy / 500`；静态前端无内联脚本、无 `innerHTML`；接口地址由 `BASE` 推导并去前导斜杠，兼容 `/api/v1/rpkg-ui/linuxbox/subsys/` 反代前缀 |
| 配置 | `ui-schema.json`：`lan_if`(br-lan)、`data_root`(空)、`mirror`(空)、`dhcp_timeout`(25，钳 5–120)、`autostart`(true)；状态目录 `RPKG_DATA_DIR`（注册表 `subsystems.json`、`run/<id>/*`、`job.json/job.log`）；统一插件根字段 `subsys_lan_if / subsys_data_root / subsys_mirror / subsys_dhcp_timeout / subsys_autostart` 映射到 `subsys/main.json` |
| 统一插件集成 | `moduleDefs` 追加 `{Key:"subsys", ID:"linuxbox-subsys", Label:"子系统", BinName:"linuxbox-subsys"}`；`moduleConfigMap["subsys"]` 5 项映射；`build.py` 增第六模块；`web/index.html` 增 `#lb-tab-subsys`（两行矩形+点 SVG）、`web/app.js` `TABS` 增 `{key:'subsys',label:'子系统'}`；`ui-schema.json` 增「子系统设置」5 字段；`manifest.json`/`buildVersion` 升 1.2.0；dashboard `FAMILY_ORDER` 增 `linuxbox-subsys: 6`；子模块 `RPKG_VERSION` 统一 1.2.0 |
| 统一包体 / 内存 | `linuxbox-arm64.rpkg` **22,988,800 B**（六模块 gzip 2,566,693 / 3,345,428 / 2,682,120 / 2,711,262 / 6,441,521 / 3,123,237 B，主进程原始 27,787,424 B，xz 22,976,000 B 82.7%）；测试机 VmRSS：主进程 32.2 MB + 概览 10.5 + 文件管理 8.7 + 终端 8.5 + 任务 7.3 + 运行环境 12.7 + 子系统 9.3，合计 ≈ **89.1 MB**（91,288 kB；清单 `memory_mb: 128`） |
| 缺陷修复（E2E/UI 发现） | ① `vethOK()` 探测使用固定名 `lbchk0/1` 与测试机遗留探测网卡重名导致误报「内核不支持 veth」，改为带 PID 的 `lbck<pid>0/1` 并自清理；② 原版 status 约定 `arch` 为 `uname -m`（aarch64）而 catalog 为 `arm64`，统一按原版区分；③ Alpine 自带 `Include /etc/ssh/sshd_config.d/*.conf` 位于文件中部，原逻辑检测到即跳过导致 Included 片段被前面的默认项压制，改为移动到首行并去重；④ 安装完成消息补全 `SSH 登录：ssh root@<ip>`；⑤ 删除常驻自启项未停止守护循环，改为按名称停止对应 channel 并终止命令进程组；⑥ `sb-sub` 类名同时用于页头副标题与子系统卡片，卡片样式被副标题规则（`max-width:52vw`/`nowrap`/muted）污染，副标题改名 `sb-tagline`；⑦ 前端 `api()` 用 `BASE + '/api/...'` 生成双斜杠路径，宿主路径清洗后 301 丢失反代前缀（`/subsys/api/*` 404），改为去前导斜杠拼接 |
| 与原版差异 | uci `linuxbox` → `subsystems.json`；`/tmp/run/linuxbox` → `<状态目录>/run/<id>`；统一命名空间前缀 `lbs-`（避免与遗留 `linuxbox/lbx-*` 冲突）；CGI/命令 → JSON API；镜像目录编译期内置；未移植原版其它模块功能（文件管理、Web 终端、定时任务、运行环境、插件沙箱、`services` 服务管理） |
| 未覆盖 | 真实中兴原厂固件 + ZTEPlus 宿主内安装/联调；amd64 实机联调；无 `unshare` 的子系统内在线切换 UTS 主机名（写入文件已生效，重启子系统后生效）；`zstd` 镜像（内置镜像未使用）；签名与 Release |

验证：`zte/linuxbox-subsys` 的 `go test ./...` **17 项 PASS**（`go vet` 与 `GOOS=linux GOARCH=arm64 go vet` 干净；新增「发行版自带中部 Include 移动到首行且不重复」用例）。设备 E2E（`Temp/lbx_subsys_e2e.py`，ImmortalWrt 25.12 aarch64 内核 6.12.116，隔离目录 `/mnt/mmcblk0p6/lbx-subsys-e2e`、端口 19170）**192/192 PASS**，耗时约 **2 分 11 秒**：RPKG 契约与静态页 CSP；`/api/catalog` 11 系统 23 镜像、`/api/disks` 识别 `/mnt/mmcblk0p6`、宿主能力含 veth/cgroup；真实安装 Alpine 3.22.8（自定义源不可达告警后回退官方源，约 41 s，并发 409、任务消息含 SSH 地址、日志含 `[100%] 安装完成`/`校验通过`/`已设置自定义 root 密码`，`.linuxbox-image`、阿里云 apk 源、`policy-rc.d`、hostname/hosts、`10-linuxbox.conf`、`sshd_config` 首行 Include、ed25519 主机密钥、shadow 哈希、rootfs 内 sshd/chpasswd 全部核验）；netns/veth/DHCP 独立 IP/租约/rootfs 挂载/sshd 监听 22/paramiko SSH 登录；改密码与旧密码失效、改主机名；静态 IP（立即生效 + 新 IP 可 SSH + 5 类非法 400）、仅网关、恢复 DHCP；重启/停止（清理 netns/veth/挂载/状态文件）/启动；cgroup 内存与 CPU 限制生效/取消/非法 400；自启项规范化与非法矩阵、立即执行 `/root/as.txt=hi`、常驻 `daemon.log` 持续写入、`autostart.log`/`autostart.state` 校验、删除常驻项后停止写入、日志清空；多子系统中中文名转 ID、重名/非法名 400、未安装启动失败、重命名、`keep_data` 保留/彻底删除/唯一不可删；快照创建（600 权限、>500 KB）、路径穿越 400、同名 400、恢复后内容回滚且自动重启、重命名含空格、批量删除、不存在 404；子系统 `/var/log` 日志列表/尾部读取/宿主日志源/路径穿越 400；安装 Ubuntu 取消（`phase=cancelled`、半成品与下载包清理、保持未安装）；覆盖重装 Alpine（新密码可登、主机名沿用、自启自动执行）；模块 `SIGTERM` 退出后子系统存活、`autostart=true` 自动拉起并执行自启项、重启识别运行中实例；清理后 netns/uci/原版目录 `/mnt/mmcblk0p6/linuxbox`、`/tmp/run/linuxbox`、`/opt/linuxbox` 与快照一致，无残留进程与 `lbs-*` veth。统一插件 `go test ./...` PASS，设备 E2E **88/88 PASS**（六模块进程、`/subsys/` 反代与 `/subsys/api/{meta,status,catalog,disks,list,install}`、`subsys/main.json` 五字段映射并在子模块生效、六子模块全部退出），Playwright UI 冒烟 **92/92 PASS**（六标签顺序/图标/ARIA、`v1.2.0`、子系统 iframe 真实页面 11 个发行版与默认卡片/宿主信息卡/安装卡、布局高度 500–4200px、暗色主题传递到子系统 iframe、键盘在六标签间移动与循环、移动端六标签导航内横滑可看到「子系统」、全部请求同源且无 4xx/5xx/控制台错误）。截图：`ui-preview/suite-subsys-light.png`、`suite-subsys-dark.png`，六标签壳页截图已更新（`suite-overview-light/dark.png` 等）。说明见 `zte/linuxbox-subsys/README.md` 与 `zte/linuxbox/README.md`；原 §8.9–§8.14 仍作为前五个模块与统一插件 v1.1.0 的历史记录有效。

### 8.16 包体优化：运行环境内嵌资源按目标架构裁剪（2026-12-30）

**问题定位**。统一包 v1.2.0 初版 22,988,800 B 中，内嵌的六个子模块 gzip 占 20.87 MB（外层 xz 对已压缩数据几乎无增益，仅主进程自身代码与壳页从约 6.9 MB 压到 2.1 MB）。其中运行环境模块 gzip 后 6,441,521 B 最大，原因是 `assets.go` 用 `//go:embed assets lib` 把 **两套架构** 的离线资源都打进了二进制：`glibc-x86_64.tar.gz`（1,627,081 B）、`luajit-x86_64.tar.gz`（218,127 B）、`lib/libgcc_s.so.1.x86_64`（173,920 B）在 arm64 目标（`t.arch="aarch64"`）上永远不会被读取；这些文件本身已是 gzip 数据，外层 gzip/xz 都无法再压，相当于白占约 2.02 MB。amd64 包同理白带 `aarch64` 资源（1.53 MB）。

**改动**。
- 拆分为三个按构建目标生效的文件：`assets_linux_arm64.go`（`//go:build linux && arm64`，只嵌入 `assets/glibc-aarch64.tar.gz`、`assets/luajit-aarch64.tar.gz`）、`assets_linux_amd64.go`（`//go:build linux && amd64`，嵌入 x86_64 两归档与 `lib/libgcc_s.so.1.x86_64`）、`assets_all.go`（`//go:build !linux || (!arm64 && !amd64)`，内嵌 `assets lib` 全部，供 Windows/macOS 开发机跑跨架构用例）；均导出同一个 `embeddedAssets`，业务代码零改动。
- `TestEmbeddedAssets` 改为按平台断言：arm64 构建必须没有 x86_64 资源（`Open("assets/glibc-x86_64.tar.gz")` 报错）且 aarch64 归档可读可解；非 Linux 构建仍校验两套。

**收益**。

| 项 | 优化前 | 优化后 | 变化 |
|---|---|---|---|
| runtime 模块原始二进制 | 10,879,136 B | 8,847,520 B | −2,031,616 B |
| runtime 模块内嵌 gzip | 6,441,521 B | 4,520,887 B | −1,920,634 B |
| 独立 `linuxbox-runtime-arm64.rpkg` | 5,693,440 B | **3,788,800 B** | −1,904,640 B（−33.5%），sha256 `a4fb2ebf…8dc` |
| 独立 `linuxbox-runtime-amd64.rpkg` | 6,092,800 B | 4,556,800 B | −1,536,000 B，sha256 `9ef62d11…682` |
| 主进程原始二进制 | 27,787,424 B | 25,886,880 B | −1,900,544 B |
| 主进程 xz | 22,976,000 B | 21,054,192 B | −1,921,808 B |
| 统一 `linuxbox-arm64.rpkg` | 22,988,800 B | **21,073,920 B** | **−1,914,880 B（−8.3%）**，sha256 `e9948d8f33b133c1ab9b94ca347d67e609fa1263763a00cb805c2546cdc9f4ed` |
| 七进程 VmRSS 合计 | 91,288 kB | 87,940 kB（主 30,932 + 概览 10,196 + 文件 9,072 + 终端 8,572 + 任务 7,244 + 环境 12,716 + 子系统 9,208） | −3,348 kB |

**评估过但未采用的方案**：① 内嵌改用 xz——实测六模块 raw 拼接 xz 后 16.54 MB（gzip 20.87 MB，理论可再省约 4.3 MB），但主进程需在路由器上自行解压 xz：Go 标准库无 xz 解码器，第三方纯 Go 解码器在 Cortex-A53 上解压 46 MB 预计需数十秒（拖慢启动且破坏主进程零依赖）；调用外部 `xz` 命令则要求宿主/固件必然带 xz，风险高；② 六个子模块合并为单一进程——可省去 5 份 Go runtime 与标准库（粗估再省 8–10 MB），但属架构级重写，会失去故障隔离、独立打包与现有测试资产，暂不做；③ 运行环境的内置 `tar.gz` 改 `tar.xz`——内置 LuaJIT/glibc 的卖点是离线且不依赖外部工具，改 xz 就要依赖系统的 xz；④ zopfli 等更强 deflate 编码——构建机无该工具、收益约 3–5% 且构建时间显著变长，暂不做。

**验证**（均为裁剪后重新构建的产物）：`zte/linuxbox-runtime` `go test ./...` 19 项 PASS、`go vet` 与 `GOOS=linux GOARCH=arm64 go vet` 干净；`zte/linuxbox` `go test ./...` PASS；统一插件设备 E2E **88/88 PASS**；Playwright UI 冒烟 **92/92 PASS**；运行环境设备 E2E **168/168 PASS**（含内置 LuaJIT 安装执行 `print(6*7)`、Deno 经内置 glibc 兼容层真实执行）。

### 8.17 架构优化：六模块合并为单进程（v1.3.0，2026-12-30）

**背景**。v1.2.0 采用「主进程 + 六个子模块可执行文件」：子模块交叉编译后 gzip 内嵌进主进程（共 20.87 MB 已压缩数据，外层 xz 无法再压），启动时逐个解压到运行目录并派生六个 Go 子进程（七进程 VmRSS 合计约 86–89 MB，rpkg 21.07 MB）。原型测算表明：六份二进制合计 44.43 MB，其中绝大部分是重复的 Go runtime、标准库、net/http 与 crypto/tls；链接进同一二进制后重复部分共享，原始体积可降到约 12 MB。

**改造内容**。

| 层 | 改动 |
|---|---|
| 六个子模块 | 由 `package main` 改为库包（`dashboard / filemgr / terminal / jobs / runtimeenv / subsys`）；原 `main()` 逻辑迁入 `run.go` 的 `Serve(ctx context.Context, getenv func(string) string) error`，返回错误而非 `log.Fatalf/os.Exit`，ctx 取消时自行完成优雅退出（终端关闭全部会话、运行环境/子系统先停安装任务、任务模块等待后台收尾）；`config.go` 改为 `loadConfig()`（包 `os.Getenv`，兼容现有单测）→ `loadConfigFrom(getenv)`；新增 `version.go` 保留 `buildVersion`（ldflags 注入路径变为 `<模块导入路径>.buildVersion`）；`cmd/<模块 id>/main.go` 保留 15 行的独立入口（日志前缀、信号、调用 `Serve`），独立 rpkg 形态与全部原单测/E2E 保留 |
| 统一插件 `zte/linuxbox` | `go.mod` 升级到 `go 1.26.0`，通过 `replace` 引用 `../linuxbox-{dashboard,filemgr,terminal,jobs,runtime,subsys}`（仅 filemgr 的 7z/RAR 依赖成为间接依赖）。`supervisor.go` 重写：`defaultModuleRunners` 把六个 `Serve` 映射为进程内入口；`Suite.Prepare` 不再解包子模块，只建目录、拆分配置、分配回环端口与反代；`Suite.watch` 在 goroutine 中调用 `Serve(runCtx, s.moduleEnv(m))`，对 panic 做 recover，异常退出/返回错误按 0.5s→5s 指数退避重启并重新轮询 `/api/health` 标记就绪；`moduleEnvMap` + `moduleEnv(m)` 以「覆盖表优先、进程环境回落」实现单进程内的按模块环境隔离（`RPKG_CONFIG_DIR/DATA_DIR/RUNTIME_DIR/USB_DATA_DIR`、`LBX_LISTEN`、`RPKG_ADMIN_PORT`、宿主透传字段），模块 `Serve` 只通过注入的 `getenv` 读配置；`/api/meta` 的模块 `pid` 在就绪时返回主进程 PID。删除 `proc_unix.go/proc_windows.go`、`embed/`、gzip 解包与 `LBX_SUITE_BIN_DIR` 覆盖。`main.go` 日志改为 `mode=inproc` |
| 版本 | 统一插件与壳页资源版本升至 **1.3.0**；六个子模块版本号不变（0.1.0 / 文件管理 0.3.0）；`build.py` 用 `-X <各模块导入路径>.buildVersion=<模块版本>` 为每个链接进来的模块注入版本 |
| 构建 | `zte/linuxbox/build.py` 只 `go build .` 一次（不再编译/压缩六个子模块），xz（dict=2MiB, CRC32）后打入 USTAR tar；各模块 `build.py` 改为构建 `./cmd/<模块 id>` 并更新 `-X` 路径 |

**收益**。

| 项 | v1.2.0（多进程） | v1.3.0（单进程） | 变化 |
|---|---|---|---|
| 统一 `linuxbox-arm64.rpkg` | 21,073,920 B | **4,771,840 B（4.55 MiB）**¹ | **−16,302,080 B（−77.4%）** |
| 主进程原始二进制 | 25,886,880 B（含六模块 gzip 内嵌） | **12,517,536 B** | −51.6% |
| xz 压缩后 | 21,054,192 B（81.3%） | **4,750,992 B（38.0%）**² | −77.4% |
| 装包后磁盘占用 | 主进程 + 六个解压出的子模块二进制（约 44 MB，位于 tmpfs 运行目录） | 仅一个二进制（解压后约 12.5 MB） | 消除约 44 MB 运行目录写入与解压耗时 |
| 常驻内存（VmRSS） | 87,940 kB（七进程合计） | **17,476 kB（单进程，≈17.1 MB）** | **−70,464 kB（−80.1%）** |
| 启动耗时（至全部就绪） | 需解压 44 MB + 逐个拉起/健康检查 | 直接监听 + 六个回环健康检查 | 设备 E2E 全流程由约 1–2 分钟降到约 15 秒（含测试断言本身） |
| 回环监听端口 | 7 个（主进程 + 六个子进程） | 7 个（同一进程内主服务 + 六个模块服务） | 不变，对外仍只暴露主端口 |
| 版本 sha256 | `e9948d8f…9f4ed` | `0ad077cbe351fbd6e0453da8688273199a9102561d3102f1daa71e4208f5ac82`² | — |

> ¹ 单进程合并完成时为 4,761,600 B（sha256 `9c237153…`）；随后子系统补入 11 个发行版 Logo 矢量资源并重建，统一包体 +10,240 B 为 4,771,840 B（详见 §8.18）。
> ² 再补入运行环境/子系统的 1G 存储空间下限校验（§8.19）后重建：原始二进制与 rpkg 大小不变，xz 体积与 sha256 随代码更新（原 xz 4,749,876 B / sha256 `8906ec38…`）。

**代价与取舍**：单进程后六个模块共享同一个 Go 运行时/堆，进程级致命错误（OOM、runtime fatal、被 `kill -9`）会影响全部模块，由宿主的 `restart: on_failure` 兜底；模块级 `panic` 由 `watch` 中的 `recover` 隔离并自动重启该模块（重启期间该模块返回 503/502，约 1–2 秒恢复）。模块 `Serve` 重启会重置该模块的内存态（终端会话关闭、概览历史清空、安装任务停止并写回状态），与原多进程模式下子进程重启一致。模块内部派生外部命令（Shell、任务命令、安装器、`udhcpc`）继承主进程环境而非模块覆盖表，模块专属路径通过参数/模块配置显式传递。

**独立模块回归**：因六个模块由 `main` 改为库包，重新构建了全部独立 rpkg（尺寸基本不变，哈希变化）：dashboard 1,945,600 B（sha256 `598c4617…`）、filemgr 2,519,040 B（`c52fd112…`）、terminal 2,037,760 B（`e164443d…`）、jobs 2,048,000 B（`7b1d50a4…`）、runtime 3,778,560 B（`87bf9d01…`）、subsys 2,355,200 B（随后含 Logo 资源重建为 sha256 `0baa3eaa…`，原始不变、xz 略增约 6 KB）；并逐一重跑六个模块的设备 E2E 与单测确认独立形态无回归。

**验证**（均为 v1.3.0 最终产物）：统一插件 `go test ./...` 9 项 PASS（新增环境覆盖表/回落测试 `TestModuleEnvAndDefaults`、看护 panic+报错自动重启测试 `TestWatchRestartsAndRecovers`）；六个模块 `go test ./...` 全部 PASS、`go vet` 与 `GOOS=linux GOARCH=arm64 go vet` 干净；设备 E2E **91/91 PASS**（约 15 秒，覆盖单进程模型/无子进程/无解包 `bin/`、六模块 PID 均为主进程 PID、全部模块接口与配置生效、重载后 PID 一致、SIGTERM 无残留）；Playwright UI 冒烟 **92/92 PASS**（约 19 秒，六标签与六个子模块真实页面、WebSocket、主题、键盘与移动端，无 4xx/5xx、无控制台错误）；六个独立模块 E2E 回归通过（结果见各模块 README）。


### 8.18 子系统发行版 Logo（界面增强）

**背景**：子系统安装卡的 11 个发行版卡片此前只用一个品牌色圆点 + 名称标识，辨识度低。改为展示各自品牌 Logo，选中详情头部同步展示。

**改动**：

| 层 | 改动 |
|---|---|
| 图标资源 | 新增 `zte/linuxbox-subsys/web/logos/<id>.svg` 11 个，随 `//go:embed web` 内嵌、离线可用、无外部请求：Ubuntu / Debian / Fedora / Rocky / openSUSE / Arch / Void / Gentoo 采用 Simple Icons 单色矢量路径（品牌色填充）；Alpine 取官方 `alpinelinux-logo.svg` 图标部分（六边形 + 山峰折线，viewBox 裁为 186.2×161.6）；openEuler 取官方 `vertical-left.svg` 的六边形 + 水滴图形（`#002fa7` + 白色）；Anolis 取官方 118×118 透明底 PNG 封装为内嵌 data URI 的 SVG（保持文件名统一为 `<id>.svg`） |
| 前端渲染 | `app.js` 新增 `osLogoSrc / osLogo / osDot`：网格卡片用 `<img class="sb-os-logo">` 替换圆点，地址由 `BASE + 'logos/<id>.svg'` 推导（兼容宿主反代前缀与子路径部署）；图片加载失败自动回退为品牌色圆点。`renderOSDetail` 同步更新详情头部 22px Logo；`index.html` 在详情头部新增 `<img id="sb-os-logo" hidden>`，`style.css` 新增 `.sb-os-logo / .sb-os-logo-lg / .sb-os-title` 样式（18px/22px，`object-fit: contain`） |
| 测试 | `server_test.go` 新增 `TestDistroLogos`：校验 11 个发行版 Logo 均返回 200 `image/svg+xml`、内容为有效 SVG，未知发行版返回 404（子模块单测 18 → 19 项） |

**体积**：子系统独立包 arm64 原始二进制不变（7,733,408 B），xz 2,340,088 → **2,346,156 B**（+6,068 B），rpkg **2,355,200 B**（sha256 `0baa3eaa34437a9de9c5124092fe544e93c0e14c602ce1a4199c6864ec56a43`）；amd64 原始 8,351,904 → 8,368,288 B、xz **2,761,652 B**、rpkg **2,775,040 B**（sha256 `d094f0804885256a22bb5857f68720998bafab0d9452bfc2c4152f7d1da42000`）。统一插件 arm64 原始二进制 12,517,536 B 不变，xz **4,749,876 B**，rpkg **4,771,840 B（+10,240 B）**（sha256 `8906ec3879fb5f3b04d976fb1c22eb9f3f3c15b782fb41279b83ce23a6bdc977`）；amd64 rpkg **5,703,680 B**（sha256 `29950d059c09d89d3c9b8827cab58d2469a78b02b7dc51e9c83313c866eeb98d`）。

**验证**：子系统 `go test ./...` **19 项 PASS**（Windows 跳过 Linux 专属 1 项；`go vet` 与 arm64 `go vet` 干净）；统一插件 `go test ./...` 9 项 PASS；测试机（ImmortalWrt 25.12 aarch64）统一插件设备 E2E **91/91 PASS**；Playwright UI 冒烟 **92/92 PASS**（真实宿主主题下 11 个发行版 Logo 与详情头部 Logo 全部加载，页面所有请求同源、无 4xx/5xx、无控制台错误；`suite-subsys-light.png` / `suite-subsys-dark.png` 已更新）；本地 Windows 实跑子系统页面确认 11 个 Logo `naturalWidth > 0` 且浅色/深色下均清晰可辨。


### 8.19 运行环境与子系统：1G 存储空间下限提示

**背景**：此前运行环境要在任务启动后按各组件 `size_mb` 之和判断空间是否足够，子系统在内置小闪存（overlay 仅几十 MB 空闲）上也会先建任务、到 `disk` 阶段才报「磁盘空间不足」。按要求在**安装时**先判断是否有大于 1G 的存储空间，不足则明确提示不能安装，并引导插入 U 盘等存储介质扩容。

**改动**：

| 模块 | 改动 |
|---|---|
| 运行环境 | 新增 `storage.go`：`minStorageKB = 1 GiB`、`storageTooSmallError`、`checkMinStorage`、`availKBAtPath`（沿目标路径向上找第一个可 `Statfs` 的文件系统）。`Engine.StartJob` 在确认无并发任务后、创建任务/落盘设置前校验目标可用空间，小于 1G 返回 `存储空间小于 1G，不能安装（<目标> 当前可用 N MB）。请插入 U 盘等存储介质扩容，或更换安装位置后重试。`（HTTP 400 `bad_request`，前端显示为「启动失败：…」）；任务 `run()` 入口在创建目标目录与 `.rtdl` 前再校验一次，避免启动后空间才变小。前端下拉无可用磁盘时的选项与提示改为「未检测到可用磁盘（存储空间需大于 1G，可插入 U 盘等存储介质扩容）」。非 Linux 无法 `Statfs` 时自动跳过。 |
| 子系统 | `fs_space_linux.go` 新增 `fsAvailKB`（目标不存在时沿父目录探测；非 Linux stub 返回 `ok=false`）；新增 `storage.go`：`minStorageKB = 1 GiB`、`storageTooSmallError`（`Unwrap() → errBadRequest`，HTTP 400 但 `message` 保持纯文案，不带 `bad_request:` 前缀）、`checkMinStorage`、`diskAvailKB`（已挂载/内置盘优先实时 `Statfs`，未挂载分区退回总容量）、`Engine.targetAvailKB`（按 `data_root` → 所选磁盘 → 已绑定磁盘 → 子模块自定义数据目录 → `bestDisk` 估算，与 `resolveTarget` 规则一致且无挂载/建目录副作用）。`StartInstall` 在宿主依赖校验之后、创建任务之前校验，小于 1G 返回 `存储空间小于 1G，不能安装（当前可用 N MB）。请插入 U 盘等存储介质扩容，或更换安装位置后重试。`；`checkSpace` 在计算 `need` 前也先以 `<1G` 拒绝作为任务内兜底（>1G 但不足预计占用时仍用原「磁盘空间不足：至少需要 X MB 可用，当前仅 Y MB」）。非 Linux 自动跳过。 |

**测试**：

| 层 | 新增/更新 |
|---|---|
| 单测 | 运行环境 `server_test.go` 新增 `TestMinStorageGuard`：300 MB 拒绝且文案含「存储空间小于 1G / 不能安装 / 300 MB / U 盘 / 扩容」与目标目录，恰好 1G 与 >1G 放行，无法获取空间放行，0 可用拒绝并提示 0 MB，非 Linux `availKBAtPath` 返回 `ok=false`（单测 **19 → 20 项 PASS**）。子系统新增 `TestStorageTooSmallGuard`：512 MB 拒绝、`errors.Is(err, errBadRequest)`、文案无错误码前缀、边界与未知空间放行、0 可用拒绝、`diskAvailKB` 未挂载取总容量 / 已挂载回退 `FreeKB` / `nil` 安全（单测 **19 → 20 项**，Windows 跳过 Linux 专属 1 项）。 |
| 运行环境设备 E2E | `Temp/lbx_rt_e2e.py` Job 13 改为：挂 300 MB tmpfs 作为目标盘后 `POST /api/install`（`rust,zig,go`）直接 400 `bad_request`，文案含「存储空间小于 1G / 不能安装 / 300 MB / U 盘 / 扩容」；被拒后未创建 `.rtdl`、未写安装日志、无运行中任务、`settings.json` 的 `last_target` 未被改写；整套 **168/168 PASS**（239.0 s）。 |
| 子系统设备验证 | 新增 `Temp/lbx_subsys_1g_check.py`（arm64 测试机端口 19171）：`LBX_SUBSYS_DATA_ROOT=/tmp/...`（tmpfs 可用约 950 MB）时 `POST /api/install` → 400 且文案含关键片段，未创建数据目录 / 无安装任务 / `job.log` 为空；数据根换到 `/mnt/mmcblk0p6`（100+ GB 可用）后同一请求 200 并启动任务（随后停止并清理）；**5/5 PASS**。 |
| 回归 | 运行环境、子系统、统一插件 `go test ./...` 全 PASS（20 / 20（Windows 19 PASS + 1 skip）/ 9），`go vet` 与 `GOOS=linux GOARCH=arm64 go vet` 干净；统一插件设备 E2E **91/91 PASS**；Playwright UI 冒烟 **92/92 PASS**。 |

**产物**（arm64 原始二进制不变；运行环境压缩包因新增逻辑微增 10 KB，其余包体大小不变、哈希随重建更新）：

| 包 | 大小 | sha256 |
|---|---|---|
| `linuxbox-runtime-arm64.rpkg` | **3,788,800 B**（raw 8,913,056 B，xz 3,773,816 B） | `8e1bc4a6e7097640461be2e4ae1f44a476cb72eca22d9d508df42ea206b96381` |
| `linuxbox-runtime-amd64.rpkg` | 4,556,800 B（raw 9,941,152 B，xz 4,549,832 B） | `42fc35084b801c56f2649c3be3dcbf19c1fe2a3b602a3539efdc0543f658e2f2` |
| `linuxbox-subsys-arm64.rpkg` | **2,355,200 B**（raw 7,733,408 B，xz 2,347,032 B） | `60635a0cf924e4dcf83226fca477fbfccac030a081d059575b216b4294ff0573` |
| `linuxbox-subsys-amd64.rpkg` | 2,775,040 B（raw 8,372,384 B，xz 2,763,116 B） | `017ec9faff9029dd5fd65efdaec4ad4416091c658ad89e00b86acbeb635f4caa` |
| `linuxbox-arm64.rpkg`（统一） | **4,771,840 B（4.55 MiB）**（raw 12,517,536 B，xz 4,750,992 B 38.0%） | `0ad077cbe351fbd6e0453da8688273199a9102561d3102f1daa71e4208f5ac82` |
| `linuxbox-amd64.rpkg`（统一） | 5,703,680 B（raw 13,848,736 B，xz 5,691,140 B 41.1%） | `8c583e1b867104d65a25ad201bc65f26c7d88ae81787263a63624cc97f70c3f5` |


### 8.20 真实中兴 ZTEPlus 宿主联调与运行环境目标磁盘可执行性预检

**真机环境**：星云 MAX / ZXSLC SR1010（ZX279133 2 核 / 512 MB RAM / 128 MB NAND），固件 `V1.0.0.2B7.8000`，ZTEPlus `2.4.0+721e4ab`，`http://192.168.5.1:9099` 与 `/api/v1/mcp`（Bearer 令牌）可用。

**安装与运行结果**：

| 项 | 实测结果 |
|---|---|
| 安装 | `POST /api/v1/rpkg/inspect?storage=internal` 通过（仅 `unsigned` 提示）；`POST /api/v1/rpkg/install?storage=internal` 成功，`storage_location=internal`，占用 4,759,853 B；宿主内部插件闪存剩余 ~31.8 MB（总 40 MB、保底 2.5 MB） |
| 启动与看护 | `POST /api/v1/rpkg/linuxbox/start` 成功，宿主状态 `running / healthy`，`rss_bytes` 13.2–18.0 MB，`cgroup_active=true`（宿主内存上限 32 MB），单进程 PID 即所有模块 `pid`；停止/再启动后 `auto_port` 由 18101 → 18735 → 19765 变化，宿主反代路径 `/api/v1/rpkg-ui/linuxbox/` 不变，数据与配置保留；MCP 探测到新工具 `plugin_status_linuxbox`，返回运行态与日志尾部 |
| 界面 | ZTEPlus 插件中心卡片显示 LinuxBox v1.3.0 / 运行中；`/plugins?ui=linuxbox` 嵌入壳页，六个标签全部加载成功，iframe 同源，无控制台错误、无 4xx/5xx |
| 概览 | 真实读取 `/proc`：CPU 2 核、内存 446 MB、根 `jffs2` 只读 100%、内核 5.4.196、主机名 SR1010、LAN 192.168.5.1；无温度传感器时显示「无传感器」 |
| 文件管理 | 根目录列表、符号链接、权限列正常；`POST /files/api/upload?path=/tmp` → `GET /files/api/read` → `POST /files/api/delete` 通过（非 GET 需带宿主同源 `Origin`，证明宿主反代的来源校验生效） |
| 终端 | WebSocket 经宿主反代建立，BusyBox v1.17.2 ash，提示符在 `/Plugin/.../data`，发送 `echo lbx-term-ok` 回显成功（root 权限） |
| 定时任务 | 创建「命令」任务 → 立即运行 → `runs` 返回输出/退出码/耗时 → 删除通过；宿主时区 UTC 在页面明确显示；BusyBox 缺少 `tail`、`df -m` 时按真实退出码 127 记录 |
| 运行环境 | 识别 `/mnt/usb1_1`（exfat，931.5 GB 总量 / 653.2 GB 可用）；首次实测安装内置 LuaJIT「成功」，但直接执行返回 `Permission denied`（rc=126），见下 |
| 子系统 | 页面与 `/subsys/api/status` 正确报告宿主能力：`root=true, xz/tar/gzip=true`，`ip_full=false, veth=false, udhcpc=false, cgroup2=false`；磁盘列表仅内部 jffs2 可选（可用 0 B），USB exfat 标记「不支持 jffs2/exfat，需 ext4 / f2fs」，无法安装/启动子系统（与原厂固件约束一致，无可用解法） |

**发现的问题与修复（运行环境）**：ZTEPlus 将 USB exfat 挂载为 `rw,nosuid,nodev,noexec,noatime,nodiratime,fmask=0111,dmask=0000,...`；`fmask=0111` 使所有文件没有执行位，且 `noexec` 禁止执行。原模块在 `POST /api/install` 时只校验 1G 存储空间，因而会「安装成功」但运行时报 `Permission denied`；同时原厂 `/usr/bin` 与 `/etc` 为只读根文件系统，软链与 `/etc/profile.d/runtime-installer.sh` 写入均失败且不会生成 `env.sh` 回退。

修复内容：

| 文件 | 改动 |
|---|---|
| `linuxbox-runtime/storage.go` | 新增 `checkExecCapable` / `execCapableAt`：按 `/proc/mounts` 最长匹配目标挂载点，遇到 `noexec` 或 `fmask/umask` 含执行位掩码（如 0111）判定不可执行；`execUnsupportedError` 生成「目标磁盘以 noexec 方式挂载 / 未保留文件执行权限……安装的运行时无法执行，不能安装（目标）。请将数据盘改为允许执行（去掉 noexec，并确保文件有执行权限，或使用 ext4 等支持执行的文件系统）后重试。」`StartJob` 在 1G 校验后、建任务/写设置前拒绝（HTTP 400） |
| `linuxbox-runtime/disks.go`、`sys_linux.go` | `mountEntry` 解析第 4 列挂载选项；`/api/detect` 每块磁盘增加 `exec / exec_reason`（`noexec` / `mask`）；自定义目标与 rootfs 回退同样计算 |
| `linuxbox-runtime/components.go`、`engine.go` | `syncProfile` 改为按顺序尝试 `/etc/profile.d/runtime-installer.sh` → `<target>/env.sh`，系统目录不可写时回退并返回实际路径；`/api/status` 的 `links` 增加 `profile_writable`；收尾日志按实际文件提示 `source` |
| `linuxbox-runtime/web/app.js` | 磁盘下拉标注「不支持执行程序」；目标提示显示警告；`/etc/profile.d` 不可写时明确提示将回退写入 `<target>/env.sh` |
| `linuxbox-runtime/server_test.go` | 新增 `TestExecCapabilityGuard`：noexec / fmask=0111 / umask=0077 拒绝并校验文案，ext4、未知挂载放行，`parseProcMounts` 解析 Options（单测 20 → 21 项） |

**修复后真机复验**：重建统一包并覆盖安装（`package_sha256` `908d91480a9101047248a80ff05dc9784e43ae9ae3553984c328dac7099e3010`）后启动：`/env/api/detect` 返回 `exec=false, exec_reason=noexec`；`POST /env/api/install`（LuaJIT）直接 400 并返回上述可执行挂载提示，不创建目录/不启动任务；页面显示「不支持执行程序」与环境文件回退提示（`env.sh`）；`/subsys` 仍按缺失能力给出明确提示。测试用 LuaJIT 目录与临时任务已清理，未改动宿主 USB 挂载。

**已知限制（真机）**：该机原厂固件无 `ip-full`、`kmod-veth`、`udhcpc`、cgroup v2 且数据盘为 exfat，子系统无法运行；USB exfat 若要运行运行时需宿主将挂载改为允许执行（去掉 `noexec`，`fmask/dmask` 保留执行位）或改用 ext4 等文件系统。插件仅交付统一 arm64 包（`linuxbox-arm64.rpkg`，4,771,840 B，sha256 `908d91480a9101047248a80ff05dc9784e43ae9ae3553984c328dac7099e3010`，xz 4,752,212 B），独立模块包不再构建/交付。

**验证**：运行环境 `go test ./...` 21 项 PASS、`go vet` 与 arm64 vet 干净；统一插件 `go test ./...` 9 项 PASS；真实 ZTE 宿主 UI 六标签无错误、核心接口与 MCP 联调通过；历史 ImmortalWrt E2E 91/91、UI 冒烟 92/92 沿用（本轮未重跑设备 E2E，因测试机当前不可达）。


### 8.21 概览存储挂载全量展示与 U 盘 ext4 格式化

**背景**：真实中兴宿主（星云 MAX / ZXSLC SR1010）的 `/proc/mounts` 含 `mtdblock3 /usercfg`、`mtdblock4 /defcfg`、`mtdblock9 /Plugin`（40 MB jffs2）等真实闪存分区，但概览只按固定候选 + `/mnt/*` 过滤，界面仅显示 `/`（jffs2 23.5 MB 只读 100%）、`/tmp`、`/mnt`、`/mnt/usb1_1` 4 项，用户误以为 flash 只有 23.5 MB；同时该机 U 盘以 exfat `noexec,fmask=0111` 挂载，运行环境无法执行安装的运行时（§8.20），需要提供把 U 盘格式化为 ext4 的入口。

**改动**：

| 层 | 改动 |
|---|---|
| 挂载列表 | `metrics.go` 的 `diskMountList` 改为：`/` 始终保留；所有真实块设备（`device` 以 `/dev/` 开头）且非伪/固件文件系统（排除 proc/sysfs/devtmpfs/tmpfs/overlay/squashfs 等）的挂载全部展示（`/Plugin`、`/usercfg`、`/defcfg` 等闪存分区与 eMMC 数据盘）；固定候选（`/tmp` 等 tmpfs）按实际挂载补充；`/mnt` 下一层外置存储挂载保留并去重。`DiskStat` 新增 `formattable`（omitempty），`collector_linux.go` 用 `isFormatCandidate(mount, dev, "/sys")` 标记 `/mnt/*` 下 USB 外接分区 |
| 指标磁贴 | 存储磁贴由「根目录存储」改为「存储空间」：根分区可写且有余量时用 `/`，否则选剩余可用最多的可写闪存分区（本机即 `/Plugin` 40 MB），副标题与 note 展示该分区文件系统/挂载点/可用空间；避免只读根分区 100% 红条误导 |
| 格式化后端 | 新增 `format.go` / `format_test.go`：`POST /api/format {mount, fs:"ext4"}` 异步任务，`GET /api/format/status` 返回 `state/step/message/error/mount/device/fs/startedAt/finishedAt`。校验：仅 `ext4`、仅 Linux、`/mnt/<x>` 挂载点存在、设备为 `/dev/sd*` 或 `/dev/mmcblk*`、且 `isUSBBlockDevice` 判定为 USB（`/sys/block/<disk>/device` 的 realpath 含 `/usb`，或 `removable=1`）；拒绝 `/`、`/Plugin`、`/mtdblock*`、`/loop*` 等内部设备并提示；需系统存在 `mkfs.ext4`/`umount`/`mount`（先 `exec.LookPath` 再回退 `/bin:/sbin:/usr/bin:/usr/sbin`）。执行顺序：`sync` → `umount <mount>` → 校验挂载表已卸载（仍在则报「仍在使用中」且不继续）→ `mkfs.ext4 -F -L LinuxBox -m 0 <dev>` → `mkdir -p <mount>` → `mount -t ext4 -o rw,noatime <dev> <mount>` → 校验挂载表出现同设备 `ext4` → `sync`；任一阶段失败写入明确中文错误（卸载/格式化/重新挂载/校验），并发任务返回 409，单任务超时 5 分钟 |
| 前端 | 存储卡片对 `formattable` 挂载点显示「格式化为 ext4」按钮；点击展开内联确认面板：红色危险标题 + 目标设备/当前文件系统/已用与总量（如「已用 278 GB / 共 931 GB，无法恢复」）+ 必须勾选的确认复选框（未勾选「确认格式化」禁用）+ 取消/确认按钮；确认后提交 `POST api/format` 并每 600ms 轮询状态显示「正在卸载/正在格式化为 ext4/正在重新挂载」，期间不重建挂载列表（定时刷新不会清掉勾选与进度），完成后顶部提示并立即 `POST api/refresh`；错误在原面板展示可关闭。样式适配宿主 theme.css（修正 SDK 全局 `label` 的 `flex-direction: column` 影响，显式 row） |
| 运行环境引导 | `linuxbox-runtime/web/app.js` 的 noexec 警告追加「或到『概览 → 存储挂载』将该 U 盘格式化为 ext4」 |

**真机验证（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，2026-12-30）**：

| 项 | 结果 |
|---|---|
| 挂载列表 | `/overview/api/overview` 返回 7 项：`/` jffs2 23.5 MB 只读 100%、`/Plugin` jffs2 40 MB 已用 24.2% 可用 30.3 MB、`/defcfg` 2 MB 20.7%、`/usercfg` 2 MB 24.4%、`/tmp` tmpfs 20 MB、`/mnt` tmpfs 16 KB、`/mnt/usb1_1` exfat 29.9% 且 `formattable=true`；界面徽标「7 个挂载」，磁贴「存储空间 24.2% 充足 /Plugin 可用 30.3 MB」 |
| 接口安全校验 | 带同源 `Origin` 的 `POST /overview/api/format`：`/`、`/Plugin`、`/mnt` → 400「只能格式化挂载在 /mnt 下的 U 盘（系统分区与内部闪存不允许格式化）」；`/mnt/nope` → 400「挂载点不存在或 U 盘已拔出」；`fs=xfs` → 400「仅支持格式化为 ext4」；`GET /api/format` → 405 + `Allow: POST`；`GET /api/format/status` → idle；缺少 `Origin` → 宿主反代 403（证明来源校验生效） |
| UI 交互 | 无控制台错误/4xx；点击按钮出现确认面板，未勾选确认禁用、勾选后启用；等待 3 秒定时刷新后勾选仍保留；点击取消后面板消失且未发送任何 `/api/format` 请求；`layout` 实测 checkbox 与文字横排（`flex-direction: row`） |
| 宿主工具链 | 真机存在 `/bin/mkfs.ext4`（e2fsprogs 1.46.5，134,488 B，`-V` 正常）、busybox `mount/umount/sync`；`/proc/filesystems` 含 ext4，`/bin/mkfs.ext4` 对 `/tmp` 8 MB 临时镜像执行 `-F -q -L LBXTEST` 成功，`mount -t ext4 -o loop` 挂载成功并可读写文件，随后卸载清理成功（未触碰实有 U 盘） |
| 未做 | 未对 `/mnt/usb1_1`（exfat，已用 278 GB / 931 GB）执行真实格式化，避免清空用户数据；后端成功/失败路径由新增 7 项单测以注入 fake runner 覆盖（含命令序列、卸载失败、挂载表仍占用、mkfs 失败、mount 失败、挂载校验失败、并发 409、缺工具/非 USB/系统分区拒绝） |

**测试**：概览 `go test ./...` **27 项 PASS**（原 20 + 新 7）；运行环境 21 项 PASS、统一插件 9 项 PASS、子系统 20 项、文件管理/终端/定时任务单测全部 PASS；`go vet` 与 `gofmt -l` 干净。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 12,583,072 B |
| xz 压缩 | 4,765,440 B（37.9%） |
| rpkg | **4,782,080 B（4.56 MiB）** |
| sha256 | `4217ad5f77e97915dbf1de50f8293b0149ba8203aec5a95151323184d10e0598` |

已通过 `POST /api/v1/rpkg/inspect?storage=internal` 预检并 `POST /api/v1/rpkg/install?storage=internal` 覆盖安装到真机，`state=running / healthy`，`package_sha256` 与上表一致；截图见 `ui-preview/zte-host-overview.png`、`zte-host-format-confirm.png`、`zte-host-format-checked.png`。


### 8.22 运行环境统一底部安装、glibc 宿主 musl 兼容层与终端自动加载环境

**背景**（2026-12-30，用户反馈）：① 运行环境页每个运行时行都有「安装/重装」按钮，与底部统一安装按钮重复，要求删除行内按钮、只在底部统一安装；② 用户已把 U 盘格式化为 ext4 并装好 Python，但在插件「终端」执行 `python3` 报 `not found`。

**根因**：中兴原厂固件是 glibc 宿主（`/lib/ld-linux-aarch64.so.1` 存在，**无** `/lib/ld-musl-aarch64.so.1`），而 python-build-standalone / Node / Go / Zig / Java / Bun / PHP 8.6 是 musl 动态构建，ELF `PT_INTERP` 指向 `/lib/ld-musl-aarch64.so.1`，直接 `execve` 返回 ENOENT（busybox ash 显示 `not found`）；`python3 -m pip` 能跑，但 `subprocess` 调 `sys.executable` 与 `pip3` 等 shebang 脚本同样失败。此外原厂根文件系统只读：`/usr/bin`、`/etc/profile.d`、`/etc/pip.conf` 均不可写，终端也不会自动 `source` 回退的 `<target>/env.sh`，因此命令不在 PATH 中。

**改动**：

| 层 | 改动 |
|---|---|
| 前端统一安装 | `web/index.html` 去掉底部按钮 `hidden`，文案「安装所选」；`web/app.js` 的 `buildRows` 不再生成 `.rt-btn-inst`，行内只留「卸载」；`updateActionButtons` 按勾选数设置「安装所选（N 个）」/「安装所选」与 `disabled`（未勾选、无磁盘或安装中禁用）；删除 `doInstallOne`；intro/标题/停止/失败/完成提示统一为「安装所选」；只读根提示补充「本插件『终端』会自动加载它；SSH 中可执行 . <env.sh> 生效」 |
| musl 兼容层 | 新增 `muslcompat.go` / `muslcompat_test.go`：内嵌 Alpine musl 1.2.5-r4 加载器（`assets/ld-musl-{aarch64,x86_64}.so.1.gz`，原始 723,408 / 649,832 B，gzip 414,829 / 405,468 B，`//go:embed` 按架构打入）。仅当 Linux + aarch64/x86_64 且宿主无 `/lib/ld-musl-<arch>.so.1` 时：解加载器到 `<target>/musl/`，建短名软链 `<target>/m`（路径须 ≤ 解释器槽位：aarch64 25 字节 / x86_64 24 字节，超长回退 `/tmp/linuxbox-musl`），原地改写 ELF `PT_INTERP`（仅 `/lib/ld-musl-` 前缀、非脚本、需执行位、槽位足够，否则报错不改文件；幂等；不碰 glibc/Deno 解释器）。触发：各组件解压后、`rustup-init` 与 rustup/cargo 目录、`StartJob` 前、任务收尾 `finalizeMuslCompat` 整树扫描并写 `<target>/.musl-compat` 标记；插件启动 `go eng.repairMuslTargets()`、`detectData()` 非运行态按标记自动修复旧安装 |
| 运行环境落盘 | 只读根时 `syncProfile` 回退 `<target>/env.sh` 并登记 `/tmp/linuxbox-runtime.env`（含 `PATH` 与 `PIP_CONFIG_FILE`）；`/etc/pip.conf` 写失败回退 `<target>/python/pip.conf` 并告警；`/usr/bin` 不可写时 `link()`/`ensureLink()` 仅 `warnOnce` 一次跳过并提示由终端 PATH 与环境文件提供命令 |
| 终端自动加载 | 新增 `runtimeenv.go` / `runtimeenv_linux.go` / `runtimeenv_other.go` / `runtimeenv_test.go`：`buildEnv` 末尾 `applyRuntimeEnvFiles(out, runtimeEnvFiles())`。顺序：`/etc/profile.d/runtime-installer.sh` → `/tmp/linuxbox-runtime.env` 登记文件 → `/proc/mounts` 各挂载点 `dev-env/env.sh` → `/mnt/*/dev-env/env.sh`，去重保序。仅解析 `export KEY=VALUE`（键名白名单、双引号/单引号/裸值、`$VAR` 与 `${VAR}` 展开、单引号不展开）；`PATH` 前插并去重，其余变量覆盖 |

**真机验证**（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000，U 盘已由用户格式化为 ext4）：

| 项 | 结果 |
|---|---|
| 运行环境页 | 10 个运行时行，行内 `.rt-btn-inst` 0 个，行按钮仅「卸载」（仅已装 Python 行可点）；底部「安装所选」默认禁用，勾选 Node.js 后为「安装所选（1 个）」可点，全选「（10 个）」，全不选禁用；标题/intro 文案已更新；无 4xx/控制台错误 |
| 卸载重装 Python | `POST /env/api/install {target:'/mnt/usb1_1/dev-env',comps:['python'],mode:'overwrite'}` 约 42 s 完成：日志含「已为 1 个可执行文件写入 musl 加载器路径（/mnt/usb1_1/dev-env/m）」、pip.conf 回退、env.sh 写入、`__RTENV_DONE__ rc=0`、`python -> 3.13.18` |
| 终端调用 | 新会话 `PATH` 首段 `/mnt/usb1_1/dev-env/python/bin`；`python3 -V` → `Python 3.13.18`；`python3 -c 'import subprocess,sys; print(subprocess.run([sys.executable,"-c","print(6*7)"],capture_output=True,text=True).stdout)'` → `42`；`import ssl,sqlite3,ctypes` 正常；`pip3 --version` → `pip 26.3` |
| 自动修复 | 新包启动后 `<target>/musl/ld-musl-aarch64.so.1`、`m` 软链、`.musl-compat` 均自动生成，Python 解释器槽位改写为 `/mnt/usb1_1/dev-env/m` |
| 未解决（原厂限制） | `/usr/bin`、`/etc/profile.d` 只读，全局 SSH 会话需 `. /mnt/usb1_1/dev-env/env.sh`；子系统仍缺 `ip-full / veth / udhcpc / cgroup2` 无法创建 |

**测试**：运行环境 `go test ./...` 26 项（Linux 26 PASS；Windows 25 PASS + 1 SKIP）、终端 26 项（Linux 26 PASS；Windows 21 PASS + 5 SKIP）、统一插件 9 项、其余模块全部 PASS；`go vet`、`GOOS=linux GOARCH=arm64 go vet`、`gofmt -l` 干净。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,107,360 B |
| xz 压缩 | 5,226,368 B（39.9%） |
| rpkg | **5,242,880 B（5.00 MiB）** |
| sha256 | `d4508e4e445bf81b1fc62cfb72dbc88b0368634ddc5d4d9d65f0eae8ac6b2781` |

较 §8.21 的 4,782,080 B 增加 460,800 B，主因是内嵌两架构 musl 加载器（gzip 约 820 KB）与兼容层代码。已通过 `POST /api/v1/rpkg/install?storage=internal` 覆盖安装到真机，`state=running / healthy`，PID 7241，`package_sha256` 与上表一致；截图见 `ui-preview/zte-host-runtime-unified.png`、`zte-host-runtime-selected.png`、`zte-host-terminal-python.png`。


### 8.23 已打开终端会话的运行环境热更新（装完即用，无需退出重登）

**背景**（2026-12-30 用户反馈）：在「运行环境」页安装/卸载运行时后，已经打开的终端会话仍然使用启动时的旧环境，必须关闭标签或重新登录才生效——§8.22 只解决了「新会话」加载 `env.sh`，未覆盖运行中的会话。

**方案**：终端模块新增独立轮询协程 `Manager.RunEnvSync` 与每会话 `runtimeEnvTracker`，把新的环境覆盖项写成脚本，在 Shell 空闲于提示符时自动注入一条 `. '<脚本>'` 命令，让运行中的 Shell 自行 `export/unset`，不重启 Shell、不换 WebSocket、不丢 cwd 与回滚内容。

| 层 | 改动 |
|---|---|
| 环境解析重构 | `runtimeenv.go` 拆出 `parseRuntimeEnvFiles(base, files)`（按出现顺序返回最终覆盖项、`$VAR`/`${VAR}` 以基础环境为底展开）与 `applyRuntimeEnvFiles`（合并进会话环境，行为与原实现一致）；`session.go` 拆出 `baseEnv(id)`（不含运行环境文件的基础环境）与 `buildEnv(id)=applyRuntimeEnvFiles(baseEnv, runtimeEnvFilesHook())` |
| 覆盖项跟踪 | 新增 `runtimeEnvTracker`：`base`（会话创建时基础环境）/`applied`（已注入 Shell）/`pending`（已写脚本待注入）；`preview(files)` 返回完整状态脚本（全部覆盖项 `export` + 之前覆盖过但已移除的变量恢复基础值或 `unset`，可重复 source）；`commit`/`markApplied`/`discardPending` 管理排队，同一状态不重复生成、排队内容回到已注入状态时撤销；`shellQuote` 做单引号转义；`envFilesSignature` 对「路径+内容」做 SHA-256 |
| 变化检测 | 每 400ms 重新调用 `runtimeEnvFiles()` 计算指纹（覆盖 `/etc/profile.d/runtime-installer.sh`、`/tmp/linuxbox-runtime.env`、各挂载点 `dev-env/env.sh`、`/mnt/*/dev-env/env.sh`），指纹变化时对全部会话 `queueRuntimeEnv(files)`：`preview` → 原子写入 `/tmp/linuxbox-terminal/sess-<id>.env`（临时文件 + rename）→ `commit`；写入失败不改变状态 |
| 安全注入 | `tryApplyRuntimeEnv` 仅在四个条件同时满足时注入：① 有排队更新；② 最近用户输入早于最近输出（提示符后没有半截输入）；③ 输入与输出都静置 ≥250ms；④ `ioctl(TIOCGPGRP)` 取到的前台进程组等于 Shell 自身 pid（没有 `vim/top/sleep` 等前台子进程）。用户正在输入或前台程序运行中一律推迟到回到提示符；`writeMu` 串行化用户输入与注入的 PTY 写入；会话关闭时删除脚本文件 |
| 生命周期 | `run.go` 启动 `go mgr.RunEnvSync(ctx)`；`Create` 启动 PTY 后用 `newRuntimeEnvTracker(base, files)` 记录初始已应用覆盖项，并立即 `queueRuntimeEnv(runtimeEnvFilesHook())` 补偿启动窗口内的变化；非 Linux 平台 `runtimeEnvHookSupported()=false`，协程直接随 ctx 结束、无任何改动 |
| 前端 | 无需改动：xterm 仅多出一行自动执行的 `. '/tmp/linuxbox-terminal/sess-<id>.env'` 回显与随后的新提示符 |

**真机验证**（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000，只读根文件系统；升级到 sha256 `05851f14…`，`state=running / healthy`，PID 8938）：

| 项 | 结果 |
|---|---|
| 会话中环境变更即时生效 | 保持 WS 会话（`/bin/sh` busybox ash，`cwd=/Plugin/zteplus/plugins/rpkg-v1/linuxbox/data`），`env.sh` 追加 `PATH=/mnt/usb1_1/dev-env/livetest/bin:$PATH` 与 `LBX_LIVE_TEST=1` → 约 1s 内终端出现 `. '/tmp/linuxbox-terminal/sess-23eedb8e.env'`；同一会话 `LBX_LIVE_TEST=1`、`PATH` 首段为 `.../livetest/bin`，无需任何操作 |
| 移除项恢复 | 恢复 `env.sh` 原内容 → 同一会话再次自动注入，`LBX_LIVE_TEST` 为空、`PATH` 回到 `java/bin:python/bin:/sbin:/bin:/usr/sbin:/usr/bin`，与基线一致 |
| 真实安装/卸载联动 | 会话中 `luajit -e 'print(6*7)'` → `/bin/sh: luajit: not found`（127）→ `POST /env/api/install {target:'/mnt/usb1_1/dev-env',comps:['luajit'],mode:'skip'}` 完成（日志「已写入 /mnt/usb1_1/dev-env/env.sh」、`__RTENV_DONE__ rc=0`）→ 同一会话自动注入后 `luajit` 已被 PATH 找到并运行（该内置 OpenWrt 构建在当前宿主缺 `libgcc_s` 符号属既有问题，与 PATH 生效无关）→ `POST /env/api/uninstall {comp:'luajit'}` → 同一会话再次自动注入，`luajit` 回到 `not found`，`env.sh` 与测试前逐字节一致；测试会话已关闭（`sessions` 计数 0） |
| 前台忙时推迟 | 会话执行 `sleep 3; echo SLEPT` 期间改写 `env.sh`，注入等到 `SLEPT` 与提示符输出后才发生，随后 `LBX_LIVE_TEST` 生效；`TIOCGPGRP != Shell pid` 时不注入 |
| 测试状态 | 运行环境/Java/终端既有会话未受影响（用户原会话在升级重启后重建），测试后无残留 `/tmp` 会话脚本（会话关闭即删） |

**测试**：终端 `go test ./...` 共 29 项（Linux 29 PASS；Windows 24 PASS + 5 SKIP），新增 3 项：`TestRuntimeEnvTrackerLivePreview`（初始 applied、无变化不更新、新增/改写 PATH 与移除变量恢复基础值、排队不重复、`markApplied` 追平、回到已注入状态撤销排队）、`TestRuntimeEnvTrackerUnsetRemovedKey`（基础环境无该变量时 `unset`）、`TestShellQuoteAndEnvSignature`（单引号转义、指纹稳定性与变化）；统一插件 9 项、概览 27、文件管理 17、终端 29、定时任务 15、运行环境 26（Win 25 PASS+1 SKIP）、子系统 20 全部 PASS；`gofmt -l`、`go vet`、`GOOS=linux GOARCH=arm64 go vet` 干净。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,107,360 B |
| xz 压缩 | 5,230,516 B（39.9%） |
| rpkg | **5,242,880 B（5.00 MiB）**（与 §8.22 同大小） |
| sha256 | `05851f14790a4aa9e652a78792442638e35e05097c58779c250d432a4fb5c20b` |

已通过 `POST /api/v1/rpkg/inspect?storage=internal` 预检并 `POST /api/v1/rpkg/install?storage=internal` 覆盖安装到真机，`state=running`，`package_sha256` 与上表一致。


### 8.24 概览「存储空间」磁贴列出 U 盘等外置存储

**背景**（2026-12-30 用户反馈）：概览页顶部「存储空间」磁贴只显示闪存 `jffs2 · /Plugin`（25.3%），看不到已插入的 U 盘，要求 U 盘也列出来。实际接口 `/overview/api/overview` 与页面下方「存储挂载」卡片都已返回 `/mnt/usb1_1`（7 个挂载），只是磁贴主数字按 §8.21 设计只选取闪存主分区（避免只读根分区 100% 误导），未展示外置存储。

**改动**：

| 文件 | 改动 |
|---|---|
| `web/index.html` | 「存储空间」磁贴 `.db-tile-note` 之后新增 `<div id="db-disk-ext" class="db-disk-ext" hidden></div>` |
| `web/app.js` | 新增 `renderDiskExt(disks, th)`（在磁贴渲染段末尾调用）：从 `snap.disks` 筛选挂载点匹配 `/mnt/...` 且 `totalBytes > 0` 的外置存储，逐项渲染 `U 盘` 标签 + 等宽挂载点、`文件系统 · 使用率[ · 只读]`、迷你进度条（`levelOf` 阈值与主条一致）、`已用 / 共` 与 `可用`；无外置存储时 `hidden` 不占位，多块 U 盘/移动硬盘逐条列出 |
| `web/style.css` | 新增 `.db-disk-ext*` 样式：虚线分隔、主色浅底 `U 盘` 标签、11.5px 等宽挂载点、5px 细进度条，全部使用 `--db-*` 主题变量，深色主题与移动端自适应 |

**真机验证**（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，U 盘 `/mnt/usb1_1` 已为 ext4；升级至 sha256 `a2245dcc…`，`state=running`，PID 9363）：

| 项 | 结果 |
|---|---|
| 存储磁贴 | `存储空间 \| 充足 \| 25.3% \| 已用 10.1 MB / 共 40.0 MB \| jffs2 · /Plugin \| 可用 29.9 MB \| U 盘 \| /mnt/usb1_1 \| ext4 · 0.0% \| 已用 440 MB / 共 916 GB \| 可用 915 GB`；外置条目 1 个 |
| 存储挂载卡片 | 仍为 7 项（`/`、`/Plugin`、`/defcfg`、`/usercfg`、`/tmp`、`/mnt`、`/mnt/usb1_1`），`/mnt/usb1_1` 带「格式化为 ext4」按钮 |
| 视口 | 1440×1000 桌面与 430px 移动视口渲染正常无横向溢出；无控制台错误、无 4xx/5xx |
| 截图 | `ui-preview/zte-host-disk-tile-usb.png`、`ui-preview/zte-host-overview-usb.png` |

**测试**：概览 `go test ./...` 27 项 PASS；`node --check web/app.js` 语法通过。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,172,896 B |
| xz 压缩 | 5,231,876 B（39.7%） |
| rpkg | **5,253,120 B（5.01 MiB）** |
| sha256 | `a2245dcc2bf50173c74dcd1c3d86b75a9616166f412331aa2ef6625ec0c75fc1` |

已通过 `POST /api/v1/rpkg/inspect?storage=internal` 预检并 `POST /api/v1/rpkg/install?storage=internal` 覆盖安装到真机，`state=running`，`package_sha256` 与上表一致。


### 8.25 「格式化为 ext4」按钮改为红色危险样式 + BusyBox 来源确认

**改动**（2026-12-30 用户要求）：`zte/linuxbox-dashboard/web/style.css` 中 `.db-fmt-btn` 由中性描边按钮改为危险样式：`border: 1px solid var(--db-red)`、`background: var(--db-red-soft)`、`color: var(--db-red)`，悬停切换为 `background: var(--db-red)` + 白字，`focus-visible` 轮廓改为 `var(--db-red)`；沿用 `--db-*` 主题变量（深色主题自动跟随宿主变量），交互逻辑与确认面板不变。

**真机验证**（星云 MAX，升级至 sha256 `329fb7d3…`，`state=running`，PID 9649）：`.db-fmt-btn` 计算样式默认态 `color rgb(185,50,50)` / `background rgb(253,238,238)` / `border rgb(185,50,50)`，悬停态 `color #fff` / `background rgb(185,50,50)`；点击弹出确认面板、取消关闭，无控制台错误；截图 `ui-preview/zte-host-mounts-red-format-btn.png`。

**终端 BusyBox 来源确认**（用户询问）：终端模块**不自带** BusyBox，仅 `//go:embed web` 内嵌前端页面；Shell 由宿主系统提供。真机 `/bin/busybox` 为中兴原厂固件自带（`BusyBox v1.17.2 (2026-08-17 13:38:48 CST)`，412,972 B，属主 `Z500_w9b`），`/bin/sh` 与 `/bin/ash` 均为指向 `/bin/busybox` 的软链，无 `/bin/bash`；`/terminal/api/meta` 探测结果 `defaultShell=/bin/sh`、`shells=["/bin/sh","/bin/ash"]`。因此终端内可用命令受原厂 busybox 裁剪限制（无独立 `head`/`od`/`dd`/`env` 等），属宿主固件行为；如需完整命令集可后续在运行环境中安装独立静态 busybox。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,172,896 B |
| xz 压缩 | 5,232,040 B（39.7%） |
| rpkg | **5,253,120 B（5.01 MiB）** |
| sha256 | `329fb7d3acb82b7c09b669845772375450a87a34459b6ed50f5d6c073d86101c` |

已覆盖安装到真机，`state=running`，`package_sha256` 与上表一致。


### 8.26 运行环境新增静态 BusyBox（多版本可选）

**背景**（2026-12-30 用户要求）：原厂固件自带 BusyBox 1.17.2 裁剪很厉害，终端缺 `head / od / dd / env` 等命令；希望在「运行环境」里能安装一份**静态 BusyBox**，并提供**各个仍在维护的版本选择**。

**版本与来源**：BusyBox 上游当前三个近期发布版本（1.36.1 为最后一个标 stable 的稳定分支，1.37.0 / 1.38.0 为后续发布），均采用 Alpine 官方 `busybox-static` 包（musl 静态链接、无解释器、无需宿主 musl/glibc 兼容层）：

| 界面选项 | 版本 | 默认 | Alpine 分支 | 固定 apk（双架构） | 内置命令数（真机实测） |
|---|---|---|---|---|---|
| 1.38.0（最新） | 1.38.0 | 是 | v3.25（fallback edge） | `busybox-static-1.38.0-r13.apk` | 310 |
| 1.37.0 | 1.37.0 | 否 | v3.24（fallback v3.23 / v3.22） | `busybox-static-1.37.0-r35.apk` | 305 |
| 1.36.1（稳定分支） | 1.36.1 | 否 | v3.20 | `busybox-static-1.36.1-r31.apk` | 305 |

**改动**：

| 层 | 改动 |
|---|---|
| 目录与设置 | 新增 `busybox.go`：`newBusyboxComponent()` 返回 11 号组件 `busybox`（`Sel=true`、默认 `138`、3 个选项×双架构固定 URL + SHA256）；`catalog.go` 在清单末尾追加该组件；`engine.go` 的 `Settings` 增 `busybox_ver` 字段（`/api/version` 切换与 `settings.json` 持久化直接生效）；`download.go` 的 `sourceURLs` 增 `busybox` 分支：镜像根 → 阿里云 → 清华 → 官方 CDN |
| 下载与校验 | `downloadBusybox()` 先按固定地址 + 内置 SHA256 走正常 `fetchOne` 流程；若全部失败（Alpine 更新包修订号导致 404），`resolveBusyboxURLs()` 抓取阿里云 / 清华 / CDN 的 `<branch>/main/<arch>/` 目录页，用正则选出该版本修订号最大的 `busybox-static-<ver>-rNN.apk` 再下载，此时校验改为静态 ELF（`debug/elf`：64 位、架构匹配、无 `PT_INTERP`）+ 运行 `BusyBox v<版本>` 自检 |
| 安装布局 | `extractBusyboxAPK()` 解压 Alpine 多 gzip 流串联 apk（签名 / 控制 / 数据 tar），提取 `bin/busybox.static` 到 `<target>/busybox/bin/busybox`（0755）；运行 `busybox --list` 得到 applet 名单，在 `<target>/busybox/applets/` 下为每个 applet 建相对软链 `../bin/busybox`（不覆盖系统命令）；写 `.rtenv-version`，并 `t.link(busybox)`（只读根上按既有逻辑跳过并提示一次） |
| PATH 顺序 | `components.go` 的 `syncProfile()` 追加两行：`export PATH="<target>/busybox/bin:$PATH"`（该目录仅含 `busybox` 本体，使 `busybox` 命令指向新装版本）与 `export PATH="$PATH:<target>/busybox/applets"`（放在 PATH 末尾，仅补齐系统中不存在的 `head/od/dd/env/sha*` 等命令，不覆盖系统自带命令）；终端模块的环境解析/热更新自动处理这两行顺序 |
| 卸载/收尾 | `installComponent` 分发 `busybox`；`ensureLinks` 补 `busybox` 软链；`uninstallComponent` 删 `<target>/busybox` 与软链并重写 `env.sh`；`manifest.json`（独立 + 统一插件）描述补 BusyBox；前端 `selOptionLabel` 为 BusyBox 选项加「（最新）/（稳定分支）」标注 |

**真机验证**（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000，只读根文件系统；升级至 sha256 `6605b6ab…`，`state=running`，PID 10527）：

| 项 | 结果 |
|---|---|
| 运行环境页 | 11 行；BusyBox 行显示「已安装 1.38.0」「占用约 2 MB · 当前 1.1M」「已完成」；下拉三选项 `1.38.0（最新）`（默认）/`1.37.0`/`1.36.1（稳定分支）`；选 1.37.0 后提示「与所选版本不同，点『安装所选』会替换」；桌面 1440 与移动 430px 布局正常，无控制台错误、无 4xx/5xx |
| 安装 1.38.0 | 安装前宿主 `head`/`od`/`env` 均 `not found`（127）；`POST /env/api/install {target:'/mnt/usb1_1/dev-env',comps:['busybox'],mode:'skip'}` 约 1 s 完成：源 `https://mirrors.aliyun.com/alpine/v3.25/main/aarch64/busybox-static-1.38.0-r13.apk`、`SHA256 校验通过`、`BusyBox 自检通过（310 个内置命令）`、生成 310 个 applet 软链、`busybox -> 1.38.0`、`__RTENV_DONE__ rc=0`，最终 1.1 MB |
| 终端可用 | `PATH` 为 `<target>/busybox/bin:<python>/<java>/系统路径:<target>/busybox/applets`；`command -v busybox`→`<target>/busybox/bin/busybox`、`command -v head/od/dd/env` 均指向 `<target>/busybox/applets/*`；`busybox \| head -1`→`BusyBox v1.38.0 (2026-12-17 16:06:55 UTC) multi-call binary.`；`echo ABCDEF \| head -c 3`→`ABC`；`dd if=/dev/zero bs=1 count=2 \| od -An -tx1`→`00 00`；`env \| head -2` 正常 |
| 版本切换 | `/env/api/version {comp:'busybox',key:'137'}` + 安装 → 日志「当前已装 1.38.0，将切换为 1.37.0」、源 v3.24 r35 校验通过、自检 305 命令、终端立即可见 `BusyBox v1.37.0`；切 1.36.1（v3.20 r31，305 命令）成功；回切 1.38.0 成功，`status` 显示 `installed=true version=1.38.0 match=true size=1.1M` |
| 热更新 | 保持已打开的终端会话，经 API 卸载 BusyBox 后会话自动注入更新脚本，`head` 变回 `not found`（127）；重新安装后同一会话自动恢复，`head` 与 `busybox` 再次可用 |
| 只读根 | `/usr/bin` 不可写只告警一次并跳过软链；`/etc/profile.d` 只读回退 `<target>/env.sh`；全局 SSH 需 `. /mnt/usb1_1/dev-env/env.sh`，插件终端自动加载 |

**测试**：运行环境 `go test ./...` 共 33 项（Linux 33 PASS；Windows 32 PASS + 1 SKIP），新增 7 项：`TestBusyboxCatalog`、`TestBusyboxSourceURLs`、`TestPickBusyboxAPKName`、`TestExtractBusyboxAPK`（模拟 Alpine 三段 tar.gz 串联 apk 提取与缺文件报错）、`TestVerifyBusyboxStaticELF`（静态 ELF 通过，带 `PT_INTERP` / 架构不符 / 非 ELF 拒绝）、`TestParseBusyboxAppletListAndLinks`、`TestBusyboxVersionMatches`；另用真实 Alpine 三版本双架构 apk 离线验证提取结果与官方二进制 SHA256 一致、静态 ELF 校验通过。统一插件 9 项、其余模块全部 PASS；`gofmt`、`go vet`、`GOOS=linux GOARCH=arm64 go vet` 干净。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`；BusyBox 按需下载，不内嵌二进制）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,238,432 B |
| xz 压缩 | 5,245,496 B（39.6%） |
| rpkg | **5,263,360 B（5.02 MiB）** |
| sha256 | `6605b6ab983f3a3eb6e89096406e0f447b1c333eb22df44d014d227d13d562ff` |

较 §8.25 的 5,253,120 B 仅增加 10,240 B（代码与前端增量，未内嵌 BusyBox 二进制）。已通过 `POST /api/v1/rpkg/install?storage=internal` 覆盖安装到真机，`state=running`，`package_sha256` 与上表一致；截图 `ui-preview/zte-host-runtime-busybox.png`、`zte-host-runtime-busybox-full.png`。

### 8.27 运行环境改为子系统式卡片网格 + 详情面板

**背景**（2026-12-30 用户要求）：运行环境页原为纵向列表（每行复选框 + 版本下拉 + 卸载），希望改成子系统页那种「卡片网格 + 下方详情面板 + 版本胶囊按钮」的排版。

**界面改动**（仅前端，后端接口与行为不变）：

| 部分 | 改动 |
|---|---|
| 卡片网格 | `#rt-rows` 改为 `.rt-grid`（`auto-fill, minmax(150px, 1fr)`，移动端 128px）；11 个组件各一张 `.rt-comp` 卡片：18px 品牌 Logo + 名称 + 右上角圆形勾选标记（✓）+ 一行简介（单行省略）+ 「已安装 x / 未安装」与「N 个版本」小徽标；点击卡片切换勾选（`.rt-on` 蓝框 + 浅蓝底），可多选；键盘 Enter/空格可切换；删除行内版本下拉、大小文字与卸载按钮 |
| 详情面板 | 新增 `#rt-detail`（与子系统 `.sb-os-detail` 同款灰底圆角面板）：22px Logo + 组件名 + 安装状态/版本数量标签；完整描述（随所选版本变化）；版本胶囊按钮 `.rt-ver`（选中项主色实心，角标「最新 / 默认 / 稳定分支」，`title` 保留原下拉完整文案）；占用/当前大小/版本不同提示 + 安装目录（`comp.dir`）；右下角「卸载」按钮（仅已安装且非安装中可用） |
| 进度显示 | 每个组件原有的 `.rt-prog`（进度条 + 文案）移入对应卡片底部，安装/完成/失败/等待时显示，未参与本次安装则隐藏；整体进度条与日志不变 |
| 顶部交互 | 保留「全选 / 全不选」与底部「安装所选（N 个）/ 停止安装 / 刷新状态」；初始不勾选、详情面板隐藏，点卡片后显示 |
| 图标资源 | 新增 `web/logos/*.svg` 11 个（Python/Node.js/Go/Rust/Zig/OpenJDK/Deno/Bun/Lua/PHP 取 Simple Icons 路径并调品牌色，Java 用 `#437291`、Rust `#CE422B`；BusyBox 自绘黄色六边形 + `>_`）；加载失败回退为品牌色圆点首字母 |

**代码**：`web/index.html`（网格 + 详情面板结构、资源版本 `?v=0.2.0`）、`web/app.js`（`state.focus`；`compLogo/compDot/verBtnLabel/cardOf/setCardOn/toggleCard/toggleAll`；`buildRows` 生成卡片；`updateRows` 更新卡片徽标并调用 `updateDetail`；`renderVers` 生成版本按钮并保存版本；`applyProgress` 改为计算后统一设置进度条与显隐）；`web/style.css`（`.rt-grid/.rt-comp/.rt-comp-*/.rt-ver/.rt-detail*/.rt-tag*/.rt-logo-*`，删除旧 `.rt-row*` 样式；响应式 2 列）。`server_test.go` 的静态页断言由 `.rt-row` 改为 `.rt-grid/.rt-comp/.rt-ver/.rt-detail`，`app.js` 仍含 `rt-sel-`（版本按钮 id）等既有标记。

**真机验证**（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000；升级至 sha256 `319b398f…`，`state=running`）：

| 项 | 结果 |
|---|---|
| 卡片与详情 | 11 张卡片、Logo 全部加载；点击 Python：详情面板显示「Python / 已安装 3.13.18 / 5 个版本可选」、描述、5 个版本按钮（`3.13.18 默认` 选中）与 `占用约 140 MB · 当前 141.7M · 安装目录 /mnt/usb1_1/dev-env/python`、卸载按钮；点击 BusyBox：`1.38.0 最新 / 1.37.0 / 1.36.1 稳定分支`；点击 Java：`JDK 8 / 11 / 17 / 21 / JDK 25 最新`；LuaJIT 单版本不显示版本按钮 |
| 多选与计数 | 点 Python + BusyBox → 两卡蓝框 + ✓，底部按钮「安装所选（2 个）」；全选 → 11 个高亮且「安装所选（11 个）」；全不选 → 0 个高亮、按钮禁用并恢复「安装所选」 |
| 版本切换 | 点 BusyBox `1.37.0` 按钮 → 元信息切换为「与所选版本不同，点『安装所选』会替换」，再点 `1.38.0` 恢复；`POST /env/api/version` 与 `settings.json` 持久化沿用原逻辑 |
| 响应式 | 1440px 桌面 6 列卡片 + 通栏详情；420px 移动端 2 列卡片 + 详情面板单列换行正常，无横向溢出；无控制台错误、无 4xx/5xx |

**测试**：运行环境 `go test ./...` 33 项 PASS（Windows 32 PASS + 1 SKIP）；统一插件 9 项、其他模块不变。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,238,432 B |
| xz 压缩 | 5,253,088 B（39.7%） |
| rpkg | **5,273,600 B（5.03 MiB）** |
| sha256 | `319b398fbd4be6cfb1dfdd2b15aab140abfbbd48295ed238b90d0d7a6adfc944` |

较 §8.26 的 5,263,360 B 增加 10,240 B（11 个品牌 SVG 与卡片/详情样式脚本）。已通过 `POST /api/v1/rpkg/inspect|install?storage=internal` 覆盖安装到真机；截图 `ui-preview/zte-host-runtime-grid.png`、`zte-host-runtime-grid-detail.png`、`zte-host-runtime-grid-multi.png`、`zte-host-runtime-grid-mobile.png`。

### 8.28 终端 `reboot` 后 U 盘识别不到：根因与插件自动挂载 ext4 U 盘

**背景**（2026-12-30 用户反馈）：在插件终端执行 `reboot` 重启路由器后，U 盘「识别不到」——概览无 U 盘、运行环境路径与终端 PATH 里的 `/mnt/usb1_1/dev-env` 全部消失。

**真机排查**（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000）：

| 检查项 | 现象 |
|---|---|
| 内核识别 | 正常：`usb 2-1: ... LanKxin HighSpeed USB`、`sd 0:0:0:0: [sda] 122880000 512-byte logical blocks (62.9 GB/58.6 GiB)`、`sda: sda1 sda2`；`/sys/block/sda`、`/dev/sda1`、`/dev/sda2` 均存在，`/proc/partitions` 含 `sda`、`sda1`（61,406,208 KB）、`sda2`（32,768 KB） |
| 挂载状态 | 异常：`/mnt` 为空，无 `/mnt/usb1_1`，`/proc/mounts` 无 U 盘；`uptime` 已约 300 s 仍不恢复 |
| 内核日志 | 出现 3 次 `[EXFAT] trying to mount...` / `EXFAT: Attempted to mount VFAT filesystem[EXFAT]` / `[EXFAT] ffsMountVol failed` 后不再重试 |
| 文件系统 | `blkid`：`/dev/sda1: LABEL="LinuxBox" UUID="ef179c2c-7b29-4321-a279-61f1d68b8619"`；`/dev/sda2: LABEL="VTOYEFI"`（32 MB EFI，Ventoy 布局）。`fdisk -l /dev/sda` 的 `Id=7 HPFS/NTFS` 只是 MBR 分区类型字节，不代表真实文件系统 |
| 手动只读挂载 | `mount -t ext4 -o ro /dev/sda1 /tmp/ut` 成功，含 `dev-env/{env.sh, .musl-compat, m, musl/, python/}`，数据完好 |
| 手动挂到原挂载点 | `mkdir -p /mnt/usb1_1 && mount -t ext4 -o rw,noatime /dev/sda1 /mnt/usb1_1` 成功；终端 PATH 首段恢复 `/mnt/usb1_1/dev-env/python/bin`、`python3 -V` → `Python 3.13.18`；概览 7 个挂载含 `/mnt/usb1_1 ext4 61.5 GB` |

**根因**：该 U 盘此前经概览「格式化为 ext4」（LABEL `LinuxBox`）改成了 ext4。原厂固件的开机/插拔自动挂载只支持 exFAT/VFAT：`/mnt` 是 tmpfs 每次启动清空（挂载不持久），重启后原厂按 exFAT 尝试挂载 3 次均失败（`ffsMountVol failed`）便放弃，不会 fallback 到 ext4；之前能用是因为格式化流程末尾手动 `mount -t ext4 ... /mnt/usb1_1` 的挂载在本次开机周期内有效。与「在终端敲 `reboot`」本身无关——任何重启都会丢掉这个 ext4 挂载；插件本身装在内部 `/Plugin` 仍正常运行，只是运行环境在 U 盘上而不可见。

**修复**（统一插件主进程，所有模块共享）：新增 `zte/linuxbox/usbmount.go`（+ `usbmount_test.go`），`main.go` 在启动 `suite.Run(ctx)` 的同时 `go runUSBAutoMount(ctx)`：

| 机制 | 行为 |
|---|---|
| 巡检 | 启动立即扫一次，之后每 5 秒一次（`usbScanInterval`），仅在存在未挂载 USB ext4 分区时才执行挂载；`ctx` 随进程优雅退出结束 |
| 候选识别 | 枚举 `/sys/block/sd*`（排除含数字的整盘名），`isUSBBlockPath` 判断 USB（`device` realpath 含 `/usb` 或 `removable=1`）；枚举其 `sdX<数字>` 分区；读分区开头 2048 B 判 ext4 超级块（偏移 1024 起：魔数 `0xEF53@56`、`inodes>0`、`logBlockSize<=6`）；`sda2`（VTOYEFI，FAT）自然排除 |
| 规划 | 已按设备出现在 `/proc/mounts` 的跳过（不触碰原厂已挂载的 exFAT 盘）；默认挂载点按原厂命名 `/mnt/usb<盘序号>_<分区号>`（sda→1，sdaa→27），若被别的挂载占用则顺延 `usbN+1` |
| 挂载 | `mount -t ext4 -o rw,noatime <dev> <mount>`（20 s 超时；工具按 `/bin/mount` → `/sbin` → `/usr/bin` → `/usr/sbin` → `/kmodule/bin` → PATH 查找）；成功记日志「已自动挂载 ext4 U 盘 /dev/sda1 → /mnt/usb1_1」；失败记录并 30 秒退避，避免每轮刷日志 |
| 热拔清理 | `/proc/mounts` 中 `/mnt/usb<数字>*` 且设备为 `/dev/sd*`，当设备节点与 `/sys/block/<disk>` 同时消失（盘已拔出）时 `umount -l` 清理残留（失败同样 30 秒退避），避免重新插入后同名 `/dev/sda1` 被误判为已挂载 |

**测试**：统一插件 `go test ./...` **15 项 PASS**（原 9 项 + 新增 6 项：`TestParseProcMounts`、`TestIsExt4Superblock`、`TestSDDiskIndexAndMountPoint`、`TestPlanUSBMounts`、`TestBlockDiskOfAndStaleUSBMounts`、`TestUSBMountStateRetry`）；`gofmt` / `go vet` / `GOOS=linux GOARCH=arm64 go vet` 干净。

**真机验证**（部署 sha256 `f3df72b3…`，rpkg 5,273,600 B）：

| 步骤 | 结果 |
|---|---|
| 部署与确认 | `POST /api/v1/rpkg/inspect|install?storage=internal` 200，插件重启为单进程 `linuxbox`；U 盘保留挂载 |
| 终端 `sync; reboot` | 连接重置；约 **81.1 s** 后 `http://192.168.5.1:9099/` 返回 200 |
| 重启后挂载 | 设备恢复后 `uptime=75.49 s` 时 `/proc/mounts` 已为 `/dev/sda1 /mnt/usb1_1 ext4 rw,noatime 0 0`，`/mnt` 仅 `usb1_1`；dmesg 为 `EXT4-fs (sda1): recovery complete` + `EXT4-fs (sda1): mounted filesystem with ordered data mode.`（本次未再出现 EXFAT 失败日志，说明插件先于原厂 exFAT 尝试完成了挂载） |
| 终端/运行环境 | 新会话 `PATH=/mnt/usb1_1/dev-env/python/bin:/sbin:/bin:/usr/sbin:/usr/bin`；`python3 -V` → `Python 3.13.18`；`/mnt/usb1_1` 下 `dev-env`、`lost+found` 完好 |
| 概览接口 | `GET /overview/api/overview` 200，snapshots.disks 7 项，含 `{mount:/mnt/usb1_1, fsType:ext4, totalBytes:61569110016, usedBytes:145498112, formattable:true}` |
| 复现性 | 首版（sha256 `411ed7ca…`）与最终版（`f3df72b3…`）各做一次真实 `reboot`，恢复时间 82.8 s / 81.1 s，均自动挂载成功 |

**说明与限制**：依赖 LinuxBox 插件运行（宿主开机自启，插件位于内部 `/Plugin` 不受 U 盘影响）；若插件未运行/未安装，重启后仍需手动 `mkdir -p /mnt/usb1_1 && mount -t ext4 -o rw,noatime /dev/sda1 /mnt/usb1_1`。不写系统启动脚本（根只读，且不修改原厂配置）。本次 U 盘容量 58.6 GB（LanKxin，sda1 58.56 GiB + sda2 VTOYEFI 32 MB），此前 §8.24/§8.25 截图的 916 GB 是另一块盘。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 13,238,432 B（不变） |
| xz 压缩 | 5,260,676 B（39.7%） |
| rpkg | **5,273,600 B（5.03 MiB）**（rpkg 对齐，较 §8.27 不变） |
| sha256 | `f3df72b327c09dcf8307cf07b32702b40cbf6931b5178a2417842c60c4958823` |

### 8.29 子系统：宿主环境一键修复（ip-full / udhcpc / cgroup2）、cgroup v1 回退与 `br0` 适配

**背景**（2026-12-30 用户反馈 + 截图）：真机子系统页「宿主环境」chips 显示 `ip-full 缺失`、`udhcpc 缺失`（`root / veth / xz / cgroup2` 为 ✓，但 `cgroup2` 仅剩 `pids` 控制器），要求**子系统模块提供一键安装宿主环境的修复按钮**，不改只读根目录、无需重启、不让用户手工装包。

**真机现状**（星云 MAX / ZXSLC SR1010，aarch64，内核 5.4.196，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000）：

| 项 | 现状 |
|---|---|
| `/` | jffs2 只读；`/Plugin` 可写（可用约 27 MB）；`/mnt/usb1_1` ext4 59.9 GB 可写 |
| `ip` | 宿主 `/bin/ip` 为 iproute2-ss120521，无 `netns` 子命令，也无 `RPKG` 意义上的 ip-full |
| veth | 内核内置（`kallsyms` 有 `veth_*`；`ip link add type veth` 成功），此前因 `ip_full=false` 未探测 |
| udhcpc / 缺 applet | 宿主无 `udhcpc`，且无 `head / od / env / modprobe / tail` 等 applet |
| cgroup | 宿主是 cgroup v1（`/sys/fs/cgroup/{memory,cpu,...}` 已绑定），cgroup2 可挂载但仅剩 `pids` |
| 网桥 | 真实局域网接口是 `br0`（`RPKG_LAN_BRIDGE=br0`、`RPKG_LAN_IP=192.168.5.1`），OpenWrt 式 `br-lan` 不存在 |

**方案**（`zte/linuxbox-subsys/hostfix.go`，纯标准库，约 700 行；`hostfix_test.go` 10 项）：

| 机制 | 行为 |
|---|---|
| 存放位置 | `<状态目录>/hostfix`（真机 `/Plugin/zteplus/plugins/rpkg-v1/linuxbox/data/subsys/hostfix`），不触碰只读根；`installed.json` 记录 `arch/line/installed_at/packages` |
| 包来源 | Alpine `v3.25` main：`iproute2-minimal`、`libcap2`、`libmnl`、`libelf`、`zlib`、`zstd-libs`、`busybox-static`（7 个 apk）；镜像按清华 → 官方 dl-cdn → 阿里云顺序回退；固定文件名 404 时抓取目录页用 `hostFixVersionCmp` 选最新修订号重试；单包上限 32 MB |
| 校验与解包 | 每个 apk 校验编译期内置 SHA256（arm64 / x86_64 两套）；apk 为「控制流 + 数据流」两个 gzip 流，`extractAPKMembers` 只接受 `TypeReg` 且要求每条成员规则命中（控制流里的软链名不会误当文件） |
| 运行方式 | 内嵌 musl 加载器（`assets/ld-musl-{aarch64,x86_64}.so.1.gz`，414,829 / 405,468 B）解到 `lib/ld-musl-<arch>.so.1`；`bin/ip` 为 sh 包装脚本 `exec <dir>/lib/ld-musl-<arch>.so.1 --library-path <dir>/lib <dir>/libexec/ip "$@"`；`bin/udhcpc → ../libexec/busybox`；库文件放 `lib/*.so.*` |
| ELF 校验 | `hostFixCheckELF` 区分 `needMusl`（`ip`：有 `PT_INTERP=/lib/ld-musl-<arch>.so.1` 且为对应架构）、`static`（busybox：无 `PT_INTERP`）、`any`（共享库：Alpine `libcap.so.2.78` 自身也带 musl `PT_INTERP`，只校验架构） |
| 生效方式 | 暂存到 `hostfix.tmp` 校验通过后整体替换；`os.Setenv("PATH", ...)` 前置 `hostfix/bin`；`ensureCgroup2Mount()` 挂载 cgroup2 到 `/sys/fs/cgroup/unified`；写 `installed.json`；`capabilitiesForce()` 重新探测 |
| 重启恢复 | 模块 `Serve` 启动时 `initHostFix(eng)`：存在标记则恢复 PATH、挂载 cgroup2、刷新能力，无需再次下载 |
| 并发与权限 | 只在 `GOOS=linux && euid==0` 时可修复；非 root `400 bad_request`；安装任务进行中或修复进行中 `409 busy` |
| 进度状态 | `hostFixState{Running,Stage,Pct,Message,Error,Result,UpdatedAt}`：`prepare(2%) → download(8–66%) → extract(68–88%) → apply(90%) → done(100%)/fail`；`result{Ok,Fixed,Missing,Message,ElapsedMS,Bytes}` |
| API | `GET /api/status` 新增 `hostfix` 字段；`GET /api/hostfix` 查状态；`POST /api/hostfix` 启动（单独注册，不与 `posts` 循环的 405 路由冲突） |
| 前端 | 「宿主环境」卡片标题右侧新增主色小按钮 `修复宿主环境`（就绪时置灰显示「宿主环境已就绪」、修复中显示「修复中 N%」并禁用）；卡片内进度条 `.sb-hostfix-prog` + 状态文字 `.sb-hostfix-text`；缺失提示追加「可点击『修复宿主环境』一键安装所需组件，无需退出重登」；点击后 600 ms 轮询 `/api/hostfix`，完成清定时器、`setFlash` 结果并 `reloadAll(true)`；刷新页面时若 `running` 自动续接轮询；页面导语改为说明可一键修复 |

**同时修复的真机适配**：

| 问题 | 修复 |
|---|---|
| cgroup2 只有 `pids`，v2 写入 `memory.max`/`cpu.max` 不存在 | `limits.go` 重写：`cgroup2LimitsUsable()` 要求 `cgroup.controllers` 同时含 `memory` 与 `cpu`；否则 `cgroupV1Available()` 时走 `applyLimitsV1`（`/sys/fs/cgroup/{memory,cpu}/linuxbox[/<id>]` 写 `memory.limit_in_bytes`、`cpu.cfs_period_us`、`cpu.cfs_quota_us` 并迁移 netns 进程与 udhcpc）；`limitsInfo` 按实际生效位置读取；`cgroup2Root()` 支持 `/sys/fs/cgroup/unified` 与 `/proc/mounts` 中任意挂载点 |
| `lan_if=br-lan` 在真机不存在，安装网络阶段失败 | `config.go`：`hostIfaceExists` 校验失败时优先采用 `RPKG_LAN_BRIDGE`（合法且存在），其次按 `RPKG_LAN_IP` 反查承载接口（`hostIfaceByIP`）→ 真机得到 `br0` |
| `veth` 探测依赖 ip-full | `engine.go`：`capabilities()` 改为 `if c.Root { c.Veth = vethOK() }`，root 且内核内置 veth 即报告 ✓ |

**测试**：子系统 `go test ./...` **30 项 PASS**（原 20 项 + 宿主修复 10 项：`TestHostFixCatalog`、`TestPickLatestAPKName`、`TestExtractAPKMembers`、`TestPrependPathEntry`、`TestHostFixCheckELF`、`TestCgroupV1LimitsInfo`、`TestHostFixAPI`、`TestHostFixMarkerAndInit`、`TestHostFixCapReport`、`TestHostFixMemberPatterns`）；`gofmt -l` 无输出，`go vet ./...`、`GOOS=linux GOARCH=arm64 go vet ./...`、`GOOS=linux GOARCH=mipsle go build ./...` 均干净。

**真机验证**（部署 sha256 `b4186496…`，统一包 6,113,280 B；模块在 `POST /api/v1/rpkg/inspect|install?storage=internal` 后重载）：

| 步骤 | 结果 |
|---|---|
| 修复前能力 | `{root:true, ip_full:false, veth:true, cgroup2:true, udhcpc:false, xz:true, cg_controllers:["pids"]}`（`veth` 为本次新探测） |
| 一键修复 | `POST /rpkg-ui/linuxbox/subsys/api/hostfix`（带 `Origin: http://192.168.5.1:9099`）200；轮询约 **2.9 s** 完成：`ok:true, fixed:[ip-full,veth,udhcpc,cgroup2], bytes:1840450, message:"宿主环境已就绪：ip-full / veth / udhcpc / cgroup2 全部可用"` |
| 落盘 | `hostfix/{bin/ip(包装脚本), bin/udhcpc→../libexec/busybox, lib/ld-musl-aarch64.so.1(723408 B), lib/lib{cap.so.2,elf.so.1,mnl.so.0,z.so.1,zstd.so.1}, libexec/{ip,busybox}, installed.json}`；`/Plugin` 使用 25%→32%（剩 27,704 KB） |
| 修复后能力 | 模块重载后 `ip_full:true, veth:true, udhcpc:true, cgroup2:true`，`hostfix.installed:true`，`lan_if=br0`（PATH 与 cgroup2 自动恢复） |
| 终端实测 | `PATH` 含 `…/subsys/hostfix/bin`；`ip -V` → `iproute2-7.3.0`；`ip netns list`、`ip netns add lbtest1`、`ip link add lbt_h0 type veth peer name lbt_g0`、移入 netns、`ip netns exec lbtest1 ip -o link`、清理全部成功；`udhcpc --help` → BusyBox v1.38.0；`/proc/mounts` 出现 `none /sys/fs/cgroup/unified cgroup2 rw,relatime 0 0` |
| 资源限制（v1 回退） | `POST /subsys/api/limits {sub:"linuxbox",mem_mb:256,cpu_pct:30}` 200；宿主 `/sys/fs/cgroup/memory/linuxbox/memory.limit_in_bytes=268435456`、`/sys/fs/cgroup/cpu/linuxbox/cpu.cfs_quota_us=30000`、`cpu.cfs_period_us=100000`；子系统 `udhcpc`（pid 4403）已迁入 memory/cpu 分组；`/api/info` 返回 `mem_eff_mb:256, cpu_eff_pct:30, procs:1` |
| 子系统安装/启动 | `POST /api/install {sub:"linuxbox", os:"alpine", ver:"3.22.8", disk:"mnt:/mnt/usb1_1"}` 下载 3.8 MB 解压成功；修正 `br0` 后 `POST /api/start` 成功：「已启动『linuxbox』，IP：192.168.5.3」，`info` 显示 `running=true, ip=192.168.5.3/24, gw=192.168.5.1`（测试后已 `POST /api/stop-sub` 停止并 `rmdir` 清理 `/sys/fs/cgroup/{memory,cpu}/linuxbox`） |
| 前端 Playwright | 真实态：按钮「宿主环境已就绪」且禁用，提示已安装路径；拦截 `/api/status` 模拟缺失：按钮「修复宿主环境」可点、提示条含一键修复文案；点击后模拟 `running 46%`：按钮「修复中 46%」禁用、进度条 46%、文字「正在下载并校验宿主组件（4/7）：libelf」；完成后结果文字绿色「宿主环境已就绪…」；390px 移动端布局无溢出；控制台 0 错误。截图 `ui-preview/zte-host-subsys-hostfix-{ready,missing,running,done,mobile}.png`（02–05 为接口拦截模拟态，01 为真机真实态） |

**说明与限制**：修复方案依赖宿主可访问 Alpine 镜像（清华 / 官方 / 阿里云），离线环境无法使用；宿主内核完全没有 veth 时一键修复无法解决 veth 缺失；`hostfix` 目录占用 `/Plugin` 约 1.8 MB；模块重载已实测恢复，整机重启后的恢复依赖模块开机自启（与 §8.28 相同路径，本次未额外做整机重启）。

**产物**（仅 arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：

| 项 | 大小 / 值 |
|---|---|
| 原始二进制 | 14,155,936 B（+917,504 B：`hostfix.go` 代码与内嵌两架构 musl 加载器 gzip） |
| xz 压缩 | 6,098,200 B（43.1%） |
| rpkg | **6,113,280 B（5.83 MiB）** |
| sha256 | `b4186496e45e25758513018e64cff6a98427dc3ffadb179e1fec3ae0d70b8dc1` |

### 8.30 留空 root 密码无法 SSH 登录：原厂固件 root 账户被改名导致密码同步失败

**现象**（2026-12-30 用户反馈）：在子系统页安装 Ubuntu 26.04.1 时 root 密码留空（提示「留空则同步路由器 root 密码」），安装完成、页面显示运行中且 `sshd=true`，但用路由器密码 `18819478773` 与 ZTEPlus 密码 `123456yi` SSH 登录均失败。

**排查**：

| 检查项 | 结果 |
|---|---|
| 子系统状态 | `running=true, ip=192.168.5.3, sshd=true, custom_password=false`；宿主进程表有 `sshd`，22 端口可达 |
| 安装日志 | `[94%] 设置 root 密码 ...` → **「未同步宿主 root 密码（宿主未设置密码或哈希格式不受支持）」**；但结束日志又打印「root 密码：与宿主 root 密码一致」（误导） |
| 宿主 `/etc/passwd` | 仅两行：`Z500_w9bZ:x:0:0:root:/root:/bin/sh` 与 `nobody:...`——**原厂固件把 UID 0 账户改名为 `Z500_w9bZ`，不存在 `root` 用户** |
| 宿主 `/etc/shadow` | 仅 `Z500_w9bZ:$5$qGm…`（SHA-256 crypt，55 字符）与 `nobody:*`——无 `root:` 行，旧逻辑只按 `root:` 前缀匹配，必然取不到哈希 |
| 子系统 `/etc/shadow` | `root:*:…`（锁定、无密码），因此任何密码都无法登录（sshd 配置 `PermitRootLogin yes` 正常） |

**修复**（`zte/linuxbox-subsys/install.go`）：

- 新增 `hostRootShadowHash(passwdPath, shadowPath)`：先读 `/etc/passwd` 找 **UID 0 / GID 0** 账户名（原厂为 `Z500_w9bZ`），再回退 `root`；按候选名在 `/etc/shadow` 取哈希，跳过空值、`*` 与 `!` 开头的锁定哈希。`syncRootPassword` 改用它（`$1$/$5$/$6$/$y$/$2a$/$2b$/$2y$` 格式校验与写回逻辑不变）。
- 同步失败时结束日志改为明确指引：「root 密码：未设置（宿主 root 密码无法同步），请在本页面『root 密码与主机名』设置后再 SSH 登录」，不再误报与宿主一致。
- 新增单测 `TestHostRootShadowHash`（改名账户取哈希、普通 root、锁定哈希跳过回退、缺失返回空、文件不存在），子系统单测 31 项。

**处理与验证**：

| 步骤 | 结果 |
|---|---|
| 现有子系统应急处理 | `POST /subsys/api/passwd {sub:"linuxbox", password:"18819478773"}` → 200「root 密码已更新，SSH 登录：ssh root@192.168.5.3」 |
| SSH 实测 | paramiko 登录 `root@192.168.5.3` 成功：`uid=0(root)`、`Ubuntu 26.04.1 LTS`，内核 5.4.196（宿主内核） |
| 部署修复版 | sha256 `cc335cac…`（rpkg 6,113,280 B，raw 14,221,472 B，xz 6,098,528 B 42.9%）；模块重载后子系统继续运行、`plugin_version=1.3.0`、`hostfix.installed=true`，SSH 仍可登录 |
| 后续安装 | 留空密码时将同步宿主 UID 0 账户（`Z500_w9bZ`）的 `$5$` 哈希到子系统 root，无需再手工设置；若宿主 UID 0 被锁定则在日志明确提示到页面设置 |

**产物**（arm64 统一包 `zte/linuxbox/dist/linuxbox-arm64.rpkg`）：rpkg **6,113,280 B（5.83 MiB）**，sha256 `cc335cac483a0ed219801d14a76d52bf833973417a0d714ceb669af1ab837689`；独立子系统包重建（arm64 sha256 `dcd4eabb…`，amd64 sha256 `91147295…`）。

### 8.31 文案统一：root 密码「不设置则使用路由器管理员密码」

**改动**（2026-12-30 用户要求）：将页面与日志里含义模糊的「留空则同步路由器 root 密码 / 同步宿主 root 密码」统一改为用户可理解的「路由器管理员密码」：

| 位置 | 旧文案 | 新文案 |
|---|---|---|
| 安装表单 placeholder | 留空则同步路由器 root 密码 | 不设置则使用路由器管理员密码 |
| 安装表单提示（新增 `#sb-pw-hint`） | — | 不设置密码时，安装会自动使用路由器管理员密码作为子系统 root 密码（安装时同步一次）；之后可在子系统卡片的「root 密码与主机名」中单独修改。 |
| 卡片 meta | 同步宿主 root 密码 | 使用路由器管理员密码 |
| 增加子系统弹窗 placeholder | root 密码（留空同步宿主） | root 密码（不设置则使用路由器管理员密码） |
| 详情提示 | 当前未设置自定义密码：每次启动会同步路由器 root 密码…（与实际不符：仅在安装时同步一次） | 当前未设置独立密码：使用路由器管理员密码登录（安装时同步；之后修改路由器密码不会自动跟随，建议在此设置独立密码）。 |
| 安装日志 | 已设置自定义 root 密码 / root 密码已同步为宿主 root 密码 / 未同步宿主 root 密码（宿主未设置密码或哈希格式不受支持）… | 已设置独立 root 密码 / root 密码已设为路由器管理员密码（同步宿主 root 账户哈希） / 未能使用路由器管理员密码（宿主 root 账户被锁定或哈希格式不受支持）… |
| 安装结束日志 | root 密码：与宿主 root 密码一致（如未登录成功，请在本页面修改 root 密码） | root 密码：使用路由器管理员密码（如已修改过路由器密码，请在本页面「root 密码与主机名」中设置） |
| 安装结束日志（同步失败） | root 密码：未设置（宿主 root 密码无法同步）… | root 密码：未设置（无法读取路由器管理员密码），请在本页面「root 密码与主机名」设置后再 SSH 登录 |

**说明**：密码哈希仅在安装时同步一次（`syncRootPassword`），之后修改路由器管理员密码不会自动更新子系统 root 密码，页面文案已如实说明并建议设置独立密码。

**验证**：`gofmt` / `go vet` / arm64 vet 干净，子系统单测 31 项与统一插件单测 PASS；重建部署至真机（统一包 6,113,280 B，sha256 `d922465a6ba7a9fd08d25efae6624683c3e75528b2bf2952bf50cbc9c9094b71`；独立子系统包 arm64 sha256 `d8d06df3…`、amd64 `43ce3f7f…`）。Playwright 打开真机页面核对：placeholder「不设置则使用路由器管理员密码」、新提示可见、卡片与详情文案正确、控制台 0 错误，截图 `ui-preview/zte-host-subsys-pwcopy.png`；模块重载后子系统继续运行（Ubuntu 26.04.1，192.168.5.3）。

### 8.32 插件上架 ZTEPlus 社区市场：Ed25519 签名流程、独立发布仓库与 v1.3.0 Release

**目标**（2026-12-30 用户要求）：按 ZTEPlus 文档把插件上架社区插件市场，补齐独立仓库 README（带预览截图）、manifest 市场字段、Release 说明，并把签名流程接入构建脚本。

**market 上架规则**（`MiohalationM/zteplus` → `plugins/README.md` §三）：市场直接按 GitHub `topic:zteplus-plugin` 检索公开仓库并读取其 **Latest Release** 资产；每个插件独立公开仓库（未归档）、推荐 1 个分类 Topic、可选硬件 Topic；上传 `<id>-arm64.rpkg` 与可选 `.pub`（≤256 B 自动选中验签），`revision` 严格递增升级；无后台上传/审核入口。

**签名接入**（`zte/linuxbox/rpkg_sign.py` + `build.py`）：

| 项 | 实现 |
|---|---|
| 算法 | 纯标准库 Ed25519（RFC 8032，按 ZTEPlus `docs/design/RPKG-V1.md` 约定，无第三方依赖；20 组随机用例与 `cryptography` 交叉验证一致，并用官方 `tools/verify_rpkg.py` 验证） |
| 密钥文件 | 私钥 `~/.zteplus-plugin-linuxbox/publisher.key`（`0600`，`rpkg-v1-seed <64hex>`），公钥 `publisher.pub` / `dist/linuxbox.pub`（`rpkg-v1-public <64hex>`，80 B） |
| 构建参数 | `python build.py --keygen [--force]` 生成密钥；默认读取 `RPKG_KEY` 或 `~/.zteplus-plugin-linuxbox/publisher.key`；`--key PATH`、`--pub PATH`（核对公钥）、`--no-sign`（强制未签名）；无私钥时输出未签名包并提示 |
| 签名过程 | 读 `manifest.json` → 注入 `publisher = sha256(32B 公钥).hexdigest()` → 序列化为 staging `manifest.json` 原始字节 → 对 `b"rpkg-v1\n" + manifest_raw` 签名 → 64 B `signature.sig` 入包（成员顺序 `manifest.json, signature.sig, ui-schema.json, assets/icon.svg, bin/linuxbox.xz`）→ 输出 `dist/linuxbox.pub`、`dist/SHA256SUMS.txt` |
| 发布者 | 公钥 `457b0889dce23ceae12996a252a12e3891e554d592008e4988794e94ced82444`；`publisher` `50adf41f02f41c00aaa013971cb99189eaf1594f23bb0cfca85c7fc0be1c5a77` |
| 产物 | 原始 14,221,472 B；xz 6,096,644 B（42.9%）；`linuxbox-arm64.rpkg` **6,113,280 B**，sha256 `159bf582fa711e1075834cd7009c8dadf6484189df190dcec315c097b29f3749`；`linuxbox.pub` 80 B；`SHA256SUMS.txt` |

**manifest 补充**（`zte/linuxbox/manifest.json`）：`description` 收敛为市场卡片用的一句话（「ZTEPlus 一体化路由器工具箱：概览监控、文件管理、Web 终端、定时任务、开发运行环境与独立 Linux 子系统，单进程低占用。」）；`homepage` 指向独立发布仓库 `https://github.com/HWYWL/zteplus-plugin-linuxbox`；版本保持 `1.3.0` / `revision: 1` / `min_host_version: 2.1.0` / `requires.storage: usb_preferred`；`publisher` 由构建时注入签名清单，不改源文件。

**独立发布仓库** `HWYWL/zteplus-plugin-linuxbox`（公开，MIT，`main` 分支）：

| 项 | 内容 |
|---|---|
| Topics | `zteplus-plugin`、`zteplus-cat-tools`（7 选 1 分类）、`zteplus`、`linuxbox`、`router` |
| Description | ZTEPlus 社区插件：LinuxBox 一体化路由器工具箱 — 概览、文件管理、终端、定时任务、运行环境与独立 Linux 子系统（ARM64） |
| 文件 | `README.md`（功能一览、宿主适配表、系统要求、安装升级、校验签名、源码构建、已知限制）、`RELEASE.md`、`LICENSE`、`manifest.json`、`linuxbox.pub`、`docs/screenshots/{overview,files,terminal,runtime,subsystem,hostfix-running,mobile}.png`（均来自真机，另截图 `ui-preview/zte-host-subsys-current.png`） |
| Release | `v1.3.0`「v1.3.0 — LinuxBox 一体化插件（ZTEPlus 社区版）」，非 Draft / 非 Pre-release，正文取 `RELEASE.md`；附件 `linuxbox-arm64.rpkg` 6,113,280 B、`linuxbox.pub` 80 B、`SHA256SUMS.txt` 165 B |
| 仓库链接 | https://github.com/HWYWL/zteplus-plugin-linuxbox ；Release：https://github.com/HWYWL/zteplus-plugin-linuxbox/releases/tag/v1.3.0 |

**验证**：

| 验证项 | 结果 |
|---|---|
| 官方离线校验 | 下载 Release 资产后 `python -I -B -S verify_rpkg.py --in linuxbox-arm64.rpkg --pub linuxbox.pub` → `signature_status: verified`、`publisher: 50adf41f…`、`package_sha256: 159bf582…`、`revision: 1`、`version: 1.3.0`、`expanded_bytes: 6,104,054` |
| Release 资产 | GitHub API 最新 Release 非 Draft/Prerelease，3 个附件大小与本地一致；下载复算 sha256 与 `SHA256SUMS.txt` 一致 |
| 真机市场接口 | `POST /api/v1/rpkg/market {"query":"linuxbox"}` 返回 `HWYWL/zteplus-plugin-linuxbox`（topics 全含）；`{"repo":"HWYWL/zteplus-plugin-linuxbox"}` 返回 `tag_name: v1.3.0`，`assets` 中 `linuxbox-arm64.rpkg` `arch_match=true, fits_storage=true, fits_usb=true`，`linuxbox.pub` 80 B 已识别 |
| 真机部署签名包 | `inspect` 返回 `signature_status: signed_unverified`（本地上传未带 `.pub`，符合预期）、`publisher: 50adf41f…`、`package_sha256: 159bf582…`；安装后模块 `running`、子系统 Ubuntu 26.04.1 继续运行（192.168.5.3） |
| 测试 | 统一插件与六个模块 `go test ./...` 全部 PASS（子系统 31 项）；`gofmt` / `go vet` 无输出 |

**说明**：私钥只保存在本机 `~/.zteplus-plugin-linuxbox/publisher.key`，不入库、不进 Release，请离线备份；如遗失需重新 `--keygen` 并更换 Release 公钥（publisher 同步变化，市场验签信任需重新建立）。后续发版保持 `id: linuxbox`、递增 `revision`，重新构建签名包并上传新 Release 即可被市场识别为更新。

### 8.33 市场卡片简介优化：突出「运行环境一键安装 + Linux 子系统」并重新签名替换 Release 资产

**背景**（2026-12-30 用户反馈）：社区插件市场卡片简介显示为「ZTEPlus 社区插件：LinuxBox 一体化路由器工具箱 — 概览、文件管理、终端、定时任务、运行环境与独立…」，主打的运行环境安装与 Linux 子系统被排在末尾并截断，完全看不出核心功能。排查确认市场卡片（`rpkg-desc`）取自 **GitHub 仓库 `description`**，而非包内 `manifest.description`。

**修改**：

| 位置 | 新内容 |
|---|---|
| GitHub 仓库 `description`（市场卡片来源） | 「一键安装运行环境与 Linux 子系统：支持 Python/Node.js/Go/Java 等运行时，以及 Alpine/Ubuntu/Debian 等发行版，内置 Web 终端、文件管理与定时任务。」 |
| `zte/linuxbox/manifest.json` / 独立仓库 `manifest.json`（已安装插件卡片与详情） | 同上，保持一致 |
| 独立仓库 README 开头 | 「路由器上的运行环境一键安装与独立 Linux 子系统」置顶，列出支持的运行时与发行版、辅助模块 |
| 主仓库 `zte/linuxbox/README.md` 开头 | 首段改为核心能力说明：运行环境一键安装 / 独立 Linux 子系统，再介绍四个辅助模块与单进程合并 |
| Release `v1.3.0` 资产 | 重新构建签名后原地替换 `linuxbox-arm64.rpkg`、`SHA256SUMS.txt`、`linuxbox.pub`（版本仍 1.3.0 / revision 1，`publisher` 不变） |

**验证**：

| 项 | 结果 |
|---|---|
| 市场卡片（真机 ZTEPlus 2.4.0，Playwright） | 搜索 `linuxbox`，卡片两行简介显示「一键安装运行环境与 Linux 子系统：支持 Python/Node.js/Go/Java 等运行时，以及…」，核心功能第一行即可见；控制台 0 错误；截图 `ui-preview/zte-host-market-card.png` |
| 市场接口 | `POST /rpkg/market {"query":"linuxbox"}` 返回的新 `description` 与仓库一致 |
| 官方验签 | 新包 `verify_rpkg.py --pub linuxbox.pub` → `signature_status: verified`、`publisher: 50adf41f…`、`version: 1.3.0`、`revision: 1`、`package_sha256: 8820be23…` |
| Release 资产 | GitHub API 最新 Release 非 Draft/Pre-release，附件大小不变（rpkg 6,113,280 B / pub 80 B / SHA256SUMS 165 B），下载复算 sha256 为 `8820be2398a4ff1d6d3d2aaaf32be15d54c6f3a48b05f3c216458b0559eb7c55` |
| 真机部署 | 新包 `inspect` / `install` 200，manifest.description 已为新文案；模块运行中、`hostfix.installed=true`，Ubuntu 26.04.1 子系统继续运行（192.168.5.3） |

**产物**：raw 14,221,472 B；xz 6,098,732 B（42.9%）；`linuxbox-arm64.rpkg` **6,113,280 B（5.83 MiB）**，sha256 `8820be2398a4ff1d6d3d2aaaf32be15d54c6f3a48b05f3c216458b0559eb7c55`（替代 §8.32 的 `159bf582…`）；`linuxbox.pub` 80 B（公钥与 publisher 不变）；`SHA256SUMS.txt` 更新。独立仓库提交 `c8ef792`，主仓库同步提交。

### 8.34 市场卡片简介再次精简为方案 C（两行完整显示）

**背景**：§8.33 的简介仍超两行，第二行末尾被省略号截断（用户截图反馈），要求简写、只保留重要信息，先看草稿再发布。给出 A/B/C 三版及显示宽度估算（卡片两行可见容量约 76 单位，当前 142），用户选定 **C**。

**最终文案**（GitHub 仓库 `description`、`manifest.description`、独立仓库 `manifest.json` 同步）：

> 一键安装 Python/Node.js 等运行环境与 Ubuntu/Alpine 等 Linux 子系统。

**验证**：

| 项 | 结果 |
|---|---|
| 真机市场卡片（Playwright 2x） | `.rpkg-desc` 文本与文案完全一致；`clientHeight=40`、`scrollHeight=40`（两行 `line-height: 20.15px`），**无溢出、无省略号**；控制台 0 错误；截图 `ui-preview/zte-host-market-card.png` |
| 重新签名 | raw 14,221,472 B；xz 6,098,328 B（42.9%）；rpkg **6,113,280 B**，sha256 `7eb67dcb5f0d308580a15c4bf4f245d5f8bbc40790ef1f13fc28b7ad455e0369`；`verify_rpkg.py` → `verified`，publisher/公钥不变 |
| Release `v1.3.0` | 原地替换 rpkg / SHA256SUMS / pub，非 Draft/Pre-release，附件大小不变 |
| 真机部署 | `inspect` / `install` 200，manifest.description 为方案 C；模块运行中、`hostfix.installed=true`，Ubuntu 26.04.1 子系统继续运行（192.168.5.3） |

独立仓库提交 `661f934`；主仓库同步提交。

### 8.35 概览温度不再显示「无传感器」：回退读取中兴原厂 `/proc/tempsensor`

**背景**（2026-12-31 用户截图）：星云 MAX 概览「温度」磁贴显示 `—°C`、`未检测到温度传感器`，用户询问是否真的无法获取。排查发现该固件**没有注册 `/sys/class/thermal` 与 `/sys/class/hwmon`**（`ls` 均为 No such file or directory），但内核提供 **`/proc/tempsensor`**，内容含 `temper value: 59`（同时还有 `temper dout / voltage / svt / hvt / lvt` 等电压与工艺角信息），多次读取在 **58–59 °C** 间变化。

**实现**（`zte/linuxbox-dashboard`）：`readTemps()` 在原 thermal / hwmon 采集后，若仍无任何传感器则读取 `/proc/tempsensor`，用新增的 `parseProcTempSensor()` 解析 `temper value`（仅匹配 `temper value` / `temperature` / `temp` 键，忽略 `temper dout`，支持小数、负数、`°C`/`C` 后缀，复用 `parseTempRaw` 的 −50–200 °C 合法范围校验），生成 `{name:"SoC", source:"proc", tempC:58}`；无需改前端与接口，卡片/传感器列表/趋势历史自动生效。

**验证**：

| 项 | 结果 |
|---|---|
| 单测 | 新增 `TestParseProcTempSensor`（真机样例、大小写与空格、小数、负数、单位后缀、空值、`temper dout` 不误判）；概览模块 `go test ./...` **28 项 PASS**，`gofmt` / `go vet` / arm64 vet 干净 |
| 真机接口 | `GET /rpkg-ui/linuxbox/overview/api/overview` → `temp: {"maxC":58,"sensor":"SoC","sensors":[{"name":"SoC","source":"proc","tempC":58}]}`；历史点 `temp` 随采样记录（58–59） |
| 真机页面（Playwright） | 温度磁贴 `59.0 °C`、副标题 `SoC`、状态徽标「正常」；「温度传感器」面板列出 `SoC 59.0°C`；「无传感器 / 未检测到温度传感器」不再出现；控制台 0 错误；截图 `ui-preview/zte-host-overview-temp.png` |
| 版本与发布 | `manifest.revision` 递增为 **2**（version 仍 1.3.0）；重签 rpkg 6,113,280 B，sha256 `54832b5de12adcc7fdea699f20fcc68f71cccab6de7e9302a2df43adefdafcaf`（raw 14,221,472 B，xz 6,100,760 B 42.9%）；`verify_rpkg.py` → `verified`、`revision: 2`；Release `v1.3.0` 资产与正文已替换；真机 `inspect`/`install` 200，模块运行中、Ubuntu 26.04.1 子系统继续运行（192.168.5.3） |

**说明**：仅 `SoC` 一路温度（原厂未暴露其它 thermal zone）；若未来固件提供标准 thermal/hwmon 仍优先使用标准接口。

### 8.36 版本号调整为 v1.3.1（revision 3）

**背景**（2026-12-31 用户要求）：已上架的版本改为 **v1.3.1**。

**修改**：

| 位置 | 变更 |
|---|---|
| `zte/linuxbox/manifest.json`、独立仓库 `manifest.json` | `version` 1.3.0 → **1.3.1**；`revision` 2 → **3**（严格递增，保证市场识别为更新） |
| `zte/linuxbox/main.go`、`zte/linuxbox/web/index.html` | `buildVersion` 与壳页版本徽标、静态资源查询串改为 `1.3.1` |
| 主仓库 `zte/linuxbox/README.md`、独立仓库 `README.md` / `RELEASE.md` | 当前版本号、产物哈希与发布说明同步为 v1.3.1 |
| 构建与签名 | 重新 `python build.py`（Ed25519 签名，公钥 / publisher 不变） |

**产物**：raw 14,221,472 B；xz 6,099,452 B（42.9%）；`linuxbox-arm64.rpkg` **6,113,280 B（5.83 MiB）**，sha256 `eb2910daa5669c069b9d068174bc0163283fa57324c1aced53696359d74d368a`（替代 §8.35 的 `54832b5d…`）；`linuxbox.pub` 80 B（不变）。

**验证**：

| 项 | 结果 |
|---|---|
| 官方验签 | `verify_rpkg.py --in linuxbox-arm64.rpkg --pub linuxbox.pub` → `signature_status: verified`、`version: 1.3.1`、`revision: 3`、`publisher: 50adf41f…`、`package_sha256: eb2910da…`、`expanded_bytes: 6,106,782` |
| 单测 | 统一插件 `go test ./...` PASS |
| 发布 | 独立仓库提交并推送 `main`；GitHub Release `v1.3.1`（非 Draft / 非 Pre-release）上传 rpkg / pub / SHA256SUMS，旧 `v1.3.0` Release 与 tag 移除 |
| 真机 | 部署 v1.3.1 包后 `inspect`/`install` 200，模块运行中，壳页版本徽标 `v1.3.1`，概览温度仍为 `SoC 58–59 °C`，子系统（Ubuntu 26.04.1，192.168.5.3）继续运行 |
