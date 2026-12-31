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
var buildVersion = "1.3.1"

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[linuxbox] ")

	cfg := loadConfig()
	suite := NewSuite(cfg)
	if err := suite.Prepare(); err != nil {
		log.Fatalf("初始化失败: %v", err)
	}

	// 不设置 WriteTimeout：终端反代包含 WebSocket 长连接。
	httpSrv := &http.Server{
		Handler:           suite.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		log.Fatalf("监听 %s 失败: %v", cfg.Listen, err)
	}

	log.Printf("已启动 version=%s listen=%s modules=%d mode=inproc config=%q data=%q",
		buildVersion, cfg.Listen, len(suite.mods), cfg.ConfigDir, cfg.DataDir)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go runUSBAutoMount(ctx)
	go suite.Run(ctx)

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP 服务异常退出: %v", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	suite.Stop()
	log.Printf("已停止")
}
