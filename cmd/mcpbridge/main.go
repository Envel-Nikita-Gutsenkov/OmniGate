// Command mcpbridge is the isolated external MCP reverse proxy. It is a single
// static binary intended to run in a minimal, hardened container on the VPS.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"private-gateway/internal/mcpbridge"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check a local bridge health endpoint and exit")
	flag.Parse()

	listenAddr := envOr("MCPBRIDGE_LISTEN_ADDR", mcpbridge.DefaultListenAddr)

	if *healthcheck {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := mcpbridge.CheckHealth(ctx, listenAddr); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg := mcpbridge.Config{
		ListenAddr:    listenAddr,
		UpstreamURL:   strings.TrimSpace(os.Getenv("MCPBRIDGE_UPSTREAM_URL")),
		StatsURL:      strings.TrimSpace(os.Getenv("MCPBRIDGE_STATS_URL")),
		StatsToken:    strings.TrimSpace(os.Getenv("MCPBRIDGE_STATS_TOKEN")),
		StatsInterval: envDuration("MCPBRIDGE_STATS_INTERVAL", mcpbridge.DefaultStatsInterval),
		MaxBody:       envInt64("MCPBRIDGE_MAX_BODY", mcpbridge.DefaultMaxBody),
		MaxConns:      envInt("MCPBRIDGE_MAX_CONNS", mcpbridge.DefaultMaxConns),
	}
	bridge, err := mcpbridge.New(cfg, logger)
	if err != nil {
		logger.Error("invalid bridge configuration", "reason", err.Error())
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           bridge.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go bridge.RunReporter(ctx)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	logger.Info("mcpbridge listening",
		"addr", cfg.ListenAddr,
		"upstream_configured", strings.TrimSpace(cfg.UpstreamURL) != "",
		"stats_configured", strings.TrimSpace(cfg.StatsURL) != "",
	)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("mcpbridge server failed", "reason", err.Error())
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt64(key string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}
