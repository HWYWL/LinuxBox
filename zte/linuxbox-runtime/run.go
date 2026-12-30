package runtimeenv

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// Serve 启动运行环境模块的 HTTP 服务，并阻塞直到 ctx 取消或服务异常退出。
// getenv 用于读取宿主环境：独立运行时传 os.Getenv；单进程合并模式由主插件按模块注入隔离的环境。
func Serve(ctx context.Context, getenv func(string) string) error {
	cfg := loadConfigFrom(getenv)
	eng := newEngine(cfg)
	// 启动后异步修复 glibc 宿主上已安装运行时的 musl 加载器解释器（幂等，有标记跳过），
	// 这样升级插件后用户直接打开终端也能调用已装的 python3 等命令。
	go eng.repairMuslTargets()
	srv := NewServer(cfg, eng)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", cfg.Listen, err)
	}

	log.Printf("已启动 version=%s listen=%s arch=%s links=%v target=%q state=%s",
		buildVersion, cfg.Listen, eng.arch, cfg.SystemLinks, cfg.TargetDir, eng.stateDir)

	serveErr := make(chan error, 1)
	go func() {
		err := httpSrv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP 服务异常退出: %v", err)
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-serveErr:
	}
	// 先中止可能仍在运行的安装任务（杀掉子进程组并写回 stop 状态），再关闭 HTTP。
	if eng.running() {
		if msg, err := eng.StopJob(); err == nil {
			log.Printf("退出前停止安装任务：%s", msg)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	return runErr
}
