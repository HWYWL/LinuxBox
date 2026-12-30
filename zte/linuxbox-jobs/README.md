# linuxbox-jobs — LinuxBox 定时任务 ZTEPlus RPKG 插件（Go 版 v0.1.0）

LinuxBox「定时任务」按 ZTEPlus 插件生态重写的版本（分支 `zte`，`v0.1.0`）：
纯 Go 标准库零第三方依赖的后端 + 内嵌原生前端，打成 RPKG v1.2 插件包，由 ZTEPlus 宿主负责安装、验签、守护、开机自启与反代；**不依赖 LuCI / Python / cron / uci / opkg**（自带进程内调度器）。

> 状态：调度器、三类动作、运行记录与界面已在本机单测 + OpenWrt aarch64 测试机 E2E + Playwright UI 冒烟通过；尚未在真实中兴原厂固件的 ZTEPlus 宿主里安装验证（本机无中兴真机）。

## 目录结构

```
zte/linuxbox-jobs/
├── manifest.json        # RPKG 清单（id=linuxbox-jobs，arch=arm64，entry_mode=xz_runtime，web_ui.auto_port，memory_mb=16）
├── ui-schema.json       # 宿主配置表单（enabled / default_timeout_s / backup_dir）
├── assets/icon.svg      # 插件图标
├── run.go               # Serve(ctx, getenv)：服务入口（加载配置 / HTTP 服务 / 调度器 / 优雅退出），独立插件与单进程共用
├── cmd/linuxbox-jobs/main.go     # 独立插件薄入口（package main：日志前缀、信号后调用 jobs.Serve）
├── config.go            # RPKG_* 环境变量 + ${RPKG_CONFIG_DIR}/main.json，默认备份目录推导
├── cron.go              # 5 段 Cron 解析、6 种调度类型校验/下次触发时间/中文描述
├── store.go             # 任务与运行记录模型、jobs.json/runs.json 原子持久化、调度循环、并发控制
├── actions.go           # 动作校验与执行：cmd（/bin/sh -c，进程组超时终止）、backup（tar.gz + 保留份数）、cleanup（过期文件，演练/保护目录）
├── proc_unix.go / proc_windows.go   # 命令进程组（Setpgid / 整组 SIGKILL）
├── server.go            # HTTP 路由、JSON API、校验、静态前端
├── server_test.go       # Go 单元 + httptest 接口测试
├── web/                 # 内嵌前端（index.html / app.js / style.css，全部 go:embed）
└── build.py             # 交叉编译 + xz(dict=2MiB, CRC32) + 打 .rpkg
```

## 与 ZTEPlus 宿主的契约

- **清单**：`kind: service`、`arch: arm64`、`entry: bin/linuxbox-jobs`、`entry_mode: xz_runtime`、`web_ui.auto_port: true`（宿主注入 `RPKG_ADMIN_PORT`）、`requires.storage: "usb_preferred"`、`healthcheck.http_path: /api/health`、`mcp.expose_status: true`、`memory_mb: 16`。
- **环境变量**：读取 `RPKG_ID / VERSION / PKG_DIR / CONFIG_DIR / DATA_DIR / RUNTIME_DIR / USB_DIR / USB_DATA_DIR / ADMIN_PORT / LAN_IP / HW_TIER / STORAGE_TIER / HOST_VERSION`。
- **数据落盘**：`${RPKG_DATA_DIR}/jobs.json`（任务定义 + 最近运行状态）、`runs.json`（最近 100 条运行记录，单条输出上限 2048 字符）；写入均为临时文件 + 原子 rename；损坏的 `jobs.json` 会被忽略并另存为 `jobs.json.corrupt`。
- **默认备份目录**：`ui-schema` 的 `backup_dir` > `RPKG_USB_DATA_DIR/backups` > `${RPKG_DATA_DIR}/backups`。
- **反代与主题**：前端只走相对路径 `api/...`；跟随宿主 `theme.css`/`bridge.js`（亮/暗主题、iframe 高度同步），宿主未提供时也能独立运行。

## 内置能力（v0.1.0）

| 类别 | 内容 |
|---|---|
| 调度方式 | `interval` 固定间隔（1–10080 分钟，对齐分钟）、`daily` 每天 `HH:MM`、`weekly` 每周多选（周一–周日）+ `HH:MM`、`monthly` 每月多日（1–31，超出当月天数按月末）+ `HH:MM`、`boot` 插件启动后延迟 N 秒（0–3600，每次进程启动只触发一次）、`cron` 标准 5 段（分 时 日 月 周；支持 `* , - /`、英文月/周缩写、`7`=周日、日与周同时限定时取「或」） |
| 执行命令 `cmd` | `/bin/sh -c` 执行（Windows 调试为 `cmd /C`），超时 5–600 秒（默认取 `default_timeout_s`），超时按进程组整组 SIGKILL；合并 stdout/stderr，保留前 8 KiB 并注明截断；注入 `LBX_JOB_ID / LBX_JOB_NAME / LBX_DATA_DIR / LBX_BACKUP_DIR`；工作目录为数据目录 |
| 备份目录 `backup` | 将源文件/目录打包为 `tar.gz`（默认文件名 `前缀-YYYYMMDD-HHMMSS.tar.gz`），保留目录结构与权限/时间，跳过符号链接与设备文件，目标目录在源内时自动跳过；上限 20000 条目 / 512 MiB；`keep`（0–100，0=不清理）只清理同前缀旧备份；先写临时文件再 rename |
| 清理过期文件 `cleanup` | 按通配符（默认 `*`）与 `olderDays`（1–3650）删除普通文件，可选递归、可选 `dryRun` 演练；仅删普通文件，不跟随符号链接；`/`、`/etc` `/usr` `/bin` `/sbin` `/lib*` `/proc` `/sys` `/dev` `/overlay` `/rom` `/boot` `/www` `/Plugin` `/status` 及其子树拒绝，插件自身数据目录 / USB 数据目录 / 备份目录例外；输出最多列出 50 个文件 |
| 运行记录 | 每次执行（定时 `schedule` / 手动 `manual`）记录时间、耗时、成功/失败、退出码、摘要与输出；最多保留 100 条；界面按任务查看最近 20 条，任务行显示上次结果与相对时间 |
| 并发与状态 | 同一任务运行中再次触发返回 409 `running`；调度到点先推进下一次触发时间再执行，避免重复触发；停机期间错过的任务不补跑；`enabled: false` 时仅禁止自动调度，仍可手动运行 |
| 配置 | `ui-schema.json`：`enabled`（默认 true）、`default_timeout_s`（5–600，默认 60）、`backup_dir`（留空 = 自动）→ `${RPKG_CONFIG_DIR}/main.json`，保存后宿主重启插件生效 |

### HTTP API（均位于反代前缀之后）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | `{ok,id,version,pluginVersion,arch,uptimeS}`（健康检查） |
| GET | `/api/meta` | 版本、当前时间/时区、调度器状态、`config{enabled,defaultTimeoutS,backupDir,backupDirCustom}`、`dirs`、`env` |
| GET | `/api/jobs` | `{ok,now,jobs[{...Job,running,scheduleText,actionText}],total}`（含已计算好的 `nextRunAt`） |
| POST | `/api/jobs` | 创建任务 `{name, enabled?, schedule{...}, action{...}}` → 201 `{ok, job}` |
| PUT | `/api/jobs/{id}` | 更新任务（保留 `createdAt` 与最近运行状态，重算 `nextRunAt`） |
| DELETE | `/api/jobs/{id}` | 删除任务及其运行记录 |
| POST | `/api/jobs/{id}/run` | 立即运行一次（不影响调度）→ 202 `{ok,started,id}`；运行中 409 `running`；不存在 404 |
| GET | `/api/runs?job=&limit=` | 运行记录（新的在前，默认 50，最大 200）→ `{ok,now,runs[{jobId,jobName,actionType,trigger,startedAt,durationMs,ok,exitCode,message,output}],count}` |

`schedule` 形状：

```json
{"type":"interval","minutes":30}
{"type":"daily","time":"03:30"}
{"type":"weekly","time":"04:00","weekdays":[1,3,5]}
{"type":"monthly","time":"02:00","days":[1,31]}
{"type":"boot","delayS":60}
{"type":"cron","cron":"*/10 * * * *"}
```

`action` 形状：

```json
{"type":"cmd","command":"echo hi","timeoutS":60}
{"type":"backup","source":"/etc/config","dest":"","prefix":"backup","keep":5}
{"type":"cleanup","dir":"/tmp","pattern":"*.log","olderDays":7,"recursive":true,"dryRun":false}
```

错误统一为 `{"ok":false,"error":"<code>","message":"<中文说明>"}`，常见 `error`：`bad_json / bad_name / bad_schedule / bad_action / not_found / running`。

## 构建

```bash
cd zte/linuxbox-jobs
python build.py              # 默认 arm64 → dist/linuxbox-jobs-arm64.rpkg
python build.py --arch amd64 # 仅用于本地/容器联调
```

需要本机有 Go（≥ 1.24，`go.mod` 无第三方依赖）与 Python 3（标准库 `lzma`/`tarfile`）。产物是**未压缩 tar**（RPKG 约定的 `.rpkg`），成员：`manifest.json`、`ui-schema.json`、`assets/icon.svg`、`bin/linuxbox-jobs.xz`（`xz --lzma2=dict=2MiB --check=crc32`）。

## 本地运行与调试

```bash
# 1) 直接跑（Windows/Linux 均可；Windows 上命令由 cmd /C 执行）
go run ./cmd/linuxbox-jobs      # 默认 127.0.0.1:19130
# 可用环境变量：LBX_LISTEN / LBX_DATA_DIR / LBX_BACKUP_DIR / RPKG_ADMIN_PORT / RPKG_USB_DATA_DIR ...

# 2) 模拟 ZTEPlus 宿主：解包 .rpkg，设 RPKG_* 环境变量后启动解出的二进制
tar -xf dist/linuxbox-jobs-arm64.rpkg -C pkg && xz -dc pkg/bin/linuxbox-jobs.xz > pkg/bin/linuxbox-jobs && chmod +x pkg/bin/linuxbox-jobs
RPKG_ADMIN_PORT=19130 RPKG_PKG_DIR=$PWD/pkg RPKG_DATA_DIR=$PWD/data RPKG_CONFIG_DIR=$PWD/cfg RPKG_USB_DATA_DIR=$PWD/usbdata ./pkg/bin/linuxbox-jobs
```

## 测试

- **Go 测试**：`go test ./...`（12 组：Cron 解析与下次触发、6 种调度规范化/描述/`nextRun`、动作校验、清理目录保护、`main.json` 与默认目录推导、任务 CRUD/运行/记录 API、持久化与损坏文件、命令成功/失败/环境变量/输出截断、进程组超时终止、备份 tar.gz 内容/保留份数/自包含/默认目录/缺失源、清理演练/递归/通配符/异常、调度循环 boot 与 interval、并发冲突、运行中删除）。Linux 专属用例（清理目录保护、进程组超时、并发窗口）在 Windows 上自动跳过。
- **设备 E2E**（2026-12-29，ImmortalWrt 25.12 aarch64 测试机，`/tmp/lbx-jobs` 模拟宿主）：**96/96 PASS** —— `.rpkg` 经 BusyBox `tar -xf` 解包、`xz -t`、独立启动监听 `127.0.0.1:19130`、meta/静态资源/14 组非法创建校验、任务创建/更新/删除与 404、命令成功/失败退出码/5 秒超时（子进程随进程组终止无残留）、备份（归档内容、跳过符号链接、保留份数清理、默认 USB 目录、缺失源）、清理（演练/实际/递归/通配符保护 `/etc` `/proc` `/` `/Plugin`）、boot 任务由调度器自动触发一次后 `nextRunAt` 清空、运行中再次运行 409、`jobs.json`/`runs.json` 落盘与无 `.tmp` 残留、重启后状态恢复、`main.json`（`enabled=false` 不自动触发但可手动、默认超时 30、自定义 `backup_dir`）、`jobs.json` 损坏回退并保留 `.corrupt`、SIGTERM 优雅退出。
- **前端 UI 冒烟**（Playwright + Edge，模拟 `/api/v1/rpkg-ui/linuxbox-jobs/` 反代前缀并接入真实 `theme.css`/`bridge.js`）：**81/81 PASS**，覆盖初始空态、新建每天任务、空名称/每周未选日拦截、服务端通配符错误回显、立即运行与完成提示、运行记录弹窗（成功/手动/退出码/输出）、编辑为 Cron、备份任务（默认目录 placeholder、保留份数摘要、归档落盘）、清理演练任务（开机后延迟、演练输出、文件未被删）、编辑回填、停用、删除确认（取消/确认）、刷新提示、全部请求走相对路径、亮/暗主题与无控制台错误。
- 实测：`linuxbox-jobs-arm64.rpkg` **2,048,000 B**（原始二进制 6,684,832 B，xz 后 2,038,384 B，30.5%，sha256 `7b1d50a434ec2805d5d7d8d98913dd6ff68d4be47309301d3f9475c5aab0172a`；单进程改造后重测）；全量接口压测后 VmRSS ≈ **10.3 MB**（`memory_mb: 16` 余量充足）。

## 尚未包含（后续迭代）

- 任务执行并发上限/全局开关以外的限流、错过任务的补跑策略、任务导入导出、一键模板（清理 `/tmp`、备份配置到 USB 等预设）。
- 命令动作的账号降权或白名单；`backup` 的增量/差异备份与远程推送；`cleanup` 的空目录清理。
- 独立终端（`linuxbox-terminal`）、Lite（`armv5`）变体、Ed25519 签名与 GitHub Release 资产发布、真实中兴固件 + ZTEPlus 宿主内的安装/反代/自启联调。
