package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/HWYWL/LinuxBox/zte/linuxbox-filemgr"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[linuxbox-filemgr] ")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := filemgr.Serve(ctx, os.Getenv); err != nil {
		log.Fatal(err)
	}
	log.Printf("已停止")
}
