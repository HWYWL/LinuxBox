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

	log.Printf("已启动 version=%s listen=%s arch=%s lan_if=%s data_root=%q state=%s",
		buildVersion, cfg.Listen, eng.arch, cfg.LanIf, cfg.DataRoot, eng.cfg.StateDir)

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP 服务异常退出: %v", err)
			stop()
		}
	}()

	go bootAutostart(eng)

	<-ctx.Done()
	// 先中止可能仍在运行的安装任务（写回 cancelled 状态并清理半成品），再关闭 HTTP。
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

// bootAutostart 在模块启动时按顺序拉起「已启用且配置了自启项」的子系统；
// 子系统本身不会随模块退出而停止（netns 进程独立存活），因此已在运行的会跳过。
func bootAutostart(eng *Engine) {
	if !eng.cfg.Autostart {
		return
	}
	for _, s := range eng.subsSnapshot() {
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
		bctx, cancel := context.WithTimeout(context.Background(), time.Duration(eng.cfg.DHCPTimeout+60)*time.Second)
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
