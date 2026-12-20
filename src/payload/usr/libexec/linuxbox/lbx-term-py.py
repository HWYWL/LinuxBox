#!/usr/bin/env python3
# LinuxBox 网页终端后端（仅 Python3 标准库，无第三方依赖）
#
# linuxbox term-serve 以 root 启动本脚本，在 127.0.0.1:<随机端口> 提供 WebSocket + 真实 PTY：
#   - 只服务本机回环（uhttpd CGI 中转），必须携带随机令牌（/ws/<token> 或 Cookie lbx_term）
#   - 每条连接 spawn 一个 PTY：ip netns exec <netns> chroot <rootfs> /usr/bin/env -i ... /bin/sh -l
#   - 浏览器输入原样写入 PTY，PTY 输出原样回传（颜色/光标/全屏程序/交互式命令均正常）
#   - 文本帧 {"type":"resize","cols":N,"rows":N} 同步窗口大小；其余帧为终端输入
#   - 看门狗：无连接超过空闲时间 / 父进程（linuxbox term-serve）退出后自动退出
#   - 浏览器配置由 LuCI 写入 STATE_DIR/term/config（0600），本机进程可读；URL 中不含任何密码
import sys


def _boot():
    import os
    here = os.path.dirname(os.path.abspath(__file__))
    if here not in sys.path:
        sys.path.insert(0, here)


_boot()

import base64  # noqa: E402
import fcntl  # noqa: E402
import hashlib  # noqa: E402
import hmac  # noqa: E402
import json  # noqa: E402
import os  # noqa: E402
import pty  # noqa: E402
import re  # noqa: E402
import selectors  # noqa: E402
import ssl  # noqa: E402
import signal  # noqa: E402
import socket  # noqa: E402
import struct  # noqa: E402
import termios  # noqa: E402
import threading  # noqa: E402
import time  # noqa: E402

WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
TOKEN_RE = re.compile(r"^[0-9a-f]{16,64}$")
MAX_WS_FRAME = 1 << 20
KILL_GRACE = 0.08


def log(msg):
    try:
        sys.stderr.write("[lbx-term] %s\n" % msg)
        sys.stderr.flush()
    except Exception:
        pass


# ---------------- WebSocket（RFC 6455） ----------------
def ws_send(conn, opcode, payload):
    b0 = 0x80 | (opcode & 0x0F)
    n = len(payload)
    if n < 126:
        hdr = bytes((b0, n))
    elif n < 65536:
        hdr = struct.pack("!BBH", b0, 126, n)
    else:
        hdr = struct.pack("!BBQ", b0, 127, n)
    conn.sendall(hdr + payload)


def _ws_read_exact(conn, n, buf):
    while len(buf) < n:
        chunk = conn.recv(65536)
        if not chunk:
            raise EOFError()
        buf.extend(chunk)
    out = bytes(buf[:n])
    del buf[:n]
    return out


def ws_read_frame(conn, buf):
    h = _ws_read_exact(conn, 2, buf)
    fin = bool(h[0] & 0x80)
    opcode = h[0] & 0x0F
    masked = bool(h[1] & 0x80)
    n = h[1] & 0x7F
    if n == 126:
        n = struct.unpack("!H", _ws_read_exact(conn, 2, buf))[0]
    elif n == 127:
        n = struct.unpack("!Q", _ws_read_exact(conn, 8, buf))[0]
    if n > MAX_WS_FRAME:
        raise ValueError("frame too large")
    mask = _ws_read_exact(conn, 4, buf) if masked else None
    payload = _ws_read_exact(conn, n, buf) if n else b""
    if mask:
        payload = bytes(c ^ mask[i & 3] for i, c in enumerate(payload))
    return fin, opcode, payload


# ---------------- HTTP ----------------
def read_http_request(conn, deadline=10.0):
    conn.settimeout(deadline)
    data = b""
    while b"\r\n\r\n" not in data:
        chunk = conn.recv(4096)
        if not chunk:
            raise EOFError()
        data += chunk
        if len(data) > 65536:
            raise ValueError("header too large")
    head = data.split(b"\r\n\r\n", 1)[0].decode("latin-1", "replace")
    lines = head.split("\r\n")
    parts = lines[0].split(" ")
    if len(parts) < 2:
        raise ValueError("bad request")
    headers = {}
    for line in lines[1:]:
        if ":" in line:
            k, v = line.split(":", 1)
            headers[k.strip().lower()] = v.strip()
    return parts[0], parts[1], headers


def http_reply(conn, status, body=b"", ctype="text/plain; charset=utf-8"):
    reason = {200: "OK", 400: "Bad Request", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed", 500: "Internal Server Error"}.get(status, "Error")
    head = ("HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n" % (status, reason, ctype, len(body))).encode("latin-1")
    try:
        conn.sendall(head + body)
    except Exception:
        pass
    try:
        conn.close()
    except Exception:
        pass


def http_reply_raw(conn, status, body=b"", ctype="text/plain; charset=utf-8"):
    """不关闭连接，供后端 /start 使用。"""
    reason = {200: "OK", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed"}.get(status, "OK")
    head = ("HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n" % (status, reason, ctype, len(body))).encode("latin-1")
    try:
        conn.sendall(head + body)
    except Exception:
        pass
    try:
        conn.close()
    except Exception:
        pass


def parse_cookie(header, name):
    if not header:
        return None
    for part in header.split(";"):
        if "=" in part:
            k, v = part.split("=", 1)
            if k.strip() == name:
                return v.strip()
    return None


# ---------------- PTY ----------------
LAUNCHER_CODE = r"""
import os, sys, fcntl, termios
slave = sys.argv[1]
shell_argv = sys.argv[2:]
try:
    f = os.open(slave, os.O_RDWR | os.O_NOCTTY)
except OSError:
    f = -1
if f >= 0:
    # 当前进程是宿主 pty.fork 的后代：已是新会话首进程并持有控制终端；
    # 重新把 chroot 后子系统里同名的 slave 设为控制终端，让 shell 得到真正的 tty
    try:
        os.setsid()
    except OSError:
        pass
    try:
        fcntl.ioctl(f, termios.TIOCSCTTY, 0)
    except OSError:
        pass
    os.dup2(f, 0); os.dup2(f, 1); os.dup2(f, 2)
    if f > 2:
        os.close(f)
try:
    os.execve(shell_argv[0], shell_argv, os.environ)
except OSError as e:
    os.write(2, ("linuxbox: cannot exec %s: %s\r\n" % (shell_argv[0], e)).encode())
    os._exit(127)
"""


def spawn_pty(cfg, cols=100, rows=30, command=None):
    """在子系统内启动 PTY 登录 shell，返回 (pid, master_fd)。

    流程（只依赖 Python 标准库）：
      1) pty.fork() 得到 slave（/dev/pts/N；rootfs 的 /dev/pts 绑定宿主 devpts，共享同一实例）
      2) 子进程 exec：ip netns exec <ns> /usr/sbin/chroot <rootfs> <env -i ...> <python> -c LAUNCHER <slave> <shell>...
         （launcher 在子系统根内、netns 已生效后，对该 slave 执行 setsid/TIOCSCTTY/dup2，再 exec shell）
      3) 若子系统内没有 python，则退化为直接 chroot+env 启动（无显式 TIOCSCTTY，tty 判定可能受影响）
    """
    rootfs = cfg.get("rootfs", "/data/linuxbox/rootfs")
    ns = cfg.get("namespace", "linuxbox")
    shell = cfg.get("shell") or "/bin/sh"
    path = cfg.get("path") or "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
    env_bin = "/usr/bin/env"
    if not os.path.exists(os.path.join(rootfs, "usr/bin/env")):
        env_bin = "/bin/env"
    login = os.path.basename(shell) in ("sh", "bash", "ash", "dash", "zsh")
    if command:
        cmd = list(command)
    else:
        cmd = [shell] + (["-l"] if login else []) + (["-i"] if login else [])
    try:
        cols = max(2, min(1000, int(cols)))
        rows = max(1, min(500, int(rows)))
    except Exception:
        cols, rows = 100, 30

    # 注意：ptmx 打开（pty.fork 内部）会触发了宿主 devpts /dev/pts/N 的节点创建；
    # 不在 fork 前 chdir 到 rootfs（fork 后 cwd 会被复位为进程的"/"），而是在 chroot 之后由
    # 命令前缀 `cd /root && exec ...` 把 shell 的初始目录切到子系统 /root。
    try:
        saved_cwd = os.getcwd()
    except OSError:
        saved_cwd = "/"

    pid, fd = pty.fork()
    if pid == 0:
        try:
            host_path = "/usr/sbin:/usr/bin:/sbin:/bin"
            os.environ["PATH"] = host_path
            os.environ.setdefault("TERM", "xterm-256color")
            os.environ.setdefault("HOME", "/root")
            try:
                slave = os.readlink("/proc/self/fd/0")
            except OSError:
                slave = "/dev/pts/0"
            # 子系统内是否有 python3 用于显式接管控制终端（多数发行版默认没有，此时退化为直接 exec shell）
            py_in = None
            for cand in ("/usr/bin/python3", "/usr/local/bin/python3", "/bin/python3"):
                if os.path.exists(os.path.join(rootfs, cand.lstrip("/"))):
                    py_in = cand
                    break
            env_argv = [env_bin, "-i", "HOME=/root", "TERM=xterm-256color", "COLORTERM=truecolor", "PATH=" + path]
            # 子系统在独立 UTS 命名空间里设置主机名（unshare -u + hostname），让提示符 \h / hostname
            # 显示子系统主机名（默认 linuxbox），而不是宿主 OpenWrt 的主机名。
            hostname = (cfg.get("hostname") or "").strip()
            unshare_bin = None
            for cand in ("/usr/bin/unshare", "/bin/unshare"):
                if os.path.exists(os.path.join(rootfs, cand.lstrip("/"))):
                    unshare_bin = cand
                    break
            hostname_bin = None
            for cand in ("/bin/hostname", "/usr/bin/hostname"):
                if os.path.exists(os.path.join(rootfs, cand.lstrip("/"))):
                    hostname_bin = cand
                    break
            if py_in:
                inner = env_argv + [py_in, "-c", LAUNCHER_CODE, slave] + cmd
            else:
                # chroot 切换后 cwd 为 /：先 cd /root 再 exec shell，让登录后的提示符显示 ~
                inner = env_argv + ["/bin/sh", "-c", 'cd /root 2>/dev/null || cd /; exec "$0" "$@"', cmd[0]] + cmd[1:]
            if unshare_bin and hostname and hostname_bin:
                inner = [unshare_bin, "-u", "/bin/sh", "-c", "%s '%s' 2>/dev/null; exec \"$@\"" % (hostname_bin, hostname.replace("'", "")), "sh"] + inner
            argv = ["ip", "netns", "exec", ns, "/usr/sbin/chroot", rootfs] + inner
            os.execvpe("ip", argv, {"PATH": host_path, "TERM": "xterm-256color", "HOME": "/root"})
        except Exception as e:
            try:
                os.write(2, ("linuxbox: 无法启动子系统 shell: %s\r\n" % e).encode("utf-8", "replace"))
            except Exception:
                pass
            os._exit(127)
    try:
        if saved_cwd:
            os.chdir(saved_cwd)
    except OSError:
        pass
    try:
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    except OSError:
        pass
    fl = fcntl.fcntl(fd, fcntl.F_GETFL)
    fcntl.fcntl(fd, fcntl.F_SETFL, fl | os.O_NONBLOCK)
    return pid, fd


def set_winsize(fd, pid, cols, rows):
    try:
        cols = max(2, min(1000, int(cols)))
        rows = max(1, min(500, int(rows)))
    except Exception:
        return
    try:
        fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    except OSError:
        return
    try:
        os.kill(pid, signal.SIGWINCH)
    except OSError:
        pass


def remove_pty(pid):
    """子进程退出后删除 pty.fork 创建的 /dev/pts/N（避免设备节点权限残留）。"""
    try:
        name = os.path.basename(os.readlink("/proc/%d/fd/0" % pid))
        if name.startswith("pts/"):
            num = name[4:]
            if num.isdigit() and num != "0":
                try:
                    os.close(os.open("/dev/ptmx", os.O_RDWR | os.O_NOCTTY))
                except OSError:
                    pass
    except Exception:
        pass


def kill_tree(pid):
    """结束 PTY 子进程及其进程组（shell 退出后残留的后台任务一并清理）。"""
    gone = False
    for sig in (signal.SIGHUP, signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(pid, sig)
        except OSError:
            pass
        try:
            os.kill(pid, sig)
        except OSError:
            gone = True
        try:
            wpid, _st = os.waitpid(pid, os.WNOHANG)
            if wpid == pid:
                return
        except ChildProcessError:
            return
        except Exception:
            pass
        if gone and sig == signal.SIGTERM:
            break
        time.sleep(KILL_GRACE * (1 if sig == signal.SIGHUP else 2))
    try:
        os.waitpid(pid, os.WNOHANG)
    except Exception:
        pass


def pty_write_all(fd, data):
    view = memoryview(data)
    while view:
        try:
            n = os.write(fd, view)
            view = view[n:]
        except BlockingIOError:
            time.sleep(0.003)
        except OSError:
            return


class Server(object):
    def __init__(self, cfg_path, token, ready_path):
        self.cfg_path = cfg_path
        self.token = token
        self.ready_path = ready_path
        self.token_path = os.path.join(os.path.dirname(cfg_path), "token")
        self.key_path = os.path.join(os.path.dirname(cfg_path), "key")
        self.running = True
        self.lock = threading.Lock()
        self.active = 0
        self.last_activity = time.time()

    def load_cfg(self):
        try:
            with open(self.cfg_path, "r", encoding="utf-8") as f:
                cfg = json.load(f)
            if isinstance(cfg, dict):
                cfg["_dir"] = os.path.dirname(self.cfg_path)
                cfg["__cfg_path__"] = self.cfg_path
            return cfg
        except Exception as e:
            log("load config failed: %s" % e)
            return None

    def handle(self, conn, addr):
        conn.settimeout(10.0)
        try:
            method, path, headers = read_http_request(conn)
        except Exception:
            try:
                conn.close()
            except Exception:
                pass
            return
        p = path.split("?", 1)[0]
        if p == "/health":
            http_reply(conn, 200, b"ok")
            return
        if p == "/start":
            if method != "POST":
                http_reply(conn, 405, b"method not allowed", "application/json; charset=utf-8")
                return
            body = b""
            try:
                n = int(headers.get("content-length") or 0)
                if 0 < n <= 4096:
                    body = conn.recv(n)
            except Exception:
                body = b""
            resp = json.dumps({
                "port": self.bound_port,
                "token": self._read_secret(self.token_path),
                "tls": bool(self._tls_enabled),
            }).encode("utf-8")
            http_reply_raw(conn, 200, resp, "application/json; charset=utf-8")
            return
        if method != "GET":
            http_reply(conn, 405, b"method not allowed")
            return
        if not p.startswith("/ws/"):
            http_reply(conn, 404, b"not found")
            return
        self.handle_ws(conn, p[4:], headers)

    def _read_secret(self, path):
        try:
            with open(path, "r") as f:
                return f.read().strip()
        except Exception:
            return ""

    def handle_ws(self, conn, tok, headers):
        expect = self._read_secret(self.token_path)
        ok = False
        if expect and TOKEN_RE.match(tok or ""):
            ok = hmac.compare_digest(tok, expect)
        if not ok:
            ck = parse_cookie(headers.get("cookie"), "lbx_term")
            if ck and expect and TOKEN_RE.match(ck):
                ok = hmac.compare_digest(ck, expect)
        if not ok:
            # uhttpd CGI 中转：URL 中的 key 与会话 key 文件比对（文件由 LuCI 写入 0600）
            key = headers.get("x-lbx-term-key", "")
            kexp = self._read_secret(self.key_path)
            if key and kexp:
                ok = hmac.compare_digest(key, kexp)
        if not ok:
            http_reply(conn, 403, b"forbidden")
            return
        key = headers.get("sec-websocket-key")
        upgrade = headers.get("upgrade", "").lower()
        if not key or "websocket" not in upgrade:
            http_reply(conn, 400, b"bad websocket handshake")
            return
        cfg = self.load_cfg()
        if not cfg:
            http_reply(conn, 500, b"config missing")
            return
        accept = base64.b64encode(hashlib.sha1((key + WS_GUID).encode("latin-1")).digest()).decode("latin-1")
        resp = ("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n" % accept).encode("latin-1")
        try:
            conn.sendall(resp)
        except Exception:
            try:
                conn.close()
            except Exception:
                pass
            return
        conn.settimeout(None)
        with self.lock:
            self.active += 1
            self.last_activity = time.time()
        try:
            self.session(conn, cfg)
        except Exception as e:
            log("session error: %s" % e)
        finally:
            try:
                conn.close()
            except Exception:
                pass
            with self.lock:
                self.active -= 1
                self.last_activity = time.time()

    def session(self, conn, cfg):
        send_lock = threading.Lock()
        closed = threading.Event()

        def push(opcode, payload):
            if closed.is_set():
                return
            with send_lock:
                ws_send(conn, opcode, payload)

        try:
            pid, fd = spawn_pty(cfg, cfg.get("cols") or 100, cfg.get("rows") or 30, cfg.get("command"))
        except Exception as e:
            log("spawn failed: %s" % e)
            try:
                push(0x1, json.dumps({"type": "error", "message": "无法启动子系统 shell：%s" % e}).encode("utf-8"))
                push(0x8, b"")
            except Exception:
                pass
            return
        log("session start pid=%d" % pid)

        def reader():
            buf = bytearray()
            frag_op = None
            frag = bytearray()
            try:
                while not closed.is_set() and self.running:
                    try:
                        fin, opcode, payload = ws_read_frame(conn, buf)
                    except Exception:
                        break
                    if opcode == 0x8:
                        try:
                            push(0x8, payload[:2])
                        except Exception:
                            pass
                        break
                    if opcode == 0x9:
                        try:
                            push(0xA, payload)
                        except Exception:
                            pass
                        continue
                    if opcode == 0xA:
                        continue
                    if opcode in (0x1, 0x2, 0x0):
                        if opcode != 0x0:
                            frag_op = opcode
                            frag = bytearray()
                        elif frag_op is None:
                            frag_op = 0x2
                        frag.extend(payload)
                        if not fin:
                            if len(frag) > MAX_WS_FRAME:
                                break
                            continue
                        data = bytes(frag)
                        is_text = (frag_op == 0x1)
                        frag = bytearray()
                        frag_op = None
                        if is_text:
                            txt = data.decode("utf-8", "replace").strip()
                            if txt.startswith("{") and '"resize"' in txt:
                                try:
                                    msg = json.loads(txt)
                                    if isinstance(msg, dict) and msg.get("type") == "resize":
                                        set_winsize(fd, pid, msg.get("cols"), msg.get("rows"))
                                        continue
                                except Exception:
                                    pass
                        pty_write_all(fd, data)
            finally:
                closed.set()
                kill_tree(pid)

        t = threading.Thread(target=reader, daemon=True)
        t.start()

        sel = selectors.DefaultSelector()
        try:
            sel.register(fd, selectors.EVENT_READ)
            while not closed.is_set() and self.running:
                events = sel.select(timeout=0.25)
                if not events:
                    continue
                try:
                    data = os.read(fd, 65536)
                except BlockingIOError:
                    continue
                except OSError:
                    data = b""
                if not data:
                    break
                try:
                    push(0x2, data)
                except Exception:
                    break
        finally:
            try:
                sel.close()
            except Exception:
                pass
            closed.set()
            remove_pty(pid)
            kill_tree(pid)
            try:
                os.close(fd)
            except OSError:
                pass
            try:
                push(0x1, b'{"type":"exit"}')
            except Exception:
                pass
            try:
                conn.shutdown(socket.SHUT_RDWR)
            except Exception:
                pass
            t.join(timeout=1.0)
            log("session end pid=%d" % pid)

    def watchdog(self, idle, parent_pid):
        while self.running:
            time.sleep(1.0)
            if parent_pid:
                try:
                    os.kill(parent_pid, 0)
                except OSError:
                    self.running = False
                    break
            with self.lock:
                idle_for = time.time() - self.last_activity
                active = self.active
            if active == 0 and idle_for > min(float(idle), 10.0):
                log("no active session, exiting")
                self.running = False
                break
            if idle_for > float(idle) and active == 0:
                self.running = False
                break
        os._exit(0)

    def _ssl_ctx(self):
        try:
            cert = self.cfg_tls_cert
            key = self.cfg_tls_key
            if not cert or not key or not os.path.exists(cert) or not os.path.exists(key):
                return None
            ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            ctx.load_cert_chain(cert, key)
            return ctx
        except Exception as e:
            log("tls setup failed: %s" % e)
            return None

    def serve(self, port):
        self.cfg_tls_cert = ""
        self.cfg_tls_key = ""
        try:
            _cfg = self.load_cfg() or {}
            self.cfg_tls_cert = _cfg.get("tls_cert") or ""
            self.cfg_tls_key = _cfg.get("tls_key") or ""
        except Exception:
            pass
        ssl_ctx = self._ssl_ctx()
        self._tls_enabled = ssl_ctx is not None
        self.bound_port = port
        srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        # 监听所有地址（LAN 直连 WebSocket；uhttpd CGI 无法透传 Upgrade 头，前端将直接连接本端口）
        srv.bind(("0.0.0.0", port))
        srv.listen(32)
        srv.settimeout(0.5)
        if self.ready_path:
            try:
                tmp = self.ready_path + ".tmp"
                with open(tmp, "w") as f:
                    f.write(str(port))
                os.rename(tmp, self.ready_path)
            except Exception as e:
                log("write ready failed: %s" % e)
        log("listening on 0.0.0.0:%d%s" % (port, " (wss)" if ssl_ctx else " (ws)"))
        while self.running:
            try:
                conn, addr = srv.accept()
            except socket.timeout:
                continue
            except OSError:
                if not self.running:
                    break
                continue
            if ssl_ctx is not None:
                def _wrap_wrap(c=conn, a=addr, ctx=ssl_ctx):
                    try:
                        c.settimeout(5.0)
                        first = c.recv(1, socket.MSG_PEEK)
                        if first == b"\x16":
                            w = ctx.wrap_socket(c, server_side=True)
                            w.settimeout(10.0)
                            self.handle(w, a)
                            return
                    except Exception as e:
                        log("tls handshake failed from %s: %s" % (a[0], e))
                        try:
                            c.close()
                        except Exception:
                            pass
                        return
                    # 明文 HTTP/WebSocket（前端 wss 失败后回退 ws，同一端口同时支持）
                    try:
                        c.settimeout(10.0)
                    except Exception:
                        pass
                    self.handle(c, a)
                threading.Thread(target=_wrap_wrap, daemon=True).start()
            else:
                threading.Thread(target=self.handle, args=(conn, addr), daemon=True).start()
        try:
            srv.close()
        except Exception:
            pass

    def stop(self, *_a):
        self.running = False


def main():
    args = sys.argv[1:]
    cfg_path = args[0] if len(args) > 0 else ""
    port = int(args[1]) if len(args) > 1 else 0
    ready_path = args[2] if len(args) > 2 else ""
    idle = float(args[3]) if len(args) > 3 else 120.0
    if not cfg_path or not port:
        log("usage: lbx-term-py.py <config.json> <port> [ready_file] [idle]")
        sys.exit(2)
    # 自身加入资源限制 cgroup（linuxbox/limits）；失败忽略（例如 cgroup 未启用）
    try:
        _cgp = "/sys/fs/cgroup/linuxbox/limits/cgroup.procs"
        if os.path.exists(_cgp):
            with open(_cgp, "w") as _f:
                _f.write(str(os.getpid()))
    except Exception:
        pass
    # 令牌文件每次握手时读取（cmd_term_serve 每次打开终端都会轮换），不缓存启动时的旧值
    srv = Server(cfg_path, "", ready_path)
    signal.signal(signal.SIGTERM, srv.stop)
    signal.signal(signal.SIGINT, srv.stop)
    signal.signal(signal.SIGHUP, srv.stop)
    threading.Thread(target=srv.watchdog, args=(idle, 0), daemon=True).start()
    srv.serve(port)


if __name__ == "__main__":
    main()
