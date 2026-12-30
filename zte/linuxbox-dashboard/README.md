# linuxbox-dashboard — LinuxBox 概览 ZTEPlus RPKG 插件（Go 版 v0.1.0）

LinuxBox「概览」按 ZTEPlus 插件生态重写的版本（分支 `zte`，`v0.1.0`）：
纯 Go 标准库零第三方依赖的后端直接读取 `/proc` 与 `/sys`，内嵌原生前端（无外部资源、无内联脚本），打成 RPKG 插件包，由 ZTEPlus 宿主负责安装、验签、守护、开机自启与反代；**不依赖 LuCI / Python / ttyd / uci / opkg**。嵌入宿主时通过同源接口（`ZTEPlusSDK` / `/api/v1/*`）汇聚 LinuxBox 套件插件状态与宿主运行概览，独立运行时自动降级为本地指标面板。

> 状态：后端、历史趋势、配置、设备 E2E 与 Playwright UI 冒烟均已在 OpenWrt aarch64 测试机 / Chromium 上通过；尚未在真实中兴原厂固件的 ZTEPlus 宿主里安装验证（本机无中兴真机）。

## 目录结构

```
zte/linuxbox-dashboard/
├── manifest.json         # RPKG 清单（id=linuxbox-dashboard，arch=arm64，entry_mode=xz_runtime，web_ui.auto_port，memory_mb=16）
├── ui-schema.json        # 宿主配置表单（refresh_interval_s / history_points / temp_warn_c / show_all_plugins）
├── assets/icon.svg       # 插件图标（蓝底四宫格 + 仪表）
├── run.go                # Serve(ctx, getenv)：服务入口（加载配置 / HTTP 服务 / 优雅退出），独立插件与单进程共用
├── cmd/linuxbox-dashboard/main.go  # 独立插件薄入口（package main：日志前缀、信号后调用 dashboard.Serve）
├── config.go             # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json，默认值与区间夹紧
├── metrics.go            # 快照/历史数据结构 + 纯解析函数（/proc/stat、meminfo、loadavg、net/dev、mounts、pid/stat、温度）
├── collector.go          # 采样器：区间 CPU/网络/进程速率、历史环形缓冲、首次快照等待
├── collector_linux.go    # Linux 真实采集：/proc、/sys/class/thermal、/sys/class/hwmon、Statfs（仅真实挂载点）
├── collector_other.go    # 非 Linux 占位（仅用于本地开发与单测，supported=false）
├── server.go             # HTTP 路由、JSON 接口、内嵌静态前端
├── server_test.go        # Go 单元 + httptest 接口测试
├── web/                  # 内嵌前端（index.html / style.css / app.js，全部 go:embed）
└── build.py              # 交叉编译 + xz(dict=2MiB, CRC32) + 打 .rpkg
```

## 与 ZTEPlus 宿主的契约

- **清单**：`kind: service`、`arch: arm64`、`entry: bin/linuxbox-dashboard`、`entry_mode: xz_runtime`、`web_ui.auto_port: true`（宿主注入 `RPKG_ADMIN_PORT`）、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 16`；无 `requires.storage`（不落盘）。
- **环境变量**：读取 `RPKG_ADMIN_PORT / PKG_DIR / CONFIG_DIR / RUNTIME_DIR / VERSION / HOST_VERSION / LAN_IP / HW_TIER / STORAGE_TIER`；本地调试可用 `LBX_LISTEN` 覆盖监听地址。
- **配置**：`ui-schema.json` → `${RPKG_CONFIG_DIR}/main.json`，保存后宿主重启插件生效；损坏的 JSON 忽略并写日志，越界值夹紧。
- **反代与主题**：前端只走相对路径 `api/...`；跟随宿主 `theme.css` / `bridge.js`（亮/暗主题、iframe 高度同步、`ZTEPlusSDK`）；宿主未提供时也能独立运行。
- **宿主信息**：前端在宿主内以同源方式读取 `GET /api/v1/rpkg-sdk/context`、`GET /api/v1/rpkg`、`GET /api/v1/status`（携带宿主会话 Cookie）；接口不可用（独立运行 / 未登录）时全部降级，不影响本地指标。
- **统一插件（v1.0.0）**：本模块也被 `zte/linuxbox` 一体化插件作为概览子模块内嵌，`pluginVersion` 显示统一插件版本；插件卡片过滤已兼容统一 id（`linuxbox` 或 `linuxbox-*`），并把 `linuxbox` 标记为「当前」。

## 采集能力（v0.1.0）

| 指标 | 数据来源 | 说明 |
|---|---|---|
| CPU 使用率 | `/proc/stat` 汇总行（前 8 字段，guest 不计） | 两次采样区间忙碌占比 `(Δtotal-Δidle-Δiowait)/Δtotal`，0–100，1 位小数；同时读取 `/proc/loadavg` 的 1/5/15 分钟负载与 `/proc/cpuinfo` 型号/核数 |
| 内存 / 交换 | `/proc/meminfo` | `MemAvailable` 优先，老内核回退 `MemFree+Buffers+Cached(+SReclaimable-Shmem)`；展示已用/总量/百分比、缓存、交换已用；单位字节 |
| 存储挂载 | `/proc/mounts` + `statfs(2)` | 固定候选 `/ /tmp /overlay /mnt /opt /data /boot` 仅保留真实挂载点（`/` 始终保留），并补充 `/mnt` 下一层真实挂载（如 `/mnt/sda1`、`/mnt/mmcblk0p6`，过滤 proc/sysfs/tmpfs/overlay 等伪文件系统与嵌套挂载）；返回设备、文件系统、只读标志、总量/已用/可用/使用率（按 `used/(used+avail)`） |
| 温度 | `/sys/class/thermal/thermal_zone*`、`/sys/class/hwmon/hwmon*/temp*_input`（含 `_label`） | 毫摄氏度自动换算 °C（`|v|≥1000` 除以 1000），合法范围 −50–200 °C；按温度降序，最高者为主读数 |
| 网络 | `/proc/net/dev` | 汇总除 `lo` 外全部接口的累计字节与区间速率（B/s），并列出各接口；首次采样速率为 0 |
| 进程 | `/proc/<pid>/stat` | 扫描数字 PID 目录，解析含空格/括号的 `comm`；`utime+stime` 差值按 `USER_HZ=100` 计算相对单核 CPU%（可超 100），RSS 页数 × 页大小；返回 Top 10（CPU 降序、内存降序、PID 升序）与进程总数 |
| 静态信息 | `/proc/sys/kernel/osrelease`、`/etc/os-release`、`/tmp/sysinfo/model`、`/proc/device-tree/model`、`/proc/cpuinfo` | 主机名、设备型号、系统名（PRETTY_NAME）、内核、架构、处理器型号、核数 |
| 运行时间 | `/proc/uptime` + 插件自身 uptime | 系统运行时长与插件运行时长分别暴露在 `/api/overview` 与 `/api/meta` |

**采样与历史**：启动后先 250 ms 预热并记录第一份快照（避免首屏 0%），随后按 `refresh_interval_s` 周期采样；历史点 `{t,cpu,mem,temp,rx,tx}` 最多保留 `history_points` 个（默认 60），手动刷新不会在同一间隔内挤入多个点；`OVERVIEW` 请求距离上次采样超过间隔时会即时补采一次。趋势历史保存在内存中，进程重启后重新累积。

**预警阈值**（`/api/meta.thresholds`）：CPU 90%（≥70 为中高）、内存 85%（≥70 为中高）、磁盘 90%（≥75 为偏高）、温度 `temp_warn_c`（默认 75 °C，≥ warn−10 为微热；传感器条 ≥ warn 为偏高）。

## 前端（内嵌，无外部依赖）

| 区域 | 内容 |
|---|---|
| 顶部 | 标题/副标题（`主机名 · LinuxBox 概览 · v版本`）、`linux/arm64` 徽标、更新时间（时钟 + 相对秒数）、立即刷新按钮（`POST /api/refresh`，加载态旋转禁用） |
| 指标磁贴（6 张） | CPU 使用率（负载、迷你趋势）、内存使用（已用/总量/交换、迷你趋势）、根目录存储（进度条、文件系统/挂载点、可用空间）、温度（最高传感器、迷你趋势）、网络吞吐（↓/↑ 速率、累计流量、双线迷你趋势）、系统运行（时长、进程数、宿主插件运行比、内核/架构芯片） |
| 资源趋势 | 双 Canvas 图：CPU/内存（%，0–100 固定刻度）与网络吞吐（自动 nice 上限，KB/s–MB/s 自适应刻度），带网格、首尾时间轴、面积填充与末端圆点，长度/采样间隔/覆盖时长实时显示 |
| 系统信息 | 16 项键值：主机名、设备型号、操作系统、内核、架构、处理器、CPU 核心、系统运行、平均负载、内存、交换分区、进程数、LAN 地址、宿主/硬件档/存储档、插件版本、采样间隔 |
| 存储挂载 / 温度传感器 | 逐挂载点展示文件系统、使用率、进度条与已用/总量/可用；逐传感器展示温度条与读数（≥阈值为琥珀/红） |
| 进程 Top | Top 10 进程表：PID、名称（含 title 全文）、CPU%（0 值弱化）、内存 RSS；徽标显示 `Top N / 共 M` |
| 插件与宿主 | **LinuxBox 套件**：来自宿主 `/api/v1/rpkg`，默认只显示 `linuxbox-*`（按概览/文件管理/定时任务/终端排序，`show_all_plugins: true` 显示全部），行内含运行状态圆点 + 胶囊、id · 版本 · PID、RSS、新标签页「打开 ↗」、当前插件标记；**宿主概览**：运行模式（bypass/explicit/hybrid/tun_only 中文化）、核心状态、WAN 接口与实时速率、在线设备、广告过滤、安全模式、告警列表（warning 琥珀 / error 红）；接口不可用时显示「独立模式」与说明 |
| 主题与适配 | 复用宿主 `theme.css` 变量（带独立回退），`data-theme` 变化与系统深浅色切换时自动重绘 Canvas；≤980px 单列、≤680px 两列磁贴 + 单列系统信息、≤400px 单列；`prefers-reduced-motion` 降级；响应期间 `visibilitychange` 暂停轮询 |

## HTTP API（均位于反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,version,pluginVersion,arch,uptimeS,supported}`（健康检查，`Cache-Control: no-store`） |
| GET | `/api/meta` | 标识、版本、平台、hostname、pid/uid/root、`supported`、`intervalS/historyPoints/tempWarnC/showAllPlugins`、宿主环境变量、`static{hostname,model,kernel,os,arch,cpuModel,cores}`、`thresholds` |
| GET | `/api/overview?points=N` | 最新快照 + 最近 N 个历史点（N 缺省/非法取上限，超过 `history_points` 夹紧）；返回 `time/pluginVersion/intervalS/historyMax/snapshot/history` |
| POST | `/api/refresh` | 立即采样并返回与 `/api/overview` 相同结构；`GET` 返回 405 JSON `method_not_allowed`（`Allow: POST`） |
| GET | `/` 及其它静态路径 | 内嵌前端；`/api/` 未匹配返回 404 JSON `not_found`；静态资源 `nosniff`，html/js/css/svg 为 `no-cache` |

`/api/overview` 快照形状（节选）：

```json
{
  "time": 1767013112000,
  "cpu": {"usagePct": 25.7, "cores": 4, "load1": 1.12, "load5": 1.11, "load15": 1.03},
  "mem": {"totalBytes": 2079055872, "usedBytes": 520183808, "availBytes": 1558872064, "usedPct": 25,
          "swapTotalBytes": 0, "swapUsedBytes": 0, "swapPct": 0},
  "disks": [{"mount": "/", "fsType": "overlay", "device": "overlayfs:/overlay", "totalBytes": 66060288,
             "usedBytes": 33751040, "availBytes": 27086080, "usedPct": 55.6, "readOnly": false}],
  "net": {"rxBps": 20377.8, "txBps": 19863.6, "rxBytes": 126000000000, "txBytes": 162000000000,
          "ifaces": [{"name": "eth0", "rxBytes": 1, "txBytes": 1, "rxBps": 0, "txBps": 0}]},
  "temp": {"maxC": 60.9, "sensor": "cpu-thermal",
           "sensors": [{"name": "cpu-thermal", "source": "thermal", "tempC": 60.9}]},
  "topProcs": [{"pid": 8123, "name": "linuxbox-dashbo", "cpuPct": 2.0, "rssBytes": 11534336}],
  "processCount": 153,
  "uptimeS": 968700
}
```

历史点：`{"t": 毫秒时间戳, "cpu": 25.7, "mem": 25.0, "temp": 60.9, "rx": 20377.8, "tx": 19863.6}`；无温度传感器时 `temp` 为 0。

错误统一为 `{"ok":false,"error":"<code>","message":"<中文说明>"}`（如 `not_found`、`method_not_allowed`）。

## 配置项（`${RPKG_CONFIG_DIR}/main.json`）

| 字段 | 默认 | 区间 | 说明 |
|---|---|---|---|
| `refresh_interval_s` | 2 | 1–10 | 采样与前端自动轮询间隔（秒）；越界夹紧 |
| `history_points` | 60 | 20–180 | 内存趋势历史点数（每点一个采样间隔）；越界夹紧 |
| `temp_warn_c` | 75 | 50–110 | 温度告警阈值（°C）；≤ warn−10 为微热、≥ warn 为偏高 |
| `show_all_plugins` | false | 布尔 | 插件卡片是否显示全部宿主插件（false 仅 `linuxbox-*`） |

非正数保持默认；损坏 JSON 忽略并记日志「忽略无法解析的 …」。

## 构建

```bash
cd zte/linuxbox-dashboard
python build.py              # 默认 arm64 → dist/linuxbox-dashboard-arm64.rpkg
python build.py --arch amd64 # 仅用于本地 / 容器联调
```

需要本机有 Go（≥ 1.23，`go.mod` 无第三方依赖）与 Python 3（标准库 `lzma`/`tarfile`）。产物为**未压缩 tar**（RPKG 约定 `.rpkg`），成员顺序：`manifest.json`、`ui-schema.json`、`assets/icon.svg`、`bin/linuxbox-dashboard.xz`（`xz --lzma2=dict=2MiB --check=crc32`）。当前产物：**1,945,600 B**（原始二进制 6,291,616 B → xz 1,934,672 B，30.8%，rpkg 1,945,600 B，sha256 `598c46177bee426a73eff56fa31ccbc174113ece741c4eb37d68e9f18c5a92c2`）。本模块源码为库包 `package dashboard`（入口 `Serve(ctx, getenv)`，配置读取支持注入 `getenv`），`cmd/linuxbox-dashboard` 为独立插件薄入口；统一插件 `zte/linuxbox` 直接链接该包复用同一份代码。

## 测试与验证

- **Go 单测**：`go test ./...` **20 项 PASS**（`/proc/stat`、`/proc/meminfo` 含老内核回退、`loadavg/uptime`、`/proc/net/dev`、`/proc/mounts` 转义与 ro、挂载点过滤、`/proc/<pid>/stat` 含括号 `comm`、温度换算与异常值、os-release/cpuinfo、配置默认/生效/夹紧/损坏回退、采集器历史容量/间隔节流/points 夹紧/JSON 空数组、health/meta/overview/refresh/405/404/静态与路径穿越）。
- **设备 E2E**：OpenWrt aarch64 测试机 **51/51 PASS**（真实 `/proc` + `/sys` + `statfs`：仅监听 `127.0.0.1:19150`、启动日志、health/meta 字段、真实 CPU/内存/磁盘/网络/温度/进程与 Top 10、2 秒间隔历史累积与均值间隔、`points` 截断、`POST /api/refresh` 即时采样且不挤密历史、405、12 并发、静态资源无内联脚本、路径穿越、VmRSS、`main.json` 生效（1 s / 20 点 / 88 °C / 全部插件）与夹紧（10 s / 20 点 / 110 °C）、损坏配置回退并记日志、SIGTERM 优雅退出且无残留进程 / 端口释放）。
- **UI 冒烟**：Playwright + msedge **85/85 PASS**（本地代理模拟 ZTEPlus 反代前缀、`Origin`/`Host` 重写、宿主 CSP 与宿主 `status`/`rpkg`/`context` 同源接口 mock，后端为测试机真实 arm64 插件；覆盖 6 张磁贴文本/胶囊/Canvas 绘制、双重趋势图与持续采样、16 项系统信息、挂载/传感器/进程行、插件过滤与排序/当前标记/内存/打开链接、宿主概览字段与 2 条告警、刷新按钮、overview 中断后的错误提示与自愈、深色主题与 Canvas 重绘、移动端 430×820 无横向溢出与两列磁贴、请求同源审计、宿主 401 独立模式降级、无控制台错误）。
- **实测资源**：测试机（ImmortalWrt 25.12、4 核、2 GB 内存、约 150 进程）上插件进程 VmRSS ≈ **9.1 MB**（9,336 kB，清单 `memory_mb: 16`）；全程只读 `/proc`、`/sys` 与配置，不写数据目录。
- **截图**：`ui-preview/zte-dash-light.png`、`zte-dash-dark.png`、`zte-dash-mobile.png`、`zte-dash-standalone.png`。

## 已知限制

- 仅 `arch: arm64`（与 LinuxBox 套件一致）；非 Linux 平台（`supported=false`）仅用于本地联调，指标为空。
- 依赖 `/proc` 与 `/sys`；部分厂商固件若挂载了 `hidepid` 或裁剪 `/sys/class/thermal`，对应字段会为空/显示「未检测到温度传感器」。
- CPU / 进程百分比为区间采样值（非精确瞬时值）；容器 / 网络命名空间嵌套场景下 `/proc/net/dev` 统计的是插件所在命名空间的接口。
- 插件卡片与宿主概览依赖宿主的 `/api/v1/rpkg`、`/api/v1/status`（需要宿主登录会话）；宿主接口字段变化时前端做容错降级。
- 历史趋势只保存在内存，插件重启或宿主重启后清空。
- 未在真实中兴原厂固件 + ZTEPlus 宿主内安装联调；未创建 tag / Release。
