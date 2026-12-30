package jobs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// Serve 启动定时任务模块的 HTTP 服务与调度器，并阻塞直到 ctx 取消或服务异常退出。
// getenv 用于读取宿主环境：独立运行时传 os.Getenv；单进程合并模式由主插件按模块注入隔离的环境。
func Serve(ctx context.Context, getenv func(string) string) error {
	cfg, err := loadConfigFrom(getenv)
	if err != nil {
		return fmt.Errorf("配置加载失败: %w", err)
	}

	store := NewStore(cfg)
	srv := NewServer(cfg, store)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", cfg.Listen, err)
	}

	log.Printf("已启动 version=%s listen=%s scheduler=%v default_timeout=%ds data=%q backup_dir=%q usb_data=%q",
		buildVersion, cfg.Listen, cfg.Enabled, cfg.DefaultTimeoutS, effectiveDataDir(cfg), effectiveBackupDir(cfg), cfg.USBDataDir)

	go store.RunScheduler(ctx)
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
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	store.WaitShutdown(2 * time.Second)
	return runErr
}
