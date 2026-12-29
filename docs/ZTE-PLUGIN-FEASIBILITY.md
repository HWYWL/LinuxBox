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
