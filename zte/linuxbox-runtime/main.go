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

	cfg := loadConfig()
	eng := newEngine(cfg)
	srv := NewServer(cfg, eng)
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

	log.Printf("已启动 version=%s listen=%s arch=%s links=%v target=%q state=%s",
		buildVersion, cfg.Listen, eng.arch, cfg.SystemLinks, cfg.TargetDir, eng.stateDir)

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP 服务异常退出: %v", err)
			stop()
		}
	}()

	<-ctx.Done()
	// 先中止可能仍在运行的安装任务（杀掉子进程组并写回 stop 状态），再关闭 HTTP。
	if eng.running() {
		if msg, err := eng.StopJob(); err == nil {
			log.Printf("退出前停止安装任务：%s", msg)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	log.Printf("已停止")
}
