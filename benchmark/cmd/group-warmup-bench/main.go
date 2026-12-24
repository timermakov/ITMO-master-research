package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/itmo-vkr/dwss/benchmark/internal/groupwarm"
)

func main() {
	configPath := flag.String("config", "", "path to run configuration JSON")
	flag.Parse()
	if *configPath == "" {
		slog.Error("config is required")
		os.Exit(1)
	}
	cfg, err := groupwarm.LoadRunConfig(*configPath)
	if err != nil {
		slog.Error("load config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	result, err := groupwarm.Run(ctx, cfg)
	if err != nil {
		slog.Error("run failed", slog.String("err", err.Error()))
		os.Exit(1)
	}
	slog.Info("run completed",
		slog.String("session", result.SessionID),
		slog.Int("ready", result.ReadyAlive),
		slog.Int("alive", result.AliveNodes),
		slog.Bool("timeout", result.TimedOut),
		slog.Int64("t100Ns", result.T100ReadyNs),
	)
}
