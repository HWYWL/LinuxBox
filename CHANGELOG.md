# Changelog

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
