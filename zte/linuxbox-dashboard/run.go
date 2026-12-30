package dashboard

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// Serve 启动概览模块的 HTTP 服务与采样器，并阻塞直到 ctx 取消或服务异常退出。
// getenv 用于读取宿主环境：独立运行时传 os.Getenv；单进程合并模式由主插件按模块注入隔离的环境。
func Serve(ctx context.Context, getenv func(string) string) error {
	cfg, err := loadConfigFrom(getenv)
	if err != nil {
		return fmt.Errorf("配置加载失败: %w", err)
	}

	col := NewCollector(cfg)
	srv := NewServer(cfg, col)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", cfg.Listen, err)
	}

	log.Printf("已启动 version=%s listen=%s supported=%v interval=%ds history=%d temp_warn=%d show_all_plugins=%v",
		buildVersion, cfg.Listen, col.Supported(), cfg.RefreshIntervalS, cfg.HistoryPoints, cfg.TempWarnC, cfg.ShowAllPlugins)

	go col.Run(ctx)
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
	_ = httpSrv.Shutdown(shutdownCtx)
	return runErr
}
