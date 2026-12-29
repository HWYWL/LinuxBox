# LinuxBox 一体化插件 — ZTEPlus RPKG（v1.1.0）

把五个功能模块（概览 / 文件管理 / 终端 / 定时任务 / 运行环境）收进**同一个 RPKG 插件包**：宿主菜单只装一个 **LinuxBox**，页面顶部有统一导航栏，点标签即可切换功能（与旧版 LinuxBox 的上方导航体验一致）。

- **一个安装包**：`dist/linuxbox-arm64.rpkg` 只含一个入口 `bin/linuxbox.xz` 与一份清单 / schema / 图标。
- **一个主进程**：`bin/linuxbox` 启动后把内嵌的五个子模块程序流式解压到运行目录，以独立子进程在回环随机端口运行，主进程负责守护、重启、配置分发与同源反代（含 WebSocket）。
- **一套界面**：主进程内嵌壳页（`web/`）——品牌 + 版本 + 五个分段式导航标签（概览 / 文件管理 / 终端 / 定时任务 / 运行环境），内容区用同源 iframe 承载各子模块原有完整界面；每个子模块**首次点开才加载**，切换时保留状态（终端会话不断、文件路径不丢、概览历史继续累积、运行环境页不重载）。
- **一份配置**：宿主仍只保存一份 `main.json`；主进程启动时把带前缀的字段拆到各子模块自己的配置目录，子模块无需改动。

> 状态：单测（9 项）、OpenWrt aarch64 测试机 E2E（73/73）与 Playwright 壳页/导航 UI 冒烟（78/78）均已通过；**尚未在真实中兴原厂固件的 ZTEPlus 宿主里安装验证**（本机无真机）。

## 目录结构

```
zte/linuxbox/
├── manifest.json           # id=linuxbox，name=LinuxBox，version=1.1.0，memory_mb=128，entry=bin/linuxbox
├── ui-schema.json          # 宿主配置表单：概览 / 文件管理 / 终端 / 定时任务 / 运行环境五组（字段带前缀）
├── assets/icon.svg         # 统一品牌图标（蓝底终端提示符）
├── main.go                 # 入口：加载配置 → Prepare（解包/配置分发/端口）→ Run 守护子模块 → 优雅退出
├── config.go               # RPKG_* 环境变量、默认端口 19100、子目录辅助
├── supervisor.go           # 内嵌子模块解压、配置拆分映射、子进程守护/重启、反代与 Host/Origin 重写
├── server.go               # 壳页静态资源、/api/health、/api/meta、前缀路由与错误响应
├── proc_unix.go / proc_windows.go  # 进程组、SIGTERM 优雅退出（Windows 开发占位）
├── server_test.go          # 9 项单测（壳页/路由/反代重写/配置拆分/环境变量等）
├── web/                    # 壳页：index.html / style.css / app.js（无内联脚本，适配宿主 CSP）
├── embed/                  # 构建产物：五个子模块 *.bin.gz（由 build.py 生成，已 gitignore）
└── build.py                # 编译五个子模块 → gzip 内嵌 → 编译主进程 → xz → .rpkg
```

五个子模块源码仍是仓库中既有目录（`zte/linuxbox-dashboard`、`linuxbox-filemgr`、`jobs`、`terminal`、`runtime`），构建时被编译并内嵌，**独立插件形态保留**，可继续单独打包安装；日常部署统一用本插件即可。运行环境模块的接口、安装流程与原版差异详见 `zte/linuxbox-runtime/README.md`。

## 与 ZTEPlus 宿主的契约

- 清单：`kind: service`、`arch: arm64`、`entry: bin/linuxbox`、`entry_mode: xz_runtime`、`web_ui.auto_port: true`、`web_ui.title: LinuxBox`、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 128`、`requires.storage: usb_preferred`。
- 环境变量：读取 `RPKG_ADMIN_PORT / PKG_DIR / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / USB_DIR / USB_DATA_DIR / VERSION / HOST_VERSION / LAN_IP / HW_TIER / STORAGE_TIER`；本地调试可用 `LBX_LISTEN`（默认 `127.0.0.1:19100`）与 `LBX_SUITE_BIN_DIR`（跳过内嵌解包，直接使用目录下的五个子模块二进制）。
- 主题与嵌入：壳页与各子模块都加载宿主 `theme.css` 与 `bridge.js`；壳页跟随宿主亮/暗主题并传递给嵌套 iframe；子模块上报的内容高度由壳页经 `zteplus-rpkg-height` 换算成 iframe 高度，再由壳页把整体高度同步给宿主（终端等视口型子模块填满可用高度）。
- 子模块看到的宿主环境：`RPKG_VERSION` 统一为 **1.1.0**；`LAN_IP / HOST_VERSION / HW_TIER / STORAGE_TIER / PKG_DIR / USB_DIR` 原样透传；各子模块自身的 `version` 仍保留（文件管理 0.3.0，其余 0.1.0），便于排障。

## 配置分发（`${RPKG_CONFIG_DIR}/main.json`）

宿主表单字段全部带前缀，主进程在启动守护子模块前映射成各子模块原生的 `main.json`（写到 `${RPKG_CONFIG_DIR}/<key>/main.json`）。未填写的字段不写；根文件里已删除的字段对应的旧子配置会被清掉；根配置损坏时忽略并记日志（子模块按默认值启动）。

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

各子模块的区间夹紧、无效值回退等逻辑沿用原实现（运行环境为字符串校验：`target_dir` 须为挂载点下至少两段的绝对路径，`mirror` 须为 `http(s)://` 且 ≤512 字符）。

## 目录隔离

主进程为每个子模块设置独立的 `RPKG_CONFIG_DIR / RPKG_DATA_DIR / RPKG_RUNTIME_DIR / RPKG_USB_DATA_DIR` 子目录（以 `overview / files / terminal / jobs / env` 为 key）：

```
${RPKG_CONFIG_DIR}/<key>/main.json     # 由根 main.json 拆分生成
${RPKG_DATA_DIR}/<key>/                # 任务 jobs.json/runs.json 位于 jobs/；运行环境 settings.json/install.log/progress.json 位于 env/
${RPKG_RUNTIME_DIR}/bin/<模块名>       # 主进程解压出的五个子模块二进制
${RPKG_USB_DATA_DIR}/<key>/            # USB 数据按模块分目录（文件管理 files/、任务 jobs/backups/…）
```

主进程监听 `RPKG_ADMIN_PORT`（回环），每个子模块另取一个 `127.0.0.1` 随机空闲端口（`LBX_LISTEN` + `RPKG_ADMIN_PORT` 注入），不对外暴露。

## HTTP 路由（均位于宿主反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 壳/主进程健康：`{ok,id,name,version,pluginVersion,arch,uptimeS,ready,modules[...]}`；`ready` 表示五个子模块全部就绪 |
| GET | `/api/meta` | 版本、平台、pid、hostname、宿主环境变量与 `modules[]`（key/id/label/prefix/ready/pid/restarts/lastError）；壳页用其显示版本号 |
| GET | `/`、`/style.css`、`/app.js` | 内嵌壳页静态资源（`no-cache`、`nosniff`、路径穿越防护） |
| * | `/overview/...` | 概览子模块（`linuxbox-dashboard`）：`/overview/`、`/overview/api/meta`、`/overview/api/overview`、`/overview/api/refresh` 等 |
| * | `/files/...` | 文件管理子模块（`linuxbox-filemgr`）：页面与 `/files/api/*` |
| * | `/terminal/...` | 终端子模块（`linuxbox-terminal`）：页面、`/terminal/api/*` 与 WebSocket `/terminal/api/ws` |
| * | `/jobs/...` | 定时任务子模块（`linuxbox-jobs`）：页面与 `/jobs/api/*` |
| * | `/env/...` | 运行环境子模块（`linuxbox-runtime`）：页面与 `/env/api/{health,meta,detect,status,log,install,stop,uninstall,version,mirror}` |
| GET | `/overview`、`/files` 等无斜杠路径 | 301 到相对地址 `xxx/`（手写 `Location`，兼容宿主反代前缀） |

反代要点：

- 剥离模块前缀后转发到 `127.0.0.1:<子端口>`；`FlushInterval: -1`，原生透传 WebSocket 升级（终端）；
- 与宿主行为一致地重写 `Host`、`Origin`、`Referer` 到子模块自身地址，子模块的同源校验（终端 WS）与下载链接无需改动；
- 子模块尚未就绪时，网关最多等待 12 秒（启动阶段），超时返回 `503 {"error":"module_unavailable"}`；反代上游失败返回 `502` 同码；
- 子模块异常退出（如 `kill -9`）由主进程自动重启（指数退避 0.5s→5s，健康检查每 100ms 轮询，15 秒未就绪也会重启）；`/api/meta` 的 `restarts` 可观察；
- 收到 `SIGTERM/SIGINT`：关闭监听 → 向子模块发 `SIGTERM` → 最多等 4 秒 → 超时对子进程组 `SIGKILL`，日志输出 `已停止`。

## 壳页前端

- 顶部品牌行：蓝色圆角终端图标 + `LinuxBox` + 版本徽标（取自 `/api/meta` 的 `pluginVersion`，如 `v1.1.0`）；右侧分段式导航（当前项为主色胶囊），样式沿用宿主 `theme.css` 变量。
- 五个标签：**概览 / 文件管理 / 终端 / 定时任务 / 运行环境**；点击或键盘 `←/→/Home/End` 切换，`#overview|#files|#terminal|#jobs|#env` 哈希路由（刷新/直达保留标签，首次无哈希自动写入 `#overview`）。
- 内容区：同源 iframe 懒加载 + 缓存；切走的 iframe 仅隐藏，不销毁（终端会话保持、文件列表与输入状态保留、概览历史继续采样）；回切时主动派发 `resize` 让 Canvas 与 xterm 重新测量；内容高度监听子模块 `zteplus-rpkg-height` 消息动态调整；`zteplus-rpkg-toast` 透传宿主提示。
- 适配：无内联脚本/事件/样式（通过宿主 `default-src 'self'` CSP）；亮/暗主题由壳页 `data-theme` 自动传递到已加载的 iframe；≤720px 时导航换到第二行并在 `.lb-nav` 内部横向滚动（五个标签不压缩、页面本身无横向溢出），430px 宽度无横向溢出。

## 构建

```bash
cd zte/linuxbox
python build.py              # 默认 arm64 → dist/linuxbox-arm64.rpkg
python build.py --arch amd64 # 仅用于本地 / 容器联调
```

流程：依次在 `../linuxbox-{dashboard,filemgr,terminal,jobs,runtime}` 编译五个静态二进制（`CGO_ENABLED=0`、`-trimpath -s -w`）→ gzip 写入 `embed/<id>.bin.gz` → 编译主进程内嵌（`go:embed embed/*` 与 `web`）→ xz（`dict=2MiB, CRC32`）→ 未压缩 tar 打入 `manifest.json / ui-schema.json / assets/icon.svg / bin/linuxbox.xz`。

当前产物（2026-12-30）：

| 项 | 大小 |
|---|---|
| 子模块原始二进制 | dashboard 6,291,616 B / filemgr 8,192,160 B / terminal 6,684,832 B / jobs 6,684,832 B / runtime 10,879,136 B |
| 内嵌 gzip 后 | 2,566,638 / 3,345,423 / 2,682,118 / 2,711,259 / 6,441,521 B |
| 主进程原始二进制（含内嵌与壳页） | 24,641,696 B |
| 主进程 xz 后 | 19,853,116 B（80.6%） |
| `linuxbox-arm64.rpkg` | **19,865,600 B**，sha256 `951bd54746b0d5850c9490243c963fa0c4282b00988e63f32007be376bc4a18e` |

> 子模块用 gzip 内嵌（而不是原样内嵌）是为控制主进程常驻内存：启动时流式解压到运行目录，解压后 `runtime.GC()` 回收；外层 xz 对已压缩数据增益有限，包体比五个独立 rpkg 之和（约 13.6 MB）大，但只占一次安装、一个菜单项。运行环境模块中含内嵌的 LuaJIT 与 Deno glibc 兼容层（约 4 MB 原始、gzip 后仍明显），是本次包体增长的主要来源。

## 测试与验证

- **Go 单测**：`go test ./...` **9 项 PASS**（壳页静态资源/无内联脚本/CSP 安全与 `lb-tab-env`、壳 API 与 404/405、未就绪模块 503 与网关超时、反代剥离前缀/保留查询串/重写 Host·Origin·Referer/上游 502、相对 301、根配置 → 五模块配置映射与旧配置清理、仅布尔字段时的 `env/main.json`、损坏配置忽略、环境变量合并与子模块端口/目录注入、行日志、端口分配）。
- **设备 E2E**：OpenWrt aarch64 测试机 **73/73 PASS**（脚本 `Temp/lbx_suite_e2e.py`）：rpkg 成员与 manifest 契约（1.1.0）；主进程 + 五个子模块进程（`linuxbox-runtime` 在列）与运行目录解包；监听 `127.0.0.1:19100` 与 ≥6 个新增回环端口、退出后回落基线；health/meta 五模块顺序 `overview/files/terminal/jobs/env` 且全部 ready、`restarts=0`；壳页含 `lb-tab-env`、`>运行环境<`、`v1.1.0` 与五标签前端字节串；`/files` 相对 301、`/env` 相对 301；四个原子模块真实接口，及 `/env/` 页面（`rt-root`/`rt-rows`、无内联）、`/env/app.js`（`api('api/status')`、`__RTENV_DONE__`）、`/env/style.css`、`/env/api/meta`（id `linuxbox-runtime`、pluginVersion 1.1.0、arch `aarch64`、systemLinks true、targetDir 空、stateDir 位于 `env/`）、`/env/api/status`（10 组件、links enabled、`env_sh` 以 `/dev-env/env.sh` 结尾）、`/env/api/detect`（含 `/mnt/mmcblk0p6`）、`/env/api/log`；终端 WebSocket 经反代升级并返回 `session` 首帧（外部 `Host`/`Origin` 被重写为 `router.example:8080` 仍成功）；12 并发跨模块 200；根配置拆分出五份 `main.json` 并在各子模块生效（含 `env/main.json` 精确等于 `{"target_dir":"/mnt/mmcblk0p6/lbx-suite-env","mirror":"https://mirror.example/rt","system_links":false}`，`/env/api/meta`、`/env/api/status`、`/env/api/detect` 均反映目标目录/镜像/关闭系统接入，自定义 `env_target_dir` 并入候选并成为默认）；`kill -9` 概览子进程后主进程自动重启（PID 变化、`restarts≥1`、服务恢复、其他子模块不受影响）；SIGTERM 主进程退出、五个子模块全部退出、日志含「已停止」、端口释放。
- **UI 冒烟**：Playwright + msedge **78/78 PASS**（脚本 `Temp/lbx_suite_ui_test.py`；本地代理模拟宿主反代前缀、宿主 CSP、宿主三接口 mock，并透传 WebSocket；后端为测试机上的真实主进程与五个子模块）：五标签顺序/图标/ARIA、版本号来自 meta（`v1.1.0`）、首屏 `#overview` 与 iframe 懒加载；壳页按子模块高度撑开；概览 6 磁贴、历史累积到 8 点以上、宿主/档位精简值、插件卡片只显示统一 `LinuxBox`（当前标记 / 运行中 / `linuxbox · v1.1.0 · PID 8123` / 23.0 MB / 打开链接 / 汇总 `1 个 · 1 运行 · 内存 56/128 MB`）；点选文件管理加载真实根目录（`tmp`/`etc`、面包屑、插件版本 1.1.0）；点选终端自动建立 WebSocket 会话、提示符渲染、键入 `echo LBX$((40+2))` 回显 `LBX42`；定时任务页空态与「新建任务」；**新增点选「运行环境」**：`/env/` iframe 加载真实页面（10 个运行时行、`空闲` 徽章、磁盘列表含 `/mnt/mmcblk0p6`、运行时行横排且行高 <150px——防止宿主 `theme.css` 全局 `label{flex-direction:column}` 回归、策略单选横排、下载源输入框 36px、底部状态栏显示命令软链与 `runtime-installer.sh`、iframe 高度 700–2600px 无膨胀）；切走再回终端内容保留、回概览 Canvas 仍有绘制；暗色主题传递到概览/终端/运行环境 iframe 且 Canvas 重绘；`#jobs` 直达、键盘 `→` 依次到运行环境并循环到概览、`End` 到运行环境、`Home` 回概览；430×820 无横向溢出、五标签在 `.lb-nav` 内横向滚动且滚后可完整看到「运行环境」、概览磁贴两列；全部请求同源审计、无 4xx/5xx、无控制台错误。
- **实测资源**（测试机 ImmortalWrt 25.12，4 核，2 GB）：主进程 VmRSS ≈ **28.2 MB**（28,884 kB），概览 10.3 MB（10,504 kB）、文件管理 8.9 MB、终端 8.5 MB、任务 7.0 MB、运行环境 12.6 MB（12,916 kB），合计 ≈ **75.4 MB**（77,256 kB；清单 `memory_mb: 128`）。启动时流式解压五个子模块并逐个健康检查，通常数秒内就绪。
- **截图**：`ui-preview/suite-overview-light.png`、`suite-overview-dark.png`、`suite-files-light.png`、`suite-terminal-light.png`、`suite-jobs-light.png`、`suite-env-light.png`、`suite-env-dark.png`、`suite-mobile.png`。

## 已知限制

- 采用「主进程 + 五个子进程」而非单进程合并：好处是五个子模块的代码/测试/独立打包完全不动、故障隔离；代价是总内存约 75 MB（旧四个独立插件合计约 44 MB，多出主进程约 28 MB 与运行环境模块约 13 MB）。
- 子模块界面在壳页中以同源 iframe 承载，**各子模块自带的标题行保留**（因此顶部分段导航下方还能看到当前模块标题与自身工具栏）；子模块内部 `position: fixed` 的弹窗以 iframe 视口为边界。
- 运行环境的「系统接入」默认开启，会改写 `/usr/bin` 软链、`/etc/profile.d/runtime-installer.sh`、`/etc/pip.conf` 与 `/root/.cargo|.rustup`；可在配置里关掉 `env_system_links` 改为完全隔离在安装目录内。大体积组件（Rust 工具链约 400 MB、Java 约 100–300 MB）下载耗时取决于路由器外网速度，支持随时停止（`rc=130`，已完成组件保留可续装）。
- 概览子模块的「LinuxBox 套件」卡片在统一插件下只显示宿主清单中的 `linuxbox` 一行（标记「当前」并给打开链接）；旧的 `linuxbox-*` 独立插件若仍安装也会一并列出。
- 每个子模块的版本号仍是自己的（文件管理 0.3.0、运行环境 0.1.0 等），壳页/宿主清单统一显示 1.1.0。
- 子模块崩溃重启期间（约 0.5 秒起）该模块返回 503/502；终端会话与运行环境安装任务在子模块进程重启后会丢失（与原模块独立运行时一致）。
- 历史趋势、任务调度状态等仍遵循各子模块原有限制（概览历史仅内存、重启清空）。
- 未在真实中兴原厂固件的 ZTEPlus 宿主内安装联调；未创建 tag / Release。
