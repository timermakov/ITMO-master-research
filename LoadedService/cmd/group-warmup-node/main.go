package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/itmo-vkr/dwss/LoadedService/internal/groupwarm"
	"github.com/itmo-vkr/dwss/warmkit"
)

func main() {
	configPath := flag.String("config", "", "path to group cluster JSON")
	id := flag.String("id", "", "node identifier")
	flag.Parse()
	if *configPath == "" || *id == "" {
		slog.Error("config and id are required")
		os.Exit(1)
	}
	cfg, err := warmkit.LoadGroupConfig(*configPath)
	if err != nil {
		slog.Error("load config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	peer, ok := cfg.Peer(*id)
	if !ok {
		slog.Error("node is absent from config", slog.String("id", *id))
		os.Exit(1)
	}
	node, err := groupwarm.NewNode(*id, cfg)
	if err != nil {
		slog.Error("create node", slog.String("err", err.Error()))
		os.Exit(1)
	}
	server := &http.Server{Addr: peer.HTTPAddr, Handler: node.Handler()}
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server", slog.String("err", err.Error()))
			os.Exit(1)
		}
	}()
	slog.Info("group warmup node started", slog.String("id", *id), slog.String("addr", peer.HTTPAddr))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
	node.Close()
}
