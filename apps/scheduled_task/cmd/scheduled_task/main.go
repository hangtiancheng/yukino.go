package main

import (
	"context"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"os/signal"
	"syscall"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/app"
)

func main() {
	migratorApp := app.GetMigratorApp()
	schedulerApp := app.GetSchedulerApp()
	webServer := app.GetWebServer()
	monitor := app.GetMonitorApp()

	migratorApp.Start()
	defer migratorApp.Stop()

	schedulerApp.Start()
	defer schedulerApp.Stop()

	monitor.Start()
	defer monitor.Stop()

	webServer.Start()

	debug := &http.Server{Addr: "127.0.0.1:9999", ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := debug.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Warn("profiling server stopped", "error", err)
		}
	}()

	quit, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-quit.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := webServer.Shutdown(ctx); err != nil {
		slog.Warn("HTTP shutdown", "error", err)
	}
	_ = debug.Shutdown(ctx)
}
