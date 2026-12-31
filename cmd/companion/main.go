// Command companion is an optional localhost-only companion bridge. It
// serves a locally supplied JSON export (for example exported Viber desktop
// data) to the gateway operator over a loopback HTTP endpoint protected by a
// random bearer token. It never contacts external networks and does not claim
// direct undocumented access to messenger databases.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const maxCompanionFile = 16 << 20

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "companion:", err)
		os.Exit(1)
	}
}

func run() error {
	fs := flag.NewFlagSet("companion", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:8790", "loopback listen address")
	token := fs.String("token", os.Getenv("GATEWAY_COMPANION_TOKEN"), "bearer token (generated when empty)")
	file := fs.String("file", "", "path to a local JSON export to serve")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(*listen)
	if err != nil {
		return fmt.Errorf("invalid -listen: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("companion only listens on loopback addresses")
	}
	if *token == "" {
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err != nil {
			return err
		}
		*token = hex.EncodeToString(buf)
		fmt.Fprintln(os.Stderr, "generated companion token:", *token)
	}
	if len(*token) < 16 {
		return errors.New("companion token must be at least 16 characters")
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "companion", "version": "1.0.0"})
	})
	mux.HandleFunc("GET /v1/export", func(w http.ResponseWriter, r *http.Request) {
		got := ""
		if len(r.Header.Get("Authorization")) > 7 && r.Header.Get("Authorization")[:7] == "Bearer " {
			got = r.Header.Get("Authorization")[7:]
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(*token)) != 1 {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if *file == "" {
			http.Error(w, `{"error":"no local export file configured"}`, http.StatusNotFound)
			return
		}
		clean := filepath.Clean(*file)
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() || info.Size() > maxCompanionFile {
			http.Error(w, `{"error":"export file unavailable or too large"}`, http.StatusNotFound)
			return
		}
		data, err := os.ReadFile(clean)
		if err != nil {
			http.Error(w, `{"error":"cannot read export file"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})

	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	slog.Info("companion listening", "addr", *listen, "has_export", *file != "")
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
