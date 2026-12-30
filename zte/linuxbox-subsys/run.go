package subsys

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// Serve 启动子系统模块的 HTTP 服务与自启编排，并阻塞直到 ctx 取消或服务异常退出。
// getenv 用于读取宿主环境：独立运行时传 os.Getenv；单进程合并模式由主插件按模块注入隔离的环境。
func Serve(ctx context.Context, getenv func(string) string) error {
	cfg := loadConfigFrom(getenv)
	eng := newEngine(cfg)
	// 恢复上次已安装的宿主修复（PATH 与 cgroup2 挂载不随重启保留）。
	initHostFix(eng)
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

	log.Printf("已启动 version=%s listen=%s arch=%s lan_if=%s data_root=%q state=%s",
		buildVersion, cfg.Listen, eng.arch, cfg.LanIf, cfg.DataRoot, eng.cfg.StateDir)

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

	go bootAutostart(ctx, eng)

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-serveErr:
	}
	// 先中止可能仍在运行的安装任务（写回 cancelled 状态并清理半成品），再关闭 HTTP。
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

// bootAutostart 在模块启动时按顺序拉起「已启用且配置了自启项」的子系统；
// 子系统本身不会随模块退出而停止（netns 进程独立存活），因此已在运行的会跳过。
func bootAutostart(ctx context.Context, eng *Engine) {
	if !eng.cfg.Autostart {
		return
	}
	for _, s := range eng.subsSnapshot() {
		if ctx.Err() != nil {
			return
		}
		if !s.Enabled || len(s.Autostart) == 0 {
			continue
		}
		if eng.isRunning(s) {
			eng.triggerAutostart(s.ID)
			continue
		}
		if s.DataDir == "" || !dirExists(s.DataDir) {
			continue
		}
		eng.opMu.Lock()
		cur, err := eng.getSub(s.ID)
		if err != nil || eng.isRunning(cur) {
			eng.opMu.Unlock()
			continue
		}
		log.Printf("开机自启：拉起子系统 %s", cur.Name)
		bctx, cancel := context.WithTimeout(ctx, time.Duration(eng.cfg.DHCPTimeout+60)*time.Second)
		err = eng.startSub(bctx, cur)
		cancel()
		eng.opMu.Unlock()
		if err != nil {
			log.Printf("开机自启：启动 %s 失败: %v", cur.Name, err)
			continue
		}
		eng.triggerAutostart(cur.ID)
	}
}
