#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""LinuxBox 主机文件管理后端（移植 Harbor File 的文件管理能力）

同时用作：
  - CLI：python3 filemgr.py token|nav|list|read|prefs ...
  - CGI：/www/linuxbox-filemgr-cgi（/cgi-bin/lbx-fm）导入本模块调用 cgi_main()
  - 后台任务子进程：python3 filemgr.py _task <state.json>

设计要点：
  - 全盘浏览（root 权限），写入操作分两类保护：
    1) 关键系统目录（/bin /sbin /usr/bin /usr/lib /proc /sys /dev ...）默认只读，需在页面设置中开启「允许系统目录操作」；
    2) 删除/重命名/移动/改权限禁止作用于 /、/etc、/usr、/tmp、/root、/mnt 等顶层关键目录，且禁止作用于含挂载点的目录，
       关键认证文件（/etc/passwd、/etc/shadow 等）任何情况下只读。
  - 所有接口要求 Authorization: Bearer <令牌>（兼容 X-Lbx-Fm-Token 头与 raw/download 的 token 查询参数），
    令牌由 LuCI 会话内 `linuxbox fm token` 签发（12 小时有效）。uhttpd 只向 CGI 透传白名单请求头（Authorization/Cookie 等），
    自定义 X- 头不会进入环境变量，因此主通道使用 Authorization。
  - 大文件（上传、下载、预览、压缩解压、软件包安装）全程流式或后台任务，不把内容整体读入内存。
"""
import json
import os
import posixpath
import re
import shutil
import signal  # noqa: F401  (任务子进程相关，保留)
import stat
import subprocess
import sys
import tarfile
import time
import urllib.parse
import zipfile

STATE_DIR = os.environ.get("LBX_STATE_DIR") or "/tmp/run/linuxbox"
TOKEN_FILE = os.path.join(STATE_DIR, "fm-token.json")
TASK_FILE = os.path.join(STATE_DIR, "fm-task.json")
TASK_LOG = os.path.join(STATE_DIR, "fm-task.log")

MAX_TEXT = 512 * 1024
MAX_HEX = 16 * 1024
MAX_JSON = 256 * 1024
MAX_UPLOAD = 1024 * 1024 * 1024
MAX_LIST = 2000
SPACE_RATIO = 0.05

SRC = os.path.abspath(__file__)

IMAGE_EXT = {"png", "jpg", "jpeg", "gif", "bmp", "webp", "svg", "ico", "avif"}
VIDEO_EXT = {"mp4", "webm", "ogg", "ogv", "mov", "m4v", "mkv", "avi"}
AUDIO_EXT = {"mp3", "flac", "wav", "m4a", "aac", "opus"}
TEXT_EXT = {
    "txt", "log", "md", "conf", "cfg", "ini", "json", "xml", "csv", "yaml", "yml", "lua", "sh",
    "js", "css", "html", "htm", "py", "go", "rs", "c", "h", "cpp", "toml", "env", "list", "rule",
    "sed", "awk", "uci", "service", "script", "opkg", "mk", "properties", "reg", "sql",
}
ARCHIVE_SUFFIXES = (".tar.gz", ".tar.bz2", ".tar.xz", ".zip", ".tar", ".tgz", ".tbz2", ".tbz", ".txz", ".gz", ".bz2", ".xz")
MIME_MAP = {
    "png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif", "bmp": "image/bmp",
    "webp": "image/webp", "svg": "image/svg+xml", "ico": "image/x-icon", "avif": "image/avif",
    "mp4": "video/mp4", "webm": "video/webm", "ogg": "video/ogg", "ogv": "video/ogg", "mov": "video/quicktime",
    "m4v": "video/x-m4v", "mkv": "video/x-matroska", "avi": "video/x-msvideo",
    "mp3": "audio/mpeg", "flac": "audio/flac", "wav": "audio/wav", "m4a": "audio/mp4", "aac": "audio/aac",
    "opus": "audio/ogg", "pdf": "application/pdf",
}

SYSTEM_ROOTS = ["/bin", "/sbin", "/proc", "/dev", "/sys", "/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib64",
                "/lib", "/lib64", "/overlay", "/rom"]
HARD_PROTECT = {"/", "/bin", "/sbin", "/lib", "/lib64", "/usr", "/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib64",
                "/etc", "/proc", "/sys", "/dev", "/www", "/overlay", "/rom", "/tmp", "/root", "/var", "/mnt", "/boot"}
CRIT_RO_RE = re.compile(r"^/etc/(passwd|shadow|gshadow|sudoers|ssh/sshd_config|ssh/ssh_host_[^/]*)$")
NAME_BAD_RE = re.compile(r"[\x00-\x1f\x7f/]")
MOUNT_CACHE = None


class FMError(Exception):
    def __init__(self, message, status=400, extra=None):
        Exception.__init__(self, message)
        self.message = message
        self.status = status
        self.extra = extra or {}


# ---------------------------------------------------------------- 基础工具
def fmt_size(n):
    n = int(n or 0)
    units = ["B", "KB", "MB", "GB", "TB"]
    v = float(n)
    i = 0
    while v >= 1024 and i < len(units) - 1:
        v /= 1024.0
        i += 1
    if i == 0:
        return "%d B" % n
    if v >= 100:
        return "%.0f %s" % (v, units[i])
    if v >= 10:
        return "%.1f %s" % (v, units[i])
    return "%.2f %s" % (v, units[i])


def fmt_time(ts):
    try:
        return time.strftime("%Y-%m-%d %H:%M", time.localtime(int(ts)))
    except Exception:
        return ""


def now_text():
    return time.strftime("%Y-%m-%d %H:%M:%S")


def norm_path(p):
    if not isinstance(p, str):
        raise FMError("路径参数无效", 400)
    if "\x00" in p:
        raise FMError("路径包含非法字符", 400)
    if not p.startswith("/"):
        p = "/" + p
    p = posixpath.normpath(p)
    if p.startswith("//"):
        p = "/" + p.lstrip("/")
    return p or "/"


def in_roots(path, roots):
    for r in roots:
        if path == r or path.startswith(r + "/"):
            return True
    return False


def is_critical_ro(path):
    if CRIT_RO_RE.match(path):
        return True
    try:
        rp = os.path.realpath(path)
    except Exception:
        rp = path
    return rp != path and bool(CRIT_RO_RE.match(rp))


def ext_of(name):
    n = name or ""
    i = n.rfind(".")
    if i <= 0 or i == len(n) - 1:
        return ""
    return n[i + 1:].lower()


def is_archive_name(name):
    low = (name or "").lower()
    for suf in ARCHIVE_SUFFIXES:
        if low.endswith(suf):
            return True
    return False


def classify(name, is_link=False, is_dir=False):
    if is_dir:
        return "dir"
    low = (name or "").lower()
    ext = ext_of(name)
    if ext in ("ipk", "apk"):
        return "pkg"
    if ext in IMAGE_EXT:
        return "image"
    if ext in VIDEO_EXT:
        return "video"
    if ext in AUDIO_EXT:
        return "audio"
    if ext == "pdf":
        return "pdf"
    if is_archive_name(low):
        return "archive"
    if ext in TEXT_EXT:
        return "text"
    if is_link:
        return "link"
    return "file"


def valid_name(name):
    if not isinstance(name, str) or name == "" or name in (".", ".."):
        return False
    if len(name.encode("utf-8", "ignore")) > 255:
        return False
    if NAME_BAD_RE.search(name):
        return False
    if name.endswith(" ") and False:
        return False
    return True


def fmt_mode(st_mode):
    try:
        return "%04o" % stat.S_IMODE(st_mode)
    except Exception:
        return "0000"


def owner_group(uid, gid):
    u = g = ""
    try:
        import pwd
        u = pwd.getpwuid(uid).pw_name
    except Exception:
        u = str(uid)
    try:
        import grp
        g = grp.getgrgid(gid).gr_name
    except Exception:
        g = str(gid)
    return u, g


def stat_space(path):
    try:
        v = os.statvfs(path)
        if v.f_frsize:
            unit = v.f_frsize
        else:
            unit = v.f_bsize
        total = v.f_blocks * unit
        avail = v.f_bavail * unit
        if total <= 0:
            return 0, 0, 0
        margin = int(total * SPACE_RATIO) + (1 if total * SPACE_RATIO > int(total * SPACE_RATIO) else 0)
        return avail, total, margin
    except Exception:
        return 0, 0, 0


def ensure_space(path, need):
    avail, total, margin = stat_space(path)
    need = int(need or 0)
    if total > 0 and avail < need + margin:
        raise FMError("剩余空间不足：可用 %s，需要 %s（含 5%% 安全余量 %s）" % (
            fmt_size(avail), fmt_size(need + margin), fmt_size(margin)), 507)
    return avail, total, margin


def read_json(path):
    try:
        with open(path, "r", encoding="utf-8") as f:
            return json.load(f)
    except Exception:
        return None


def write_json_atomic(path, obj):
    d = os.path.dirname(path)
    if d and not os.path.isdir(d):
        os.makedirs(d, 0o700, exist_ok=True)
    tmp = "%s.tmp.%d.%s" % (path, os.getpid(), os.urandom(3).hex())
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(obj, f, ensure_ascii=False)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def write_bytes_atomic(path, data, mode):
    d = os.path.dirname(path) or "/"
    tmp = os.path.join(d, ".lbx-fm-save-%d-%s.tmp" % (os.getpid(), os.urandom(4).hex()))
    fd = None
    try:
        fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        os.write(fd, data)
        os.fsync(fd)
        os.close(fd)
        fd = None
        os.chmod(tmp, mode)
        os.replace(tmp, path)
    except Exception:
        if fd is not None:
            try:
                os.close(fd)
            except Exception:
                pass
        try:
            os.remove(tmp)
        except Exception:
            pass
        raise


def proc_alive(pid):
    try:
        pid = int(pid)
    except Exception:
        return False
    if pid <= 0:
        return False
    try:
        os.kill(pid, 0)
        return True
    except OSError:
        return False


def mount_points():
    global MOUNT_CACHE
    if MOUNT_CACHE is not None:
        return MOUNT_CACHE
    mps = []
    try:
        with open("/proc/mounts", "r", encoding="utf-8", errors="replace") as f:
            for line in f:
                parts = line.split()
                if len(parts) >= 2:
                    mp = re.sub(r"\\([0-7]{3})", lambda m: chr(int(m.group(1), 8)), parts[1])
                    mps.append(posixpath.normpath(mp))
    except Exception:
        pass
    MOUNT_CACHE = mps
    return mps


def contains_mount(path):
    p = norm_path(path)
    base = p.rstrip("/")
    for mp in mount_points():
        if mp == p or mp == base or mp.startswith((base or "/") + "/"):
            return True
    return False


def guard_write(path, prefs):
    p = norm_path(path)
    variants = [p]
    try:
        rp = os.path.realpath(p)
        if rp != p:
            variants.append(rp)
    except Exception:
        pass
    for v in variants:
        if is_critical_ro(v):
            raise FMError("该文件为关键系统文件，只读，不能通过页面修改", 403)
        if not prefs.get("allow_system") and in_roots(v, SYSTEM_ROOTS):
            raise FMError("系统目录已保护：需在「设置」中开启「允许系统目录操作」后才能修改 %s" % p, 403)


def guard_destructive(path, prefs):
    p = norm_path(path)
    if p in HARD_PROTECT:
        raise FMError("不允许对关键目录执行此操作：%s" % p, 403)
    guard_write(p, prefs)
    if os.path.isdir(p) and not os.path.islink(p) and contains_mount(p):
        raise FMError("目录或其子目录包含挂载点，禁止删除、重命名或移动：%s" % p, 409)


# ---------------------------------------------------------------- 偏好设置（UCI）
def uci_get(key, default):
    try:
        p = subprocess.run(["uci", "-q", "get", key], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=5)
        v = p.stdout.decode("utf-8", "replace").strip()
        return v if p.returncode == 0 and v != "" else default
    except Exception:
        return default


def get_prefs():
    home = uci_get("linuxbox.main.fm_home", "/root")
    if not home.startswith("/"):
        home = "/root"
    view = uci_get("linuxbox.main.fm_view", "list")
    if view not in ("list", "grid"):
        view = "list"
    hidden = uci_get("linuxbox.main.fm_hidden", "0") in ("1", "true", "yes", "on")
    allow_system = uci_get("linuxbox.main.fm_allow_system", "0") in ("1", "true", "yes", "on")
    if not os.path.isdir(home):
        home = "/" if home == "/root" else home
        if not os.path.isdir(home):
            home = "/"
    return {"home": home, "view": view, "hidden": hidden, "allow_system": allow_system}


def uci_set(key, val):
    p = subprocess.run(["uci", "set", "%s=%s" % (key, val)], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=5)
    if p.returncode != 0:
        raise FMError("保存设置失败：%s" % (p.stderr.decode("utf-8", "replace").strip() or "uci 执行失败"), 500)


def save_prefs(body, prefs):
    new = dict(prefs)
    if "home" in body:
        home = norm_path(body.get("home"))
        if home == "/" or not os.path.isdir(home):
            raise FMError("主目录必须是已存在的目录，且不能为根目录 /", 400)
        new["home"] = home
    if "view" in body:
        v = str(body.get("view") or "")
        if v not in ("list", "grid"):
            raise FMError("视图设置无效", 400)
        new["view"] = v
    if "hidden" in body:
        new["hidden"] = _to_bool(body.get("hidden"))
    if "allow_system" in body:
        new["allow_system"] = _to_bool(body.get("allow_system"))
    try:
        uci_set("linuxbox.main.fm_home", new["home"])
        uci_set("linuxbox.main.fm_view", new["view"])
        uci_set("linuxbox.main.fm_hidden", "1" if new["hidden"] else "0")
        uci_set("linuxbox.main.fm_allow_system", "1" if new["allow_system"] else "0")
        subprocess.run(["uci", "commit", "linuxbox"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5)
    except FMError:
        raise
    except Exception as e:
        raise FMError("保存设置失败：%s" % e, 500)
    return new


def _to_bool(v):
    if isinstance(v, bool):
        return v
    return str(v).strip().lower() in ("1", "true", "yes", "on")


# ---------------------------------------------------------------- 令牌
def token_path():
    return TOKEN_FILE


def verify_token(tok):
    if not tok:
        return False
    obj = read_json(TOKEN_FILE)
    if not isinstance(obj, dict):
        return False
    want = str(obj.get("token") or "")
    try:
        exp = float(obj.get("exp") or 0)
    except Exception:
        exp = 0
    if len(want) < 16 or exp < time.time():
        return False
    if len(tok) != len(want):
        return False
    r = 0
    for a, b in zip(tok, want):
        r |= ord(a) ^ ord(b)
    return r == 0


def create_token(ttl, reuse=False):
    try:
        ttl = int(ttl)
    except Exception:
        ttl = 43200
    if ttl < 60 or ttl > 604800:
        ttl = 43200
    # 页面 / 多标签页调用 `fm token`（不带 ttl）时复用仍有效的令牌，避免新页面把其他标签页的令牌顶掉
    if reuse:
        obj0 = read_json(TOKEN_FILE)
        if isinstance(obj0, dict):
            old = str(obj0.get("token") or "")
            try:
                exp0 = int(float(obj0.get("exp") or 0))
            except Exception:
                exp0 = 0
            now0 = int(time.time())
            if len(old) >= 32 and exp0 > now0 + 30:
                return {"ok": True, "token": old, "exp": exp0, "ttl": exp0 - now0}
    if not os.path.isdir(STATE_DIR):
        os.makedirs(STATE_DIR, 0o700, exist_ok=True)
    try:
        os.chmod(STATE_DIR, 0o700)
    except Exception:
        pass
    tok = os.urandom(16).hex()
    exp = int(time.time()) + ttl
    write_json_atomic(TOKEN_FILE, {"token": tok, "exp": exp})
    try:
        os.chmod(TOKEN_FILE, 0o600)
    except Exception:
        pass
    return {"ok": True, "token": tok, "exp": exp, "ttl": ttl}


# ---------------------------------------------------------------- 导航 / 列表
def _quick_access(prefs):
    home = prefs["home"]
    subs = [("Downloads", "下载", "download"), ("Documents", "文档", "doc"), ("Pictures", "图片", "image"),
            ("Videos", "视频", "video"), ("Music", "音乐", "music")]
    if home != "/" and not in_roots(home, SYSTEM_ROOTS) and home not in ("/tmp", "/mnt", "/www", "/overlay", "/rom"):
        for sub, _n, _i in subs:
            try:
                os.makedirs(os.path.join(home, sub), exist_ok=True)
            except Exception:
                pass
    quick = [{"group": "快速访问", "items": [{"name": "主目录", "path": home, "icon": "home"}]}]
    if home != "/":
        for sub, title, ico in subs:
            p = posixpath.join(home, sub)
            quick[0]["items"].append({"name": title, "path": p, "icon": ico, "exists": os.path.isdir(p)})
    quick.append({"group": "常用位置", "items": [
        {"name": "根目录", "path": "/", "icon": "root"},
        {"name": "配置", "path": "/etc", "icon": "config"},
        {"name": "临时目录", "path": "/tmp", "icon": "temp"},
        {"name": "挂载目录", "path": "/mnt", "icon": "mount"},
        {"name": "网站", "path": "/www", "icon": "web"},
    ]})
    return quick


def _drives():
    rows = []
    seen_mount = set()
    seen_key = set()
    hidden = {"/rom", "/overlay", "/dev"}
    try:
        p = subprocess.run(["df", "-kP"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=6)
        text = p.stdout.decode("utf-8", "replace")
    except Exception:
        text = ""
    for line in text.splitlines()[1:]:
        m = re.match(r"^(\S+)\s+(\d+)\s+(\d+)\s+(\d+)\s+(\d+)%\s+(.+)$", line.strip())
        if not m:
            continue
        dev, total, used, avail, pct, mp = m.groups()
        mp = posixpath.normpath(mp)
        is_root = (mp == "/")
        is_tmp = (mp == "/tmp")
        is_dev = dev.startswith("/dev/")
        if mp in hidden or mp in seen_mount or mp.startswith("/dev/"):
            continue
        if not (is_root or is_tmp or is_dev):
            continue
        if is_root:
            name = "系统盘"
        elif is_tmp:
            name = "临时空间"
        else:
            name = os.path.basename(dev) or dev
        key = name.lower()
        if is_root or is_tmp:
            key = mp
        if key in seen_key:
            continue
        seen_mount.add(mp)
        seen_key.add(key)
        rows.append({
            "name": name, "device": dev, "path": mp,
            "total": int(total) * 1024, "used": int(used) * 1024,
            "avail": int(avail) * 1024, "percent": int(pct),
        })
    if not any(r["path"] == "/" for r in rows):
        a1, t1, _m = stat_space("/")
        rows.insert(0, {"name": "系统盘", "device": "rootfs", "path": "/", "total": t1, "used": max(0, t1 - a1), "avail": a1,
                        "percent": int(round((t1 - a1) * 100.0 / t1)) if t1 else 0})
    rows.sort(key=lambda r: (0 if r["path"] == "/" else (1 if r["path"] == "/tmp" else 2), r["path"]))
    return rows


def op_nav():
    prefs = get_prefs()
    return {"ok": True, "home": prefs["home"], "prefs": prefs, "quick": _quick_access(prefs), "disks": _drives()}


def _build_item(name, full, prefs):
    try:
        lst = os.lstat(full)
    except Exception:
        return None
    link = stat.S_ISLNK(lst.st_mode)
    is_dir = False
    st = lst
    if link:
        try:
            st = os.stat(full)
            is_dir = stat.S_ISDIR(st.st_mode)
        except Exception:
            st = lst
            is_dir = False
    else:
        is_dir = stat.S_ISDIR(lst.st_mode)
    if is_dir:
        typ = "dir"
    elif stat.S_ISREG(st.st_mode) and not link:
        typ = "file"
    elif stat.S_ISREG(st.st_mode) and link:
        typ = "file"
    elif link:
        typ = "link"
    else:
        typ = "other"
    kind = classify(name, is_link=link, is_dir=is_dir)
    if link and not is_dir and not stat.S_ISREG(st.st_mode):
        kind = "link"
    size = st.st_size if (typ == "file" and stat.S_ISREG(st.st_mode)) else 0
    target = ""
    if link:
        try:
            target = os.readlink(full)
        except Exception:
            target = ""
    own, grp = owner_group(st.st_uid, st.st_gid)
    item = {
        "name": name, "path": full, "type": typ, "kind": kind,
        "size": int(size or 0), "mtime": int(st.st_mtime), "mtime_text": fmt_time(st.st_mtime),
        "perm": fmt_mode(st.st_mode), "owner": own, "group": grp,
        "link": link, "target": target,
        "ro": is_critical_ro(full),
        "sys": in_roots(full, SYSTEM_ROOTS) or in_roots(os.path.realpath(full), SYSTEM_ROOTS),
    }
    return item


def op_list(path, hidden=None):
    prefs = get_prefs()
    p = norm_path(path)
    if not os.path.exists(p):
        raise FMError("路径不存在：%s" % p, 404)
    if not os.path.isdir(p):
        raise FMError("不是目录：%s" % p, 400)
    show_hidden = prefs["hidden"] if hidden is None else _to_bool(hidden)
    try:
        names = os.listdir(p)
    except PermissionError:
        raise FMError("没有权限读取目录：%s" % p, 403)
    except Exception as e:
        raise FMError("读取目录失败：%s" % e, 500)
    items = []
    truncated = False
    for name in sorted(names, key=lambda x: x.lower()):
        if not show_hidden and name.startswith("."):
            continue
        # 上传中的内部临时文件永不展示（异常中断后由 cleanup_stale_uploads 回收）
        if name.startswith(".lbx-fm-up-") and name.endswith(".tmp"):
            continue
        it = _build_item(name, posixpath.join(p, name), prefs)
        if it is None:
            continue
        if len(items) >= MAX_LIST:
            truncated = True
            break
        items.append(it)
    items.sort(key=lambda x: (0 if x["type"] == "dir" else 1, x["name"].lower()))
    avail, total, margin = stat_space(p)
    parent = posixpath.dirname(p) if p != "/" else "/"
    return {
        "ok": True, "path": p, "parent": parent, "hidden": show_hidden,
        "prefs": prefs, "allow_system": prefs["allow_system"],
        "system_path": in_roots(p, SYSTEM_ROOTS), "truncated": truncated,
        "avail": avail, "total": total, "margin": margin,
        "items": items,
    }


def op_read(path):
    prefs = get_prefs()
    p = norm_path(path)
    if not os.path.exists(p):
        raise FMError("文件不存在：%s" % p, 404)
    if os.path.isdir(p):
        raise FMError("这是目录，不能按文本打开", 400)
    try:
        st = os.stat(p)
    except Exception as e:
        raise FMError("无法读取文件信息：%s" % e, 400)
    ro = is_critical_ro(p)
    size = int(st.st_size)
    out = {"ok": True, "path": p, "size": size, "mtime": int(st.st_mtime), "mtime_text": fmt_time(st.st_mtime),
           "ro": ro, "truncated": False, "binary": False, "content": "", "max": MAX_TEXT,
           "mode": fmt_mode(st.st_mode), "owner": owner_group(st.st_uid, st.st_gid)[0]}
    try:
        with open(p, "rb") as f:
            raw = f.read(MAX_TEXT + 1)
    except PermissionError:
        raise FMError("没有权限读取文件：%s" % p, 403)
    except Exception as e:
        raise FMError("读取文件失败：%s" % e, 500)
    if b"\x00" in raw[:MAX_TEXT]:
        out["binary"] = True
        out["truncated"] = size > MAX_TEXT
        return out
    truncated = len(raw) > MAX_TEXT
    raw = raw[:MAX_TEXT]
    text = None
    for enc in ("utf-8", "gb18030"):
        try:
            text = raw.decode(enc)
            break
        except Exception:
            text = None
    if text is None:
        text = raw.decode("utf-8", "replace")
    out["truncated"] = truncated
    out["content"] = text
    return out


def op_save(path, raw):
    prefs = get_prefs()
    p = norm_path(path)
    if len(raw) > MAX_TEXT:
        raise FMError("文件内容过大（最大 512KB）", 413)
    target = os.path.realpath(p) if os.path.islink(p) else p
    guard_write(target, prefs)
    if os.path.isdir(target):
        raise FMError("目标是目录，无法保存为文件", 400)
    parent = posixpath.dirname(target) or "/"
    if not os.path.isdir(parent):
        raise FMError("父目录不存在：%s" % parent, 400)
    ensure_space(target if os.path.exists(target) else parent, len(raw))
    mode = 0o644
    if os.path.exists(target):
        try:
            mode = stat.S_IMODE(os.stat(target).st_mode)
        except Exception:
            mode = 0o644
    try:
        write_bytes_atomic(target, raw, mode)
        st = os.stat(target)
    except PermissionError:
        raise FMError("没有权限写入文件：%s" % p, 403)
    except Exception as e:
        raise FMError("保存失败：%s" % e, 500)
    return {"ok": True, "path": p, "size": int(st.st_size), "mtime": int(st.st_mtime),
            "mtime_text": fmt_time(st.st_mtime), "mode": fmt_mode(st.st_mode)}


def op_hex(path, offset, length):
    p = norm_path(path)
    if not os.path.isfile(p):
        raise FMError("文件不存在：%s" % p, 404)
    try:
        off = int(str(offset or "0"), 0)
    except Exception:
        raise FMError("offset 无效", 400)
    if off < 0:
        raise FMError("offset 无效", 400)
    try:
        ln = int(str(length or MAX_HEX), 0)
    except Exception:
        ln = MAX_HEX
    ln = max(16, min(ln, MAX_HEX))
    size = os.path.getsize(p)
    try:
        with open(p, "rb") as f:
            f.seek(min(off, size))
            data = f.read(ln)
    except PermissionError:
        raise FMError("没有权限读取文件：%s" % p, 403)
    except Exception as e:
        raise FMError("读取文件失败：%s" % e, 500)
    rows = []
    base = min(off, size)
    for i in range(0, len(data), 16):
        chunk = data[i:i + 16]
        hx = []
        asc = []
        for j, b in enumerate(chunk):
            if j == 8:
                hx.append("")
                asc.append(" ")
            hx.append("%02x" % b)
            asc.append(chr(b) if 32 < b <= 126 else ".")
        rows.append({"offset": "%08x" % (base + i), "hex": " ".join(hx), "ascii": "".join(asc)})
    return {"ok": True, "path": p, "size": size, "offset": base, "length": len(data),
            "truncated": base + len(data) < size, "rows": rows, "max": MAX_HEX}


# ---------------------------------------------------------------- 增删改
def op_mkdir(body, prefs):
    d = norm_path(body.get("dir"))
    name = body.get("name")
    if not valid_name(name):
        raise FMError("文件夹名称无效（不能为空、不能包含 / 或控制字符）", 400)
    if not os.path.isdir(d):
        raise FMError("目标目录不存在：%s" % d, 400)
    target = posixpath.join(d, name)
    guard_write(target, prefs)
    if os.path.lexists(target):
        raise FMError("已存在同名项目：%s" % name, 409)
    try:
        os.mkdir(target)
        os.chmod(target, 0o755)
    except PermissionError:
        raise FMError("没有权限创建文件夹", 403)
    except Exception as e:
        raise FMError("创建文件夹失败：%s" % e, 500)
    return {"ok": True, "path": target}


def op_touch(body, prefs):
    d = norm_path(body.get("dir"))
    name = body.get("name")
    if not valid_name(name):
        raise FMError("文件名称无效（不能为空、不能包含 / 或控制字符）", 400)
    if not os.path.isdir(d):
        raise FMError("目标目录不存在：%s" % d, 400)
    target = posixpath.join(d, name)
    guard_write(target, prefs)
    if os.path.lexists(target):
        raise FMError("已存在同名项目：%s" % name, 409)
    ensure_space(d, 0)
    try:
        fd = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o644)
        os.close(fd)
    except PermissionError:
        raise FMError("没有权限创建文件", 403)
    except Exception as e:
        raise FMError("创建文件失败：%s" % e, 500)
    return {"ok": True, "path": target}


def op_rename(body, prefs):
    p = norm_path(body.get("path"))
    name = body.get("name")
    if not valid_name(name):
        raise FMError("名称无效（不能为空、不能包含 / 或控制字符）", 400)
    if not os.path.lexists(p):
        raise FMError("源项目不存在：%s" % p, 404)
    guard_destructive(p, prefs)
    if p == "/":
        raise FMError("不允许重命名根目录", 403)
    d = posixpath.dirname(p) or "/"
    if not os.access(d, os.W_OK):
        raise FMError("所在目录不可写：%s" % d, 403)
    target = posixpath.join(d, name)
    guard_write(target, prefs)
    if target == p:
        return {"ok": True, "path": p, "new_path": p}
    if os.path.lexists(target):
        raise FMError("已存在同名项目：%s" % name, 409)
    try:
        os.rename(p, target)
    except Exception as e:
        raise FMError("重命名失败：%s" % e, 500)
    return {"ok": True, "path": p, "new_path": target}


def _tree_size(path):
    try:
        st = os.lstat(path)
    except Exception:
        return 0
    if stat.S_ISREG(st.st_mode):
        return int(st.st_size)
    if not stat.S_ISDIR(st.st_mode):
        return 0
    total = 0
    try:
        for root, dirs, files in os.walk(path, followlinks=False):
            for fn in files:
                try:
                    total += int(os.lstat(os.path.join(root, fn)).st_size)
                except Exception:
                    pass
    except Exception:
        pass
    return total


def _remove_path(p):
    if os.path.islink(p) or os.path.isfile(p):
        os.unlink(p)
    elif os.path.isdir(p):
        shutil.rmtree(p)
    else:
        os.unlink(p)


def op_delete(body, prefs):
    paths = body.get("paths")
    if not isinstance(paths, list) or not paths:
        raise FMError("未选择要删除的项目", 400)
    if len(paths) > 500:
        raise FMError("一次最多删除 500 项", 400)
    norm = []
    for raw in paths:
        p = norm_path(raw)
        if p in norm:
            continue
        if not os.path.lexists(p):
            raise FMError("项目不存在：%s" % p, 404)
        guard_destructive(p, prefs)
        norm.append(p)
    done = 0
    for p in norm:
        try:
            _remove_path(p)
            done += 1
        except Exception as e:
            raise FMError("删除第 %d 项失败（%s）：%s" % (done + 1, p, e), 500, {"deleted": done})
    return {"ok": True, "deleted": done}


def _copy_one(src, dst):
    if os.path.islink(src):
        os.symlink(os.readlink(src), dst)
    elif os.path.isdir(src):
        shutil.copytree(src, dst, symlinks=True, copy_function=shutil.copy2)
    else:
        shutil.copy2(src, dst)


def op_transfer(body, prefs, mode):
    paths = body.get("paths")
    target = norm_path(body.get("target"))
    overwrite = _to_bool(body.get("overwrite"))
    if not isinstance(paths, list) or not paths:
        raise FMError("未选择项目", 400)
    if len(paths) > 500:
        raise FMError("一次最多处理 500 项", 400)
    if not os.path.isdir(target):
        raise FMError("目标目录不存在：%s" % target, 400)
    if target in HARD_PROTECT and mode == "move":
        guard_write(target, prefs)
    guard_write(target, prefs)
    srcs = []
    seen = set()
    for raw in paths:
        p = norm_path(raw)
        if p in seen:
            continue
        seen.add(p)
        if not os.path.lexists(p):
            raise FMError("项目不存在：%s" % p, 404)
        if p in HARD_PROTECT:
            raise FMError("不允许%s关键目录：%s" % ("移动" if mode == "move" else "复制", p), 403)
        if mode == "move":
            guard_write(p, prefs)
        if os.path.isdir(p) and not os.path.islink(p) and contains_mount(p):
            raise FMError("目录或其子目录包含挂载点，禁止操作：%s" % p, 409)
        rp = os.path.realpath(p)
        rt = os.path.realpath(target)
        if os.path.isdir(p) and not os.path.islink(p) and (rt == rp or rt.startswith(rp.rstrip("/") + "/")):
            raise FMError("不能把目录复制或移动到它自身或其子目录中：%s" % p, 400)
        if rp == rt:
            raise FMError("源和目标相同：%s" % p, 400)
        srcs.append(p)
    conflicts = []
    names = set()
    for p in srcs:
        name = posixpath.basename(p.rstrip("/"))
        if not name:
            raise FMError("无效的源路径：%s" % p, 400)
        if name in names:
            raise FMError("所选项目中包含同名项：%s" % name, 409)
        names.add(name)
        dst = posixpath.join(target, name)
        if os.path.lexists(dst):
            both_files = os.path.isfile(dst) and not os.path.isdir(dst) and os.path.lexists(p) and not (
                    os.path.isdir(p) and not os.path.islink(p))
            if not (overwrite and both_files):
                conflicts.append(name)
    if conflicts:
        raise FMError("目标目录已存在同名项：%s%s" % ("、".join(conflicts[:5]), " 等" if len(conflicts) > 5 else ""), 409,
                      {"conflicts": conflicts})
    need = 0
    for p in srcs:
        if mode == "copy" or os.stat(p).st_dev != os.stat(target).st_dev:
            need += _tree_size(p)
    if need > 0:
        ensure_space(target, need)
    done = 0
    for p in srcs:
        name = posixpath.basename(p.rstrip("/"))
        dst = posixpath.join(target, name)
        try:
            if mode == "move":
                try:
                    os.rename(p, dst)
                    done += 1
                    continue
                except OSError:
                    pass
                _copy_one(p, dst)
                _remove_path(p)
            else:
                if overwrite and os.path.isfile(dst) and os.path.lexists(dst):
                    os.unlink(dst)
                _copy_one(p, dst)
            done += 1
        except Exception as e:
            try:
                if os.path.lexists(dst) and not (mode == "move" and not os.path.lexists(p)):
                    _remove_path(dst)
            except Exception:
                pass
            raise FMError("第 %d 项%s失败（%s）：%s" % (
                done + 1, "移动" if mode == "move" else "复制", posixpath.basename(p), e), 500, {"done": done})
    return {"ok": True, "mode": mode, "count": done}


def op_chmod(body, prefs):
    paths = body.get("paths")
    mode_s = str(body.get("mode") or "")
    if not isinstance(paths, list) or not paths:
        raise FMError("未选择项目", 400)
    if not re.match(r"^[0-7]{3,4}$", mode_s):
        raise FMError("权限值无效（应为 3-4 位八进制数字，如 755）", 400)
    mode = int(mode_s, 8)
    norm = []
    for raw in paths:
        p = norm_path(raw)
        if not os.path.lexists(p):
            raise FMError("项目不存在：%s" % p, 404)
        if p in HARD_PROTECT:
            raise FMError("不允许修改关键目录权限：%s" % p, 403)
        guard_write(p, prefs)
        norm.append(p)
    done = 0
    for p in norm:
        try:
            os.chmod(p, mode)
            done += 1
        except Exception as e:
            raise FMError("修改权限失败（%s）：%s" % (p, e), 500, {"done": done})
    return {"ok": True, "count": done, "mode": mode_s}


# ---------------------------------------------------------------- 上传
def cleanup_stale_uploads(d):
    try:
        now = time.time()
        for name in os.listdir(d):
            if name.startswith(".lbx-fm-up-") and name.endswith(".tmp"):
                fp = os.path.join(d, name)
                try:
                    st = os.lstat(fp)
                    if stat.S_ISREG(st.st_mode) and now - st.st_mtime > 300:
                        os.unlink(fp)
                except Exception:
                    pass
    except Exception:
        pass


def op_upload_start(dir_s, name, overwrite, clen):
    prefs = get_prefs()
    d = norm_path(dir_s)
    if not valid_name(name):
        raise FMError("文件名无效（不能为空、不能包含 / 或控制字符）", 400)
    if not os.path.isdir(d):
        raise FMError("目标目录不存在：%s" % d, 400)
    if clen is None or clen < 0:
        raise FMError("缺少 Content-Length（无法确定上传大小）", 411)
    if clen > MAX_UPLOAD:
        raise FMError("文件过大（单文件最大 1GB）", 413)
    final = posixpath.join(d, name)
    guard_write(final, prefs)
    if not os.access(d, os.W_OK):
        raise FMError("目标目录不可写：%s" % d, 403)
    if os.path.lexists(final):
        if os.path.isdir(final) and not os.path.islink(final):
            raise FMError("已存在同名文件夹：%s" % name, 409)
        if not overwrite:
            raise FMError("已存在同名文件：%s" % name, 409, {"exists": True})
    ensure_space(d, clen)
    cleanup_stale_uploads(d)
    return d, final


def op_upload_stream(dir_s, name, overwrite, clen, inp):
    d, final = op_upload_start(dir_s, name, overwrite, clen)
    tmp = os.path.join(d, ".lbx-fm-up-%d-%s.tmp" % (os.getpid(), os.urandom(4).hex()))
    remaining = int(clen)
    written = 0
    f = None
    try:
        f = open(tmp, "wb")
        while remaining > 0:
            chunk = inp.read(min(65536, remaining))
            if not chunk:
                raise FMError("上传中断：数据不完整（收到 %d / %d 字节）" % (written, clen), 400)
            f.write(chunk)
            written += len(chunk)
            remaining -= len(chunk)
        f.flush()
        os.fsync(f.fileno())
        f.close()
        f = None
        try:
            os.chmod(tmp, 0o644)
        except Exception:
            pass
        os.replace(tmp, final)
    except FMError:
        try:
            if f is not None:
                f.close()
        except Exception:
            pass
        try:
            os.remove(tmp)
        except Exception:
            pass
        raise
    except Exception as e:
        try:
            if f is not None:
                f.close()
        except Exception:
            pass
        try:
            os.remove(tmp)
        except Exception:
            pass
        raise FMError("保存上传文件失败：%s" % e, 500)
    return {"ok": True, "name": name, "path": final, "size": written}


# ---------------------------------------------------------------- 后台任务（压缩 / 解压 / 安装软件包）
def task_view(st):
    out = dict(st or {})
    log = ""
    try:
        sz = os.path.getsize(TASK_LOG)
        with open(TASK_LOG, "rb") as f:
            if sz > 32768:
                f.seek(sz - 32768)
            log = f.read().decode("utf-8", "replace")
    except Exception:
        pass
    out["log"] = log
    out["running"] = not bool(out.get("done"))
    return out


def _task_alive_state(st):
    if not st or st.get("done"):
        return False
    pid = 0
    try:
        pid = int(st.get("pid") or 0)
    except Exception:
        pid = 0
    if pid > 0:
        if proc_alive(pid):
            return True
        st["state"] = "done"
        st["done"] = True
        st["success"] = False
        st["message"] = "任务进程意外退出（可能被系统终止或设备重启）"
        st["exit_code"] = -1
        st["finished_at"] = now_text()
        write_json_atomic(TASK_FILE, st)
        return False
    try:
        age = time.time() - float(st.get("started_ts") or 0)
    except Exception:
        age = 999
    if age > 15:
        st["state"] = "done"
        st["done"] = True
        st["success"] = False
        st["message"] = "任务未能启动（超时）"
        st["exit_code"] = -1
        st["finished_at"] = now_text()
        write_json_atomic(TASK_FILE, st)
        return False
    return True


def _task_start(kind, title, fields):
    if not os.path.isdir(STATE_DIR):
        os.makedirs(STATE_DIR, 0o700, exist_ok=True)
    cur = read_json(TASK_FILE)
    if cur and _task_alive_state(cur):
        raise FMError("已有后台任务正在执行（%s），请等待其完成" % (cur.get("title") or cur.get("kind") or "任务"), 409)
    st = {
        "id": "%d-%s" % (int(time.time() * 1000), os.urandom(3).hex()),
        "kind": kind, "title": title, "state": "pending", "done": False, "success": False,
        "message": "准备中…", "exit_code": None, "pid": 0,
        "started_at": now_text(), "started_ts": time.time(), "finished_at": None,
    }
    st.update(fields)
    write_json_atomic(TASK_FILE, st)
    try:
        with open(TASK_LOG, "w", encoding="utf-8"):
            pass
        logf = open(TASK_LOG, "a", encoding="utf-8")
        env = dict(os.environ)
        env.pop("HTTP_COOKIE", None)
        subprocess.Popen([sys.executable, "-B", SRC, "_task", TASK_FILE], stdin=subprocess.DEVNULL,
                         stdout=logf, stderr=subprocess.STDOUT, close_fds=True, start_new_session=True, env=env)
        logf.close()
    except Exception as e:
        st["state"] = "done"
        st["done"] = True
        st["success"] = False
        st["message"] = "启动后台任务失败：%s" % e
        write_json_atomic(TASK_FILE, st)
        raise FMError(st["message"], 500)
    return task_view(st)


def _update_task(path, **kw):
    st = read_json(path) or {}
    st.update(kw)
    write_json_atomic(path, st)


def op_compress_start(body, prefs):
    paths = body.get("paths")
    name = str(body.get("name") or "").strip()
    if not isinstance(paths, list) or not paths:
        raise FMError("未选择要压缩的项目", 400)
    norm = []
    parent = None
    for raw in paths:
        p = norm_path(raw)
        if not os.path.lexists(p):
            raise FMError("项目不存在：%s" % p, 404)
        if p == "/":
            raise FMError("不允许压缩根目录", 400)
        if os.path.isdir(p) and not os.path.islink(p) and contains_mount(p):
            raise FMError("目录或其子目录包含挂载点，无法压缩：%s" % p, 409)
        pa = posixpath.dirname(p) or "/"
        if parent is None:
            parent = pa
        elif pa != parent:
            raise FMError("只能压缩同一目录下的项目（当前所选不在同一目录）", 400)
        norm.append(p)
    if not name:
        base = posixpath.basename(norm[0].rstrip("/"))
        name = (base + ".tar.gz") if len(norm) == 1 else ("archive-%d项.tar.gz" % len(norm))
    if not name.lower().endswith(".tar.gz"):
        name = name + ".tar.gz"
    if not valid_name(name):
        raise FMError("压缩文件名无效", 400)
    guard_write(posixpath.join(parent, name), prefs)
    dest = posixpath.join(parent, name)
    if os.path.lexists(dest):
        raise FMError("目标文件已存在：%s" % name, 409)
    ensure_space(parent, 0)
    return _task_start("compress", "压缩为 tar.gz", {"paths": norm, "dest": dest, "out_name": name})


def detect_archive(path):
    low = os.path.basename(path).lower()
    for suf, fmt in ((".tar.gz", "tar.gz"), (".tar.bz2", "tar.bz2"), (".tar.xz", "tar.xz"), (".tgz", "tgz"),
                     (".tbz2", "tar.bz2"), (".tbz", "tar.bz2"), (".txz", "tar.xz"), (".zip", "zip"),
                     (".tar", "tar"), (".gz", "gz"), (".bz2", "bz2"), (".xz", "xz")):
        if low.endswith(suf) and len(low) > len(suf):
            return fmt
    return None


def strip_archive_suffix(name):
    low = name.lower()
    for suf in (".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".tbz2", ".tbz", ".txz", ".zip", ".tar", ".gz", ".bz2", ".xz"):
        if low.endswith(suf) and len(name) > len(suf):
            return name[:-len(suf)]
    return "archive_extract"


def op_extract_start(body, prefs):
    p = norm_path(body.get("path"))
    if not os.path.lexists(p) or not os.path.isfile(p):
        raise FMError("压缩包不存在：%s" % p, 404)
    fmt = detect_archive(p)
    if not fmt:
        raise FMError("不支持或不认识的压缩格式（支持 zip / tar / tar.gz / tgz / tar.bz2 / tar.xz / gz / bz2 / xz）", 400)
    parent = posixpath.dirname(p) or "/"
    base = strip_archive_suffix(os.path.basename(p))
    if not base or base in (".", ".."):
        base = "archive_extract"
    dest = posixpath.join(parent, base)
    guard_write(dest, prefs)
    if os.path.lexists(dest):
        raise FMError("解压目标已存在：%s" % dest, 409)
    ensure_space(parent, 0)
    return _task_start("extract", "解压压缩包", {"path": p, "dest": dest, "fmt": fmt, "archive_name": os.path.basename(p)})


def op_pkg_start(body, prefs):
    p = norm_path(body.get("path"))
    if not os.path.lexists(p) or not os.path.isfile(p):
        raise FMError("安装包不存在：%s" % p, 404)
    ext = ext_of(p)
    if ext not in ("ipk", "apk"):
        raise FMError("仅支持 .ipk 或 .apk 安装包", 400)
    installer = "apk" if ext == "apk" else "opkg"
    exe = shutil.which(installer)
    if not exe:
        raise FMError("未找到 %s 命令，无法安装该软件包" % installer, 400)
    return _task_start("pkg", "安装软件包", {"path": p, "installer": installer, "exe": exe,
                                          "package_name": os.path.basename(p), "pkg_type": ext})


def op_task_get(tid):
    st = read_json(TASK_FILE)
    if not st or str(st.get("id")) != str(tid):
        raise FMError("任务不存在或已过期", 404)
    if not st.get("done"):
        _task_alive_state(st)
        st = read_json(TASK_FILE) or st
    return {"ok": True, "task": task_view(st)}


# ---------------------------------------------------------------- 任务子进程实现
def _safe_member(dest, name):
    if not name or name.startswith("/"):
        raise FMError("压缩包包含不安全的绝对路径：%s" % (name or "(空)"), 400)
    parts = []
    for seg in name.replace("\\", "/").split("/"):
        if seg in ("", "."):
            continue
        if seg == "..":
            raise FMError("压缩包包含不安全的路径（../）：%s" % name, 400)
        parts.append(seg)
    if not parts:
        return dest
    target = os.path.normpath(os.path.join(dest, *parts))
    base = os.path.normpath(dest)
    if not (target == base or target.startswith(base + os.sep)):
        raise FMError("压缩包包含越界路径：%s" % name, 400)
    return target


def _safe_link(dest, member_name, linkname, hard=False):
    if not linkname or linkname.startswith("/"):
        raise FMError("压缩包包含指向绝对路径的链接：%s -> %s" % (member_name, linkname), 400)
    if hard:
        target = _safe_member(dest, linkname)
        if target == os.path.normpath(dest):
            raise FMError("压缩包包含无效的硬链接：%s" % member_name, 400)
        return target
    base = os.path.dirname(_safe_member(dest, member_name))
    resolved = os.path.normpath(os.path.join(base, linkname))
    root = os.path.normpath(dest)
    if not (resolved == root or resolved.startswith(root + os.sep)):
        raise FMError("压缩包包含越界的符号链接：%s -> %s" % (member_name, linkname), 400)
    return linkname


def _extract_tar(arc, dest, parent):
    with tarfile.open(arc, "r:*") as tf:
        members = tf.getmembers()
    total = 0
    for m in members:
        if m.issym() or m.islnk():
            _safe_link(dest, m.name, m.linkname, hard=m.islnk())
        else:
            _safe_member(dest, m.name)
        if m.isfile():
            total += int(m.size or 0)
    ensure_space(parent, total)
    created = False
    count = 0
    hardlinks = []
    try:
        os.makedirs(dest, 0o755)
        created = True
        with tarfile.open(arc, "r:*") as tf:
            for m in tf.getmembers():
                target = _safe_member(dest, m.name)
                if m.isdir():
                    os.makedirs(target, exist_ok=True)
                    if m.mode:
                        try:
                            os.chmod(target, m.mode & 0o777)
                        except Exception:
                            pass
                elif m.issym():
                    os.makedirs(os.path.dirname(target), exist_ok=True)
                    link = _safe_link(dest, m.name, m.linkname)
                    if os.path.lexists(target):
                        _remove_path(target)
                    os.symlink(link, target)
                    count += 1
                elif m.islnk():
                    hardlinks.append(m)
                elif m.isfile():
                    os.makedirs(os.path.dirname(target), exist_ok=True)
                    src = tf.extractfile(m)
                    if src is None:
                        raise FMError("无法读取压缩包成员：%s" % m.name, 400)
                    with src, open(target, "wb") as out:
                        shutil.copyfileobj(src, out, 64 * 1024)
                    try:
                        os.chmod(target, (m.mode or 0o644) & 0o777)
                        os.utime(target, (m.mtime, m.mtime))
                    except Exception:
                        pass
                    count += 1
                    print("  %s" % m.name)
                    sys.stdout.flush()
                else:
                    raise FMError("压缩包包含不支持的成员类型：%s" % m.name, 400)
            for m in hardlinks:
                target = _safe_member(dest, m.name)
                src = _safe_link(dest, m.name, m.linkname, hard=True)
                if not os.path.exists(src):
                    raise FMError("压缩包硬链接目标不存在：%s -> %s" % (m.name, m.linkname), 400)
                os.makedirs(os.path.dirname(target), exist_ok=True)
                if os.path.lexists(target):
                    _remove_path(target)
                os.link(src, target)
                count += 1
    except Exception:
        if created:
            shutil.rmtree(dest, ignore_errors=True)
        raise
    return count


def _extract_zip(arc, dest, parent):
    with zipfile.ZipFile(arc) as zf:
        infos = zf.infolist()
        total = 0
        for info in infos:
            _safe_member(dest, info.filename)
            mode = (info.external_attr >> 16) & 0o170000
            if mode == 0o120000:
                raise FMError("压缩包包含符号链接（%s），为避免风险已拒绝解压" % info.filename, 400)
            if not info.is_dir():
                total += int(info.file_size or 0)
    ensure_space(parent, total)
    created = False
    count = 0
    try:
        os.makedirs(dest, 0o755)
        created = True
        with zipfile.ZipFile(arc) as zf:
            for info in zf.infolist():
                target = _safe_member(dest, info.filename)
                if info.is_dir():
                    os.makedirs(target, exist_ok=True)
                    continue
                os.makedirs(os.path.dirname(target), exist_ok=True)
                with zf.open(info) as src, open(target, "wb") as out:
                    shutil.copyfileobj(src, out, 64 * 1024)
                unix_mode = (info.external_attr >> 16) & 0o777
                try:
                    os.chmod(target, unix_mode or 0o644)
                except Exception:
                    pass
                count += 1
                print("  %s" % info.filename)
                sys.stdout.flush()
    except Exception:
        if created:
            shutil.rmtree(dest, ignore_errors=True)
        raise
    return count


def task_compress(st):
    dest = st["dest"]
    tmp = dest + ".part"
    paths = st.get("paths") or []
    print("开始压缩 %d 项 → %s" % (len(paths), os.path.basename(dest)))
    sys.stdout.flush()
    try:
        with tarfile.open(tmp, "w:gz") as tf:
            for p in paths:
                nm = os.path.basename(p.rstrip("/"))
                print("  + %s" % nm)
                sys.stdout.flush()
                tf.add(p, arcname=nm, recursive=True)
        os.replace(tmp, dest)
    except Exception:
        try:
            os.remove(tmp)
        except Exception:
            pass
        raise
    sz = os.path.getsize(dest)
    print("完成：%s（%s）" % (os.path.basename(dest), fmt_size(sz)))
    return True, 0, "压缩完成：%s（%s，%d 项）" % (os.path.basename(dest), fmt_size(sz), len(paths))


def task_extract(st):
    arc = st["path"]
    dest = st["dest"]
    fmt = st.get("fmt") or ""
    parent = os.path.dirname(dest) or "/"
    name = os.path.basename(arc)
    print("解压 %s → %s（%s）" % (name, dest, fmt))
    sys.stdout.flush()
    if fmt == "zip":
        count = _extract_zip(arc, dest, parent)
    elif fmt in ("tar", "tar.gz", "tgz", "tar.bz2", "tar.xz"):
        count = _extract_tar(arc, dest, parent)
    elif fmt in ("gz", "bz2", "xz"):
        ensure_space(parent, 0)
        tmp = dest + ".part"
        try:
            if fmt == "gz":
                import gzip
                src = gzip.open(arc, "rb")
            elif fmt == "bz2":
                import bz2
                src = bz2.open(arc, "rb")
            else:
                import lzma
                src = lzma.open(arc, "rb")
            with src, open(tmp, "wb") as out:
                shutil.copyfileobj(src, out, 64 * 1024)
            os.chmod(tmp, 0o644)
            os.replace(tmp, dest)
            count = 1
            print("  %s" % os.path.basename(dest))
        except Exception:
            try:
                os.remove(tmp)
            except Exception:
                pass
            raise
    else:
        raise FMError("不支持的压缩格式：%s" % fmt, 400)
    print("完成：共 %d 项 → %s" % (count, dest))
    return True, 0, "已解压 %d 项到 %s" % (count, dest)


def task_pkg(st):
    p = st["path"]
    installer = st.get("installer") or ""
    exe = st.get("exe") or shutil.which(installer)
    if not exe:
        raise FMError("未找到 %s 命令" % installer, 400)
    if installer == "apk":
        cmd = [exe, "add", "--allow-untrusted", p]
    else:
        cmd = [exe, "install", p]
    print("$ " + " ".join(cmd))
    sys.stdout.flush()
    try:
        p1 = subprocess.run(cmd, stdout=sys.stdout, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
    except Exception as e:
        raise FMError("执行 %s 失败：%s" % (installer, e), 500)
    rc = int(p1.returncode)
    print("退出码：%d" % rc)
    sys.stdout.flush()
    if rc == 0:
        return True, 0, "安装成功：%s" % os.path.basename(p)
    return False, rc, "安装失败（退出码 %d）：%s" % (rc, os.path.basename(p))


def task_main(argv):
    if not argv:
        return 1
    state_path = argv[0]
    st = read_json(state_path)
    if not st:
        return 1
    _update_task(state_path, pid=os.getpid(), state="running", message="正在执行…")
    ok = False
    rc = 0
    msg = ""
    kind = st.get("kind")
    try:
        if kind == "compress":
            ok, rc, msg = task_compress(st)
        elif kind == "extract":
            ok, rc, msg = task_extract(st)
        elif kind == "pkg":
            ok, rc, msg = task_pkg(st)
        else:
            raise FMError("未知任务类型：%s" % kind, 400)
    except FMError as e:
        ok = False
        rc = 1
        msg = e.message
    except Exception as e:
        ok = False
        rc = 1
        msg = "执行失败：%s" % e
    try:
        _update_task(state_path, state="done", done=True, success=bool(ok), message=msg, exit_code=rc,
                     finished_at=now_text(), finished_ts=time.time())
    except Exception:
        pass
    try:
        sys.stdout.flush()
    except Exception:
        pass
    return 0


# ---------------------------------------------------------------- 令牌 / 偏好 CLI
def cli_main(argv):
    if not argv:
        print(json.dumps({"ok": False, "error": "用法: filemgr.py token|nav|list|read|prefs ..."}, ensure_ascii=False))
        return 2
    cmd = argv[0]
    try:
        if cmd == "token":
            if len(argv) > 1:
                print(json.dumps(create_token(argv[1]), ensure_ascii=False))
            else:
                print(json.dumps(create_token(43200, reuse=True), ensure_ascii=False))
            return 0
        if cmd == "verify-token":
            print(json.dumps({"ok": verify_token(argv[1] if len(argv) > 1 else ""), "exp": (read_json(TOKEN_FILE) or {}).get("exp")}, ensure_ascii=False))
            return 0
        if cmd == "nav":
            print(json.dumps(op_nav(), ensure_ascii=False))
            return 0
        if cmd == "list":
            hidden = None
            if len(argv) > 2:
                hidden = argv[2]
            print(json.dumps(op_list(argv[1] if len(argv) > 1 else "/", hidden), ensure_ascii=False))
            return 0
        if cmd == "read":
            print(json.dumps(op_read(argv[1] if len(argv) > 1 else "/"), ensure_ascii=False))
            return 0
        if cmd == "prefs":
            prefs = get_prefs()
            if len(argv) == 1:
                print(json.dumps({"ok": True, "prefs": prefs}, ensure_ascii=False))
                return 0
            body = {}
            i = 1
            while i < len(argv):
                k = argv[i]
                v = argv[i + 1] if i + 1 < len(argv) else ""
                if k == "--home":
                    body["home"] = v
                elif k == "--view":
                    body["view"] = v
                elif k == "--hidden":
                    body["hidden"] = v
                elif k == "--allow-system":
                    body["allow_system"] = v
                i += 2
            print(json.dumps({"ok": True, "prefs": save_prefs(body, prefs)}, ensure_ascii=False))
            return 0
        if cmd == "_task":
            return task_main(argv[1:])
        print(json.dumps({"ok": False, "error": "未知命令：%s" % cmd}, ensure_ascii=False))
        return 2
    except FMError as e:
        print(json.dumps({"ok": False, "error": e.message}, ensure_ascii=False))
        return 1


# ---------------------------------------------------------------- CGI 实现
STATUS_TEXT = {
    200: "OK", 206: "Partial Content", 400: "Bad Request", 401: "Unauthorized", 403: "Forbidden",
    404: "Not Found", 405: "Method Not Allowed", 409: "Conflict", 411: "Length Required",
    413: "Payload Too Large", 416: "Range Not Satisfiable", 500: "Internal Server Error",
    507: "Insufficient Storage",
}


def _env_int(name):
    v = os.environ.get(name, "")
    if v == "":
        return None
    try:
        return int(v)
    except Exception:
        return None


def _split_qs(qs):
    out = {}
    for kv in (qs or "").split("&"):
        if not kv:
            continue
        k, _, v = kv.partition("=")
        out[urllib.parse.unquote_plus(k)] = urllib.parse.unquote_plus(v)
    return out


def _same_origin():
    origin = os.environ.get("HTTP_ORIGIN", "")
    host = os.environ.get("HTTP_HOST", "")
    if not origin or origin == "null" or not host:
        return True
    try:
        o = urllib.parse.urlparse(origin)
        return o.netloc.lower() == host.lower()
    except Exception:
        return False


def _cgi_send_json(status, obj):
    body = json.dumps(obj, ensure_ascii=False).encode("utf-8")
    hdr = ("Status: %d %s\r\nContent-Type: application/json; charset=utf-8\r\n"
           "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\n"
           "Content-Length: %d\r\nConnection: close\r\n\r\n" % (status, STATUS_TEXT.get(status, "Error"), len(body)))
    sys.stdout.write(hdr)
    sys.stdout.flush()
    sys.stdout.buffer.write(body)
    sys.stdout.buffer.flush()


def _cgi_send_headers(status, headers):
    lines = ["Status: %d %s" % (status, STATUS_TEXT.get(status, ""))]
    for k, v in headers:
        lines.append("%s: %s" % (k, v))
    lines.append("Connection: close")
    sys.stdout.write("\r\n".join(lines) + "\r\n\r\n")
    sys.stdout.flush()


def _cgi_body_json():
    clen = _env_int("CONTENT_LENGTH") or 0
    if clen > MAX_JSON:
        raise FMError("请求体过大", 413)
    raw = sys.stdin.buffer.read(clen) if clen > 0 else b""
    if not raw:
        return {}
    try:
        obj = json.loads(raw.decode("utf-8"))
    except Exception:
        raise FMError("请求体不是有效的 JSON", 400)
    if not isinstance(obj, dict):
        raise FMError("请求体格式无效", 400)
    return obj


def _cgi_stream_file(path, download, rng=""):
    p = norm_path(path)
    if not os.path.exists(p):
        raise FMError("文件不存在：%s" % p, 404)
    if os.path.isdir(p):
        raise FMError("这是目录，不能下载或预览", 400)
    if not os.path.isfile(p):
        raise FMError("不是普通文件：%s" % p, 400)
    name = posixpath.basename(p.rstrip("/"))
    ext = ext_of(name)
    if download:
        ctype = "application/octet-stream"
    else:
        if ext not in MIME_MAP:
            raise FMError("该文件类型不支持在页面内预览，请下载后查看", 400)
        ctype = MIME_MAP[ext]
    try:
        size = os.path.getsize(p)
    except Exception as e:
        raise FMError("读取文件信息失败：%s" % e, 500)
    headers = [
        ("Content-Type", ctype),
        ("Cache-Control", "no-store"),
        ("X-Content-Type-Options", "nosniff"),
        ("Accept-Ranges", "bytes"),
    ]
    if download:
        fallback = "".join(ch if 32 <= ord(ch) < 127 and ch not in '"\\;' else "_" for ch in name) or "download"
        headers.append(("Content-Disposition", "attachment; filename=\"%s\"; filename*=UTF-8''%s" % (
            fallback, urllib.parse.quote(name, safe=""))))
    else:
        headers.append(("Content-Disposition", "inline"))
        if ext == "svg":
            headers.append(("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'"))
    status = 200
    start = 0
    end = size - 1
    # uhttpd 不向 CGI 透传 Range 头（白名单里只有 HTTP_IF_RANGE），故同时支持 range 查询参数；
    # 浏览器 <video>/<audio> 发出的 Range 在 uhttpd 下会被忽略而返回 200 全量内容。
    if rng and not download and size > 0:
        m = re.match(r"^bytes=(\d*)-(\d*)$", rng.strip())
        if not m or (m.group(1) == "" and m.group(2) == ""):
            headers.append(("Content-Range", "bytes */%d" % size))
            _cgi_send_headers(416, headers + [("Content-Length", "0")])
            return
        if m.group(1) == "":
            suffix = int(m.group(2))
            start = max(0, size - suffix)
            end = size - 1
        else:
            start = int(m.group(1))
            end = int(m.group(2)) if m.group(2) != "" else size - 1
        if end >= size:
            end = size - 1
        if start > end or start >= size:
            headers.append(("Content-Range", "bytes */%d" % size))
            _cgi_send_headers(416, headers + [("Content-Length", "0")])
            return
        status = 206
        headers.append(("Content-Range", "bytes %d-%d/%d" % (start, end, size)))
    length = max(0, end - start + 1) if size > 0 else 0
    headers.append(("Content-Length", str(length)))
    _cgi_send_headers(status, headers)
    if length <= 0:
        return
    try:
        with open(p, "rb") as f:
            f.seek(start)
            remaining = length
            while remaining > 0:
                chunk = f.read(min(65536, remaining))
                if not chunk:
                    break
                sys.stdout.buffer.write(chunk)
                remaining -= len(chunk)
        sys.stdout.buffer.flush()
    except (BrokenPipeError, ConnectionResetError):
        pass


def _req_token(qs):
    """提取访问令牌：Authorization: Bearer（主）/ X-Lbx-Fm-Token（兼容）/ token 查询参数（raw/download）。"""
    t = os.environ.get("HTTP_X_LBX_FM_TOKEN", "")
    if not t:
        a = os.environ.get("HTTP_AUTHORIZATION", "")
        if a[:7].lower() == "bearer ":
            t = a[7:].strip()
    if not t:
        t = qs.get("token", "")
    return t


def cgi_main():
    method = os.environ.get("REQUEST_METHOD", "GET").upper()
    qs = _split_qs(os.environ.get("QUERY_STRING", ""))
    action = qs.get("action", "")
    try:
        if not _same_origin():
            _cgi_send_json(403, {"ok": False, "error": "跨源请求被拒绝"})
            return
        tok = _req_token(qs)
        if not verify_token(tok):
            _cgi_send_json(401, {"ok": False, "unauth": True, "error": "未授权或令牌已过期，请重新验证登录"})
            return
        prefs = get_prefs()
        if method == "GET":
            if action == "nav":
                _cgi_send_json(200, op_nav())
                return
            if action == "list":
                hidden = qs.get("hidden")
                _cgi_send_json(200, op_list(qs.get("path") or prefs["home"], hidden if hidden in ("0", "1") else None))
                return
            if action == "read":
                _cgi_send_json(200, op_read(qs.get("path") or ""))
                return
            if action == "hex":
                _cgi_send_json(200, op_hex(qs.get("path") or "", qs.get("offset") or "0", qs.get("length") or MAX_HEX))
                return
            if action == "raw":
                _cgi_stream_file(qs.get("path") or "", False, os.environ.get("HTTP_RANGE", "") or qs.get("range", ""))
                return
            if action == "download":
                _cgi_stream_file(qs.get("path") or "", True, os.environ.get("HTTP_RANGE", "") or qs.get("range", ""))
                return
            if action == "prefs":
                _cgi_send_json(200, {"ok": True, "prefs": prefs})
                return
            if action == "task":
                _cgi_send_json(200, op_task_get(qs.get("id") or ""))
                return
            _cgi_send_json(400, {"ok": False, "error": "未知操作：%s" % action})
            return

        if method != "POST":
            _cgi_send_json(405, {"ok": False, "error": "不支持的请求方法"})
            return

        if action == "save":
            p = qs.get("path") or ""
            clen = _env_int("CONTENT_LENGTH")
            if clen is None:
                raise FMError("缺少 Content-Length", 411)
            if clen > MAX_TEXT:
                raise FMError("文件内容过大（最大 512KB）", 413)
            raw = sys.stdin.buffer.read(clen) if clen > 0 else b""
            _cgi_send_json(200, op_save(p, raw))
            return
        if action == "upload":
            clen = _env_int("CONTENT_LENGTH")
            if clen is None:
                raise FMError("缺少 Content-Length（无法确定上传大小）", 411)
            res = op_upload_stream(qs.get("path") or "", qs.get("name") or "", qs.get("overwrite") in ("1", "true"),
                                   clen, sys.stdin.buffer)
            _cgi_send_json(200, res)
            return
        body = _cgi_body_json()
        if action == "mkdir":
            _cgi_send_json(200, op_mkdir(body, prefs))
            return
        if action == "touch":
            _cgi_send_json(200, op_touch(body, prefs))
            return
        if action == "rename":
            _cgi_send_json(200, op_rename(body, prefs))
            return
        if action == "delete":
            _cgi_send_json(200, op_delete(body, prefs))
            return
        if action == "copy":
            _cgi_send_json(200, op_transfer(body, prefs, "copy"))
            return
        if action == "move":
            _cgi_send_json(200, op_transfer(body, prefs, "move"))
            return
        if action == "chmod":
            _cgi_send_json(200, op_chmod(body, prefs))
            return
        if action == "compress":
            res = op_compress_start(body, prefs)
            res["ok"] = True
            _cgi_send_json(200, res)
            return
        if action == "extract":
            res = op_extract_start(body, prefs)
            res["ok"] = True
            _cgi_send_json(200, res)
            return
        if action == "pkg":
            res = op_pkg_start(body, prefs)
            res["ok"] = True
            _cgi_send_json(200, res)
            return
        if action == "prefs":
            saved = save_prefs(body, prefs)
            _cgi_send_json(200, {"ok": True, "prefs": saved})
            return
        _cgi_send_json(400, {"ok": False, "error": "未知操作：%s" % action})
    except FMError as e:
        out = {"ok": False, "error": e.message}
        out.update(e.extra or {})
        _cgi_send_json(e.status, out)
    except (BrokenPipeError, ConnectionResetError):
        pass
    except Exception as e:
        try:
            _cgi_send_json(500, {"ok": False, "error": "服务器内部错误：%s" % e})
        except Exception:
            pass


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "_cgi":
        cgi_main()
    else:
        sys.exit(cli_main(sys.argv[1:]))
