// 命令 kubeshellgate 启动网关进程。
// 进程读取配置，打开审计库，创建首个管理员，然后提供 HTTP 服务。
// 收到停止信号后，进程先结束全部会话，再关闭 HTTP 服务。
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"kubeshellgate/internal/config"
	"kubeshellgate/internal/server"
	"kubeshellgate/internal/store"
)

func main() {
	// 日志时间使用 UTC，与审计库中的时间一致。
	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg := config.Load()
	if cfg.AdminPassword == "changeme" {
		log.Print("warning: ADMIN_PASSWORD is still the placeholder changeme")
	}

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	created, err := st.BootstrapAdmin(ctx, cfg.AdminUsername, cfg.AdminPassword)
	if err != nil {
		log.Fatalf("bootstrap admin: %v", err)
	}
	if created {
		log.Printf("created admin user %s", cfg.AdminUsername)
	}
	if err := st.DeleteExpiredLogins(ctx); err != nil {
		log.Printf("clean login sessions: %v", err)
	}

	app := server.New(cfg, st)
	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("listening on %s cluster=%s", cfg.ListenAddr, cfg.ClusterName)
		errCh <- httpSrv.ListenAndServe()
	}()

	// 先回收会话并落盘，再停止接受新请求。宽限时间是 15 秒。
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-sigCtx.Done():
		log.Print("shutting down")
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
		return
	}

	app.CloseSessions("shutdown")
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
