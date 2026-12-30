package terminal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// Serve 启动终端模块的 HTTP/WebSocket 服务与空闲清理器，并阻塞直到 ctx 取消或服务异常退出。
// getenv 用于读取宿主环境：独立运行时传 os.Getenv；单进程合并模式由主插件按模块注入隔离的环境。
func Serve(ctx context.Context, getenv func(string) string) error {
	cfg, err := loadConfigFrom(getenv)
	if err != nil {
		return fmt.Errorf("配置加载失败: %w", err)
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
		return fmt.Errorf("监听 %s 失败: %w", cfg.Listen, err)
	}

	log.Printf("已启动 version=%s listen=%s enabled=%v pty=%v shells=%v default_shell=%q max_sessions=%d idle_timeout=%ds font=%d scrollback=%d",
		buildVersion, cfg.Listen, cfg.Enabled, ptySupported(), srv.shells, srv.defaultShell,
		cfg.MaxSessions, cfg.IdleTimeoutS, cfg.FontSize, cfg.Scrollback)

	go mgr.RunJanitor(ctx)
	go mgr.RunEnvSync(ctx)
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
	return runErr
}
