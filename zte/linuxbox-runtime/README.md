# linuxbox-runtime — LinuxBox 运行环境 ZTEPlus RPKG 插件（Go 版 v0.1.0）

把原版 LinuxBox（`main` 分支）的「运行环境安装器」——`usr/libexec/runtime-installer/*.sh` + LuCI `#re-root` 页面——按 ZTEPlus 插件生态重写：**纯 Go 标准库零第三方依赖**的后端负责磁盘探测、下载校验、解压落盘、软链与卸载，内嵌原生前端（无外部资源、无内联脚本），打成 RPKG 插件包。**不依赖 LuCI / Python / uci / opkg（同时兼容 apk 与 opkg）**。在统一插件 `linuxbox` 中作为第五个标签「运行环境」（key = `env`）运行，也可独立安装。

一键把开发运行时装到路由器的数据盘（默认 `<数据盘挂载点>/dev-env`，可自定义）：

| 运行时 | 版本 / 形态 | 说明 |
|---|---|---|
| Python | 3.11–3.15（默认 3.13.18） | python-build-standalone 独立构建 + pip，已配阿里源；修正含 `realpath` 的包装脚本 |
| Node.js | 22 / 24 / 26（默认 v26.14.0） | musl 原生构建 + npm，已配 npmmirror；缺 libstdc++ 时自动补装 |
| Go | 1.27.4 | `go env -w` 写入 GOPATH / GOCACHE / GOPROXY（goproxy.cn）等六项 |
| Rust | rustup + musl 工具链 | rustup-init 校验值优先取官方 `.sha256`，回退内置值；镜像→rsproxy→官方三级回退；装 rustfmt/clippy、cargo 配置、rust-lld 软链；x86_64 自动补 `libgcc_s.so.1` |
| Zig | 0.17.1 | 自带 C 编译器，全局缓存落盘 |
| Java | JDK 8 / 11 / 17 / 21 / 25（默认 25） | musl 原生 OpenJDK（Azul Zulu / Eclipse Temurin） |
| Deno | 2.8.3 / 2.9.8（默认 2.9.8） | 官方 glibc 构建 + 内置 glibc 兼容层包装脚本（musl 系统可直接跑 TS / WebAPI） |
| Bun | v1.4.5 | musl 原生构建，含 bun / bunx |
| LuaJIT | 2.1.0-beta3 | OpenWrt 官方构建，二进制内嵌在插件里，无需下载 |
| PHP | 8.2–8.5 静态 CLI（默认 8.5.8）+ 8.6 musl 构建 | 写入 php.ini、`PHPRC` 包装脚本并自检 `php -r` |
| BusyBox | 1.38.0 / 1.37.0 / 1.36.1（默认 1.38.0，最新） | 静态多合一工具（Alpine 官方 `busybox-static`，musl 静态链接、无 PT_INTERP），补齐系统精简缺失的 `head / od / dd / env / sha*` 等命令；`bin/` 仅含 `busybox` 本体并前置让 `busybox` 命令用新版本，`applets/` 追加在 PATH 末尾只兜底缺失命令、不覆盖系统命令 |

> 状态：Go 单测（`go test ./...` 全过）、OpenWrt aarch64 测试机设备 E2E 与真实中兴星云 MAX（ZTEPlus 2.4.0，glibc 宿主 + 只读根文件系统）实测均通过；真实宿主上已安装并运行 Python 3.13.18 与静态 BusyBox 1.38.0（见下「真实中兴宿主实测」）。

## 目录结构

```
zte/linuxbox-runtime/
├── manifest.json           # id=linuxbox-runtime，version=0.1.0，memory_mb=24，entry=bin/linuxbox-runtime
├── ui-schema.json          # 宿主配置表单：target_dir / mirror / system_links
├── assets/icon.svg         # 蓝底圆角 + 白色立方体/对勾图标
├── assets/*.tar.gz         # 内嵌二进制：glibc-{aarch64,x86_64}（Deno 兼容层）、luajit-{aarch64,x86_64}
├── assets/ld-musl-*.so.1.gz # 内嵌 Alpine musl 1.2.5 加载器（aarch64 / x86_64，gzip 后约 820 KB），供 glibc 宿主直接执行 musl 构建的运行时
├── lib/libgcc_s.so.1.x86_64 # x86_64 版 rustc 运行时依赖兜底
├── assets_linux_arm64.go   # //go:build linux && arm64：只内嵌 aarch64 的 glibc/LuaJIT
├── assets_linux_amd64.go   # //go:build linux && amd64：只内嵌 x86_64 的 glibc/LuaJIT/libgcc_s
├── assets_all.go           # 其它平台（Windows/macOS 开发机测试）内嵌全部，便于跨架构用例
├── tools/                  # gen_catalog.py + 原版 versions.conf（生成 catalog_data.go）
├── catalog.go / catalog_data.go  # 10 个运行时的版本清单、下载地址规则、默认版本与回退
├── busybox.go              # BusyBox 组件：多版本目录、Alpine 仓库解析/固定源回退、apk 提取、静态 ELF 与版本自检、applet 软链
├── busybox_test.go         # BusyBox 单测（清单/地址/目录解析/apk 提取/静态 ELF/applet 软链/版本匹配）
├── config.go               # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json（target_dir / mirror / system_links）
├── engine.go               # 检测/状态/安装任务调度/停止/卸载/日志与进度接口、设置持久化
├── runner.go               # 外部命令执行（取消时杀进程组）、HEAD/小文件探测、apk/opkg 包管理封装
├── components.go           # 各运行时安装流程、软链、cc 垫片、环境文件、逐组件卸载
├── ops.go                  # 版本选择与自定义镜像校验/持久化
├── download.go             # 候选地址（镜像优先 → 官方/加速源）、流式下载进度、SHA256 校验、换源重试
├── extract.go              # tar.gz/tar.xz/zip 解压（strip、权限、软/硬链、拒绝路径穿越）、内嵌资源解压
├── disks.go                # /proc/mounts 解析与候选磁盘筛选（同原版 detect.sh 规则）、自定义目标并入
├── storage.go              # 存储空间下限（1G）校验、目标磁盘可执行性（noexec / fmask）检查与提示文案
├── muslcompat.go           # musl 加载器兼容层：解出加载器、建短路径软链、原地改写 ELF PT_INTERP、整树修复与标记
├── muslcompat_test.go      # 兼容层单测（宿主判定、ELF 改写/幂等/跳过、加载器解包、整树扫描）
├── sys_linux.go / sys_other.go  # Statfs、可写判断、进程组/取消（Windows 开发占位）
├── run.go                  # Serve(ctx, getenv)：加载配置 → HTTP 服务 → ctx 取消时先停任务再退出（独立插件与单进程共用）
├── cmd/linuxbox-runtime/main.go  # 独立插件薄入口（package main：日志前缀、信号后调用 runtimeenv.Serve）
├── server.go               # API 路由、参数校验、静态资源（内嵌 web）
├── server_test.go          # Go 单测
├── web/                    # 内嵌前端：index.html / style.css / app.js（无 innerHTML、无内联脚本）+ logos/ 各组件品牌 SVG（Simple Icons 路径，BusyBox 自绘）
└── build.py                # 交叉编译 → xz(dict=2MiB, CRC32) → 未压缩 USTAR tar .rpkg
```

## 与 ZTEPlus 宿主的契约

- 清单：`kind: service`、`arch: arm64`、`entry: bin/linuxbox-runtime`、`entry_mode: xz_runtime`、`web_ui.auto_port: true`、`web_ui.title: 运行环境`、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 24`；**无 `requires.storage`**（安装目标由自身磁盘探测决定，插件本体不占 USB 数据目录）。
- 环境变量：读取 `RPKG_ADMIN_PORT / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / PKG_DIR / VERSION / HOST_VERSION / LAN_IP / HW_TIER / STORAGE_TIER`；本地联调可用 `LBX_LISTEN`（默认 `127.0.0.1:19160`）、`LBX_RUNTIME_STATE_DIR`（状态/日志目录，默认 `RPKG_DATA_DIR`）、`LBX_RUNTIME_TARGET`、`LBX_RUNTIME_MIRROR`（覆盖配置）。
- 前端：加载宿主 `theme.css` 与 `bridge.js`，`ZTEPlusSDK.syncHeight / toast` 可用时自动调用；无内联脚本/事件/样式（通过宿主 `default-src 'self'` CSP），无 `innerHTML`。

## 配置

宿主表单（`${RPKG_CONFIG_DIR}/main.json`，统一插件中由根配置 `env_*` 字段映射而来）：

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `target_dir` | string | 空 | 自定义安装基准目录（须为挂载点下至少两段的绝对路径，如 `/mnt/data/dev-env`）；留空自动探测数据盘，默认 `<可用空间最大的挂载点>/dev-env` |
| `mirror` | string | 空 | 默认下载源根地址（`http://` 或 `https://`，≤512 字符）；界面内保存的自定义镜像优先于此项 |
| `system_links` | bool | true | 是否把命令接入系统：`true` 时软链到 `/usr/bin`、环境写入 `/etc/profile.d/runtime-installer.sh`；`false` 时软链放 `<target>/bin`、环境写入 `<target>/env.sh`、pip.conf 写入 `<target>/python/pip.conf`、不碰 `/root/.cargo|.rustup`、不装 cc 垫片、不卸载系统 python3 包 |

界面内的选择（版本按钮、自定义镜像、上次目标目录、已安装组件处理方式）保存在 `${数据目录}/settings.json`：

```json
{
  "python_ver": "313", "node_ver": "26", "java_ver": "8", "deno_ver": "29",
  "bun_ver": "14", "luajit_ver": "21", "php_ver": "85",
  "mirror": "https://example.com/releases",
  "mode": "skip",
  "last_target": "/mnt/mmcblk0p6/lbx-rt-e2e/env"
}
```

> 原版把上述选择写在 uci `runtime_installer`；RPKG 后端不依赖 uci，改为 `settings.json`，随数据目录持久化，重启自动重载。

## HTTP API（独立运行时为 `/api/*`；统一插件下为 `/env/api/*`）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,name,version,pluginVersion,arch,uptimeS,running}`（`arch` 为 Go 架构名 `arm64`） |
| GET | `/api/meta` | 版本、`goos/goarch/arch`、pid/uid/root、stateDir/targetDir/mirror/mode/systemLinks、configDir/dataDir 与宿主环境 |
| GET | `/api/detect` | 候选磁盘：`{ok,default,current,target_default,disks[{path,avail_mb,total_mb,fstype,dev,rootfs,recommended,target,custom?}]}` |
| GET | `/api/status` | `{ok,arch,base,target,free_mb,mirror,mode,comps[11],sel{8 组件},links{enabled,writable,profile,env_sh}}`；`comps[]` 含 `installed/version/latest/match/size/size_mb/desc/base_desc/display/dir/sel` |
| GET | `/api/log` | `{ok,running,done,size,text,progress}`；`text` 为安装日志最后 120 行，`progress` 即 `progress.json` |
| POST | `/api/install` | 体 `{target,comps[],mode?}`（`mode=skip|overwrite`），返回 `{ok,message,running}`；目录非法 `400 bad_target`、参数错 `400 bad_request`、已有任务 `409 already_running` |
| POST | `/api/stop` | 取消当前任务并等待收尾（杀子进程组、写 `rc=130` 与 `stage=stop`）；无任务 `409 not_running` |
| POST | `/api/uninstall` | 体 `{comp}`；运行中 `409 busy`、未知组件 `400` |
| POST | `/api/version` | 体 `{comp,key}`；保存版本选择并联动 `status.sel/display/desc/latest/size_mb` |
| POST | `/api/mirror` | 体 `{mirror}`；空串表示清除自定义镜像（回退 `main.json` 配置），返回 `{ok,mirror,message}` |
| GET | `/`、`/style.css`、`/app.js` | 内嵌前端（`no-cache`、`nosniff`）；未知 `/api/*` 返回 `404 {"error":"not_found"}` |

所有 POST 接口对 GET 返回 `405` + `Allow: POST`；JSON 响应统一 `Cache-Control: no-store` 与 `nosniff`。

## 安装任务语义（与原版 `install.sh` 对齐）

- 日志文件 `${状态目录}/install.log`（每任务截断重写），进度文件 `${状态目录}/progress.json`（原子重命名写入）：`{running,comp,stage,pct,bytes,detail,idx,total,overall,done,failed,list}`，`overall = ((idx-1)+pct/100)/total*100`。阶段：`prep / download / verify / extract / config / toolchain / link / skip / done / fail / stop`。
- 结束时日志追加 `__RTENV_DONE__ rc=<0|1|130>`：`0` 全部完成、`1` 存在失败组件或致命错误（如空间不足）、`130` 手动停止（已完成组件保留，可续装）。
- 任务开始前校验：目标目录合法、组件名合法且非空、**目标所在存储可用空间大于 1G**、空间 ≥ 各组件 `size_mb` 之和（不足直接 `fail`，不开始下载）；随后确保 xz 可用（缺则尝试 apk/opkg 安装 `xz`/`xz-utils`）。
- **存储空间下限（1G）**：`POST /api/install` 启动前与任务入口各校验一次目标位置所在文件系统可用空间，小于 1G 时直接拒绝并提示「存储空间小于 1G，不能安装（<目标> 当前可用 N MB）。请插入 U 盘等存储介质扩容，或更换安装位置后重试。」——界面立即提示，不创建目录/临时文件、不启动任务、不改写设置；界面磁盘下拉为空时也提示「未检测到可用磁盘（存储空间需大于 1G，可插入 U 盘等存储介质扩容）」。非 Linux 平台无法读取 Statfs 时跳过该校验。
- **目标磁盘可执行性**：`POST /api/install` 启动前检查目标所在挂载：`noexec` 挂载或 `fmask`/`umask` 屏蔽执行位（如中兴 ZTEPlus 把 USB exfat 以 `noexec,fmask=0111` 挂载）时直接返回 400「目标磁盘……安装的运行时无法执行，不能安装……请将数据盘改为允许执行……或使用 ext4 等支持执行的文件系统」；界面磁盘项标注「不支持执行程序」并在目标提示中给出警告；`/api/detect` 每块磁盘返回 `exec / exec_reason`。`syncProfile()` 生成环境文件时，若 `/etc/profile.d` 不可写（原厂只读根文件系统）自动回退写入 `<target>/env.sh`，日志与界面提示实际 `source` 路径，并把该文件路径登记到 `/tmp/linuxbox-runtime.env` 供插件终端加载。`syncProfile()` 在存在 `busybox/bin` 时追加 `export PATH="<target>/busybox/bin:$PATH"`（仅含 `busybox` 本体），存在 `busybox/applets` 时追加 `export PATH="$PATH:<target>/busybox/applets"`（只兜底系统缺失命令）。只读根上 `/etc/pip.conf` 写入失败时回退 `<target>/python/pip.conf` 并在环境文件中导出 `PIP_CONFIG_FILE`；`/usr/bin` 不可写时跳过命令软链并只告警一次（不再逐条报错）。
- 每个组件流程：步骤标题 → 跳过/切换判断（同版本且非覆盖 → `skip`；版本不同仅记录「下载成功后才删除旧目录」）→ 镜像优先的候选地址逐个下载（流式进度、SHA256 不通过或不可用则换下一个源）→ 清理旧目录（`overwrite` 模式或版本切换）→ 解压 → 配置（pip.conf / npmrc / go env / rust 配置 / php.ini 与包装脚本）→ 自检 → 标记 `.rtenv-version` → 建软链。
- 收尾 `ensureLinks()` 补齐缺失的软链（Rust 额外检查 `rust-lld`；`links=true` 且无 `cc` 时提供 `/usr/libexec/runtime-installer/cc` 垫片仅用于 rustc 链接，不覆盖真实编译器）与 `syncProfile()` 生成环境文件（PATH 顺序与原版一致：zig → php → luajit → bun → deno → java → cargo → go-path → go → nodejs → python；`links=false` 时 `<target>/bin` 在最前，并追加 `GOROOT/GOPATH/GOENV/RUSTUP_HOME/CARGO_HOME/JAVA_HOME/ZIG_GLOBAL_CACHE_DIR/DENO_DIR/BUN_INSTALL/PHPRC`）。
- 停止：`context.Cancel` + 杀进程组（含 `rustup-init`、`xz` 等子进程），删除 `<target>/.rtdl` 临时目录。
- 卸载（`POST /api/uninstall`）：逐组件删除对应目录与软链并重写环境文件，行为对应原版 `uninstall.sh`（如 `go` 同时删 `go`+`go-path`；`zig` 同时删 `zig`+`zig-cache`；`rust` 在 `links=true` 时仅在 `/usr/bin/cc` 指向垫片时才删除并清理 `/root/.cargo|.rustup`；`python` 在 `links=true` 时删 `/etc/pip.conf`）。

## musl 加载器兼容层（glibc 宿主直接执行 musl 运行时）

中兴原厂固件是 glibc 宿主（`/lib/ld-linux-aarch64.so.1` 存在，**没有** `/lib/ld-musl-aarch64.so.1`），而 Python（python-build-standalone）、Node.js、Go、Zig、Java、Bun、PHP 8.6 等运行时是 musl 动态构建，ELF `PT_INTERP` 指向 `/lib/ld-musl-<arch>.so.1`，在这类宿主上直接 `execve` 会 ENOENT（shell 显示 `not found`），`python3 -m pip` 能跑但 `subprocess` 调 `sys.executable` 和 `pip3` 这类 shebang 脚本都会失败。

- **加载器来源**：内嵌 Alpine `musl-1.2.5-r4` 的 `/lib/ld-musl-<arch>.so.1`（`assets/ld-musl-{aarch64,x86_64}.so.1.gz`，原始 723,408 B / 649,832 B，sha256 `44647d7c…` / `42ce1c3a…`），构建时由 `//go:embed` 按架构打入（`assets_linux_*.go`），不联网下载。
- **启用条件**：仅 Linux 且 `arch` 为 `aarch64`/`x86_64` 且宿主不存在 `/lib/ld-musl-<arch>.so.1` 时启用；已有 musl 加载器的系统（OpenWrt 测试机）完全走原逻辑。
- **安装位置**：解出到 `<target>/musl/ld-musl-<arch>.so.1`，建短名软链 `<target>/m`（绝对路径必须 ≤ 原解释器槽位：aarch64 25 字节、x86_64 24 字节；如 `/mnt/usb1_1/dev-env/m` 为 21 字节）；路径过长回退 `/tmp/linuxbox-musl`（重启后由检测/安装任务重建）。
- **改写方式**：仅对「普通文件、≥64 B、有执行位、以 `\x7fELF` 开头、`PT_INTERP` 以 `/lib/ld-musl-` 开头且不等于目标短路径」的文件，原地把解释器字符串覆写为短路径（剩余槽位填 NUL），长度+1 超过槽位则报错且不改文件；不碰 glibc 解释器（如 Deno 的 `/lib/ld-linux-*`）、不碰脚本。幂等，重复执行无副作用。
- **触发点**：`extractOrDie` 解压后（`python/node/go/zig/java` 归档）、`bun/php/luajit` 解压后、`rustup-init` 与 rustup/cargo 目录、`StartJob` 启动前 `ensureMuslCompat`、任务收尾 `finalizeMuslCompat`（整树扫描 + 写 `<target>/.musl-compat` 标记记录短路径）。插件启动时 `go eng.repairMuslTargets()`、`/api/detect` 非运行态也会按标记修复（标记一致跳过），升级后旧安装自动修复。
- 改写后直接执行、`subprocess`、shebang 脚本均正常；真机实测见下表。

## 与原版（LuCI + shell）的差异

- **不移植「移除本应用」**：本插件由 ZTEPlus 宿主安装/卸载，页面只管理运行时组件。
- **配置持久化**：uci `runtime_installer` → `settings.json`（见上）；`main.json` 的 `target_dir/mirror/system_links` 替代原版固定行为。
- **新增「系统接入」开关**（`system_links`）：关闭后所有改动都限制在安装基准目录内（软链 + `env.sh` + pip.conf），适合隔离测试或多版本共存；默认 `true` 与原版一致。
- **镜像规则**：`mirror` 作为最高优先级候选地址，文件名与官方保持一致（`mirror/<文件名>`；Deno/Bun/PHP 85 及更早为 `mirror/deno/v<ver>/<file>` 等子路径；PHP 8.6 为 `mirror/<file>`），校验失败或不可用自动回退官方源 / gh-proxy / rsproxy。
- **Rust**：`rustup-init` 校验值优先读官方 `.sha256`，读取失败回退内置值；若镜像带 `rust/dist/channel-rust-stable.toml` 则工具链也走镜像。rustup-init 本身缺失时逐级回退 rsproxy → 官方；`rustTry` 期间每 2 秒按 `RUSTUP_HOME` 已写入体积刷新 `toolchain` 进度。
- **PHP 8.6**：沿用 GitHub Release `php86-rootfs-<arch>.tar.gz`（`php/bin/php86` + `php/lib/*` + `php86.ini.in`），解包后重排为 `bin/php.real`、`lib/`、`etc/php.ini`。
- **Go / Rust / Zig 跳过判断**沿用原版「只看标记文件」；可版本化组件看版本号，版本不同则走「切换」。
- **HTTP 接口替代 CGI**：原版 `runtime.sh` CGI 的 `detect/status/install/uninstall/log/stop/progress` 合并为上述 JSON API，停止由 `progress.stop` 文件改为 `POST /api/stop` + 进程组终止。

## 构建

```bash
cd zte/linuxbox-runtime
python build.py              # 默认 arm64 → dist/linuxbox-runtime-arm64.rpkg
python build.py --arch amd64 # 交叉编译 linux/amd64（仅用于本地/容器联调）
```

流程：`CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w -X github.com/HWYWL/LinuxBox/zte/linuxbox-runtime.buildVersion=<version>" ./cmd/linuxbox-runtime` → xz（`--lzma2=dict=2MiB --check=crc32`）→ 未压缩 USTAR tar 打入 `manifest.json / ui-schema.json / assets/icon.svg / bin/linuxbox-runtime.xz`。

> 说明：独立 `linuxbox-runtime-*.rpkg` 自 2026-12-30 起不再交付（仅交付统一插件 `zte/linuxbox/dist/linuxbox-arm64.rpkg`），下列独立包体积/哈希为最后一次独立构建记录。

### 当前产物（arm64）

| 项 | 大小 |
|---|---|
| 原始二进制（内嵌本架构 glibc 兼容层与 LuaJIT、web 与图标；arm64 仅含 aarch64 资源） | 8,913,056 B |
| xz 压缩后 | 3,773,816 B（42.3%） |
| `linuxbox-runtime-arm64.rpkg` | **3,788,800 B**，sha256 `8e1bc4a6e7097640461be2e4ae1f44a476cb72eca22d9d508df42ea206b96381` |
| `linuxbox-runtime-amd64.rpkg`（仅内嵌 x86_64 资源，amd64 本地联调用） | 4,556,800 B（原始 9,941,152 B，xz 4,549,832 B 45.8%），sha256 `42fc35084b801c56f2649c3be3dcbf19c1fe2a3b602a3539efdc0543f658e2f2` |

> 相比原版（shell 脚本 + 外部下载 glibc/luajit 包），插件把 LuaJIT（约 0.5 MB）与 Deno 的 glibc 兼容层（约 3.3 MB）直接内嵌，离线即可装 LuaJIT、Deno 只差官方二进制本身。内嵌资源按构建目标架构裁剪（`assets_linux_<arch>.go`）：arm64 包不再携带 x86_64 的 glibc/LuaJIT/libgcc_s（原始二进制 −2,031,616 B，rpkg −1,904,640 B）。

## 测试与验证

- **Go 单测**（`go test ./...`，**共 33 项**：Linux 下 33 PASS；Windows 下 32 PASS + 1 SKIP（依赖 Unix 执行位的整树用例），`go vet` 与 `GOOS=linux GOARCH=arm64 go vet` 干净）：清单/顺序/默认版本/`Pick` 回退、版本清单归档、各组件各架构候选地址规则（镜像优先、gh-proxy、rsproxy）、BusyBox（组件元数据/3 版本顺序与默认 138/双架构固定地址与 SHA256/镜像+阿里云+清华+CDN 候选顺序/Alpine 目录页选取指定版本最大修订号/apk 多 gzip 流提取 `bin/busybox.static` 与缺文件报错/静态 ELF 校验（aarch64/x86_64 通过、带 PT_INTERP、架构不符、非 ELF 拒绝）/applet 列表解析去重过滤与软链创建幂等/版本输出匹配）、目标目录校验、单位换算、日志尾部截取与进度字段清洗、`/proc/mounts` 解析与磁盘筛选/排序/自定义目标并入、`settings.json` 读写与损坏忽略、tar 解压 strip/权限/路径穿越拒绝、内嵌资源完整性与按架构裁剪（arm64 只含 aarch64 归档且不含 x86_64、x86_64 含 libgcc_s，归档可读可解）、php.ini 与包装脚本、环境文件与分组卸载、Rust 辅助函数（`isHex64`/`findRustToolchain`）、API（health/meta/detect/status/log、version/mirror 持久化联动、install 参数与目标校验、405/Allow、409 already_running/busy/not_running、并发、静态资源与前端 CSP 约束）、存储空间下限（<1G 拒绝且文案含「存储空间小于 1G / 不能安装 / 当前可用 N MB / U 盘 / 扩容」，恰好 1G 与 >1G 放行，无法获取空间时放行）、目标磁盘可执行性（noexec 挂载与 fmask/umask 屏蔽执行位拒绝且文案含 noexec / fmask/umask / 不能安装 / 允许执行 / 目标目录，ext4 与未知挂载放行，`parseProcMounts` 解析 Options）。
- **设备 E2E**（`Temp/lbx_rt_e2e.py`，ImmortalWrt 25.12 aarch64，隔离目录 `/mnt/mmcblk0p6/lbx-rt-e2e`，**168/168 PASS**，总耗时 **241.9 s**）：

| 范围 | 实测内容 |
|---|---|
| 契约与接口 | RPKG 成员、manifest 字段、`xz -t`、`ui-schema.json` 键、图标；`/api/health`（arch=`arm64`）/`meta`/`detect`（含 `/mnt/mmcblk0p6` 候选）/`status`（该轮 10 组件 / 7 组版本选择 / links；新增 BusyBox 后为 11 组件 / 8 组，真机已验）/`log`（空日志）；未知 API 404、POST 路由 GET 405 + `Allow`、参数校验矩阵；仅回环监听（`127.0.0.1:19160`）；静态页无内联脚本 + CSP；SIGTERM 优雅退出「已停止」、无残留进程/端口 |
| 自动探测 | 默认目标自动识别原版遗留 `/mnt/mmcblk0p6/dev-env`（已装 `python` 3.13.18 等）为 `installed=true, match=true`；未装的 `luajit/deno/php` 为未安装 |
| 内置与隔离模式 | `LBX_RUNTIME_TARGET=env` + `system_links:false`：自定义目录并入候选；LuaJIT 内置包安装（`luajit -e "print(6*7)"`=42、包装脚本带自带 `libluajit`、软链落 `<target>/bin`、`env.sh` 首行 PATH 前缀正确）；不触碰 `/etc/profile.d`、`/etc/pip.conf`、`/root/.cargo|.rustup` |
| 真实下载安装 | PHP 8.5.8（官方源，自检 `php -r`，`PHPRC` 包装与 `php.ini`）；Python 3.13.18（进度采样 `download/extract`、修正 5 个含 `realpath` 包装脚本、`pip.conf` 阿里源、四个软链、`pip3 --version`）；Node v26.14.0（`node -e` 计算、`npmrc` npmmirror、`npm --version`）；Go 1.27.4（`go env` 落盘 GOPATH/GOCACHE/GOPROXY 等 6 项、`env.sh` 导出 `GOROOT/GOPATH/GOENV`）；Deno 2.9.8（走本地 HTTP 镜像 + 内置 glibc 兼容层真实执行 `deno eval`）；Bun 1.4.5（镜像 + `bun --version` + `BUN_INSTALL`）；Java 8（镜像缺包自动回退 Azul 官方源，`java -version` 含 `1.8.0_514`，切到 25 后 `match=false`、切回 8 恢复）；PHP 8.2.32（镜像包校验不符 → 换源成功，版本切换 `8.5.8→8.2.32` 且日志含切换提示，`status` 版本/`latest`/`match` 一致，再切回 8.5） |
| 策略与卸载 | `skip` 跳过已装同版本并计入完成、`overwrite` 清旧目录重装；卸载 `php/bun/luajit` 后目录、软链、`env.sh` 均清理；卸载后 `/usr/bin` 快照恢复 |
| 长任务与异常 | Rust 任务进入 `toolchain` 阶段后 `POST /api/stop`：日志 `rc=130`、`任务已手动停止（rc=130）`、`progress.stage=stop`、`rustup-init` 无残留、`.rtdl` 已清理；运行中并发 `install` 返回 409 `already_running`、`uninstall` 返回 409 `busy`；300 MB tmpfs 目标盘（可用 <1G）：安装 `rust,zig,go` 时 `POST /api/install` 直接返回 400「存储空间小于 1G，不能安装（<目标> 当前可用约 299 MB）。请插入 U 盘等存储介质扩容…」，不创建 `.rtdl`、不写安装日志、不启动任务、不改写 `last_target`；卸载 `rust` |
| 持久化与重载 | `POST /api/mirror` 保存（去尾斜杠）、`settings.json` 仅写显式改动项（`java_ver/php_ver/mode/last_target`），清除镜像后 `mirror` 键移除；SIGTERM 重启后重载 `sel`（java=8/php=85）、已装状态与 `links:false`，并可直接运行已装 Python/Node |
| 系统接入模式 | `system_links:true` + 另一目标目录：LuaJIT 安装写入 `/etc/profile.d/runtime-installer.sh`、`/usr/bin/luajit` 指向目标目录、全局命令可执行；卸载后 `/usr/bin/luajit` 移除、环境文件重写为 `PATH="$PATH"` |
| 清理 | 结束后恢复 `/etc/profile.d/runtime-installer.sh` 备份、删除测试目录与临时文件；`/usr/bin` 软链、`/etc/pip.conf` 与快照一致，无残留进程/监听 |

- **真实中兴宿主实测**（2026-12-30，星云 MAX / ZXSLC SR1010，aarch64 内核 5.4.196，ZTEPlus 2.4.0，固件 V1.0.0.2B7.8000，glibc 宿主、`/` 只读 jffs2）：
  - **U 盘 exfat 阶段**：运行环境页正常识别 `/mnt/usb1_1`；`noexec,fmask=0111` 下安装 LuaJIT 执行 `Permission denied`（rc=126），补齐保护后 `/env/api/install` 直接 400 并提示改用可执行文件系统或调整挂载，页面标注「不支持执行程序」；`/usr/bin`、`/etc` 只读导致软链与环境文件写入失败，回退 `<target>/env.sh`。子系统页正确报告缺少 `ip-full / veth / udhcpc / cgroup2`。
  - **U 盘改为 ext4 后**：运行环境页 10 行、行内不再有「安装/重装」按钮（仅「卸载」，底部「安装所选」统一安装）；卸载 Python 后经 `POST /env/api/install {target:'/mnt/usb1_1/dev-env',comps:['python'],mode:'overwrite'}` 全新安装约 42 s：日志出现「已为 1 个可执行文件写入 musl 加载器路径（/mnt/usb1_1/dev-env/m）」，`/etc/pip.conf` 回退 `<target>/python/pip.conf` 并导出 `PIP_CONFIG_FILE`，`env.sh` 写入 PATH 与 `PIP_CONFIG_FILE`，`__RTENV_DONE__ rc=0`，`python -> 3.13.18`。
  - **终端调用**：统一插件「终端」`PATH` 首段为 `/mnt/usb1_1/dev-env/python/bin`，`python3 -V` → `Python 3.13.18`，`python3 -c 'import subprocess,sys; print(subprocess.run([sys.executable,"-c","print(6*7)"],capture_output=True,text=True).stdout)'` → `42`，`python3 -c 'import ssl,sqlite3,ctypes'` 正常，`pip3 --version` → `pip 26.3`。
  - **启动修复**：首次装新包启动后自动生成 `<target>/musl/ld-musl-aarch64.so.1`、`m` 软链与 `.musl-compat`，解释器 `PT_INTERP` 已改写为 `/mnt/usb1_1/dev-env/m`。
  - **只读根限制**：`/usr/bin`、`/etc/profile.d` 不可写，全局 SSH 会话不自动带 PATH，需执行 `. /mnt/usb1_1/dev-env/env.sh`；本插件「终端」会自动加载 `env.sh`/登记文件。
  - **静态 BusyBox（§8.26）**：安装前 `head` / `od` / `env` 均为 `not found`（127）；经 `POST /env/api/install {target:'/mnt/usb1_1/dev-env',comps:['busybox'],mode:'skip'}` 约 1 s 完成：源 `https://mirrors.aliyun.com/alpine/v3.25/main/aarch64/busybox-static-1.38.0-r13.apk`、`SHA256 校验通过`、`BusyBox 自检通过（310 个内置命令）`、生成 310 个 applet 软链、`busybox -> 1.38.0`。版本下拉可选 **1.38.0（最新）/ 1.37.0 / 1.36.1（稳定分支）**，切换 1.37.0（305 个内置命令，Alpine v3.24 r35）与 1.36.1（305 个，v3.20 r31）后均校验通过并回切 1.38.0。统一插件「终端」中 `PATH` 为 `<target>/busybox/bin:<java>/<python>/系统路径:<target>/busybox/applets`，`command -v busybox` → `<target>/busybox/bin/busybox`，`busybox | head -1` → `BusyBox v1.38.0 (2026-12-17 16:06:55 UTC) multi-call binary.`，`echo ABCDEF | head -c 3` → `ABC`，`dd … | od -An -tx1` → `00 00`，`env | head -2` 正常；保持已打开会话卸载/重装 BusyBox 时终端自动热更新 PATH，`head` 从可用变回 `not found` 再恢复可用。
  - **卡片网格排版（§8.27）**：运行环境「选择运行时」改为与子系统一致的排版——11 张运行时卡片（品牌 Logo + 名称 + 右上角 ✓ + 一行简介 + 「已安装 版本 / 未安装」与「N 个版本」徽标），点击卡片勾选并可多选（蓝框 + ✓，底部「安装所选（N 个）」）；下方详情面板显示 Logo、名称、安装状态、完整描述、版本胶囊按钮（如 Python 3.11.18…3.13.18 默认…3.15.2、Java JDK 8…JDK 25 最新、BusyBox 1.38.0 最新/1.36.1 稳定分支）、占用/当前大小/安装目录与「卸载」按钮；安装时进度条显示在对应卡片内。真机（sha256 `319b398f…`）验证：11 张卡片、点选/多选/全选/全不选计数（11→0 且安装按钮禁用）、版本按钮切换（BusyBox 1.38.0 最新/1.37.0/1.36.1 稳定分支、Java JDK 8/11/17/21/25）、LuaJIT 单版本不显示版本按钮、详情元信息（`/mnt/usb1_1/dev-env/python` 等）、移动端 2 列布局，无控制台错误与 4xx/5xx；截图 `ui-preview/zte-host-runtime-grid.png`、`zte-host-runtime-grid-detail.png`、`zte-host-runtime-grid-multi.png`、`zte-host-runtime-grid-mobile.png`。
- **内存**：独立运行 VmRSS **< 30 MB**（单测断言；清单 `memory_mb: 24`）；统一插件 v1.3.0 单进程内六个模块共用一份运行时，整进程 VmRSS 约 17.1 MB（17,476 kB）。
- **统一插件**：`zte/linuxbox` v1.3.0 将本模块作为第五个标签「运行环境」以库包方式链接进单进程集成，单测、设备 E2E（91/91）与 UI 冒烟（92/92）结果见 `zte/linuxbox/README.md`。

## 已知限制

- 与原版一致：`go` / `rust` / `zig` 只看标记文件不比对版本；`overwrite` 模式才会覆盖重装同版本组件。
- Rust 工具链（约 400 MB）走 rsproxy / 官方源；镜像不自带 rustup 分发树时无法走镜像。PHP 8.6 走 GitHub Release（优先 gh-proxy 加速）。这些大/慢源在网络受限环境下可能耗时较长，支持随时停止（rc=130）后续装。
- 目标盘必须支持执行程序：USB exfat 若以 `noexec` 或 `fmask=0111` 挂载（中兴 ZTEPlus 默认）会拒绝安装并提示改用可执行文件系统或调整挂载；只读根文件系统下 `/usr/bin` 软链与 `/etc/profile.d` 系统环境文件会跳过并回退 `<target>/env.sh`。
- glibc 宿主（无 `/lib/ld-musl-<arch>.so.1`）上 musl 运行时依赖兼容层改写解释器路径：安装目标路径需能在解释器槽位内放下 `<target>/m`（aarch64 ≤25 字节），否则回退 `/tmp/linuxbox-musl`（重启后需由插件启动/检测重建）。
- `deno` 依赖内嵌 glibc 兼容层在 musl 系统上运行官方 glibc 二进制；极少数依赖系统 NSS/ dlopen 的场景可能受限（与原版一致）。
- 卸载 `python`（`links=true`）会删除 `/etc/pip.conf`；`links=false` 时只删自身目录，不触碰系统文件。
- 安装到内置存储（overlay 仅 25 MB 可用）不在默认候选内（`/`、`/rom`、`/overlay`、`/tmp` 等被排除），候选需 ≥ 2048 MB 可用空间。
- 已在真实中兴星云 MAX（ZTEPlus 2.4.0）上安装验证 Python、静态 BusyBox 与终端调用；子系统仍受宿主内核缺少 `ip-full / veth / udhcpc / cgroup2` 限制无法创建。未创建 tag / Release。
- BusyBox 使用 Alpine 官方 `busybox-static` 包：内置固定 apk 地址与 SHA256（阿里云 / 清华 / 官方 CDN）；若 Alpine 更新包修订号（`-rNN`）导致固定地址 404，会自动查询仓库目录并改用当前构建，此时无预置哈希，改为校验静态 ELF（无 PT_INTERP、架构匹配）与 `BusyBox v<版本>` 输出。
