# LinuxBox 一体化插件 — ZTEPlus RPKG（v1.3.1，单进程）

核心能力是**运行环境一键安装**（Python / Node.js / Go / Java / Rust 等，装到数据盘、多版本切换）与**独立 Linux 子系统**（Alpine / Ubuntu / Debian / Fedora 等，独立 IP、SSH、资源限制）；另提供概览、文件管理、终端、定时任务四个模块。六个模块收进**同一个 RPKG 插件包、同一个进程**：宿主菜单只装一个 **LinuxBox**，页面顶部有统一导航栏，点标签即可切换功能。

- **一个安装包**：`dist/linuxbox-arm64.rpkg` 只含一个入口 `bin/linuxbox.xz` 与一份清单 / schema / 图标（**5.83 MiB / 6.11 MB**，含运行环境内嵌的 glibc 兼容层与 musl 加载器、子系统内嵌的宿主修复 musl 加载器）。
- **已签名并上架社区市场**：Ed25519 签名（`signature.sig` + `manifest.publisher`）已在 `build.py` 中接通；独立发布仓库 [`HWYWL/zteplus-plugin-linuxbox`](https://github.com/HWYWL/zteplus-plugin-linuxbox) 已发布 `v1.3.1`，Topic `zteplus-plugin` + `zteplus-cat-tools`，可在 ZTEPlus「插件 → 社区插件市场」搜索到（§8.32）。
- **一个进程**：六个子模块以库包方式直接链接进 `bin/linuxbox`，运行时在同一进程内以各自的回环 HTTP 服务运行；主进程负责配置分发、回环端口分配、生命周期看护（panic/异常退出后自动重启）、同源反代（含 WebSocket）与健康聚合。不再内嵌子模块二进制、不再启动时解压、不再派生六个 Go 子进程。
- **一套界面**：主进程内嵌壳页（`web/`）——品牌 + 版本 + 六个分段式导航标签（概览 / 文件管理 / 终端 / 定时任务 / 运行环境 / 子系统），内容区用同源 iframe 承载各子模块原有完整界面；每个子模块**首次点开才加载**，切换时保留状态（终端会话不断、文件路径不丢、概览历史继续累积、运行环境页不重载）。
- **一份配置**：宿主仍只保存一份 `main.json`；主进程启动时把带前缀的字段拆到各子模块自己的配置目录，并按模块隔离环境变量（`RPKG_CONFIG_DIR / DATA_DIR / RUNTIME_DIR / USB_DATA_DIR`、`LBX_LISTEN` 等）。

> 状态（v1.3.1，单进程合并）：统一插件 `go test ./...` 15 项、六个模块单测全部 PASS（概览 27 项、运行环境 33 项、终端 29 项、子系统 31 项）；OpenWrt aarch64 测试机 E2E **91/91** 与 Playwright 壳页/导航 UI 冒烟 **92/92** 均已通过；已在真实中兴 ZTEPlus 宿主（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000）完成安装、启动、界面与核心功能联调（§8.20）、概览存储展示与 U 盘 ext4 格式化（§8.21），补充运行环境统一为底部「安装所选」、glibc 宿主 musl 加载器兼容层与终端自动加载运行环境（§8.22），再补充已打开终端会话的运行环境热更新（装完即用，无需退出重登，§8.23），为概览「存储空间」磁贴增加 U 盘等外置存储列表（§8.24）、将「格式化为 ext4」按钮改为红色危险样式（§8.25），并在运行环境新增静态 BusyBox（1.38.0 / 1.37.0 / 1.36.1 多版本可选，§8.26），再将运行环境「选择运行时」改为与子系统一致的卡片网格 + 下方详情面板（品牌 Logo、勾选卡片、版本胶囊按钮，§8.27），并在主进程加入 U 盘 ext4 自动挂载巡检（重启后自动把未挂载的 ext4 U 盘挂回 `/mnt/usbN_P`，§8.28）；最新为子系统页「宿主环境」新增**修复宿主环境**一键修复（自动下载 iproute2-minimal / busybox-static 等 Alpine 包到 `<状态目录>/hostfix` 并前置 PATH、挂载 cgroup2，无需重启），同时资源限制支持 cgroup v1 回退、`lan_if` 自动适配真机 `br0`（§8.29）；修复宿主 root 账户被改名（不存在 `root` 行）时留空密码同步失败的问题：改为按 `/etc/passwd` UID 0 账户取哈希，同步失败时日志明确提示（§8.30）；统一页面与日志文案为「不设置则使用路由器管理员密码」（§8.31）；接入 RPKG Ed25519 签名流程并发布独立社区市场仓库 `HWYWL/zteplus-plugin-linuxbox` v1.3.1（§8.32）；概览温度支持回退读取原厂 `/proc/tempsensor`（§8.35）；版本号定为 **v1.3.1**、`revision: 3`（§8.36）。

## 目录结构

```
zte/linuxbox/
├── manifest.json           # id=linuxbox，name=LinuxBox，version=1.3.1，memory_mb=128，entry=bin/linuxbox
├── ui-schema.json          # 宿主配置表单：概览 / 文件管理 / 终端 / 定时任务 / 运行环境 / 子系统六组（字段带前缀）
├── assets/icon.svg         # 统一品牌图标（蓝底终端提示符）
├── go.mod / go.sum         # 六个子模块以本地 replace 引用（../linuxbox-*），仅 filemgr 的 7z/RAR 依赖为间接依赖
├── main.go                 # 入口：加载配置 → Prepare（配置分发/端口）→ Run 看护子模块 + U 盘自动挂载巡检 → 优雅退出
├── usbmount.go             # U 盘 ext4 自动挂载巡检：识别 USB ext4 分区、按原厂命名挂载、清理拔出残留
├── usbmount_test.go        # 自动挂载单测（挂载表解析/超级块判定/挂载点规划/拔出清理/失败退避）
├── config.go               # RPKG_* 环境变量、默认端口 19100、子目录辅助
├── supervisor.go           # 模块定义与进程内入口表、配置拆分映射、环境隔离、看护/重启、反代与 Host/Origin 重写
├── server.go               # 壳页静态资源、/api/health、/api/meta、前缀路由与错误响应
├── server_test.go          # 单测（壳页/路由/反代重写/配置拆分/环境隔离/看护重启/六模块元数据等）
├── web/                    # 壳页：index.html / style.css / app.js（无内联脚本，适配宿主 CSP）
├── build.py                # 交叉编译单进程主程序（链接六个子模块）→ xz → .rpkg（含 Ed25519 签名与密钥生成）
└── rpkg_sign.py            # 纯标准库 Ed25519 与 RPKG 密钥/公钥文件读写（rpkg-v1-seed / rpkg-v1-public）
```

六个子模块源码仍是仓库中既有目录（`zte/linuxbox-dashboard`、`linuxbox-filemgr`、`jobs`、`terminal`、`runtime`、`subsys`），现已改为**库包**（`package dashboard/filemgr/terminal/jobs/runtimeenv/subsys`，入口 `Serve(ctx, getenv)`；`config.go` 增加 `loadConfigFrom(getenv)`），并在各自 `cmd/<模块 id>/main.go` 保留薄包装以便继续单独打 `.rpkg` 安装，独立插件形态与原有单测/E2E 均保留。运行环境与子系统模块的接口、安装流程与原版差异详见 `zte/linuxbox-runtime/README.md`、`zte/linuxbox-subsys/README.md`。

## 与 ZTEPlus 宿主的契约

- 清单：`kind: service`、`arch: arm64`、`entry: bin/linuxbox`、`entry_mode: xz_runtime`、`web_ui.auto_port: true`、`web_ui.title: LinuxBox`、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 128`、`requires.storage: usb_preferred`。
- 环境变量：读取 `RPKG_ADMIN_PORT / PKG_DIR / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / USB_DIR / USB_DATA_DIR / VERSION / HOST_VERSION / LAN_IP / HW_TIER / STORAGE_TIER`；本地调试可用 `LBX_LISTEN`（默认 `127.0.0.1:19100`）。
- 主题与嵌入：壳页与各子模块都加载宿主 `theme.css` 与 `bridge.js`；壳页跟随宿主亮/暗主题并传递给嵌套 iframe；子模块上报的内容高度由壳页经 `zteplus-rpkg-height` 换算成 iframe 高度，再由壳页把整体高度同步给宿主（终端等视口型子模块填满可用高度）。
- 子模块看到的宿主环境：`RPKG_VERSION` 统一为 **1.3.1**；`LAN_IP / HOST_VERSION / HW_TIER / STORAGE_TIER / PKG_DIR / USB_DIR` 原样透传；各子模块自身的 `version` 仍保留（文件管理 0.3.0，其余 0.1.0），便于排障。

## 配置分发（`${RPKG_CONFIG_DIR}/main.json`）

宿主表单字段全部带前缀，主进程在启动子模块前映射成各子模块原生的 `main.json`（写到 `${RPKG_CONFIG_DIR}/<key>/main.json`）。未填写的字段不写；根文件里已删除的字段对应的旧子配置会被清掉；根配置损坏时忽略并记日志（子模块按默认值启动）。

| 根字段（ui-schema） | 子模块目录 | 子模块字段 | 默认 | 说明 |
|---|---|---|---|---|
| `overview_refresh_interval_s` | `overview` | `refresh_interval_s` | 2 | 采样与自动刷新间隔（1–10 秒） |
| `overview_history_points` | `overview` | `history_points` | 60 | 趋势历史点数（20–180） |
| `overview_temp_warn_c` | `overview` | `temp_warn_c` | 75 | 温度告警阈值（50–110 °C） |
| `overview_show_all_plugins` | `overview` | `show_all_plugins` | false | 插件卡片是否显示宿主全部插件 |
| `fm_start_path` | `files` | `start_path` | `/` | 文件管理默认打开目录 |
| `fm_show_hidden` | `files` | `show_hidden` | true | 是否显示隐藏文件 |
| `fm_max_edit_kb` | `files` | `max_edit_kb` | 512 | 在线编辑上限（KiB，1–4096） |
| `fm_readonly` | `files` | `readonly` | false | 只读模式 |
| `term_enabled` | `terminal` | `enabled` | true | 允许新建终端会话 |
| `term_default_shell` | `terminal` | `default_shell` | 空 | 默认 Shell 绝对路径 |
| `term_max_sessions` | `terminal` | `max_sessions` | 3 | 最大并发会话（1–8） |
| `term_idle_timeout_s` | `terminal` | `idle_timeout_s` | 0 | 空闲断开秒数（0 或 5–86400） |
| `term_font_size` | `terminal` | `font_size` | 14 | 终端字号（12–20） |
| `term_scrollback` | `terminal` | `scrollback` | 2000 | 回滚行数（200–10000） |
| `jobs_enabled` | `jobs` | `enabled` | true | 启用自动调度 |
| `jobs_default_timeout_s` | `jobs` | `default_timeout_s` | 60 | 命令默认超时（5–600 秒） |
| `jobs_backup_dir` | `jobs` | `backup_dir` | 空 | 默认备份目录（留空 = USB 数据/jobs/backups） |
| `env_target_dir` | `env` | `target_dir` | 空 | 运行环境默认安装目录（留空 = 自动探测数据盘下的 `dev-env`） |
| `env_mirror` | `env` | `mirror` | 空 | 运行环境默认下载源根地址（界面内保存的自定义镜像优先） |
| `env_system_links` | `env` | `system_links` | true | 运行环境是否把命令接入系统（`/usr/bin` 软链 + `/etc/profile.d/runtime-installer.sh`） |
| `subsys_lan_if` | `subsys` | `lan_if` | `br-lan` | 子系统 veth 接入的局域网网桥 |
| `subsys_data_root` | `subsys` | `data_root` | 空 | 子系统数据根目录（留空 = 默认子系统 `/opt/linuxbox` 或按所选磁盘推导） |
| `subsys_mirror` | `subsys` | `mirror` | 空 | 子系统镜像自定义源根地址（优先尝试，失败回退内置候选） |
| `subsys_dhcp_timeout` | `subsys` | `dhcp_timeout` | 25 | 子系统 DHCP 获取地址超时秒数（钳 5–120） |
| `subsys_autostart` | `subsys` | `autostart` | true | 模块启动时是否自动拉起已启用开机自启项的子系统 |

各子模块的区间夹紧、无效值回退等逻辑沿用原实现（运行环境为字符串校验：`target_dir` 须为挂载点下至少两段的绝对路径，`mirror` 须为 `http(s)://` 且 ≤512 字符）。

## 目录与环境隔离

单进程模式下各模块共用一份进程环境，因此主进程为每个子模块构造**环境覆盖表**：模块调用 `Serve(ctx, getenv)` 时，`getenv` 先查覆盖表，未覆盖的键再回落到进程环境。覆盖表包含 `LBX_LISTEN=127.0.0.1:<随机端口>`、`RPKG_ADMIN_PORT`、`RPKG_PKG_DIR / USB_DIR / LAN_IP / VERSION / HOST_VERSION / HW_TIER / STORAGE_TIER`，以及按 `overview / files / terminal / jobs / env / subsys` 为 key 的独立子目录：

```
${RPKG_CONFIG_DIR}/<key>/main.json     # 由根 main.json 拆分生成
${RPKG_DATA_DIR}/<key>/                # 任务 jobs.json/runs.json 位于 jobs/；运行环境 settings.json/install.log/progress.json 位于 env/；子系统状态位于 subsys/
${RPKG_RUNTIME_DIR}/<key>/             # 各模块运行期目录（不再有解压出的子模块二进制）
${RPKG_USB_DATA_DIR}/<key>/            # USB 数据按模块分目录（文件管理 files/、任务 jobs/backups/…）
```

主进程监听 `RPKG_ADMIN_PORT`（回环），每个子模块的服务另占一个 `127.0.0.1` 随机空闲端口（向模块注入 `LBX_LISTEN`），不对外暴露。

## HTTP 路由（均位于宿主反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 壳/主进程健康：`{ok,id,name,version,pluginVersion,arch,uptimeS,ready,modules[...]}`；`ready` 表示六个子模块全部就绪 |
| GET | `/api/meta` | 版本、平台、pid、hostname、宿主环境变量与 `modules[]`（key/id/label/prefix/ready/pid/restarts/lastError）；单进程下 `pid` 与主进程一致，壳页用其显示版本号 |
| GET | `/`、`/style.css`、`/app.js` | 内嵌壳页静态资源（`no-cache`、`nosniff`、路径穿越防护） |
| * | `/overview/...` | 概览子模块（`linuxbox-dashboard`）：`/overview/`、`/overview/api/meta`、`/overview/api/overview`、`/overview/api/refresh` 等 |
| * | `/files/...` | 文件管理子模块（`linuxbox-filemgr`）：页面与 `/files/api/*` |
| * | `/terminal/...` | 终端子模块（`linuxbox-terminal`）：页面、`/terminal/api/*` 与 WebSocket `/terminal/api/ws` |
| * | `/jobs/...` | 定时任务子模块（`linuxbox-jobs`）：页面与 `/jobs/api/*` |
| * | `/env/...` | 运行环境子模块（`linuxbox-runtime`）：页面与 `/env/api/{health,meta,detect,status,log,install,stop,uninstall,version,mirror}` |
| * | `/subsys/...` | 子系统子模块（`linuxbox-subsys`）：页面与 `/subsys/api/*`（健康/元数据/镜像目录/磁盘/子系统列表与详情/安装任务/启停/网络/限制/自启项/密码/主机名/备份恢复/日志，完整清单见 `zte/linuxbox-subsys/README.md`） |
| GET | `/overview`、`/files` 等无斜杠路径 | 301 到相对地址 `xxx/`（手写 `Location`，兼容宿主反代前缀） |

反代要点：

- 剥离模块前缀后转发到本进程内 `127.0.0.1:<子端口>` 的模块服务；`FlushInterval: -1`，原生透传 WebSocket 升级（终端）；
- 与宿主行为一致地重写 `Host`、`Origin`、`Referer` 到子模块自身地址，子模块的同源校验（终端 WS）与下载链接无需改动；
- 子模块尚未就绪时，网关最多等待 12 秒（启动阶段），超时返回 `503 {"error":"module_unavailable"}`；反代上游失败返回 `502` 同码；
- 每个子模块的 `Serve` 由看护协程调用：panic 会被 recover，异常退出或返回错误后按指数退避（0.5s→5s）自动重启并重新做健康检查（每 100ms 轮询，15 秒未就绪继续重启），`/api/meta` 的 `restarts` 可观察；
- 收到 `SIGTERM/SIGINT`：关闭监听 → 取消各模块 `Serve` 的 ctx → 各模块关闭 HTTP 服务并收尾（终端关闭会话、运行环境/子系统停止进行中的安装任务）→ 最多等待 8 秒 → 日志输出 `已停止`。

## 壳页前端

- 顶部品牌行：蓝色圆角终端图标 + `LinuxBox` + 版本徽标（取自 `/api/meta` 的 `pluginVersion`，如 `v1.3.1`）；右侧分段式导航（当前项为主色胶囊），样式沿用宿主 `theme.css` 变量。
- 六个标签：**概览 / 文件管理 / 终端 / 定时任务 / 运行环境 / 子系统**；点击或键盘 `←/→/Home/End` 切换，`#overview|#files|#terminal|#jobs|#env|#subsys` 哈希路由（刷新/直达保留标签，首次无哈希自动写入 `#overview`）。
- 内容区：同源 iframe 懒加载 + 缓存；切走的 iframe 仅隐藏，不销毁（终端会话保持、文件列表与输入状态保留、概览历史继续采样）；回切时主动派发 `resize` 让 Canvas 与 xterm 重新测量；内容高度监听子模块 `zteplus-rpkg-height` 消息动态调整；`zteplus-rpkg-toast` 透传宿主提示。
- 适配：无内联脚本/事件/样式（通过宿主 `default-src 'self'` CSP）；亮/暗主题由壳页 `data-theme` 自动传递到已加载的 iframe；≤720px 时导航换到第二行并在 `.lb-nav` 内部横向滚动（六个标签不压缩、页面本身无横向溢出），430px 宽度无横向溢出。

## 构建

```bash
cd zte/linuxbox
python build.py --keygen     # 首次生成发布者密钥（~/.zteplus-plugin-linuxbox/publisher.key，不入库）
python build.py              # 默认 arm64 → dist/linuxbox-arm64.rpkg（有私钥即签名）
python build.py --arch amd64 # 仅用于本地 / 容器联调
python build.py --no-sign    # 强制未签名构建
```

流程：`go.mod` 通过 `replace` 引用六个子模块目录 → `go build -trimpath` 交叉编译**一个**静态二进制（`CGO_ENABLED=0`，`-ldflags "-s -w -X main.buildVersion=1.3.1 -X <各模块导入路径>.buildVersion=<模块版本>"`）→ xz（`dict=2MiB, CRC32`）→ 未压缩 tar 打入 `manifest.json / signature.sig / ui-schema.json / assets/icon.svg / bin/linuxbox.xz`；签名时把公钥摘要注入 staging `manifest.json` 的 `publisher` 字段，对 `rpkg-v1\n` + manifest 原始字节做 Ed25519 签名（消息来自 RPKG v1 约定），同时输出 `dist/linuxbox.pub` 与 `dist/SHA256SUMS.txt`。

当前产物（2026-12-31，v1.3.1 单进程，含子系统 11 个发行版 Logo、1G 存储下限校验、运行环境目标磁盘可执行性预检、概览存储挂载全量展示与 U 盘 ext4 格式化、运行环境底部统一安装按钮与 musl 加载器兼容层、终端自动加载运行环境与热更新、概览 U 盘外置存储条目、红色格式化按钮、运行环境 BusyBox 多版本静态工具、运行环境卡片网格 + 详情面板与 11 个运行时品牌图标、主进程 U 盘 ext4 自动挂载巡检、子系统宿主环境一键修复与 cgroup v1 回退；仅交付 arm64 统一包）：

| 项 | 大小 |
|---|---|
| 单进程原始二进制（六个模块 + 壳页 + 运行环境内嵌 glibc/LuaJIT/musl 加载器 + 子系统发行版 Logo、宿主修复 musl 加载器 + 运行环境组件图标） | 14,221,472 B |
| xz 压缩后 | 6,099,452 B（42.9%） |
| `linuxbox-arm64.rpkg` | **6,113,280 B（5.83 MiB）**，sha256 `eb2910daa5669c069b9d068174bc0163283fa57324c1aced53696359d74d368a`（已签名，含 `signature.sig` 64 B） |
| `linuxbox.pub` | 80 B，`rpkg-v1-public 457b0889dce23ceae12996a252a12e3891e554d592008e4988794e94ced82444`；`publisher` = `50adf41f02f41c00aaa013971cb99189eaf1594f23bb0cfca85c7fc0be1c5a77` |

> 体积变化：v1.2.0 及包体优化后为 21,073,920 B；单进程合并省去了六份重复的 Go runtime / 标准库 / net/http（此前六模块原始合计 44.4 MB，现在合并后仅 12.5 MB），并去掉了 gzip 内嵌 + 启动解压层，包体降至 **4.77 MB（−77.4%）**，常驻内存从七进程合计约 86 MB 降至单进程约 **17.1 MB**（17,476 kB）。子系统随后补入 11 个发行版 Logo 资源（§8.18），rpkg 为 4,771,840 B（合并初版 4,761,600 B，+10,240 B）；再补入运行环境/子系统的 1G 存储空间下限校验（§8.19），体积不变、哈希随重建更新；再补入运行环境目标磁盘可执行性预检与环境文件回退（§8.20），原始二进制与 rpkg 大小不变，xz 变为 4,752,212 B，sha256 `908d9148…`；再补入概览存储挂载全量展示与 U 盘 ext4 格式化（§8.21），原始二进制 12,583,072 B、xz 4,765,440 B（37.9%）、rpkg 4,782,080 B，sha256 `4217ad5f…`；再补入运行环境底部统一「安装所选」、glibc 宿主 musl 加载器兼容层与终端自动加载环境（§8.22）：内嵌 Alpine musl 1.2.5 加载器（aarch64 gzip 414,829 B、x86_64 gzip 405,468 B），原始二进制 13,107,360 B、rpkg 5,242,880 B（5.00 MiB），sha256 `d4508e4e…`；再补入终端运行环境热更新（§8.23，轮询环境文件 + 空闲提示符自动注入），原始二进制 13,107,360 B、xz 5,230,516 B（39.9%）、rpkg 5,242,880 B（5.00 MiB），sha256 `05851f14…`；最新补入概览「存储空间」磁贴列出 U 盘等外置存储（§8.24），原始二进制 13,172,896 B、xz 5,231,876 B（39.7%）、rpkg 5,253,120 B（5.01 MiB），sha256 `a2245dcc…`；再补入将「格式化为 ext4」按钮改为红色危险样式（§8.25），原始二进制 13,172,896 B、xz 5,232,040 B（39.7%）、rpkg 5,253,120 B（5.01 MiB），sha256 `329fb7d3…`；再补入运行环境静态 BusyBox 多版本（§8.26，按需下载 Alpine 官方 `busybox-static`，不内嵌二进制，仅 +约 10 KB 代码），原始二进制 13,238,432 B、xz 5,245,496 B（39.6%）、rpkg 5,263,360 B（5.02 MiB），sha256 `6605b6ab…`；最新补入运行环境子系统式卡片网格 + 详情面板（§8.27，11 个 SVG 品牌图标 + 卡片/详情样式脚本），原始二进制 13,238,432 B、xz 5,253,088 B（39.7%）、rpkg **5,273,600 B（5.03 MiB）**，sha256 `319b398f…`；最新补入主进程 U 盘 ext4 自动挂载巡检（§8.28，`usbmount.go` 约 7.6 KB 代码，不占资源文件），原始二进制 13,238,432 B、xz 5,260,676 B（39.7%）、rpkg **5,273,600 B（5.03 MiB，对齐后不变）**，sha256 `f3df72b3…`；最新补入子系统宿主环境一键修复与 cgroup v1 回退（§8.29：`hostfix.go`/`hostfix_test.go` + 内嵌 aarch64/x86_64 musl 加载器 gzip，原始二进制 +917,504 B 至 14,155,936 B）、xz 6,098,200 B（43.1%）、rpkg **6,113,280 B（5.83 MiB）**，sha256 `b4186496…`；最新补入宿主 root 密码按 UID 0 账户同步（§8.30）：原始二进制 14,221,472 B、xz 6,098,528 B（42.9%）、rpkg **6,113,280 B（5.83 MiB，对齐后不变）**，sha256 `d922465a…`；市场简介改为突出「运行环境一键安装 + Linux 子系统」并重签（§8.33）：xz 6,100,760 B（42.9%）、rpkg **6,113,280 B（5.83 MiB，对齐后不变）**，sha256 `7eb67dcb…`；再补入概览温度回退读取 `/proc/tempsensor`（§8.35，`revision` 递增为 2）：xz 6,100,760 B（42.9%）、rpkg **6,113,280 B（5.83 MiB，对齐后不变）**，sha256 `eb2910da…`；版本号调整为 v1.3.1（§8.36，`manifest.version` 1.3.1、`revision` 3，`revision` 严格递增），xz 6,099,452 B（42.9%）、rpkg **6,113,280 B（5.83 MiB，对齐后不变）**，sha256 `eb2910da…`。详见 `docs/ZTE-PLUGIN-FEASIBILITY.md` §8.17–§8.36。

## 测试与验证

> 注：以下设备 E2E（91/91）与 UI 冒烟（92/92）为 v1.3.0 轮次记录；v1.3.1 仅调整版本号（含壳页资源版本）与 `revision`，统一插件 `go test ./...` 15 项复跑 PASS。

- **Go 单测**：`go test ./...` **15 项 PASS**（壳页静态资源/无内联脚本/CSP 安全与六标签、壳 API 与 404/405、未就绪模块 503 与网关超时、反代剥离前缀/保留查询串/重写 Host·Origin·Referer/上游 502、相对 301、根配置 → 六模块配置映射与旧配置清理、仅布尔字段时的 `env/main.json`、损坏配置忽略、模块环境覆盖表与进程环境回落、六模块入口齐全与配置目录隔离、看护协程 panic/报错后自动重启恢复且子模块 PID 为主进程 PID、端口分配、六模块元数据与顺序；新增 U 盘自动挂载 6 项：`/proc/mounts` 解析与 `\040` 转义、ext4 超级块判定、sdX 盘序号与挂载点命名、挂载计划（已挂载跳过/挂载点被占顺延/多盘多分区）、拔出残留挂载识别与 `blockDiskOf`、失败退避状态机）；六个子模块自身单测（概览 27 项、文件管理 17 项、终端 29 项、定时任务 15 项、运行环境 33 项、子系统 31 项；Windows 跳过 Linux 专属用例）全部 PASS。
- **设备 E2E**：OpenWrt aarch64 测试机 **91/91 PASS**，约 15 秒（脚本 `Temp/lbx_suite_e2e.py`）：rpkg 成员与 manifest 契约（1.3.0）；单进程模型（启动日志 `mode=inproc`、`pidof linuxbox` 仅一个进程、六个子模块不再以独立进程运行、运行目录无解包的 `bin/`）；监听 `127.0.0.1:19100` 与 ≥7 个新增回环端口、退出后回落基线；health/meta 六模块顺序 `overview/files/terminal/jobs/env/subsys` 且全部 ready、PID 均为主进程 PID、`restarts=0`；壳页含 `lb-tab-env`、`lb-tab-subsys`、`>运行环境<`、`>子系统<`、`v1.3.0` 与六标签前端字节串；`/files`、`/env`、`/subsys` 相对 301 与 `/subsys?x=1` 带查询串 301；四个原子模块真实接口，以及 `/env/` 页面与 `/env/api/{meta,status,detect,log}`、`/subsys/` 页面（无内联）、`/subsys/app.js`（含 `{ key: 'subsys', label: '子系统' }` 且无 `innerHTML`）、`/subsys/style.css`、`/subsys/api/meta`（id `linuxbox-subsys`、pluginVersion 1.3.0、lanIf `br-lan`、dhcpTimeout 25、autostart true、stateDir 位于 `subsys/`、arch `aarch64`）、`/subsys/api/status`（各能力 true、默认子系统 `lbs-linuxbox` 未安装）、`/subsys/api/catalog`（11 个系统）、`/subsys/api/disks`（含 `/mnt/mmcblk0p6`）、`/subsys/api/list`、GET `/subsys/api/install` 405；终端 WebSocket 经反代升级并返回 `session` 首帧（外部 `Host`/`Origin` 被重写仍成功）；12 并发跨模块 200；根配置拆分出六份 `main.json` 并在各子模块生效（`subsys/main.json` 精确映射 `lan_if/data_root/mirror/dhcp_timeout/autostart`，`/subsys/api/meta` 与 `/subsys/api/status` 均反映 `lan_if=br-guest` 等改动）；重载配置后六模块就绪且共用新主进程 PID、日志逐模块记录「子模块 <key> 已就绪 pid=<主进程 PID>」；SIGTERM 后进程退出、日志含「已停止」、端口释放、无残留进程。
- **UI 冒烟**：Playwright + msedge **92/92 PASS**（脚本 `Temp/lbx_suite_ui_test.py`；本地代理模拟宿主反代前缀、宿主 CSP、宿主三接口 mock，并透传 WebSocket；后端为测试机上的单进程真实服务）：六标签顺序/图标/ARIA、版本号来自 meta（`v1.3.0`）、首屏 `#overview` 与 iframe 懒加载；壳页按子模块高度撑开；概览 6 磁贴、历史累积、宿主/档位精简值、插件卡片只显示统一 `LinuxBox`（当前标记 / 运行中 / `linuxbox · v1.3.0 · PID 8123` / 内存 / 打开链接 / 汇总 `1 个 · 1 运行 · 内存 56/128 MB`）；文件管理加载真实根目录（`tmp`/`etc`）、面包屑与版本；终端 WebSocket 会话、提示符渲染与命令回显（`LBX42`）；定时任务页空态与「新建任务」；运行环境页 10 个运行时行、空闲徽章、磁盘列表含 `/mnt/mmcblk0p6`、运行时行横排且行高 <150px、策略单选横排、底部状态栏（该轮为 §8.27 之前的列表版；卡片网格版由 §8.27 真机脚本 `Temp/zte_ui_runtime_layout.py` 验证）；子系统页 `/subsys/` iframe 加载真实页面（宿主环境 chips 全绿、默认子系统卡未安装、安装卡 11 个发行版网格（每张卡片含各自品牌 Logo 且全部加载成功）、Ubuntu 26.04.1 选中详情（头部含 Ubuntu Logo）、root 密码/覆盖重装、添加子系统入口，页面内 `.sb-sub`（子系统卡片）仅 1 个、无类名冲突，iframe 高度 500–4200px 无膨胀）；切走再回终端内容保留、回概览 Canvas 仍有绘制；暗色主题传递到概览/终端/运行环境/子系统 iframe 且 Canvas 重绘、子系统卡片背景正确；`#jobs` 直达、键盘 `→` 依次经运行环境到子系统并循环到概览、`End` 到子系统、`Home` 回概览；430×820 无横向溢出、六标签在 `.lb-nav` 内横向滚动且滚后可完整看到「子系统」、概览磁贴两列；全部请求同源审计、无 4xx/5xx、无控制台错误、无残留进程。
- **真实中兴宿主实测**（2026-12-30，星云 MAX / ZXSLC SR1010，2 核 ZX279133 / 512 MB RAM，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000，`/api/v1/mcp` 可用）：通过 ZTEPlus 管理接口预检（`inspect` 通过，仅提示未签名）→ 安装到内部存储（`/Plugin/zteplus/plugins/rpkg-v1/linuxbox`，占用 4,759,853 B）→ 启动成功，宿主显示 `running / healthy`，PID 单进程，六个模块全部 `ready`；插件页 `打开界面` 正常嵌入（壳页 + 六个 iframe，无控制台错误、无 4xx/5xx），概览（真实 `/proc`、ZTE 133 / 5.4.196 / 446 MB RAM；存储挂载展示 7 项（`/`、`/Plugin`、`/defcfg`、`/usercfg`、`/tmp`、`/mnt`、`/mnt/usb1_1`），`/mnt/usb1_1` 提供「格式化为 ext4」确认面板与接口安全校验，§8.21）、文件管理（根目录/SD 挂载/权限列，`/tmp` 上传 → 读取 → 删除通过）、终端（WebSocket 连接 BusyBox ash，输入 `echo lbx-term-ok` 回显成功）、定时任务（创建 → 立即运行 → 查看输出 `rc`/日志 → 删除；BusyBox 无 `tail` 等命令导致的 127 属宿主 busybox 差异）、运行环境（识别 `/mnt/usb1_1` exfat，可用 653 GB；因 `noexec,fmask=0111` 按 §8.20 预检拒绝并显示警告）、子系统（正确列出 `ip-full/veth/udhcpc/cgroup2` 缺失，无法创建）均按预期；宿主 MCP 暴露 `plugin_status_linuxbox` 并返回 `running / healthy / rss_bytes`；停止 → 启动后 `auto_port` 从 18101 切到 18735/19765，数据与配置保留、RSS 13.2–18.0 MB（宿主 32 MB 内存上限内），全程无崩溃、无 4xx/5xx。
- **真实中兴宿主补充实测（U 盘改 ext4 后，§8.22）**：运行环境页 10 行、行内「安装/重装」按钮全部移除（行按钮仅「卸载」），底部「安装所选」始终显示、未勾选时禁用、勾选后显示数量；卸载并通过 `POST /env/api/install {target:'/mnt/usb1_1/dev-env',comps:['python'],mode:'overwrite'}` 全新安装 Python 3.13.18（约 42 s，`__RTENV_DONE__ rc=0`），日志显示 musl 兼容层写入 1 个可执行文件（`/mnt/usb1_1/dev-env/m`）、`/etc/pip.conf` 回退 `<target>/python/pip.conf`、`env.sh` 落盘；统一插件「终端」新会话 `PATH` 首段为 `/mnt/usb1_1/dev-env/python/bin`，`python3 -V` → `Python 3.13.18`、`subprocess` 调 `sys.executable` → `42`、`import ssl,sqlite3,ctypes` 正常、`pip3 --version` → `pip 26.3`。 之后升级到 sha256 `05851f14…`：保持已打开的终端会话，改写 `env.sh` 或经 API 真实安装/卸载 LuaJIT 后约 1s 内会话自动注入 `. '/tmp/linuxbox-terminal/sess-<id>.env'`，同一会话立即看到新 PATH/变量（卸载后正确恢复/移除），全程无需退出重登；前台 `sleep` 期间推迟到回到提示符后生效（§8.23）。再升级到 sha256 `a2245dcc…`：概览顶部「存储空间」磁贴除闪存 `/Plugin` 外新增外置存储条目 `U 盘 · /mnt/usb1_1 · ext4 · 0.0% · 已用 440 MB / 共 916 GB · 可用 915 GB`，下方「存储挂载」仍 7 项，桌面与移动视口无溢出、无控制台错误（§8.24）。升级到 sha256 `f3df72b3…` 后经 `sync; reboot` 两次重启验证（§8.28）：重启后无需任何手工操作，约 80 s 设备恢复访问时 `sda1` 已由插件自动挂成 `/mnt/usb1_1`（`ext4 rw,noatime`），终端新会话 `PATH` 自动带 `/mnt/usb1_1/dev-env/python/bin`、`python3 -V` → `Python 3.13.18`，概览接口 7 个挂载含 `/mnt/usb1_1`（61.6 GB，已用 145 MB）。此前升级到 sha256 `6605b6ab…`：运行环境页 11 行，新增 BusyBox 行（安装前系统无 `head/od/env`；安装 1.38.0 约 1 s，日志 `SHA256 校验通过`、自检 310 个内置命令、生成 310 个 applet 软链；终端 `busybox` 指向新装 1.38.0，`head -c`、`od`、`dd`、`env` 均可用；下拉可切 1.37.0 / 1.36.1 并回切，已打开终端会话卸载/重装后热更新 PATH 自动生效，§8.26）。
- **真实中兴宿主补充实测（宿主环境一键修复，§8.29）**：升级到 sha256 `b4186496…` 后，子系统状态页确认 `root / ip-full / veth / udhcpc / xz / cgroup2` 全部 ✓、`hostfix.installed=true`、按钮显示「宿主环境已就绪」并禁用，下方提示「已安装宿主修复组件（…/subsys/hostfix）」；此前 `POST /subsys/api/hostfix` 实测约 2.9 s 完成，返回 `fixed:[ip-full,veth,udhcpc,cgroup2]`、`bytes:1840450`；修复后终端 `PATH` 自动前置 `…/subsys/hostfix/bin`，`ip -V` → `iproute2-7.3.0`、`ip netns add / exec`、`ip link add type veth` 全部可用，`udhcpc --help` → BusyBox v1.38.0，`/proc/mounts` 出现 `/sys/fs/cgroup/unified cgroup2`；模块重载（重新部署）后能力与修复状态自动恢复。资源限制回退 cgroup v1 实测：`POST /subsys/api/limits {sub:'linuxbox',mem_mb:256,cpu_pct:30}` 返回生效值 `mem_eff_mb=256 / cpu_eff_pct=30`，宿主 `/sys/fs/cgroup/memory/linuxbox/memory.limit_in_bytes=268435456`、`/sys/fs/cgroup/cpu/linuxbox/cpu.cfs_quota_us=30000`、`cpu.cfs_period_us=100000`，子系统 `udhcpc` 已迁入 v1 分组。另经 `POST /subsys/api/install` 安装 Alpine 3.22.8 并 `POST /subsys/api/start` 启动：`lan_if` 自动由 `br-lan` 适配为 `br0`，获取 IP `192.168.5.3/24`、网关 `192.168.5.1`（测试完成后已停止并清理该测试子系统的 cgroup 分组）。前端四态（就绪 / 缺失可点 / 修复中 46% 进度条 / 完成结果）与 390px 移动端布局经 Playwright 验证，无控制台错误。
- **真实中兴宿主补充实测（root 密码同步，§8.30）**：用户安装 Ubuntu 26.04.1（留空 root 密码）后无法 SSH 登录；排查发现宿主 `/etc/passwd` 中 UID 0 账户被改名为 `Z500_w9bZ`（无 `root` 行），旧逻辑只匹配 `root:` 导致同步失败（安装日志「未同步宿主 root 密码…」），子系统 root 保持 `*`（锁定）；修复后部署 sha256 `d922465a…`，并通过 `POST /subsys/api/passwd` 将现有子系统密码设为路由器密码 `18819478773`，paramiko 实测 `ssh root@192.168.5.3` 成功（`uid=0`、`Ubuntu 26.04.1 LTS`、内核 5.4.196），模块重载后子系统继续运行、密码保持。
- **实测资源**（测试机 ImmortalWrt 25.12，4 核，2 GB）：单进程 VmRSS ≈ **17.1 MB**（17,476 kB，内存上限 `memory_mb: 128`）；六个模块在同一进程内，启动后全部就绪通常在 1 秒内。
- **截图**：`ui-preview/suite-overview-light.png`、`suite-overview-dark.png`、`suite-files-light.png`、`suite-terminal-light.png`、`suite-jobs-light.png`、`suite-env-light.png`、`suite-env-dark.png`、`suite-subsys-light.png`、`suite-subsys-dark.png`、`suite-mobile.png`；真实宿主 `ui-preview/zte-host-overview.png`、`zte-host-format-confirm.png`、`zte-host-format-checked.png`、`zte-host-runtime-unified.png`、`zte-host-runtime-selected.png`、`zte-host-terminal-python.png`、`zte-host-mounts-red-format-btn.png`、`zte-host-runtime-busybox.png`、`zte-host-runtime-busybox-full.png`、`zte-host-subsys-hostfix-ready.png`、`zte-host-subsys-hostfix-missing.png`、`zte-host-subsys-hostfix-running.png`、`zte-host-subsys-hostfix-done.png`、`zte-host-subsys-hostfix-mobile.png`。

## 已知限制

- 单进程合并后六个模块共享一个 Go 运行时与堆：内存与包体显著下降，但若某个模块发生 `panic`，仅由看护协程 recover 后重启该模块（短暂 503）；若出现 Go runtime 级致命错误或进程被外部 `kill -9`，整个插件一起退出，由 ZTEPlus 宿主按清单 `restart: on_failure` 拉起。
- 模块重启会重新执行该模块的 `Serve`：终端会话被关闭、运行环境/子系统正在进行的安装任务被停止并写回状态、概览历史清空（与原多进程模式子进程重启时一致）；子系统的 netns/sshd 进程独立于模块存活，重启后会被重新识别。
- 模块内部派生外部命令（终端 Shell、任务命令、运行环境安装器、子系统 udhcpc）继承的是插件主进程的环境变量，其中 `RPKG_*` 为宿主注入值，模块专属目录通过命令行参数/模块配置显式传入，不依赖子进程环境。
- 子模块界面在壳页中以同源 iframe 承载，**各子模块自带的标题行保留**（因此顶部分段导航下方还能看到当前模块标题与自身工具栏）；子模块内部 `position: fixed` 的弹窗以 iframe 视口为边界。
- 运行环境的「系统接入」默认开启，会改写 `/usr/bin` 软链、`/etc/profile.d/runtime-installer.sh`、`/etc/pip.conf` 与 `/root/.cargo|.rustup`；可在配置里关掉 `env_system_links` 改为完全隔离在安装目录内。大体积组件（Rust 工具链约 400 MB、Java 约 100–300 MB）下载耗时取决于路由器外网速度，支持随时停止（`rc=130`，已完成组件保留可续装）。
- 概览子模块的「LinuxBox 套件」卡片在统一插件下只显示宿主清单中的 `linuxbox` 一行（标记「当前」并给打开链接）；旧的 `linuxbox-*` 独立插件若仍安装也会一并列出。
- 每个子模块的版本号仍是自己的（文件管理 0.3.0、运行环境 0.1.0、子系统 0.1.0 等），壳页/宿主清单统一显示 1.3.1。
- 历史趋势、任务调度状态等仍遵循各子模块原有限制（概览历史仅内存、重启清空）。
- 已在真实中兴宿主（星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000）完成安装、启动、宿主反代页面、六个标签、文件上传/读取/删除、任务创建/运行/删除、终端命令回显与运行环境 Python 安装/调用（U 盘 ext4 后 `python3`、`subprocess`、`pip3` 可用）、MCP `plugin_status_linuxbox` 与停止再启动联调；单进程 RSS 约 13–18 MB（宿主 32 MB 内存上限内）。原厂只读根文件系统导致 `/usr/bin` 软链与 `/etc/profile.d` 系统环境文件不可写：运行环境跳过软链（只告警一次）、环境写 `<target>/env.sh`、pip 配置回退 `<target>/python/pip.conf`，本插件「终端」自动加载这些环境；全局 SSH 会话需手动 `. /mnt/usb1_1/dev-env/env.sh`。子系统原厂固件初始缺 `ip-full` 与 `udhcpc`（`veth` 内核内置可探测、`cgroup2` 可挂载但仅剩 `pids` 控制器，缺 `memory/cpu`），现可在子系统页点击「修复宿主环境」一键安装（从 Alpine 仓库下载 iproute2-minimal / busybox-static 到 `<状态目录>/hostfix`，不改只读根目录、无需重启，§8.29），资源限制自动回退 cgroup v1；`lan_if` 缺省 `br-lan` 在宿主不存在时自动改用 `RPKG_LAN_BRIDGE`/按 `RPKG_LAN_IP` 反查（真机为 `br0`）。概览的 U 盘 ext4 格式化仅支持 `/mnt` 下 USB 接入的可移除分区（需宿主有 `mkfs.ext4`）；用户已通过该功能将 U 盘格式化为 ext4，实现未再对实盘重复执行。原厂固件的开机/热插拔自动挂载只走 exFAT/VFAT，U 盘为 ext4 时重启后原厂会尝试挂载失败并放弃（`/mnt` 为空）；本插件主进程的自动挂载巡检（§8.28）会在重启或插入后 5 秒内把 USB 上的未挂载 ext4 分区挂到 `/mnt/usbN_P`，拔出时清理残留挂载；不运行本插件时需手动 `mkdir -p /mnt/usb1_1 && mount -t ext4 -o rw,noatime /dev/sda1 /mnt/usb1_1`。主仓库未创建 tag / Release；插件独立发布仓库 `HWYWL/zteplus-plugin-linuxbox` 已发布 `v1.3.1`（已签名包 + 公钥，§8.32）。
