# LinuxBox — OpenWrt 上的完整 Linux 子系统

在 OpenWrt / iStoreOS 上一键安装一个**带独立局域网 IP 的完整 Ubuntu 24.04 用户态**。它共享 OpenWrt 内核，但拥有独立的网络命名空间、端口空间和根文件系统，可以直接 `apt` 安装主流 Linux 软件，不再受 OpenWrt 精简生态的限制。

> 安装包：`dist/linuxbox-0.1.0.run`（自解压，安装后即可 SSH 登录，全程无需手工配置网络）

## 特性

- **一键安装**：自动安装依赖（`ip-full`、`kmod-veth`、`curl`）、下载并校验 Ubuntu Base rootfs、创建虚拟网络、安装 OpenSSH。
- **独立 IP**：通过 DHCP 从局域网获取与 OpenWrt 同网段的独立 IPv4 地址，无需 NAT、无需端口映射。
- **端口完全隔离**：子系统内的 22/80/443/53 与 OpenWrt 宿主的同号端口互不冲突（例如子系统跑 nginx:80，宿主 LuCI 仍然正常）。
- **与局域网双向互通**：OpenWrt 宿主、其他电脑/手机都能直接访问子系统 IP；子系统也能访问外网。
- **卸载干净、重装不冲突**：卸载时自动结束命名空间内进程、卸载挂载点、删除 netns 与 veth；重装时先清理残留再重建，MAC 固定不会抢占其他设备地址。
- **开机自启**：`/etc/init.d/linuxbox`（S99）在 `br-lan` 就绪后自动恢复网络与 sshd。
- **保留 rootfs**：重复运行安装包为升级/修复，不会覆盖已有 rootfs；`--uninstall` 才会彻底删除。

## 快速使用

```sh
# 安装 / 升级（在 OpenWrt 上以 root 运行）
sh linuxbox-0.1.0.run

# 查看状态与 IP
linuxbox status
linuxbox ip

# 直接 SSH 登录（密码与 OpenWrt root 相同）
ssh root@<子系统IP>

# 进入终端 / 执行命令
linuxbox shell
linuxbox exec "apt-get update && apt-get install -y nginx"
linuxbox exec "nginx"

# 停止 / 启动 / 重启（停止不会删除 rootfs）
linuxbox stop
linuxbox start
linuxbox restart

# 卸载并清理虚拟网络与数据目录
sh linuxbox-0.1.0.run --uninstall
# 或
linuxbox uninstall            # 加 --keep-data 保留 /opt/linuxbox
```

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
                 │  Ubuntu 24.04    │  192.168.x.y（DHCP 获取）
                 │  sshd / nginx…   │  /opt/linuxbox/rootfs
                 └─────────────────┘
```

- `ip netns add linuxbox` 创建独立网络命名空间（独立网卡、IP、路由表、socket 端口空间）。
- 一对 veth 虚拟网线：宿主端 `lb-host` 加入 `br-lan`，对端 `lb-linux` 放入 netns。
- netns 内运行 `udhcpc`（使用项目自带的 `udhcpc.script`），从 OpenWrt 的 dnsmasq 获取局域网 IP、网关和 DNS，并把 DNS 写入子系统 `/etc/resolv.conf`。
- chroot + bind mount（`/proc`、`/sys`、`/dev`、`/dev/pts`）运行 Ubuntu rootfs；挂载点由 `linuxbox stop/uninstall` 负责卸载。
- 子系统内通过 apt（默认清华镜像）安装 `openssh-server`、`iproute2`、`curl` 等基础包，启动 `sshd`；root 密码哈希从 OpenWrt `/etc/shadow` 同步。

### 卸载重装不冲突的机制

| 风险点 | 处理方式 |
|---|---|
| 残留 netns / veth 导致创建失败 | `start` 前先 `cleanup_net`：结束 netns 内进程 → 删 `lb-host`/veth → `ip netns del` → 清理 `/var/run/netns` 残留 |
| 进程占用挂载点 | 先 `kill -TERM` → 超时 `kill -KILL` netns 内全部进程，再 `umount`（失败时 lazy umount） |
| DHCP 地址冲突 | MAC 由 `br-lan` MAC 确定性派生并保存在 UCI 配置中（`02:4c:42:xx:xx:xx`，本地管理地址）；同一设备重装仍是同一 MAC，DHCP 只会分配给它自己的租约；卸载后网卡消失，不会占用地址或产生 ARP 冲突 |
| 端口与 OpenWrt 冲突 | netns 拥有独立协议栈；OpenWrt 的 22/80/443/53 与子系统内的同号端口互不影响 |
| 与宿主/局域网互通 | veth 桥接到 `br-lan`，二层直通；不使用 macvlan，因此没有“宿主无法访问容器 IP”的问题 |
| 重装保留数据 | rootfs 已有（`/opt/linuxbox/rootfs/.linuxbox-image`）时跳过下载解压，仅重启网络并重新应用 SSH 配置 |
| 开机后未恢复 | init 脚本注册 S99，在 network/dnsmasq 之后执行 `linuxbox start`；即使 boot 时 DHCP 慢，等几秒也会拿到地址 |

## 实测记录（OpenWrt 24.10.8 x86_64 虚拟机）

测试机：`192.168.101.1`（OpenWrt 24.10.8，x86_64，2GB 内存，8.5GB 磁盘）；宿主 `192.168.101.2`。

| 测试项 | 结果 |
|---|---|
| 全新环境（先移除 `ip-full`、`kmod-veth` 并卸载模块）安装 | 自动安装依赖成功；下载 30MB rootfs 约 14s；总共约 45s 安装完成 |
| DHCP 独立 IP | 子系统获得 `192.168.101.200/24`，网关/DNS `192.168.101.1`，宿主可 ping 通 |
| SSH 登录 | 宿主 `ssh root@192.168.101.200` 成功，`/etc/os-release` 为 Ubuntu 24.04.5 LTS；`ip`/`ping`/`curl`/`apt` 可用 |
| 端口隔离 | OpenWrt `.1:22` 为 Dropbear，子系统 `.200:22` 为 OpenSSH 9.6；子系统内 `nginx` 监听 80 时，`.200:80` 返回 nginx 欢迎页，`.1:80` 仍为 LuCI（HTTP 200） |
| 重复安装（运行中覆盖） | 保留 rootfs，自动停止旧实例、重建网络并重启，IP 不变，SSH 正常 |
| `linuxbox start` 幂等 | 已运行时再次 start 直接返回成功，不重复建 veth |
| 停止 (`stop`) | netns、veth、挂载、进程全部清理；`.200` ping 与端口均不可达；`.1` 不受影响 |
| 卸载 (`--uninstall`) 运行中 / 已停止 | 文件、配置、rc.d 软链、`/opt/linuxbox`、netns、veth 全部删除；无残留 |
| 卸载后重装 | 重新下载 rootfs、获取到同一地址 `192.168.101.200`，SSH 正常；全程无网络冲突 |
| 整机重启 | 开机约 20s 后 `S99linuxbox` 自动启动，约 5s 获得 DHCP 地址并拉起 sshd，SSH 恢复 |

> 说明：在 Hyper-V 测试环境中，需要为虚拟机接入 `OWRT-LAN` 的网卡开启 **MAC 地址欺骗**（`Set-VMNetworkAdapter -VMName <vm> -Name <lan-adapter> -MacAddressSpoofing On`），否则 Hyper-V 交换机会丢弃子系统独立 MAC 的帧。物理 OpenWrt 设备无此限制。

## 系统要求

- OpenWrt 24.10+ / iStoreOS（支持 opkg 或 apk；需要 `br-lan` 网桥和 dnsmasq DHCP 服务器）
- 架构：`x86_64` 或 `aarch64`（自动选择 amd64 / arm64 rootfs）
- 内核：支持 network namespace 与 veth（`kmod-veth` 可由安装器自动安装）
- 存储：数据目录默认 `/opt/linuxbox`，约 450MB 可用空间；建议放在持久 overlay 或数据盘
- 内存：建议 ≥ 1GB
- rootfs 下载默认走清华镜像 `mirrors.tuna.tsinghua.edu.cn`，失败自动回退 `cdimage.ubuntu.com`

## 构建

```sh
sh build.sh
# 产物：dist/linuxbox-0.1.0.run 与对应 .sha256
```

版本号在 `src/header.sh` 的 `VER=`，构建时自动同步到组件的 `VERSION=`。

## 项目结构

```
src/
  header.sh                          # .run 自解压头（安装 / --uninstall）
  payload/
    etc/init.d/linuxbox              # 开机自启（S99）
    usr/sbin/linuxbox                # 主命令：start/stop/status/shell/exec/uninstall
    usr/libexec/linuxbox/
      install.sh                     # 依赖、rootfs 下载校验、apt 装 sshd、同步密码
      udhcpc.script                  # netns 内 DHCP 回调：配 IP/路由/DNS
      config.default                 # UCI 默认配置（data_dir、接口名、MAC 等）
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

修改后执行 `linuxbox restart` 生效。

## 已知限制与后续计划

- 共享 OpenWrt 内核：不能在子系统内加载内核模块或换内核；`uname -r` 显示 OpenWrt 内核版本；UTS 主机名暂与宿主共享。
- 目前仅自动启动 `sshd`；其他服务可通过 `linuxbox exec` 手动启动（后续可加 supervisor / rc 脚本机制）。
- 仅 IPv4 DHCP 状态展示（IPv6 链路本地/RA 由内核自动处理，未做管理）。
- 规划中：LuCI 管理页面、iStore 上架（`luci-app-linuxbox` + `app-meta-linuxbox`）、opkg/apk 包构建、ARM 实体机实测、rootfs 版本升级/回滚。

## License

MIT
