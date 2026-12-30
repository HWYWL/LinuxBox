# linuxbox-filemgr — LinuxBox 文件管理 ZTEPlus RPKG 插件（Go 版 v0.3.0）

LinuxBox「文件管理」按 ZTEPlus 插件生态重写的版本（分支 `zte`，`v0.3.0`）：
Go 后端（静态二进制，仅依赖两个纯 Go 解压库 `bodgit/sevenzip` 与 `nwaples/rardecode/v2`）+ 内嵌原生前端，打成 RPKG v1.2 插件包，由 ZTEPlus 宿主负责安装、验签、守护、开机自启与反代；**不依赖 LuCI / Python / uci / opkg**。

> 状态：骨架可运行、可打包、接口与 UI 已联调通过；尚未在真实中兴原厂固件的 ZTEPlus 宿主里安装验证（本机无中兴真机）。

## 目录结构

```
zte/linuxbox-filemgr/
├── manifest.json        # RPKG 清单（id=linuxbox-filemgr，arch=arm64，entry_mode=xz_runtime，web_ui.auto_port）
├── ui-schema.json       # 宿主配置表单（start_path / show_hidden / max_edit_kb / readonly）
├── assets/icon.svg      # 插件图标
├── run.go               # Serve(ctx, getenv)：服务入口（加载配置 / HTTP 服务 / 优雅退出），独立插件与单进程共用
├── cmd/linuxbox-filemgr/main.go  # 独立插件薄入口（package main：日志前缀、信号后调用 filemgr.Serve）
├── config.go            # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json
├── server.go            # HTTP 路由、JSON API、上传/下载、静态前端
├── search.go            # 递归文件名搜索（子串/通配符、扫描/超时上限、跳过虚拟文件系统）
├── archive.go           # 压缩（zip / tar.gz）、解压（zip / tar.gz / tar / 7z / RAR4 / RAR5）、多选流式打包下载
├── chmod.go             # 权限修改（3×3 位 / 4 位八进制含 setuid/setgid/sticky）
├── preview.go           # 图片内联预览（白名单 + CSP sandbox + Range）
├── fsops.go             # 目录列举（排序/隐藏文件/分页/符号链接/4 位八进制 modeNum）
├── protect.go           # 写操作保护规则（增删改重命名、chmod、压缩解压）
├── testdata/            # 单测/样本：sample.7z、enc-*.7z、rar4/rar5.rar、rar*-enc.rar
├── statfs_unix.go / statfs_windows.go
├── server_test.go       # Go 单元 + httptest 接口测试
├── web/                 # 内嵌前端（index.html / app.js / style.css，全部 go:embed）
└── build.py             # 交叉编译 + xz(dict=2MiB, CRC32) + 打 .rpkg
```

## 与 ZTEPlus 宿主的契约

- **清单**：`kind: service`、`arch: arm64`、`entry: bin/linuxbox-filemgr`、`entry_mode: xz_runtime`（包内是 `bin/linuxbox-filemgr.xz`，宿主按 SHA-256 解压到 tmpfs `.exec-cache/`）、`web_ui.auto_port: true`（宿主分配回环端口并注入 `RPKG_ADMIN_PORT`）、`requires.storage: "usb_preferred"`、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`。
- **环境变量**：读取 `RPKG_ID / VERSION / PKG_DIR / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / USB_DIR / USB_DATA_DIR / ADMIN_PORT / LAN_IP / HW_TIER / STORAGE_TIER / HOST_VERSION`。
- **反代**：宿主把 `/api/v1/rpkg-ui/linuxbox-filemgr/*` 去前缀后转发到 `web_ui.path: "/"`；前端所有请求走相对路径 `api/...`（按 `location.pathname` 推导目录），不依赖 Cookie。
- **CSP**：严格遵守宿主 `script-src 'self'`，无内联 `<script>`、无内联事件；如宿主提供 `/api/v1/rpkg-sdk/theme.css` 与 `bridge.js` 则自动跟随亮/暗主题并同步 iframe 高度，缺失时也能独立运行。

## 内置能力（v0.3.0）

| 类别 | 内容 |
|---|---|
| 浏览 | 目录列表（目录在前、名称不区分大小写排序）、隐藏文件过滤、符号链接标注、分页（默认 1000 / 页）、`statfs` 容量显示、快捷目录（`/`、`/tmp`、`/etc`、`/mnt`、插件数据、USB 数据、USB 存储） |
| 搜索 | 当前目录递归按文件名搜索：默认不区分大小写子串匹配，含 `* ? [` 时按通配符；不跟随符号链接、不进入 `/proc` `/sys` `/dev`；上限 50000 次扫描 / 8 秒 / 默认 200 条（`limit` 最大 1000），超限返回 `truncated`/`timedOut`；结果带 `rel` 相对路径，界面显示搜索信息条与「返回目录」 |
| 文本编辑 | 在线查看/编辑 UTF-8 文本（默认上限 512 KiB，可配 1–4096）；原子写入并保留原权限位；非文本返回 415、超大返回 413（界面转为「仅下载」） |
| 权限修改 | 行内「权限」弹窗：3×3 读/写/执行复选框与 4 位八进制输入双向联动（保留 setuid/setgid/sticky），实时预览 `-rw-r--r--` 形式；提交 `POST /api/chmod`，回读实际权限并刷新列表；符号链接返回 400 `unsupported`，系统受保护路径 403 |
| 图片预览 | 点击 png/jpg/jpeg/gif/webp/bmp/svg/ico/avif 在弹窗内联预览（`GET /api/preview`），显示分辨率与大小并可下载；`nosniff` + `CSP sandbox` + `inline`，上限 64 MiB（超限 413），非白名单 415 |
| 文件操作 | 新建文件夹、新建文件、重命名（可覆盖同名文件，目录不自动覆盖）、删除（单行/多选/递归）、下载（`attachment` + Range）、上传（多文件，同名先 207 提示，可确认覆盖） |
| 压缩 / 解压 | 多选压缩为 ZIP（`archive`，可 `format: "tar.gz"`），默认放当前目录、同名 409（可 `overwrite`）、不把压缩包自身打进去；单文件压缩时已压缩格式（jpg/png/mp4/zip/apk/xz 等）直接 Store、其余 Deflate BestSpeed；解压按魔数识别 **ZIP / tar.gz / tar / 7z / RAR4 / RAR5**，默认解到同名目录、目标非空 409（可 `overwrite` 合并覆盖）；拒绝绝对路径/盘符/`..` 越界条目、跳过符号链接与设备文件，上限 5000 条目 / 单文件 256 MiB / 总量 512 MiB，失败回滚已写文件；加密的 7z/RAR 返回 415 `encrypted`（不支持密码解压），RAR 分卷不完整或损坏返回 415 `bad_archive`，RAR 字典上限 32 MiB |
| 批量下载 | 多选「打包下载」流式生成 ZIP（`POST /api/download-archive`，也支持 `tar.gz`），不落盘、不占闪存；压缩包内按所选名称保留目录结构，跳过符号链接与虚拟文件系统 |
| 安全 | 写/删/重命名/chmod 前统一经 `checkMutation`：`/proc` `/sys` `/dev` `/Plugin` `/status` 整棵子树禁止改动；`/` `/etc` `/usr` `/tmp` 等系统顶层目录禁止删除/重命名/改权限；插件自身 `RPKG_PKG_DIR` 受保护；`readonly` 只读模式（chmod 等拒绝，预览/下载仍可用）；上传文件名去路径穿越 |
| 配置 | `ui-schema.json`：`start_path`、`show_hidden`、`max_edit_kb`、`readonly` → `${RPKG_CONFIG_DIR}/main.json`，保存后宿主重启插件生效 |

### HTTP API（均位于反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,version,pluginVersion,arch,uptimeS}`（健康检查） |
| GET | `/api/meta` | 版本、快捷目录、配置、USB 状态、RPKG 环境 |
| GET | `/api/list?path=&show_hidden=&offset=&limit=` | 目录列表 + `disk{total,free}` + `readonly` |
| GET | `/api/search?path=&q=&show_hidden=&limit=` | 递归文件名搜索 → `{root,q,entries[{...Entry,rel}],total,scanned,truncated,timedOut,limit}` |
| GET | `/api/read?path=` | 读取文本（≤ `max_edit_kb`，UTF-8 且无 NUL） |
| GET | `/api/download?path=` | 下载（支持 Range） |
| GET | `/api/preview?path=` | 图片内联预览（白名单扩展名，`Content-Disposition: inline`，支持 Range，≤ 64 MiB） |
| POST | `/api/write` | `{path, content, encoding?}`，`encoding: "base64"` 可写二进制 |
| POST | `/api/mkdir` | `{path}` |
| POST | `/api/rename` | `{from, to, overwrite?}` |
| POST | `/api/chmod` | `{path, mode}`，`mode` 为 3–4 位八进制字符串（`"644"`/`"0644"`/`"4755"`）或整数 → `{ok,path,mode,octal}`（回读实际权限） |
| POST | `/api/delete` | `{paths:[...]}`，逐项结果；部分失败返回 207 |
| POST | `/api/upload?path=&overwrite=0\|1` | multipart，字段名 `file`（可多个）；同名冲突返回 207 `{"failed":[{"error":"exists"}]}` |
| POST | `/api/archive` | `{paths:[...], dest?, format?:"zip"\|"tar.gz", overwrite?}` → 生成压缩包（默认 dest 为第一项旁 `名称+扩展名`，多项为 `archive.zip`） |
| POST | `/api/download-archive` | `{paths:[...], format?:"zip"\|"tar.gz"}` → 以附件流式返回压缩包（单个为 `名称.zip`，多个为 `files.zip`） |
| POST | `/api/extract` | `{path, dest?, overwrite?}` → 解压 ZIP / tar.gz / tar / 7z / RAR4 / RAR5；默认 dest 为压缩包旁同名目录 |

错误统一为 `{"ok":false,"error":"<code>","message":"<中文说明>"}`，常见 `error`：`bad_path / bad_mode / not_found / forbidden / exists / not_dir / is_dir / parent_not_found / too_large / binary / bad_format / unsupported / encrypted / bad_archive / too_many / empty`。

## 构建

```bash
cd zte/linuxbox-filemgr
python build.py              # 默认 arm64 → dist/linuxbox-filemgr-arm64.rpkg
python build.py --arch amd64 # 仅用于本地/容器联调
```

需要本机有 Go（`go.mod` 要求 ≥ 1.26）与 Python 3（标准库 `lzma`/`tarfile`）。产物是**未压缩 tar**（RPKG 约定的 `.rpkg`），成员：`manifest.json`、`ui-schema.json`、`assets/icon.svg`、`bin/linuxbox-filemgr.xz`（`xz --lzma2=dict=2MiB --check=crc32`）。

第三方依赖（纯 Go，`CGO_ENABLED=0` 静态编译）：`github.com/bodgit/sevenzip v1.6.7`（7z 读取）、`github.com/nwaples/rardecode/v2 v2.4.7`（RAR4/RAR5 读取）。国内网络首次拉取建议 `GOPROXY=https://goproxy.cn,direct go mod download`。

## 本地运行与调试

```bash
# 1) 直接跑（Windows/Linux 均可，仅调试；Linux 上才有 statfs 容量）
go run ./cmd/linuxbox-filemgr   # 默认 127.0.0.1:19120
# 可用环境变量：LBX_LISTEN / LBX_START_PATH / LBX_MAX_EDIT_KB / RPKG_ADMIN_PORT / RPKG_USB_DATA_DIR ...

# 2) 模拟 ZTEPlus 宿主：解包 .rpkg，设 RPKG_* 环境变量后启动解出的二进制
tar -xf dist/linuxbox-filemgr-arm64.rpkg -C pkg && xz -dc pkg/bin/linuxbox-filemgr.xz > pkg/bin/linuxbox-filemgr && chmod +x pkg/bin/linuxbox-filemgr
RPKG_ADMIN_PORT=19120 RPKG_PKG_DIR=$PWD/pkg RPKG_CONFIG_DIR=$PWD/cfg RPKG_USB_DATA_DIR=$PWD/usbdata ./pkg/bin/linuxbox-filemgr
```

## 测试

- **Go 测试**：`go test ./...`（保护规则、上传文件名清洗、目录排序分页、配置解析、全部 HTTP 接口的增删改查/冲突/只读/二进制/超大文件，以及搜索命中/通配符/截断、ZIP 与 tar.gz 生成与内容、批量下载、解压、恶意 zip 路径穿越跳过、大小与条目上限；v0.3.0 新增 chmod 解析/往返/接口与保护、图片预览白名单/头/CSP/超大、7z 与 RAR4/RAR5 解压/加密/损坏用例）。
- **设备 E2E**（2026-12-29，ImmortalWrt 25.12 aarch64 测试机，`/tmp/lbx-fm` 模拟宿主）：**104/104 PASS** —— 包括 `.rpkg` 经 BusyBox `tar -xf` 解包、`xz -t` 校验、二进制独立启动监听 `127.0.0.1:19120`、全部接口、搜索（递归/通配符/截断/错误分支）、ZIP 与 tar.gz 压缩产物校验、解压（默认目录/覆盖冲突/tar.gz/恶意 zip 路径穿越跳过/415/403）、批量下载流式 ZIP 内容校验、只读模式下 archive/extract 拒绝与只读下预览仍可用、`main.json` 生效；v0.3.0 新增 `/api/preview`（200 + sha256 一致 + `inline` + `nosniff` + CSP sandbox、415/404/400）、`/api/chmod`（`modeNum` 回读、`600`/数字 `755`/目录 `0750` 经 `ls -l` 校验、`999`→400 `bad_mode`、`/etc`→403、符号链接→400 `unsupported`、只读→403）、7z / RAR4 / RAR5 解压产物与空目录校验、4 个加密包→415 `encrypted`、损坏 7z/RAR→415 `bad_archive`。
- **前端 UI 冒烟**（Playwright + Edge，模拟 `/api/v1/rpkg-ui/linuxbox-filemgr/` 反代前缀并接入真实 `theme.css`/`bridge.js`）：**102/102 PASS**，覆盖进入目录、新建/编辑/保存、脏数据拦截、重命名冲突、多文件上传与覆盖确认、选择条不引起列表位移、批量删除、搜索（结果相对路径、打开编辑、无匹配、返回目录）、压缩所选、批量下载 ZIP、解压与覆盖确认、亮/暗主题；v0.3.0 新增权限弹窗（复选框与八进制联动、非法输入拦截、保存后列表刷新）、图片预览（`naturalWidth×naturalHeight` 与 `360×180` 信息、经反代前缀加载、Esc/按钮关闭）、7z 与 RAR 行内解压。
- 实测：`linuxbox-filemgr-arm64.rpkg` **2,519,040 B**（未压缩 tar；原始二进制 8,257,696 B，xz 后 2,512,224 B，30.4%，sha256 `c52fd1125b33fd484f33f23286c2e7e770b0610295dfeb7b54ecf75f632c6812`；（v0.3.0 单进程改造后重测）相比 v0.2.0 的 2.10 MB 增加约 0.42 MB，来自 7z/RAR 解码依赖）；全量接口压测后 VmRSS ≈ **14.0 MB**（`memory_mb: 32` 余量充足）。

## 尚未包含（后续迭代）

- chown、十六进制预览、压缩格式 xz/bzip2；7z/RAR 分卷与密码解压（当前对加密包返回 415 `encrypted`，RAR 字典上限 32 MiB）；终端与定时任务（后续独立插件）。
- Lite（`armv5` / `/status` 单槽、包体 ≤ 4 MiB）变体：当前包 2.52 MB 未超，但需单独出 `arch: armv5` 二进制与实机验证。
- 发布配套：Ed25519 签名（`signature.sig`）、GitHub Release 资产命名 `linuxbox-filemgr-arm64.rpkg`、`zteplus-plugin` / `zteplus-cat-storage` 标签、真实中兴固件 + ZTEPlus 宿主内的安装/反代/热拔出联调。
