#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""RPKG v1 Ed25519 签名辅助（仅标准库，遵循 ZTEPlus 的 RPKG 签名约定）。

约定（来自 ZTEPlus docs/design/RPKG-V1.md）：
  - 私钥种子文件：``rpkg-v1-seed <64 位十六进制>\\n``（32 字节 seed）
  - 公钥文件：``rpkg-v1-public <64 位十六进制>\\n``
  - 签名消息：``b"rpkg-v1\\n" + manifest.json 原始字节``
  - ``signature.sig``：64 字节裸 Ed25519 签名
  - ``manifest.publisher``：``sha256(32 字节公钥原始字节)`` 的十六进制
"""
import hashlib
import os
import secrets

_P = 2 ** 255 - 19
_L = 2 ** 252 + 27742317777372353535851937790883648493
_D = (-121665 * pow(121666, _P - 2, _P)) % _P
_BX = 15112221349535400772501151409588531511454012693041857206046113283949847762202
_BY = 46316835694926478169428394003475163141307993866256225615783033603165251855960
_B = (_BX, _BY, 1, (_BX * _BY) % _P)


def _add(p1, p2):
    a = ((p1[1] - p1[0]) * (p2[1] - p2[0])) % _P
    b = ((p1[1] + p1[0]) * (p2[1] + p2[0])) % _P
    c = (2 * p1[3] * p2[3] * _D) % _P
    d = (2 * p1[2] * p2[2]) % _P
    e = (b - a) % _P
    f = (d - c) % _P
    g = (d + c) % _P
    h = (b + a) % _P
    return (e * f % _P, g * h % _P, f * g % _P, e * h % _P)


def _mul(pt, scalar):
    out = (0, 1, 1, 0)
    while scalar:
        if scalar & 1:
            out = _add(out, pt)
        pt = _add(pt, pt)
        scalar >>= 1
    return out


def _encode(pt):
    x, y, z, _ = pt
    zi = pow(z, _P - 2, _P)
    x = x * zi % _P
    y = y * zi % _P
    return (y | ((x & 1) << 255)).to_bytes(32, "little")


def _expand(seed):
    if len(seed) != 32:
        raise ValueError("ed25519 seed 必须为 32 字节")
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    return a, h[32:]


def public_key(seed):
    """由 32 字节种子派生 32 字节公钥。"""
    a, _ = _expand(seed)
    return _encode(_mul(_B, a))


def sign(seed, message):
    """返回 64 字节 Ed25519 签名（R || S）。"""
    a, prefix = _expand(seed)
    pub = public_key(seed)
    r = int.from_bytes(hashlib.sha512(prefix + message).digest(), "little") % _L
    r_enc = _encode(_mul(_B, r))
    k = int.from_bytes(hashlib.sha512(r_enc + pub + message).digest(), "little") % _L
    s = (r + k * a) % _L
    return r_enc + s.to_bytes(32, "little")


def verify(public, message, signature):
    """校验 Ed25519 签名（用于打包后自检）。"""
    if len(public) != 32 or len(signature) != 64:
        return False
    try:
        if not _decompress(public):
            return False
    except Exception:
        return False
    r_enc, s_enc = signature[:32], signature[32:]
    s = int.from_bytes(s_enc, "little")
    if s >= _L:
        return False
    try:
        a_pt = _decompress(public)
    except Exception:
        return False
    k = int.from_bytes(hashlib.sha512(r_enc + public + message).digest(), "little") % _L
    # R' = S*B - k*A = S*B + (L-k)*A
    neg_a = (a_pt[0] * -1 % _P, a_pt[1], a_pt[2], a_pt[3] * -1 % _P)
    r_check = _add(_mul(_B, s), _mul(neg_a, k))
    return _encode(r_check) == r_enc


def _decompress(enc):
    y = int.from_bytes(enc, "little")
    sign_bit = y >> 255
    y &= (1 << 255) - 1
    if y >= _P:
        raise ValueError("invalid point")
    y2 = y * y % _P
    u = (y2 - 1) % _P
    v = (_D * y2 + 1) % _P
    x2 = u * pow(v, _P - 2, _P) % _P
    x = pow(x2, (_P + 3) // 8, _P)
    if (x * x - x2) % _P != 0:
        x = x * pow(2, (_P - 1) // 4, _P) % _P
    if (x * x - x2) % _P != 0:
        raise ValueError("invalid point")
    if (x & 1) != sign_bit:
        x = _P - x
    return (x, y, 1, x * y % _P)


# ---------- 密钥文件读写 ----------

KEY_PREFIX = "rpkg-v1-seed "
PUB_PREFIX = "rpkg-v1-public "


def generate_keypair():
    """返回 (seed_bytes, pub_bytes)。"""
    seed = secrets.token_bytes(32)
    return seed, public_key(seed)


def format_seed(seed):
    return KEY_PREFIX + seed.hex() + "\n"


def format_public(pub):
    return PUB_PREFIX + pub.hex() + "\n"


def publisher_digest(pub):
    return hashlib.sha256(pub).hexdigest()


def parse_seed(text):
    s = text.strip()
    if s.startswith(KEY_PREFIX):
        s = s[len(KEY_PREFIX):].strip()
    try:
        raw = bytes.fromhex(s)
    except ValueError as exc:
        raise ValueError("无效的私钥文件（需要 rpkg-v1-seed <64位十六进制>）") from exc
    if len(raw) != 32:
        raise ValueError("无效的私钥文件（种子长度必须为 32 字节）")
    return raw


def parse_public(text):
    s = text.strip()
    if s.startswith(PUB_PREFIX):
        s = s[len(PUB_PREFIX):].strip()
    try:
        raw = bytes.fromhex(s)
    except ValueError as exc:
        raise ValueError("无效的公钥文件（需要 rpkg-v1-public <64位十六进制>）") from exc
    if len(raw) != 32:
        raise ValueError("无效的公钥文件（公钥长度必须为 32 字节）")
    return raw


def load_seed_file(path):
    with open(path, encoding="utf-8") as fh:
        return parse_seed(fh.read())


def load_public_file(path):
    with open(path, encoding="utf-8") as fh:
        return parse_public(fh.read())


def write_key_files(key_path, seed, pub):
    os.makedirs(os.path.dirname(os.path.abspath(key_path)), exist_ok=True)
    fd = os.open(key_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(format_seed(seed))
    pub_path = os.path.splitext(key_path)[0] + ".pub"
    with open(pub_path, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(format_public(pub))
    return pub_path
