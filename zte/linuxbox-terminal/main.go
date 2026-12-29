package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// buildVersion 由构建脚本通过 -ldflags "-X main.buildVersion=..." 注入。
var buildVersion = "0.1.0"

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[" + pluginID + "] ")

	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("配置加载失败: %v", err)
	}

	mgr := NewManager(cfg)
	srv := NewServer(cfg, mgr)
	// 不设置 WriteTimeout：WebSocket 终端为长连接（由各会话的写超时与 ping/pong 保活）。
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		log.Fatalf("监听 %s 失败: %v", cfg.Listen, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("已启动 version=%s listen=%s enabled=%v pty=%v shells=%v default_shell=%q max_sessions=%d idle_timeout=%ds font=%d scrollback=%d",
		buildVersion, cfg.Listen, cfg.Enabled, ptySupported(), srv.shells, srv.defaultShell,
		cfg.MaxSessions, cfg.IdleTimeoutS, cfg.FontSize, cfg.Scrollback)

	go mgr.RunJanitor(ctx)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP 服务异常退出: %v", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	closed := make(chan struct{})
	go func() {
		mgr.CloseAll("shutdown", "插件正在停止，会话已关闭")
		close(closed)
	}()
	_ = httpSrv.Shutdown(shutdownCtx)
	select {
	case <-closed:
	case <-time.After(4 * time.Second):
	}
	log.Printf("已停止")
}
