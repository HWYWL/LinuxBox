# linuxbox-filemgr — LinuxBox 文件管理 ZTEPlus RPKG 插件（Go 骨架）

LinuxBox「文件管理」按 ZTEPlus 插件生态重写的首个骨架版本（分支 `zte`，`v0.1.0`）：
纯 Go 标准库零依赖后端 + 内嵌原生前端，打成 RPKG v1.2 插件包，由 ZTEPlus 宿主负责安装、验签、守护、开机自启与反代；**不依赖 LuCI / Python / uci / opkg**。

> 状态：骨架可运行、可打包、接口与 UI 已联调通过；尚未在真实中兴原厂固件的 ZTEPlus 宿主里安装验证（本机无中兴真机）。

## 目录结构

```
zte/linuxbox-filemgr/
├── manifest.json        # RPKG 清单（id=linuxbox-filemgr，arch=arm64，entry_mode=xz_runtime，web_ui.auto_port）
├── ui-schema.json       # 宿主配置表单（start_path / show_hidden / max_edit_kb / readonly）
├── assets/icon.svg      # 插件图标
├── main.go              # 进程入口、信号处理、优雅退出
├── config.go            # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json
├── server.go            # HTTP 路由、JSON API、上传/下载、静态前端
├── fsops.go             # 目录列举（排序/隐藏文件/分页/符号链接）
├── protect.go           # 写操作保护规则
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

## 内置能力（v0.1.0 骨架）

| 类别 | 内容 |
|---|---|
| 浏览 | 目录列表（目录在前、名称不区分大小写排序）、隐藏文件过滤、符号链接标注、分页（默认 1000 / 页）、`statfs` 容量显示、快捷目录（`/`、`/tmp`、`/etc`、`/mnt`、插件数据、USB 数据、USB 存储） |
| 文本编辑 | 在线查看/编辑 UTF-8 文本（默认上限 512 KiB，可配 1–4096）；原子写入并保留原权限位；非文本返回 415、超大返回 413（界面转为「仅下载」） |
| 文件操作 | 新建文件夹、新建文件、重命名（可覆盖同名文件，目录不自动覆盖）、删除（单行/多选/递归）、下载（`attachment` + Range）、上传（多文件，同名先 207 提示，可确认覆盖） |
| 安全 | 写/删/重命名前统一经 `checkMutation`：`/proc` `/sys` `/dev` `/Plugin` `/status` 整棵子树禁止改动；`/` `/etc` `/usr` `/tmp` 等系统顶层目录禁止删除/重命名；插件自身 `RPKG_PKG_DIR` 受保护；`readonly` 只读模式；上传文件名去路径穿越 |
| 配置 | `ui-schema.json`：`start_path`、`show_hidden`、`max_edit_kb`、`readonly` → `${RPKG_CONFIG_DIR}/main.json`，保存后宿主重启插件生效 |

### HTTP API（均位于反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,version,pluginVersion,arch,uptimeS}`（健康检查） |
| GET | `/api/meta` | 版本、快捷目录、配置、USB 状态、RPKG 环境 |
| GET | `/api/list?path=&show_hidden=&offset=&limit=` | 目录列表 + `disk{total,free}` + `readonly` |
| GET | `/api/read?path=` | 读取文本（≤ `max_edit_kb`，UTF-8 且无 NUL） |
| GET | `/api/download?path=` | 下载（支持 Range） |
| POST | `/api/write` | `{path, content, encoding?}`，`encoding: "base64"` 可写二进制 |
| POST | `/api/mkdir` | `{path}` |
| POST | `/api/rename` | `{from, to, overwrite?}` |
| POST | `/api/delete` | `{paths:[...]}`，逐项结果；部分失败返回 207 |
| POST | `/api/upload?path=&overwrite=0\|1` | multipart，字段名 `file`（可多个）；同名冲突返回 207 `{"failed":[{"error":"exists"}]}` |

错误统一为 `{"ok":false,"error":"<code>","message":"<中文说明>"}`，常见 `error`：`bad_path / not_found / forbidden / exists / not_dir / is_dir / parent_not_found / too_large / binary / not_found`。

## 构建

```bash
cd zte/linuxbox-filemgr
python build.py              # 默认 arm64 → dist/linuxbox-filemgr-arm64.rpkg
python build.py --arch amd64 # 仅用于本地/容器联调
```

需要本机有 Go（≥1.23）与 Python 3（标准库 `lzma`/`tarfile`）。产物是**未压缩 tar**（RPKG 约定的 `.rpkg`），成员：`manifest.json`、`ui-schema.json`、`assets/icon.svg`、`bin/linuxbox-filemgr.xz`（`xz --lzma2=dict=2MiB --check=crc32`）。

## 本地运行与调试

```bash
# 1) 直接跑（Windows/Linux 均可，仅调试；Linux 上才有 statfs 容量）
go run .            # 默认 127.0.0.1:19120
# 可用环境变量：LBX_LISTEN / LBX_START_PATH / LBX_MAX_EDIT_KB / RPKG_ADMIN_PORT / RPKG_USB_DATA_DIR ...

# 2) 模拟 ZTEPlus 宿主：解包 .rpkg，设 RPKG_* 环境变量后启动解出的二进制
tar -xf dist/linuxbox-filemgr-arm64.rpkg -C pkg && xz -dc pkg/bin/linuxbox-filemgr.xz > pkg/bin/linuxbox-filemgr && chmod +x pkg/bin/linuxbox-filemgr
RPKG_ADMIN_PORT=19120 RPKG_PKG_DIR=$PWD/pkg RPKG_CONFIG_DIR=$PWD/cfg RPKG_USB_DATA_DIR=$PWD/usbdata ./pkg/bin/linuxbox-filemgr
```

## 测试

- **Go 测试**：`go test ./...`（保护规则、上传文件名清洗、目录排序分页、配置解析、全部 HTTP 接口的增删改查/冲突/只读/二进制/超大文件）。
- **设备 E2E**（2026-12-29，ImmortalWrt 25.12 aarch64 测试机，`/tmp/lbx-fm` 模拟宿主）：**55/55 PASS** —— 包括 `.rpkg` 经 BusyBox `tar -xf` 解包、`xz -t` 校验、二进制独立启动监听 `127.0.0.1:19120`、全部接口、文件权限保护、`main.json` 生效。
- **前端 UI 冒烟**（Playwright + Edge，模拟 `/api/v1/rpkg-ui/linuxbox-filemgr/` 反代前缀并接入真实 `theme.css`/`bridge.js`）：**53/53 PASS**，覆盖进入目录、新建/编辑/保存、脏数据拦截、重命名冲突、多文件上传与覆盖确认、选择条不引起列表位移、批量删除、亮/暗主题。
- 实测：`linuxbox-filemgr-arm64.rpkg` **1,976,320 B**（原始二进制 6,422,688 B，xz 后 1,960,796 B，30.5%）；空载 VmRSS ≈ **7.8 MB**（`memory_mb: 24` 余量充足）。

## 骨架尚未包含（后续迭代）

- 文件搜索、批量下载、压缩/解压、chmod/chown、图片/十六进制预览、终端与定时任务（后续独立插件）。
- Lite（`armv5` / `/status` 单槽、包体 ≤ 4 MiB）变体：当前包 1.9 MB 未超，但需单独出 `arch: armv5` 二进制与实机验证。
- 发布配套：Ed25519 签名（`signature.sig`）、GitHub Release 资产命名 `linuxbox-filemgr-arm64.rpkg`、`zteplus-plugin` / `zteplus-cat-storage` 标签、真实中兴固件 + ZTEPlus 宿主内的安装/反代/热拔出联调。
