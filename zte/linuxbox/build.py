#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""构建 LinuxBox 一体化插件的 ZTEPlus RPKG 插件包。

流程：先交叉编译六个子模块（dashboard / filemgr / terminal / jobs / runtime / subsys），把它们的可执行文件
嵌入主进程；主进程负责启动守护、配置分发与同源反代。再编译主进程并打成 .rpkg。

用法：
    python build.py                 # 默认 arm64，输出 dist/linuxbox-arm64.rpkg
    python build.py --arch amd64    # 交叉编译 linux/amd64（仅用于本地 / 容器联调）

产物结构（未压缩 tar，符合 RPKG v1/v1.1）：
    manifest.json
    ui-schema.json
    assets/icon.svg
    bin/linuxbox.xz                 # 主进程 + 内嵌六个子模块，xz --lzma2=dict=2MiB --check=crc32
"""
import argparse
import gzip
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

# 与 supervisor.go 的 moduleDefs 保持一致：先编译的子模块及其二进制名。
MODULES = [
    ("linuxbox-dashboard", "overview"),
    ("linuxbox-filemgr", "files"),
    ("linuxbox-terminal", "terminal"),
    ("linuxbox-jobs", "jobs"),
    ("linuxbox-runtime", "env"),
    ("linuxbox-subsys", "subsys"),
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
    modules_dir = os.path.join(build_dir, "modules")
    stage = os.path.join(build_dir, "stage")
    embed_dir = os.path.join(ROOT, "embed")
    dist = os.path.join(ROOT, "dist")
    shutil.rmtree(stage, ignore_errors=True)
    os.makedirs(modules_dir, exist_ok=True)
    os.makedirs(os.path.join(stage, "bin"), exist_ok=True)
    os.makedirs(os.path.join(stage, "assets"), exist_ok=True)
    os.makedirs(embed_dir, exist_ok=True)
    os.makedirs(dist, exist_ok=True)

    env = os.environ.copy()
    env.update({"GOOS": "linux", "GOARCH": args.arch, "CGO_ENABLED": "0"})

    # 1. 编译四个子模块，gzip 压缩后放到 embed/ 供主进程内嵌（启动时流式解压到运行目录）。
    module_sizes = []
    for module_id, key in MODULES:
        src_dir = os.path.join(PARENT, module_id)
        if not os.path.isdir(src_dir):
            raise SystemExit(f"缺少子模块目录: {src_dir}")
        out = os.path.join(modules_dir, f"{module_id}-linux-{args.arch}")
        run([
            "go", "build", "-trimpath",
            "-ldflags", f"-s -w -X main.buildVersion={module_version(module_id)}",
            "-o", out, ".",
        ], cwd=src_dir, env=env)
        with open(out, "rb") as fh:
            raw_mod = fh.read()
        gz = gzip.compress(raw_mod, compresslevel=9)
        embed_bin = os.path.join(embed_dir, f"{module_id}.bin.gz")
        with open(embed_bin, "wb") as fh:
            fh.write(gz)
        module_sizes.append((module_id, len(raw_mod), len(gz)))

    # 2. 编译主进程（内嵌 embed/*.bin 与 web/）。
    raw_bin = os.path.join(build_dir, f"{PLUGIN_ID}-linux-{args.arch}")
    run([
        "go", "build", "-trimpath",
        "-ldflags", f"-s -w -X main.buildVersion={version}",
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
    for module_id, raw_size, gz_size in module_sizes:
        print(f"mod   : {raw_size:>10,} B  (gz {gz_size:>9,} B)  {module_id}")
    print(f"raw   : {len(raw):>10,} B  ({raw_bin})")
    print(f"xz    : {len(xz):>10,} B  ({100.0 * len(xz) / len(raw):.1f}% of raw, dict={XZ_DICT // 1024} KiB)")
    print(f"rpkg  : {len(data):>10,} B  {out}")
    print(f"sha256: {hashlib.sha256(data).hexdigest()}")


if __name__ == "__main__":
    main()
