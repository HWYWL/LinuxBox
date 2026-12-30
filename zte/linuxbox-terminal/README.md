# linuxbox-terminal — LinuxBox Web 终端 ZTEPlus RPKG 插件（Go 版 v0.1.0）

LinuxBox「终端」按 ZTEPlus 插件生态重写的版本（分支 `zte`，`v0.1.0`）：
纯 Go 标准库零第三方依赖的后端（自实现 PTY 分配与 RFC 6455 WebSocket 服务端子集）+ 内嵌 xterm.js 前端，打成 RPKG v1 插件包，由 ZTEPlus 宿主负责安装、验签、守护与反代；**不依赖 LuCI / Python / ttyd / openssh / cgo**。

> 状态：后端、前端与打包已在本机 Go 单测 + OpenWrt aarch64 测试机 E2E（真实 `/dev/ptmx` PTY + 真实 WebSocket）+ Playwright UI 冒烟通过；已在真实中兴星云 MAX（ZTEPlus 2.4.0，只读根文件系统）的统一插件内验证终端与运行环境调用（`python3 -V` / `subprocess` / `pip3`）。

## 目录结构

```
zte/linuxbox-terminal/
├── manifest.json        # RPKG 清单（id=linuxbox-terminal，arch=arm64，entry_mode=xz_runtime，web_ui.auto_port，memory_mb=24）
├── ui-schema.json       # 宿主配置表单（enabled / default_shell / max_sessions / idle_timeout_s / font_size / scrollback）
├── assets/icon.svg      # 插件图标
├── run.go               # Serve(ctx, getenv)：服务入口（HTTP 服务 → ctx 取消时 CloseAll 会话 → Shutdown），独立插件与单进程共用
├── cmd/linuxbox-terminal/main.go  # 独立插件薄入口（package main：日志前缀、信号后调用 terminal.Serve）
├── config.go            # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json，Shell 候选表与可执行性校验，数值夹紧
├── hostinfo.go          # hostname / pid / uid 小包装
├── pty_linux.go         # 纯 Go PTY：/dev/ptmx ioctl(TIOCSPTLCK/TIOCGPTN/TIOCSWINSZ) + Setsid/Setctty + 会话进程清理
├── pty_other.go         # 非 Linux 桩实现（ptySupported=false，WS 返回 501）
├── proc_unix.go / proc_windows.go   # cmd.Wait 结果 → (退出码 128+signal, SIGxxx 名称)
├── ws.go                # 标准库 WebSocket 服务端：握手、掩码校验、分片重组、ping/pong、close、超限保护
├── session.go           # 会话模型与生命周期（PTY 读循环 / WS 读循环 / 心跳 / 空闲巡检 / 幂等 shutdown）
├── runtimeenv.go        # 运行环境变量加载：解析 export 行（引号/裸值、$VAR 展开、键名白名单）、合并到会话 env（PATH 追加去重）
├── runtimeenv_linux.go  # 运行时环境文件发现顺序：/etc/profile.d/runtime-installer.sh → 登记文件 → /proc/mounts 各挂载点 dev-env/env.sh → /mnt/*/dev-env/env.sh（去重）
├── runtimeenv_other.go  # 非 Linux 返回空列表
├── runtimeenv_test.go   # 环境加载单测
├── server.go            # HTTP 路由、同源校验、静态前端（go:embed web）、日志
├── server_test.go       # Go 单元 + 协议 + 会话集成测试（net.Pipe 驱动）
├── web/                 # 内嵌前端（go:embed）：index.html / app.js / style.css
│   └── vendor/          # xterm.js 5.5.0（UMD）、addon-fit 0.10.0、xterm.css、LICENSE-xterm.txt（MIT）
└── build.py             # 交叉编译 + xz(dict=2MiB, CRC32) + 打未压缩 USTAR tar 的 .rpkg
```

## 与 ZTEPlus 宿主的契约

- **清单**：`kind: service`、`arch: arm64`、`entry: bin/linuxbox-terminal`、`entry_mode: xz_runtime`、`restart: on_failure`、`web_ui.auto_port: true`（宿主注入 `RPKG_ADMIN_PORT`）、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 24`（无 `requires.storage`：会话不落盘）。
- **环境变量**：读取 `RPKG_ADMIN_PORT`（监听端口，默认 19140）、`RPKG_CONFIG_DIR`（`main.json` 所在目录）、`RPKG_PKG_DIR / RPKG_RUNTIME_DIR / RPKG_VERSION / RPKG_HOST_VERSION / RPKG_LAN_IP / RPKG_HW_TIER / RPKG_STORAGE_TIER`；本地调试可用 `LBX_LISTEN`（完整 `ip:port`）与 `LBX_IDLE_TIMEOUT_S`（覆盖 `idle_timeout_s`，仍会夹紧）。
- **仅监听回环**：固定绑定 `127.0.0.1:<port>`，不直接对外暴露；鉴权与 TLS 由宿主负责。
- **反代与 WebSocket**：ZTEPlus 的 `ServeUI` 用 `httputil.ReverseProxy`（`FlushInterval: -1`、写超时清零）转发 `/api/v1/rpkg-ui/linuxbox-terminal/*`，自身劫持并透传 Upgrade，因此 `/api/ws` 的 101 握手与双向字节流可正常通过；反代同时删除 Cookie / CSRF 头，并把 `Origin` 重写为后端自身地址（与 `Host` 一致）。
- **同源校验**：`/api/ws` 若带 `Origin` 则要求其主机与请求 `Host` 完全一致（scheme 仅 `http/https`），否则 403 `bad_origin`；无 `Origin` 的非浏览器客户端放行。
- **CSP 兼容**：宿主下发 `script-src 'self'`、`connect-src 'self'`、`style-src 'self' 'unsafe-inline'`；前端无任何内联脚本与内联事件，脚本/样式全部外部文件，接口与 WebSocket 均使用相对路径，可在反代前缀下工作，也可独立运行。
- **主题与嵌入**：复用宿主 `theme.css` 变量并跟随 `bridge.js` 写入的 `data-theme`（终端配色同步切换亮/暗），嵌入 iframe 时按父页面视口高度自适应。

## 内置能力（v0.1.0）

| 类别 | 内容 |
|---|---|
| 伪终端 | 纯 Go 直接操作 `/dev/ptmx`：`TIOCSPTLCK` 解锁、`TIOCGPTN` 取从端编号、打开 `/dev/pts/N`、`TIOCSWINSZ` 设置窗口；子进程以 `Setsid + Setctty(Ctty=0)` 成为新会话首进程并拿到控制终端，以 `<shell> -l` 启动登录 Shell（`/bin/bash` 会加载 profile，提示符/作业控制/Ctrl-C/SIGWINCH 均正常） |
| Shell 选择 | 候选表 `/bin/bash`、`/bin/sh`、`/usr/bin/bash`、`/bin/ash`、`/usr/bin/sh`、`/usr/bin/zsh`、`/bin/zsh`、`/usr/bin/dash`、`/bin/dash`、`/usr/bin/fish`，只保留「绝对路径 + 普通文件 + 可执行位」的项并按顺序去重；`default_shell` 配置不在候选表时追加；`?shell=` 支持绝对路径或 basename；默认取配置值，否则第一个可用 Shell |
| 会话环境 | 清除并重设 `TERM=xterm-256color`、`COLORTERM=truecolor`，注入 `LBX_TERM_SESSION=<会话 id>`、`LBX_TERM_PLUGIN=linuxbox-terminal`，保留原 `LANG`（缺失或为空时 `C.UTF-8`）；**自动加载运行环境写入的环境文件**（见下）；工作目录取 `$HOME`（不存在回退 `/root`、`/`） |
| 会话生命周期 | 每个会话 = 一条 WebSocket + 一个 PTY + 一个 Shell；首条文本消息为 `session{id,seq,shell,pid,cols,rows}`；`exit` 事件携带退出码与信号；关闭路径幂等（`closeOnce`）：发通知 → 关 master 挂断 PTY → 等进程退出（1.5s）→ `SIGKILL` 进程组 + 按 `/proc/<pid>/stat` 的 session 字段清理同会话后台作业 → 等 0.8s → 发 close 帧 → 注销会话 |
| 退出检测 | Shell 退出后不依赖 PTY EOF（后台作业可能仍持有从端使 master 读不到 EOF）：`cmd.Wait` 返回后等 300ms 让输出排空即主动发送 `exit` 并收尾，同时清理残留后台进程；快速路径（PTY 先 EOF）与慢路径共用 `exitOnce` 保证只发一次 `exit` |
| 窗口尺寸 | 握手查询参数 `cols/rows`（默认 100×30，夹紧列 2–500 / 行 1–200）；客户端可随时发 `resize` 控制消息，`ioctl(TIOCSWINSZ)` 生效（内核对前台进程组发 `SIGWINCH`，`stty size` 立即反映） |
| 并发与空闲 | `max_sessions` 1–8（默认 3）：超限握手前返回 429 `too_many`，名额在会话关闭后释放；`idle_timeout_s` 0（不断开）或 5–86400：后台巡检每秒检查，超过设定时间无键盘输入（二进制帧）则发 `closed{reason:"idle"}` 并以 close 4001 断开，期间只要有输入即重置计时 |
| 停用与停机 | `enabled: false` 时 `/api/health`、`/api/meta`、静态页仍可用（前端显示停用说明），`/api/ws` 返回 503 `disabled`；SIGINT/SIGTERM 时关闭全部会话（`closed{reason:"shutdown"}` + close 1001）并优雅退出 HTTP 服务 |
| 配置 | `ui-schema.json` → `${RPKG_CONFIG_DIR}/main.json`；数值越界夹紧、`enabled` 缺省 true、`default_shell` 不可执行时忽略并写日志、`main.json` 损坏时回退默认值并写日志，修改后重启插件生效 |

### 运行环境自动加载

插件「运行环境」把运行时装到数据盘后，会在下面位置写环境文件（`export PATH="<target>/python/bin:$PATH"`、`GOROOT`、`PIP_CONFIG_FILE` 等）：只读根文件系统下写 `<target>/env.sh`，可写时写 `/etc/profile.d/runtime-installer.sh`，并登记到 `/tmp/linuxbox-runtime.env`。终端新建会话时按以下顺序收集并合并进子进程环境：

1. `/etc/profile.d/runtime-installer.sh`（若存在）；
2. `/tmp/linuxbox-runtime.env` 登记的每个文件（每行一个绝对路径）；
3. 解析 `/proc/mounts` 得到的各挂载点下的 `dev-env/env.sh`；
4. `glob /mnt/*/dev-env/env.sh` 兜底（挂载信息不可用时）。

同一文件去重，顺序保留。解析只接受 `export KEY=VALUE`（`KEY` 符合 `[A-Za-z_][A-Za-z0-9_]*`），支持双引号、单引号与裸值，双引号/裸值展开 `$VAR` 与 `${VAR}`，单引号原样保留；`PATH` 采用「文件值在前、已有 PATH 在后」的追加方式且不重复，其余变量覆盖同名项。因此安装完成后新开终端即可直接使用 `python3`、`node`、`go` 等命令，无需手动 `source`；宿主 shell 已有同名 PATH 时不会丢失系统路径。

**运行中会话热更新（无需退出重登）**：已打开的终端会话不会停在旧环境——`Manager.RunEnvSync` 每 400ms 计算环境文件集合（路径 + 内容）的 SHA-256 指纹，发现安装/卸载导致的变化后：

1. 以会话创建时的基础环境为底，解析最新 `export` 覆盖项（`runtimeEnvTracker`），生成该会话的完整状态脚本 `/tmp/linuxbox-terminal/sess-<id>.env`（全部覆盖项 `export` + 之前覆盖过但现已移除的变量恢复为基础值或 `unset`，可重复 source）；
2. 在该会话 Shell **空闲于提示符**时自动向 PTY 注入一条 `. '<脚本>'` 命令。注入条件严格：最近一次用户输入早于最近一次输出（提示符之后没有正在输入的内容）、输入与输出均已静置 ≥250ms、且 `TIOCGPGRP` 读到的前台进程组就是 Shell 自身。前台有 `vim/top/sleep` 等子进程、或用户正在输入时都会推迟，等命令结束回到提示符后再注入（最迟约 0.4–0.7s 生效）；
3. `markApplied` 记录已生效覆盖项，同一环境文件重复轮询不会重复注入；会话关闭时删除脚本。

注入命令会像用户手敲一样回显在终端里（`. '/tmp/linuxbox-terminal/sess-xxxx.env'`），随后在新的提示符下 `python3` / `node` / `go` 等新装命令立即可用，当前目录、Shell 会话、后台作业与 xterm 回滚内容都保留。

### 配置项（`ui-schema.json`）

| 键 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `enabled` | bool | `true` | 关闭后拒绝新建会话（WS 503），已有会话不受影响 |
| `default_shell` | text | `""`（自动） | 留空自动优先 `/bin/bash`，其次候选表中第一个可用 Shell；填了不可执行路径会被忽略 |
| `max_sessions` | integer | `3` | 并发会话上限，夹紧到 1–8 |
| `idle_timeout_s` | integer | `0` | 无键盘输入自动断开秒数；0 = 不断开，非 0 时夹紧到 5–86400 |
| `font_size` | integer | `14` | 默认字号，夹紧到 12–20（浏览器端还可用 `A−/A+` 调整并记入 `localStorage`） |
| `scrollback` | integer | `2000` | xterm 回滚行数，夹紧到 200–10000 |

### HTTP API（均位于反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,version,pluginVersion,arch,uptimeS,enabled,activeSessions,maxSessions}`（宿主健康检查） |
| GET | `/api/meta` | `{ok,id,version,pluginVersion,goos,goarch,hostname,pid,uid,root,pty,enabled,shells,defaultShell,maxSessions,idleTimeoutS,fontSize,scrollback,sessions,uptimeS,hostVersion,hwTier,storageTier,lanIP}` |
| GET | `/api/sessions` | `{ok,enabled,maxSessions,idleTimeoutS,count,sessions[{id,seq,shell,pid,cols,rows,createdAt,lastActiveAt}]}`（按创建顺序） |
| DELETE | `/api/sessions/{id}` | 管理员终止会话：先发 `closed{reason:"killed"}` 再以 close 4002 断开 → `{ok,id}`；不存在 404 `not_found` |
| GET | `/api/ws?shell=&cols=&rows=` | WebSocket 终端通道（见下） |
| GET | `/` 及其余路径 | 内嵌前端静态资源（`/api/` 下未匹配路径返回 404 JSON） |

`/api/ws` 握手前校验顺序：停用（503 `disabled`）→ 同源（403 `bad_origin`）→ 平台（501 `unsupported`）→ Shell（400 `bad_shell` / 503 `no_shell`）→ 并发（429 `too_many`）→ 升级（非 GET 405 `bad_method`，缺 Upgrade/Key 或非 GET 400 `bad_request`，版本非 13 返回 426 `bad_version` 并带 `Sec-WebSocket-Version: 13`）。升级后启动失败发送 `{"type":"error","code","message"}` 并以 close 1013 结束。

### WebSocket 协议

- **二进制帧（双向）**：终端原始字节流（键盘输入、PTY 输出）。
- **文本帧（控制 JSON）**：
  - 服务端 → 客户端：`{"type":"session","id","seq","shell","pid","cols","rows"}`、`{"type":"exit","code","signal"}`、`{"type":"closed","reason","message"}`、`{"type":"error","code","message"}`、`{"type":"pong","t"}`。
  - 客户端 → 服务端：`{"type":"resize","cols","rows"}`（夹紧后生效）、`{"type":"ping","t"}`（回 `pong`）。未知/非法文本消息静默忽略。
- **子集与限制**：RFC 6455 服务端实现（握手 `Sec-WebSocket-Accept`、客户端帧必须掩码、自动回 ping/pong、close 帧带状态码、分片续帧重组、RSV 位必须为 0）；单条消息上限 **4 MiB**（超限 close 1009），协议错误 close 1002；服务端每 30 秒发 Ping，读超时 75 秒，写超时 10 秒；不做压缩扩展。
- **关闭码**：`1000` 正常（Shell 退出 `reason=exited` / 客户端主动关闭）、`1001` 插件正在停止（`shutdown`）、`4001` 空闲超时（`idle`）、`4002` 被管理员终止（`killed`）、`1013` 会话启动失败。

### 前端（内嵌 xterm.js）

- **xterm.js**：`@xterm/xterm@5.5.0`（UMD `xterm.js` + `xterm.css`）与 `@xterm/addon-fit@0.10.0`（`addon-fit.js`），MIT 许可（`web/vendor/LICENSE-xterm.txt`），取自 npm registry 镜像，**不含 source map**，随二进制内嵌、离线可用。
- **界面**：顶部标题/主机名/版本/`root@主机` 徽标（root 运行时红色提示「会话以 root 权限运行，请谨慎操作」）、Shell 选择器（可用 Shell 多于 1 个时显示）、「新建终端」、字号 `A− / A+`；标签栏支持多会话切换与单个关闭（关闭即注销会话并回收进程）；底部状态栏显示连接状态、Shell、PID、`列×行`，Shell 退出/断开后出现「重新连接」。
- **辅助按键**：`Esc`、`Tab`、`^C`、`^D`、`^Z`、`^L`、`↑ ↓ ← →`，窄屏下横向滚动。
- **自适应**：`ResizeObserver` + `FitAddon.fit()` 重算列行并仅在实际变化时发送 `resize`；嵌入宿主 iframe 时按父窗口高度（减 150px，夹紧 380–780px）布局。
- **持久化**：字号保存在 `localStorage['lbxTerm.fontSize']`（刷新后恢复，仍夹紧 12–20）；其余状态不落盘。
- **空状态/异常**：不支持 PTY、插件停用、无会话分别显示对应说明；xterm 组件加载失败会提示并禁用新建。

## 构建

```bash
cd zte/linuxbox-terminal
python build.py              # 默认 arm64 → dist/linuxbox-terminal-arm64.rpkg
python build.py --arch amd64 # 仅用于本地 / 容器联调
```

需要 Go（≥ 1.23，`go.mod` 零第三方依赖，`CGO_ENABLED=0`）与 `xz`（`--lzma2=dict=2MiB --check=crc32`）。产物是**未压缩 USTAR tar**（RPKG 约定的 `.rpkg`），成员固定顺序：`manifest.json`、`ui-schema.json`、`assets/icon.svg`、`bin/linuxbox-terminal.xz`。

## 本地运行与调试

```bash
# 1) 直接跑（Windows / Linux 均可；Windows 上无 PTY，/api/meta 的 pty=false、/api/ws 返回 501，可用于前端静态与接口联调）
go run ./cmd/linuxbox-terminal  # 默认监听 127.0.0.1:19140
# 常用环境变量：LBX_LISTEN=127.0.0.1:19140 / RPKG_ADMIN_PORT=19140 / RPKG_CONFIG_DIR=./cfg / LBX_IDLE_TIMEOUT_S=60

# 2) 模拟 ZTEPlus 宿主：解包 .rpkg，设 RPKG_* 环境变量后启动解出的二进制（需 Linux / arm64 设备）
tar -xf dist/linuxbox-terminal-arm64.rpkg -C pkg && xz -dc pkg/bin/linuxbox-terminal.xz > pkg/bin/linuxbox-terminal && chmod +x pkg/bin/linuxbox-terminal
RPKG_ADMIN_PORT=19140 RPKG_PKG_DIR=$PWD/pkg RPKG_CONFIG_DIR=$PWD/cfg RPKG_RUNTIME_DIR=$PWD/run RPKG_VERSION=0.1.0 RPKG_HOST_VERSION=2.9.1 ./pkg/bin/linuxbox-terminal
```

## 测试

- **Go 测试**：`go test ./...`（**共 29 项**：Linux 下 29 PASS；Windows 下 24 PASS + 5 SKIP）——WS 握手 Accept 计算、帧读写/分片/ping-pong/close 幂等、协议错误（未掩码/RSV/超限）、`main.json` 默认值/夹紧/环境变量覆盖/`default_shell` 可执行性、Shell 匹配与默认选择、`buildEnv` 环境去重与 `LANG` 保留、`homeDir`、`Origin` 同源判断、`querySize` 夹紧、health/meta/sessions 接口、静态资源与路径穿越（`no-cache`、`nosniff`、`/api/` 404）、WS 各拒绝码、退出码/信号解析；运行时环境文件加载（PATH 追加去重、GOROOT/PIP_CONFIG_FILE 覆盖、单引号不展开、花括号展开、重复文件不重复应用、无文件不改变环境、非法键名拒绝、`buildEnv` 合并结果）；运行中会话热更新（`runtimeEnvTracker` 初始 applied / 无变化不更新 / 新变量与 PATH 变更脚本 / 移除变量恢复基础值、基础环境无该变量则 `unset` / `commit` 后同内容不重复排队 / `markApplied` 追平后不再更新 / 回到已注入状态撤销排队 / `discardPending`；`shellQuote` 单引号转义；`envFilesSignature` 同内容稳定、内容变化变化、缺失文件不同指纹）；Linux 专属（真实 PTY 启停/尺寸/退出、`net.Pipe` 驱动的创建/输入/`resize`/`ping`/`exit`/`too_many`/`killed`、`runtimeEnvFiles` 仅 Linux 生效）在 Windows 上自动跳过。
- **设备 E2E**（2026-12-29，ImmortalWrt 25.12 aarch64 测试机，`/tmp/lbx-term` 模拟宿主）：**100/100 PASS** —— `.rpkg` 经 BusyBox `tar -xf` 解包与 `xz -t`、仅监听 `127.0.0.1:19140`、静态资源/`health`/`meta`、握手校验（未升级 400、跨站 Origin 403、版本 426、缺 Key 400、非法 shell 400、`enabled=false` 503、非 GET 405）、同源与无 Origin 握手、真实登录 Shell 输出、`stty size` 与 `resize`（越界夹紧 500×1）、环境变量/`$HOME`/TTY、UTF-8 中文、多帧拼接输入、JSON ping/pong、Ctrl-C 中断、200 KB 大输出、1200 字符输入 + Ctrl-D、`?shell=sh|bash`、3 会话并发上限与名额释放、`DELETE` 终止（`closed` + 4002 + 进程回收）、`exit 7`、`kill -9`（137/SIGKILL）、`exec sh -c kill -TERM`（143/SIGTERM）、交互式 ash 忽略 SIGTERM、带后台作业的 `exit 0`（不依赖 EOF 的退出检测 + 同会话后台 `sleep` 被清理）、`main.json` 生效/夹紧/无效 `default_shell` 回退/损坏回退、空闲超时 5 秒自动断开（close 4001）与输入重置计时、SIGTERM 优雅退出（`closed/shutdown` + 1001 + Shell 回收 + 日志「已停止」）、结束后无残留进程。
- **真实中兴宿主实测**（2026-12-30，星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，只读根文件系统）：统一插件「终端」新会话 `PATH` 首段为 `/mnt/usb1_1/dev-env/python/bin`，`python3 -V` 输出 `Python 3.13.18`、`python3 -c` 内 `subprocess.run([sys.executable, ...])` 输出 `42`、`import ssl,sqlite3,ctypes` 正常、`pip3 --version` 输出 `pip 26.3`（详见 `zte/linuxbox-runtime/README.md` 真实中兴宿主实测）。`/etc/profile.d` 只读，故由 `env.sh` 自动加载生效。
- **真实中兴宿主热更新实测**（2026-12-30 追加，星云 MAX / ZXSLC SR1010，ZTEPlus 2.4.0，只读根文件系统，升级包 sha256 `05851f14…`）：保持一个已打开的终端会话（Shell `/bin/sh` busybox ash，`cwd` 为插件 data 目录）：
  - 改写 `env.sh` 追加 `PATH=/mnt/usb1_1/dev-env/livetest/bin:$PATH` 与 `LBX_LIVE_TEST=1` → 约 1s 内终端自动出现 `. '/tmp/linuxbox-terminal/sess-23eedb8e.env'`，同一会话执行 `echo $LBX_LIVE_TEST` 得 `1`、`PATH` 首段变为 `.../livetest/bin`；恢复 `env.sh` 后同一会话自动执行脚本，`LBX_LIVE_TEST` 为空、`PATH` 回到 `java/bin:python/bin:/sbin:/bin:/usr/sbin:/usr/bin`（移除项正确恢复）。
  - 真实安装流程：会话中 `luajit -e 'print(6*7)'` 为 `not found`（127）→ 经 `POST /env/api/install {comps:['luajit']}` 安装（日志「已写入 /mnt/usb1_1/dev-env/env.sh」、`__RTENV_DONE__ rc=0`）→ 同一会话未做任何操作即自动注入新脚本，`luajit` 已被 PATH 找到并执行（该内置 OpenWrt 构建在当前宿主缺少 `libgcc_s` 符号属另一问题，与 PATH 无关）→ `POST /env/api/uninstall {comp:'luajit'}` 后同一会话再次自动注入，`luajit` 回到 `not found`，`env.sh` 与测试前逐字节一致。测试会话结束后删除，残留会话 0。
  - 前台忙时延迟：执行 `sleep 3; echo SLEPT` 期间改写 `env.sh`，注入等到 `SLEPT` 与提示符输出之后才发生，随后变量生效。
- **前端 UI 冒烟**（Playwright + Edge，经本地代理模拟 `/api/v1/rpkg-ui/linuxbox-terminal/` 反代前缀、反代头重写、WebSocket 原始字节透传与宿主 CSP，后端为测试机上的真实 arm64 插件）：**55/55 PASS** —— 首屏自动连接、身份/Shell 选择器/标签标题、xterm 渲染提示符、键盘输入与 UTF-8 往返、`^C` 辅助键、多标签（选择 `/bin/sh` 新建、切换保留内容）、窗口缩放触发 `resize` 并同步后端、字号 `A±` 与 `localStorage` 恢复、`exit 7` 退出态与「重新连接」、并发上限 3 禁用新建与关闭标签释放名额、`↑` 历史、移动端视口（430×820 无横向溢出、辅助键可见）、深色主题（背景 `#0f1115`）、全部请求走相对路径、无控制台/页面错误（含 CSP）；截图见 `ui-preview/zte-term-*.png`。
- 实测：`linuxbox-terminal-arm64.rpkg` **2,037,760 B**（原始二进制 6,750,368 B，xz 后 2,024,192 B，30.0%，sha256 `e164443df6b5061dac895a541ecfa72c0b3d6588040791d123f252593019a0d9`；单进程改造后重测）；3 个并发会话（3 个 bash/ash 进程 + xterm 前端由浏览器承载）时插件进程 VmRSS ≈ **9.5 MB**（`memory_mb: 24` 余量充足）。

## 已知限制与后续迭代

- WebSocket 断开即结束会话（不保留 tmux/screen 式后台会话）；浏览器刷新或断网后原 Shell 与其子进程会被回收，「重新连接」创建新 Shell。
- 仅 Linux 支持 PTY（Windows 调试二进制用于前端与接口联调）；未做多用户隔离（所有会话以插件进程身份运行，通常为 root），访问控制完全依赖宿主登录鉴权与回环监听。
- 无 SFTP/ZMODEM 文件传输、无终端搜索/复制粘贴按钮、无字体连字与 Nerd Font 图标字体（使用系统等宽字体栈）、无压缩扩展（permessage-deflate）。
- 已在真实中兴星云 MAX + ZTEPlus 2.4.0 上验证安装、反代与终端调用；未做 Ed25519 签名与 GitHub Release 资产发布，未提供 `armv5` Lite 变体。
- 自动加载的运行环境变量仅覆盖 `export KEY=VALUE` 形式，不执行环境文件里的其它 shell 语句（如 `alias`、`if` 块）；需要完整 shell 语义时仍可在终端内 `. <env.sh>`。
- 热更新依赖向交互式 Shell 的 PTY 注入一条 `. '<脚本>'` 命令：仅作用于会话自身的顶层 Shell（嵌套 `sh` 不会自动更新）；当 Shell 正在执行前台程序（`vim/top/sleep` 等）或用户正在输入时推迟到回到提示符；若用户把 Shell 切到非标准行编辑/自定义 `read` 等待状态，可能等到下一次回到提示符才注入。无会话时不产生任何注入，也不修改系统 `/etc`。
