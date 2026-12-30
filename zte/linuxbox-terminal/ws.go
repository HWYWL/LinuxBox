package terminal

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// 纯标准库实现的服务端 WebSocket（RFC 6455），仅覆盖终端所需子集：
// 文本/二进制帧、分片续帧、ping/pong/close 控制帧；客户端帧必须掩码。
const (
	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

	wsOpContinuation = 0x0
	wsOpText         = 0x1
	wsOpBinary       = 0x2
	wsOpClose        = 0x8
	wsOpPing         = 0x9
	wsOpPong         = 0xA

	wsMaxMessage = 4 << 20          // 单条消息上限：足够多行粘贴，同时防止内存滥用
	wsWriteWait  = 10 * time.Second // 单帧写超时
	wsReadWait   = 75 * time.Second // 服务端每 30s 发 ping（浏览器自动回 pong），超时视为断链
)

var (
	errWSProtocol   = errors.New("websocket 协议错误")
	errWSMessageBig = errors.New("websocket 消息过大")
	errBadUpgrade   = errors.New("非法的 WebSocket 升级请求")
)

type wsConn struct {
	conn      net.Conn
	br        *bufio.Reader
	maxMsg    int64
	writeMu   sync.Mutex
	closeOnce sync.Once
	closed    chan struct{}
}

func wsAcceptKey(key string) string {
	h := sha1.New()
	_, _ = h.Write([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// headerHasToken 判断逗号分隔的头部（如 Connection: keep-alive, Upgrade）是否包含指定 token。
func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// upgradeWS 完成握手并劫持连接；失败时已向客户端写出 JSON 错误响应。
func upgradeWS(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "bad_method", "WebSocket 仅支持 GET 升级")
		return nil, errBadUpgrade
	}
	if !headerHasToken(r.Header, "Connection", "upgrade") || !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		writeErr(w, http.StatusBadRequest, "bad_request", "需要 WebSocket 升级请求（Upgrade: websocket）")
		return nil, errBadUpgrade
	}
	if strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		writeErr(w, http.StatusUpgradeRequired, "bad_version", "仅支持 WebSocket 协议版本 13")
		return nil, errBadUpgrade
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "缺少 Sec-WebSocket-Key")
		return nil, errBadUpgrade
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "unsupported", "当前连接不支持协议升级")
		return nil, errBadUpgrade
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + wsAcceptKey(key) + "\r\n\r\n"
	_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
	if _, err := conn.Write([]byte(resp)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return &wsConn{
		conn:   conn,
		br:     rw.Reader, // 保留可能与握手一起到达的早期帧
		maxMsg: wsMaxMessage,
		closed: make(chan struct{}),
	}, nil
}

// ---------- 写 ----------

func (c *wsConn) writeFrame(op byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.writeFrameLocked(op, payload)
}

func (c *wsConn) writeFrameLocked(op byte, payload []byte) error {
	var hdr [10]byte
	hdr[0] = 0x80 | op // FIN=1
	n := 2
	switch l := len(payload); {
	case l < 126:
		hdr[1] = byte(l)
	case l <= 0xffff:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(l))
		n = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(l))
		n = 10
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
	bufs := net.Buffers{hdr[:n], payload}
	_, err := bufs.WriteTo(c.conn)
	return err
}

func (c *wsConn) WriteBinary(p []byte) error { return c.writeFrame(wsOpBinary, p) }

func (c *wsConn) WriteText(s string) error { return c.writeFrame(wsOpText, []byte(s)) }

func (c *wsConn) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.writeFrame(wsOpText, b)
}

func (c *wsConn) writePing() error { return c.writeFrame(wsOpPing, nil) }

// CloseWith 发送关闭帧（带状态码与原因）并关闭底层连接；可重复调用。
func (c *wsConn) CloseWith(code uint16, reason string) {
	c.closeOnce.Do(func() {
		if len(reason) > 123 {
			reason = reason[:123]
		}
		payload := make([]byte, 2+len(reason))
		binary.BigEndian.PutUint16(payload, code)
		copy(payload[2:], reason)
		_ = c.writeFrame(wsOpClose, payload)
		_ = c.conn.Close()
		close(c.closed)
	})
}

// ---------- 读 ----------

func (c *wsConn) readFrame() (fin bool, op byte, payload []byte, err error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(wsReadWait))
	var hdr [2]byte
	if _, err = io.ReadFull(c.br, hdr[:]); err != nil {
		return false, 0, nil, err
	}
	fin = hdr[0]&0x80 != 0
	if hdr[0]&0x70 != 0 { // RSV 位必须为 0（未启用扩展）
		return false, 0, nil, errWSProtocol
	}
	op = hdr[0] & 0x0f
	masked := hdr[1]&0x80 != 0
	length := int64(hdr[1] & 0x7f)
	switch length {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return false, 0, nil, err
		}
		length = int64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return false, 0, nil, err
		}
		u := binary.BigEndian.Uint64(b[:])
		if u > uint64(c.maxMsg) {
			return false, 0, nil, errWSMessageBig
		}
		length = int64(u)
	}
	isControl := op >= 0x8
	if isControl && (!fin || length > 125) {
		return false, 0, nil, errWSProtocol
	}
	if !masked { // 客户端发出的帧必须掩码
		return false, 0, nil, errWSProtocol
	}
	if length < 0 || length > c.maxMsg {
		return false, 0, nil, errWSMessageBig
	}
	var mask [4]byte
	if _, err = io.ReadFull(c.br, mask[:]); err != nil {
		return false, 0, nil, err
	}
	payload = make([]byte, length)
	if _, err = io.ReadFull(c.br, payload); err != nil {
		return false, 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i&3]
	}
	return fin, op, payload, nil
}

// ReadMessage 读取一条完整的文本/二进制消息；期间自动应答 ping 并处理 close。
// 客户端关闭连接时返回 io.EOF（或网络错误）。
func (c *wsConn) ReadMessage() (op byte, payload []byte, err error) {
	var msgOp byte
	var buf []byte
	for {
		fin, frameOp, data, ferr := c.readFrame()
		if ferr != nil {
			if errors.Is(ferr, errWSProtocol) {
				c.CloseWith(1002, "protocol error")
			} else if errors.Is(ferr, errWSMessageBig) {
				c.CloseWith(1009, "message too big")
			}
			return 0, nil, ferr
		}
		if frameOp >= 0x8 {
			switch frameOp {
			case wsOpPing:
				_ = c.writeFrame(wsOpPong, data)
			case wsOpPong:
				// 保活用，无需处理
			case wsOpClose:
				code := uint16(1000)
				if len(data) >= 2 {
					code = binary.BigEndian.Uint16(data[:2])
				}
				c.CloseWith(code, "")
				return 0, nil, io.EOF
			default:
				c.CloseWith(1002, "protocol error")
				return 0, nil, errWSProtocol
			}
			continue
		}
		if frameOp == wsOpContinuation {
			if msgOp == 0 {
				c.CloseWith(1002, "protocol error")
				return 0, nil, errWSProtocol
			}
		} else {
			if msgOp != 0 {
				c.CloseWith(1002, "protocol error")
				return 0, nil, errWSProtocol
			}
			msgOp = frameOp
		}
		if int64(len(buf))+int64(len(data)) > c.maxMsg {
			c.CloseWith(1009, "message too big")
			return 0, nil, errWSMessageBig
		}
		buf = append(buf, data...)
		if fin {
			return msgOp, buf, nil
		}
	}
}
