#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""构建 LinuxBox 一体化插件的 ZTEPlus RPKG 插件包（单进程模式）。

六个子模块（dashboard / filemgr / terminal / jobs / runtime / subsys）通过本地 go.mod replace
以库包方式直接链接进主进程，运行时以独立回环 HTTP 服务同进程运行；构建只需交叉编译本目录一次，
再把单一二进制 xz 压缩打包，不再内嵌子模块二进制与启动解压。

用法：
    python build.py                 # 默认 arm64，输出 dist/linuxbox-arm64.rpkg
    python build.py --arch amd64    # 交叉编译 linux/amd64（仅用于本地 / 容器联调）

产物结构（未压缩 tar，符合 RPKG v1/v1.1）：
    manifest.json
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

ROOT = os.path.dirname(os.path.abspath(__file__))
PARENT = os.path.dirname(ROOT)
PLUGIN_ID = "linuxbox"
XZ_DICT = 2 * 1024 * 1024  # 2 MiB，防路由器解压 OOM
MODULE_PATH_PREFIX = "github.com/HWYWL/LinuxBox/zte"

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
    args = ap.parse_args()

    with open(os.path.join(ROOT, "manifest.json"), encoding="utf-8") as fh:
        manifest = json.load(fh)
    version = manifest["version"]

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

    members = ["manifest.json", "ui-schema.json", "assets/icon.svg", f"bin/{PLUGIN_ID}.xz"]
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
    print(f"rpkg  : {len(data):>10,} B  {out}")
    print(f"sha256: {hashlib.sha256(data).hexdigest()}")


if __name__ == "__main__":
    main()
