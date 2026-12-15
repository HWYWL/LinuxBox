# Changelog

## v0.2.1 (2026-12-15)

支持 OpenWrt 24.x / 25.x（opkg / apk）与 x86_64 / ARM 多架构。

- 宿主兼容：自动识别 OpenWrt 24.x（opkg）与 25.x（apk-tools 3），安装器/页面/CLI 均按宿主包管理器处理依赖；25.12 下自动补齐 `ca-bundle`、先移除冲突的 `ip-tiny` 再装 `ip-full`
- 架构支持：`x86_64`（amd64/x86_64）、`aarch64`（arm64/aarch64）、`armv7`（Ubuntu armhf + Alpine armv7）、`armv6`（仅 Alpine armhf）、32 位 `x86`（仅 Alpine x86）；未知架构明确报错
- 镜像目录为每个架构补充真实 SHA256 与文件大小（Ubuntu 24.04.5 / 22.04.5 armhf，Alpine 3.22.8 / 3.20.9 的 armv7 / armhf / x86）
- 页面：页脚显示宿主架构；仅 Alpine 可用时只展示 Alpine 并提示原因；`info` JSON 增加 `arch_label` 与 `host.pkgmgr`
- 验证：OpenWrt 24.10.8 x86_64 全新重装 Ubuntu 24.04.5 成功；OpenWrt 25.12.4 chroot（apk 3.0.5）完整安装 Alpine 3.22.8 并通过 SSH 登录

## v0.2.0 (2026-12-15)

LuCI 可视化管理页面 + 多系统安装。

- 新增 LuCI 页面 `服务 → LinuxBox 子系统`（view `linuxbox/main`，ACL `luci-app-linuxbox`）：
  - Hero 状态区：运行状态、当前系统、独立 IP、`ssh root@IP`、网关、运行时长、SSH 状态
  - 4 个实时仪表：磁盘圆环、内存圆环、CPU 实时折线、rootfs 占用圆环
  - 系统卡片（Ubuntu / Alpine，预留 Debian / Arch）+ 版本卡片
  - 选完确认即后台安装：百分比、步骤条、终端日志、取消任务，页面自动轮询刷新
  - root 密码修改（显示切换 + 强度条）、启动/停止/重启/刷新/卸载
  - 视觉：模块间距统一 16px；全页面纯色扁平配色（无渐变、无光晕），支持 Maofan 浅色/深色模式
- 新增镜像目录 `catalog.sh` 与镜像元数据：Ubuntu 24.04.5 / 22.04.5、Alpine 3.22.8 / 3.20.9（amd64/arm64 或 x86_64/aarch64，内置 SHA256 与备用镜像）
- `linuxbox` 新增命令：`catalog`、`info`（JSON）、`install`、`install-stop`、`passwd`
- `install.sh` 支持 `--os` / `--ver` / `--reinstall` / `--password-file`：任意系统/版本切换与同系统重装；后台任务状态写入 `/tmp/run/linuxbox/job` 与 `job.log`
- 子系统 `/dev` 改为独立 `tmpfs` + `mknod` 设备节点（null/zero/full/random/urandom/tty/console + fd/std* 软链），`/dev/pts` 独立 `devpts`（`ptmxmode=666`），不再 bind 宿主精简 `/dev`
- 挂载改为“先清理再重建”并自检设备节点与 `/proc` 可见性，避免旧版本残留挂载（如 512k noexec 的 `/dev`）被沿用；`unmount_rootfs` 循环卸载重复挂载点
- 修复 Alpine 软件源地址缺少 `v` 前缀导致镜像 404（apk 将 404 报为 `No such file or directory`）的问题；Alpine 源改用阿里云 HTTPS
- 修复下载进度在文件尚未创建时的 `wc -c` 报错
- LuCI 页面挂在 `admin/services/linuxbox`，解包安装后自动清理 LuCI 缓存并重载 rpcd
- LuCI 页面配色统一为 Maofan 主题色板：强调色 `#18a3ba` 青色、主色 `#2c2f34` 深灰、橙/绿/红状态色，卡片与文字沿用 `--mf-*` 变量；浅色模式下顶部 Hero、安装进度面板与终端日志均为浅色卡片，深色模式（`html[data-darkmode="true"]`）自动切回深色样式

## v0.1.0 (2026-12-15)

首个可用版本。

- 新增 `linuxbox` 管理命令：`start / stop / restart / status / ip / shell / exec / uninstall`
- 通过独立 network namespace + veth（接入 `br-lan`）为子系统获取同网段 DHCP 独立 IP，端口空间与 OpenWrt 隔离
- 自动安装依赖 `ip-full`、`kmod-veth`、`curl`；按架构下载并 SHA256 校验 Ubuntu Base 24.04.5（amd64 / arm64）
- 在子系统内自动配置清华 apt 源，安装 `openssh-server`、`iproute2`、`curl`、`ca-certificates`、`iputils-ping`
- 自动同步 OpenWrt root 密码哈希到 Ubuntu，支持直接 `ssh root@<IP>`
- 内置 `udhcpc` 回调脚本，获取地址后自动写入子系统 `/etc/resolv.conf`
- 卸载时完整清理进程、挂载点、netns、veth 与文件；重复安装保留 rootfs 并清理重建网络
- 开机自启 `/etc/init.d/linuxbox`（S99）
- 在 OpenWrt 24.10.8 x86_64 虚拟机完成安装、SSH、端口隔离、卸载重装、整机重启验证
