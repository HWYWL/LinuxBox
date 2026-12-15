# LinuxBox — OpenWrt 上的完整 Linux 子系统（独立 IP + LuCI 面板）

在 OpenWrt / iStoreOS 上一键安装一个**带独立局域网 IP 的完整 Linux 用户态**，并提供 LuCI 可视化管理页面：选择系统 → 确认 → 自动安装 → 直接 SSH。

它共享 OpenWrt 内核，但拥有独立的网络命名空间、端口空间和根文件系统，可以直接 `apt` / `apk` 安装主流 Linux 软件，不再受 OpenWrt 精简生态的限制。

> 安装包：`dist/linuxbox-0.2.1.run`（自解压，安装后即可 SSH 登录，全程无需手工配置网络）

## 支持的宿主环境

| 宿主 | 包管理 | 说明 |
|---|---|---|
| OpenWrt 24.x（24.10 实测） / iStoreOS | `opkg` | 自动安装 `ip-full`、`kmod-veth`、`curl` 等依赖 |
| OpenWrt 25.x（25.12.4 实测） | `apk`（apk-tools 3） | 自动识别 apk 宿主，处理 `ip-full` 与 `ip-tiny` 的替代关系，补齐 `ca-bundle` / `ca-certificates` |

| 宿主架构（`uname -m`） | 可选子系统 |
|---|---|
| `x86_64` / `amd64` | Ubuntu 24.04 / 22.04（amd64）、Alpine 3.22 / 3.20（x86_64） |
| `aarch64` / `arm64` | Ubuntu 24.04 / 22.04（arm64）、Alpine 3.22 / 3.20（aarch64） |
| `armv7l` / `armv7` | Ubuntu 24.04 / 22.04（armhf）、Alpine 3.22 / 3.20（armv7） |
| `armv6l` / `armv6` | Alpine 3.22 / 3.20（armhf）——Ubuntu Base 无该架构镜像 |
| `i686` / `i386` | Alpine 3.22 / 3.20（x86）——Ubuntu Base 无 32 位 x86 镜像 |

## 支持的系统

| 系统 | 版本 | 包管理 | 架构 | 体积（下载 / 安装后） |
|---|---|---|---|---|
| Ubuntu 24.04 LTS | 24.04.5 | apt | amd64 / arm64 / armhf | ~27–29 MB / ~430 MB |
| Ubuntu 22.04 LTS | 22.04.5 | apt | amd64 / arm64 / armhf | ~26–28 MB / ~360 MB |
| Alpine Linux | 3.22.8 | apk | x86_64 / aarch64 / armv7 / armhf / x86 | ~3.0–3.8 MB / ~30 MB |
| Alpine Linux | 3.20.9 (LTS) | apk | x86_64 / aarch64 / armv7 / armhf / x86 | ~2.9–3.8 MB / ~28 MB |

所有镜像下载后均校验内置 SHA256；下载源失败自动切换备用镜像（清华 / 阿里云 / 官方）。不在支持列表的架构（如 `riscv64`）会直接提示不支持，不会下载错误镜像。

## 特性

- **LuCI 页面**（`服务 → LinuxBox 子系统`）：实时仪表盘（CPU 折线、内存/磁盘/rootfs 占用环）、系统与版本卡片、安装进度与终端日志、root 密码修改、启动/停止/重启/卸载。
- **选完即装**：选择系统与版本 → 确认 → 后台立即开始安装，页面实时显示百分比、步骤条与日志，可随时取消。
- **可换系统、可重装**：换系统 / 换版本 / 同系统重装都走同一套自动流程（停止旧实例 → 清理挂载 → 重新下载解压 → 重建网络 → 安装 SSH → 启动）。
- **独立 IP**：通过 DHCP 从局域网获取与 OpenWrt 同网段的独立 IPv4 地址，无需 NAT、无需端口映射。
- **端口完全隔离**：子系统内的 22/80/443/53 与 OpenWrt 宿主的同号端口互不冲突（例如子系统跑 nginx:80，宿主 LuCI 仍然正常）。
- **与局域网双向互通**：OpenWrt 宿主、其他电脑/手机都能直接访问子系统 IP；子系统也能访问外网。
- **root 密码**：安装后同步 OpenWrt root 密码；之后可在页面或 CLI 单独修改子系统 root 密码（不影响 OpenWrt）。
- **卸载干净、重装不冲突**：卸载时结束命名空间内进程、卸载挂载点、删除 netns 与 veth、移除页面与文件；重装时先清理残留再重建，MAC 固定不会抢占其他设备地址。
- **开机自启**：`/etc/init.d/linuxbox`（S99）在 `br-lan` 就绪后自动恢复网络与 sshd。
- **升级不丢系统**：重复运行安装包默认只升级程序与修复配置，不会覆盖已有 rootfs；`--reinstall` 才会清空重装。

## 快速使用

```sh
# 安装 / 升级（在 OpenWrt 上以 root 运行）
sh linuxbox-0.2.1.run

# 安装或切换到指定系统（命令行）
sh linuxbox-0.2.1.run --os alpine --ver 3.22.8
sh linuxbox-0.2.1.run --os ubuntu --ver 22.04.5 --reinstall

# 查看状态与 IP
linuxbox status
linuxbox ip

# 直接 SSH 登录（密码与 OpenWrt root 相同，之后可在页面单独修改）
ssh root@<子系统IP>

# 进入终端 / 执行命令
linuxbox shell
linuxbox exec "apt-get update && apt-get install -y nginx"
linuxbox exec "nginx"

# 修改子系统 root 密码
linuxbox passwd 'NewPassword'

# 后台安装 / 重装（与页面使用同一入口）
linuxbox install ubuntu 22.04.5 '' 1
linuxbox install-stop

# 停止 / 启动 / 重启（停止不会删除 rootfs）
linuxbox stop
linuxbox start
linuxbox restart

# 卸载并清理虚拟网络与数据目录
sh linuxbox-0.2.1.run --uninstall
# 或
linuxbox uninstall            # 加 --keep-data 保留 /opt/linuxbox
```

LuCI 页面位于 **服务 → LinuxBox 子系统**（`/cgi-bin/luci/admin/services/linuxbox`）。安装/升级后首次访问需重新登录 LuCI 以刷新菜单与 ACL。

## 工作原理

```
                 局域网 192.168.x.0/24
                          │
                 ┌────────┴────────┐
                 │    br-lan 网桥   │  OpenWrt 192.168.x.1
                 └────────┬────────┘
                          │ lb-host（仅作桥成员，不配 IP）
                    veth 虚拟网线
                          │ lb-linux（netns: linuxbox，MAC 02:4c:42:xx:xx:xx）
                 ┌────────┴────────┐
                 │  独立 netns      │
                 │  Ubuntu / Alpine │  192.168.x.y（DHCP 获取）
                 │  sshd / nginx…   │  /opt/linuxbox/rootfs
                 └─────────────────┘
```

- `ip netns add linuxbox` 创建独立网络命名空间（独立网卡、IP、路由表、socket 端口空间）。
- 一对 veth 虚拟网线：宿主端 `lb-host` 加入 `br-lan`，对端 `lb-linux` 放入 netns。
- netns 内运行 `udhcpc`（使用项目自带的 `udhcpc.script`），从 OpenWrt 的 dnsmasq 获取局域网 IP、网关和 DNS，并写入子系统 `/etc/resolv.conf`。
- chroot 运行 rootfs。**每次启动都先清理再强制重建挂载**：`/proc`、`/sys` 为 proc/sysfs；`/dev` 为独立 `tmpfs` 并 `mknod` 出完整设备节点（`null/zero/full/random/urandom/tty/console` 及 `fd/std*` 软链），不 bind 宿主精简 `/dev`；`/dev/pts` 为独立 `devpts`（`ptmxmode=0666`）。挂载后会自检设备节点与 `/proc` 是否真实可见，否则回滚报错。
- 子系统内安装 `openssh-server`、`iproute2`、`curl` 等基础包并启动 `sshd`；Ubuntu 用清华 apt 源，Alpine 用阿里云 HTTPS 源（路径必须带 `v` 前缀，如 `alpine/v3.22/main`）。
- root 密码：安装时从 OpenWrt `/etc/shadow` 同步哈希；之后由 `linuxbox passwd` 或页面通过子系统内 `chpasswd` 单独设置。

### 卸载重装不冲突的机制

| 风险点 | 处理方式 |
|---|---|
| 残留 netns / veth 导致创建失败 | `start` 前先 `cleanup_net`：结束 netns 内进程 → 删 `lb-host`/veth → `ip netns del` → 清理 `/var/run/netns` 残留 |
| 进程占用挂载点 | 先 `kill -TERM` → 超时 `kill -KILL` netns 内全部进程；再循环 `umount`（失败时 lazy umount）直到 `/proc/mounts` 干净 |
| 旧版本挂载残留（如 512k noexec 的 `/dev`） | 不再用“已挂载就跳过”，启动时强制卸载并重建，且挂载后做可见性自检 |
| DHCP 地址冲突 | MAC 由 `br-lan` MAC 确定性派生并保存在 UCI 配置中（`02:4c:42:xx:xx:xx`，本地管理地址）；同一设备重装仍是同一 MAC，DHCP 只会分配给它自己的租约；卸载后网卡消失，不会占用地址或产生 ARP 冲突 |
| 端口与 OpenWrt 冲突 | netns 拥有独立协议栈；OpenWrt 的 22/80/443/53 与子系统内的同号端口互不影响 |
| 与宿主/局域网互通 | veth 桥接到 `br-lan`，二层直通；不使用 macvlan，因此没有“宿主无法访问容器 IP”的问题 |
| 开机后未恢复 | init 脚本注册 S99，在 network/dnsmasq 之后执行 `linuxbox start`；即使 boot 时 DHCP 慢，等几秒也会拿到地址 |

## 实测记录

### OpenWrt 24.10.8 x86_64 虚拟机（`192.168.101.1`，opkg，2GB 内存，8.5GB 磁盘）

| 测试项 | 结果 |
|---|---|
| 全新安装 Ubuntu 24.04.5 | 自动装依赖、下载校验、建网、装 SSH 全部成功，约 45s；获得 `192.168.101.200/24` |
| 全新安装 Alpine 3.22.8 | 下载 3.6MB 校验通过，`apk update` + 装 openssh-server/iproute2/curl 成功，SSH 正常 |
| 全新安装 Ubuntu 22.04.5（从 Alpine 切换） | 成功切换，`/etc/os-release` 为 Ubuntu 22.04.5 LTS，apt 可用，SSH 密码同步为 OpenWrt root 密码 |
| 同系统强制重装（Ubuntu 22.04.5） | 清空重装成功，IP 不变，SSH 正常 |
| 修改 root 密码 | `linuxbox passwd` 后用新密码 SSH 登录成功，OpenWrt 侧密码不受影响 |
| 停止 / 启动 | 停止后 netns、veth、全部挂载点清理干净；启动后拿到同一 IP，SSH 恢复 |
| 卸载后全新安装 | `linuxbox uninstall` 删除文件、配置、页面、netns、veth；重新安装成功，无网络冲突 |
| 端口隔离 | OpenWrt `.1:22` 为 Dropbear，子系统 `.200:22` 为 OpenSSH；子系统内 nginx:80 不影响宿主 LuCI |
| 整机重启 | 开机约 20s 后 `S99linuxbox` 自动启动并拉起 sshd，SSH 恢复 |

> 说明：在 Hyper-V 测试环境中，需要为虚拟机接入 `OWRT-LAN` 的网卡开启 **MAC 地址欺骗**，否则 Hyper-V 交换机会丢弃子系统独立 MAC 的帧。物理 OpenWrt 设备无此限制。

### OpenWrt 25.12.4 兼容性验证（`apk` 3.0.5 / apk-tools 3）

用官方 `openwrt-25.12.4-x86-64-rootfs.tar.gz` 在同一台测试机上建立 chroot 环境验证（完整使用 25.12 的 apk、ip-full、curl、busybox 与 uci）：

| 测试项 | 结果 |
|---|---|
| 包管理器识别 | 安装器识别为 `apk` 宿主（`pkgmgr=apk`），`apk update/add` 正常，自动补齐 `ca-bundle` |
| 依赖安装 | `apk add ip-full` 成功（25.12 中 `ip-tiny` 与 `ip-full` 冲突时先移除，失败再回退） |
| 在 25.12 环境安装 Alpine 3.22.8 | 下载校验、解压、建 netns/veth、DHCP 获取 `192.168.101.200/24`、`apk add openssh-server iproute2 curl ca-certificates`、root 密码设置全部成功 |
| SSH 登录 | 用 25.12 环境下的 `linuxbox passwd` 改密码后，`ssh root@192.168.101.200` 登录 Alpine 3.22.8 成功 |

### ARM / 32 位支持验证

- 内置目录在 `x86_64` / `aarch64` / `armv7l` / `armv6l` / `i686` 下逐一生成并校验 JSON；`riscv64` 等未知架构正确返回不支持。
- 各架构镜像（Ubuntu 24.04/22.04 armhf、Alpine 3.22/3.20 的 armv7/armhf/x86）均已从实际使用的清华 / 阿里云镜像站下载并核对内置 SHA256 与文件大小，ELF 架构与 `os-release` 校验一致。
- 页面在“仅 Alpine 架构”（如 armv6）下自动只展示 Alpine、默认选中 Alpine，并显示不支持 Ubuntu 的原因提示。
- 未在 ARM 实体路由器上做整机实测；架构相关代码路径通过镜像内容、目录映射与安装器逻辑验证。

## 系统要求

- OpenWrt 24.x（opkg）或 25.x（apk）/ iStoreOS；需要 `br-lan` 网桥和 dnsmasq DHCP 服务器
- 架构：`x86_64` / `aarch64` / `armv7`（Ubuntu + Alpine）、`armv6` / 32 位 `x86`（仅 Alpine）
- 内核：支持 network namespace 与 veth（`kmod-veth` 可由安装器自动安装）
- 存储：数据目录默认 `/opt/linuxbox`，建议 ≥ 700MB 可用（Alpine 约 250MB、Ubuntu 约 600MB）
- 内存：建议 ≥ 1GB
- 镜像源：Ubuntu（清华 / 官方）、Alpine（清华 / 阿里云 / 官方），自动回退

## 构建

```sh
sh build.sh
# 产物：dist/linuxbox-<VER>.run 与对应 .sha256
```

版本号在 `src/header.sh` 的 `VER=`，构建时自动同步到组件的 `VERSION=`。

## 项目结构

```
src/
  header.sh                          # .run 自解压头（安装 / --uninstall）
  payload/
    etc/init.d/linuxbox              # 开机自启（S99）
    usr/sbin/linuxbox                # 主命令：start/stop/exec/passwd/install/info/catalog/uninstall
    usr/libexec/linuxbox/
      install.sh                     # 依赖、下载校验、解压、装 sshd、密码、进度任务
      catalog.sh                     # 镜像目录（系统 / 版本 / 镜像地址 / SHA256 / 大小）
      udhcpc.script                  # netns 内 DHCP 回调：配 IP/路由/DNS
      config.default                 # UCI 默认配置（data_dir、接口名、MAC、os/ver 等）
    usr/share/luci/menu.d/luci-app-linuxbox.json     # 菜单注册
    usr/share/rpcd/acl.d/luci-app-linuxbox.json      # ACL 授权
    www/luci-static/resources/view/linuxbox/main.js  # LuCI 页面
    www/luci-static/resources/app-icons/linuxbox.svg # 图标
build.sh
dist/                                # 构建产物
```

## 配置项（`/etc/config/linuxbox`）

| 选项 | 默认值 | 说明 |
|---|---|---|
| `data_dir` | `/opt/linuxbox` | 数据目录（rootfs 位于 `$data_dir/rootfs`） |
| `namespace` | `linuxbox` | 网络命名空间名称 |
| `host_if` | `lb-host` | 宿主侧 veth 名称 |
| `guest_if` | `lb-linux` | netns 内 veth 名称 |
| `lan_if` | `br-lan` | 接入的局域网网桥 |
| `mac` | 自动派生 | 子系统 MAC（`02:4c:42:` + br-lan MAC 后三段） |
| `dhcp_timeout` | `25` | DHCP 等待秒数 |
| `os` / `ver` / `family` | 自动记录 | 当前已装系统及版本（页面据此展示“已安装”） |
| `custom_password` | `0` / `1` | 是否已单独设置过子系统 root 密码 |

修改后执行 `linuxbox restart` 生效。

## 已知限制与后续计划

- 共享 OpenWrt 内核：不能在子系统内加载内核模块或换内核；`uname -r` 显示 OpenWrt 内核版本；UTS 主机名暂与宿主共享。
- 仅自动启动 `sshd`；其他服务可通过 `linuxbox exec` 手动启动（后续可加 supervisor / rc 脚本机制）。
- 仅 IPv4 DHCP 状态展示。
- 尚未在 ARM 实体路由器上整机实测（镜像校验、架构映射与目录/逻辑已验证）。
- 规划中：Debian / Arch 支持（页面已预留占位卡）、iStore 上架、opkg/apk 包构建、ARM 实体机实测。

## License

MIT
