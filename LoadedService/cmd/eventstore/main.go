package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/itmo-vkr/dwss/LoadedService/internal/workload"
	"github.com/itmo-vkr/dwss/internal/envcfg"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	addr, err := envcfg.Required("DWSS_EVENT_STORE_ADDR")
	if err != nil {
		logger.Error("config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	seed, err := envcfg.RequiredInt64("DWSS_EVENT_STORE_SEED")
	if err != nil {
		logger.Error("config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	events, err := envcfg.RequiredInt("DWSS_EVENT_STORE_EVENTS_PER_CLIENT")
	if err != nil || events < 1 {
		logger.Error("config", slog.String("err", "DWSS_EVENT_STORE_EVENTS_PER_CLIENT must be positive"))
		os.Exit(1)
	}
	source := workload.NewEventSource(seed, events)
	server := &http.Server{Addr: addr, Handler: source.Handler()}
	go func() {
		logger.Info("event store listening", slog.String("addr", addr))
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("event store", slog.String("err", err.Error()))
			os.Exit(1)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
}
