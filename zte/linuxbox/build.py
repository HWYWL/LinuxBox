#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""构建 LinuxBox 一体化插件的 ZTEPlus RPKG 插件包（单进程模式）。

六个子模块（dashboard / filemgr / terminal / jobs / runtime / subsys）通过本地 go.mod replace
以库包方式直接链接进主进程，运行时以独立回环 HTTP 服务同进程运行；构建只需交叉编译本目录一次，
再把单一二进制 xz 压缩打包，不再内嵌子模块二进制与启动解压。

用法：
    python build.py                       # 默认 arm64，输出 dist/linuxbox-arm64.rpkg
    python build.py --arch amd64          # 交叉编译 linux/amd64（仅用于本地 / 容器联调）
    python build.py --keygen              # 生成 Ed25519 发布者密钥（默认 ~/.zteplus-plugin-linuxbox/publisher.key）
    python build.py --key PATH            # 指定签名私钥（默认取环境变量 RPKG_KEY 或 ~/.zteplus-plugin-linuxbox/publisher.key）
    python build.py --no-sign             # 强制输出未签名包

签名（RPKG v1 约定）：
    私钥 ``rpkg-v1-seed <64hex>``，公钥 ``rpkg-v1-public <64hex>``；
    签名消息为 ``rpkg-v1\n`` + manifest.json 原始字节，64 字节裸签名写入 signature.sig；
    证书内 manifest.publisher 写公钥（32 字节）的 SHA-256 十六进制；公钥同时输出到 dist/linuxbox.pub。
    找不到私钥时输出未签名包并提示（发布前请用 --keygen 生成密钥并重新构建）。

产物结构（未压缩 tar，符合 RPKG v1/v1.1）：
    manifest.json
    signature.sig                   # 已签名时存在（64 字节 Ed25519）
    ui-schema.json
    assets/icon.svg
    bin/linuxbox.xz                 # 单进程主程序（含六个子模块），xz --lzma2=dict=2MiB --check=crc32
"""
import argparse
import hashlib
import json
import lzma
import os
import shutil
import subprocess
import sys
import tarfile

import rpkg_sign

ROOT = os.path.dirname(os.path.abspath(__file__))
PARENT = os.path.dirname(ROOT)
PLUGIN_ID = "linuxbox"
XZ_DICT = 2 * 1024 * 1024  # 2 MiB，防路由器解压 OOM
MODULE_PATH_PREFIX = "github.com/HWYWL/LinuxBox/zte"
SIGN_KEY_ENV = "RPKG_KEY"
PUB_KEY_ENV = "RPKG_PUB"
DEFAULT_KEY_PATH = os.path.join(os.path.expanduser("~"), ".zteplus-plugin-linuxbox", "publisher.key")

# 与 supervisor.go 的 moduleDefs 一致：链接进主进程的六个子模块。
MODULES = [
    "linuxbox-dashboard",
    "linuxbox-filemgr",
    "linuxbox-terminal",
    "linuxbox-jobs",
    "linuxbox-runtime",
    "linuxbox-subsys",
]


def run(cmd, **kw):
    print("+ " + " ".join(cmd))
    subprocess.check_call(cmd, **kw)


def module_version(module_id):
    path = os.path.join(PARENT, module_id, "manifest.json")
    try:
        with open(path, encoding="utf-8") as fh:
            return json.load(fh).get("version", "0.0.0")
    except Exception:
        return "0.0.0"


def main():
    try:
        sys.stdout.reconfigure(encoding="utf-8")
    except Exception:
        pass
    ap = argparse.ArgumentParser(description="构建 linuxbox RPKG 插件包")
    ap.add_argument("--arch", default="arm64", choices=["arm64", "amd64"])
    ap.add_argument("--key", default="", help="Ed25519 签名私钥路径（默认取 RPKG_KEY 或 ~/.zteplus-plugin-linuxbox/publisher.key）")
    ap.add_argument("--pub", default="", help="可选：提供公钥路径用于核对私钥派生出的公钥（默认取 RPKG_PUB）")
    ap.add_argument("--no-sign", action="store_true", help="强制输出未签名包")
    ap.add_argument("--keygen", action="store_true", help="生成 Ed25519 发布者密钥对后退出")
    ap.add_argument("--force", action="store_true", help="配合 --keygen：允许覆盖已有私钥")
    args = ap.parse_args()

    key_path = args.key or os.environ.get(SIGN_KEY_ENV, "") or DEFAULT_KEY_PATH
    pub_path = args.pub or os.environ.get(PUB_KEY_ENV, "")

    if args.keygen:
        if os.path.exists(key_path) and not args.force:
            sys.exit(f"密钥已存在：{key_path}（如需重新生成请加 --force，旧密钥签名的包将无法用新公钥验证）")
        seed, pub = rpkg_sign.generate_keypair()
        written_pub = rpkg_sign.write_key_files(key_path, seed, pub)
        print(f"密钥：{key_path}")
        print(f"公钥：{written_pub}")
        print(f"公钥内容：{rpkg_sign.format_public(pub).strip()}")
        print(f"publisher：{rpkg_sign.publisher_digest(pub)}")
        return

    with open(os.path.join(ROOT, "manifest.json"), encoding="utf-8") as fh:
        manifest = json.load(fh)
    version = manifest["version"]

    # 0. 读取签名密钥（找不到时退回未签名包，保证任意环境可本地构建）
    seed = None
    if not args.no_sign:
        if os.path.isfile(key_path):
            seed = rpkg_sign.load_seed_file(key_path)
        else:
            print(f"warn  : 未找到签名密钥 {key_path}，本次输出未签名包（可用 --keygen 生成，或 --no-sign 显式跳过）")
    pub = None
    if seed is not None:
        pub = rpkg_sign.public_key(seed)
        if pub_path:
            want = rpkg_sign.load_public_file(pub_path)
            if want != pub:
                sys.exit(f"公钥不匹配：{pub_path} 与私钥 {key_path} 派生出的公钥不一致")

    build_dir = os.path.join(ROOT, ".build")
    stage = os.path.join(build_dir, "stage")
    dist = os.path.join(ROOT, "dist")
    shutil.rmtree(stage, ignore_errors=True)
    os.makedirs(os.path.join(stage, "bin"), exist_ok=True)
    os.makedirs(os.path.join(stage, "assets"), exist_ok=True)
    os.makedirs(dist, exist_ok=True)

    env = os.environ.copy()
    env.update({"GOOS": "linux", "GOARCH": args.arch, "CGO_ENABLED": "0"})

    # 1. 编译单进程主程序：链接六个子模块库包，并按模块清单注入各自版本号。
    ldflags = ["-s", "-w", f"-X main.buildVersion={version}"]
    mod_versions = []
    for module_id in MODULES:
        mv = module_version(module_id)
        mod_versions.append((module_id, mv))
        ldflags += ["-X", f"{MODULE_PATH_PREFIX}/{module_id}.buildVersion={mv}"]
    raw_bin = os.path.join(build_dir, f"{PLUGIN_ID}-linux-{args.arch}")
    run([
        "go", "build", "-trimpath",
        "-ldflags", " ".join(ldflags),
        "-o", raw_bin, ".",
    ], cwd=ROOT, env=env)

    with open(raw_bin, "rb") as fh:
        raw = fh.read()
    filters = [{"id": lzma.FILTER_LZMA2, "preset": 9 | lzma.PRESET_EXTREME, "dict_size": XZ_DICT}]
    xz = lzma.compress(raw, format=lzma.FORMAT_XZ, check=lzma.CHECK_CRC32, filters=filters)
    xz_path = os.path.join(stage, "bin", f"{PLUGIN_ID}.xz")
    with open(xz_path, "wb") as fh:
        fh.write(xz)

    for rel in ("manifest.json", "ui-schema.json", "assets/icon.svg"):
        parts = rel.split("/")
        dst = os.path.join(stage, *parts)
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        shutil.copyfile(os.path.join(ROOT, *parts), dst)

    members = ["manifest.json"]
    if seed is not None:
        # 写入 publisher 后序列化为最终 manifest 原始字节，再对 "rpkg-v1\n" + 原始字节签名。
        manifest["publisher"] = rpkg_sign.publisher_digest(pub)
        manifest_raw = (json.dumps(manifest, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
        with open(os.path.join(stage, "manifest.json"), "wb") as fh:
            fh.write(manifest_raw)
        sig = rpkg_sign.sign(seed, b"rpkg-v1\n" + manifest_raw)
        if not rpkg_sign.verify(pub, b"rpkg-v1\n" + manifest_raw, sig):
            sys.exit("内部错误：Ed25519 签名自检失败")
        with open(os.path.join(stage, "signature.sig"), "wb") as fh:
            fh.write(sig)
        members.append("signature.sig")
    members += ["ui-schema.json", "assets/icon.svg", f"bin/{PLUGIN_ID}.xz"]
    out = os.path.join(dist, f"{PLUGIN_ID}-{args.arch}.rpkg")
    with tarfile.open(out, "w", format=tarfile.USTAR_FORMAT) as tf:
        for rel in members:
            full = os.path.join(stage, *rel.split("/"))
            ti = tf.gettarinfo(full, arcname=rel)
            ti.uid = ti.gid = 0
            ti.uname = ti.gname = ""
            ti.mtime = 0
            ti.mode = 0o755 if rel.startswith("bin/") else 0o644
            with open(full, "rb") as fh:
                tf.addfile(ti, fh)

    with open(out, "rb") as fh:
        data = fh.read()
    for module_id, mv in mod_versions:
        print(f"mod   : {module_id:18s} v{mv} (linked)")
    print(f"raw   : {len(raw):>10,} B  ({raw_bin})")
    print(f"xz    : {len(xz):>10,} B  ({100.0 * len(xz) / len(raw):.1f}% of raw, dict={XZ_DICT // 1024} KiB)")
    if seed is not None:
        with open(os.path.join(dist, f"{PLUGIN_ID}.pub"), "w", encoding="utf-8", newline="\n") as fh:
            fh.write(rpkg_sign.format_public(pub))
        sums = [f"{hashlib.sha256(data).hexdigest()}  {os.path.basename(out)}",
                f"{hashlib.sha256(rpkg_sign.format_public(pub).encode()).hexdigest()}  {PLUGIN_ID}.pub"]
        with open(os.path.join(dist, "SHA256SUMS.txt"), "w", encoding="utf-8", newline="\n") as fh:
            fh.write("\n".join(sums) + "\n")
    print(f"rpkg  : {len(data):>10,} B  {out}")
    print(f"sha256: {hashlib.sha256(data).hexdigest()}")
    if seed is not None:
        print(f"publisher: {rpkg_sign.publisher_digest(pub)}")
        print(f"pub   : {rpkg_sign.format_public(pub).strip()}  ({os.path.join(dist, PLUGIN_ID + '.pub')})")
        print(f"signed: yes ({'tar members: ' + ', '.join(members)})")
    else:
        print("signed: no（未签名包）")


if __name__ == "__main__":
    main()
