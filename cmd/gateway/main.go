// Command gateway runs the OmniGate: the local web admin
// interface, the MCP server (HTTP and optional stdio) and messenger adapters.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/mock"
	"private-gateway/internal/adapters/viber"
	"private-gateway/internal/adapters/viberlocal"
	"private-gateway/internal/adapters/vk"
	"private-gateway/internal/api"
	"private-gateway/internal/bridgestats"
	"private-gateway/internal/browser"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/diaglog"
	"private-gateway/internal/drive"
	"private-gateway/internal/mcp"
	"private-gateway/internal/modules"
	"private-gateway/internal/oauth"
	"private-gateway/internal/publicapi"
	"private-gateway/internal/relay"
	"private-gateway/internal/storage"
)

const version = "1.0.0"

// loadDotEnv loads KEY=VALUE pairs from a local .env file into the process
// environment without overriding variables that are already set. Values are
// never logged. Missing files are ignored.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if key == "" {
			continue
		}
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	loadDotEnv(".env")
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	configPath := fs.String("config", envOr("GATEWAY_CONFIG", "configs/default.yaml"), "path to YAML config")
	mcpStdio := fs.Bool("mcp-stdio", false, "serve MCP on stdio instead of the web/MCP HTTP servers")
	mcpToken := fs.String("mcp-token", "", "client bearer token for -mcp-stdio (or GATEWAY_MCP_STDIO_TOKEN)")
	showVersion := fs.Bool("version", false, "print version and exit")
	checkConfig := fs.Bool("check-config", false, "validate configuration and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(version)
		return nil
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if *checkConfig {
		fmt.Printf("configuration OK (mode=%s admin=%s:%d mcp_port=%d sync=%s)\n",
			cfg.Server.Mode, cfg.Server.AdminHost, cfg.Server.AdminPort, cfg.Server.MCPPort, cfg.Synchronization.Mode)
		return nil
	}

	logLevel := slog.LevelInfo
	logOut := os.Stderr
	if *mcpStdio {
		// stdio transport reserves stdout for JSON-RPC frames.
	}
	baseHandler := slog.NewJSONHandler(logOut, &slog.HandlerOptions{Level: logLevel})
	var handler slog.Handler = baseHandler
	var diagRec *diaglog.Recorder
	if err := os.MkdirAll(cfg.Storage.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	if cfg.Diagnostics.Enabled {
		diagPath := cfg.Diagnostics.LogPath
		if diagPath == "" {
			diagPath = filepath.Join(cfg.Storage.DataDir, "diagnostics.log")
		} else {
			diagPath = cfg.AbsPath(diagPath)
		}
		rec, err := diaglog.New(diaglog.Options{
			Path:       diagPath,
			MaxBytes:   int64(cfg.Diagnostics.MaxBytes),
			MaxFiles:   cfg.Diagnostics.MaxFiles,
			Window:     time.Duration(cfg.Diagnostics.WindowSeconds) * time.Second,
			IdleFlush:  time.Duration(cfg.Diagnostics.FlushSeconds) * time.Second,
			MaxPending: 512,
		})
		if err != nil {
			fmt.Fprintln(logOut, "gateway: diagnostics log disabled:", err)
		} else {
			diagRec = rec
			handler = diaglog.NewHandler(baseHandler, rec, slog.LevelWarn)
			defer func() { _ = rec.Close() }()
		}
	}
	slog.SetDefault(slog.New(handler))

	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		return fmt.Errorf("open storage: %w", err)
	}
	defer store.Close()

	reg := adapters.NewRegistry()
	reg.Register("mock", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return mock.New(accountID, c)
	})
	if cfg.Integrations.Telegram.Enabled {
		reg.Register("telegram", newTelegram)
	}
	if cfg.Integrations.Viber.Enabled {
		reg.Register("viber", func(accountID string, c map[string]string) (adapters.Adapter, error) {
			return viber.NewBot(accountID, c)
		})
		reg.Register("viber-local", func(accountID string, c map[string]string) (adapters.Adapter, error) {
			return viberlocal.New(accountID, c)
		})
	}
	if cfg.Integrations.VK.Enabled {
		reg.Register("vk", func(accountID string, c map[string]string) (adapters.Adapter, error) {
			return vk.New(accountID, c)
		})
	}

	svc, err := core.New(cfg, store, reg)
	if err != nil {
		return fmt.Errorf("init service: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	if diagRec != nil {
		diagRec.Start(ctx)
	}
	defer stop()

	if err := svc.Load(ctx); err != nil {
		return fmt.Errorf("load accounts: %w", err)
	}
	svc.StartBackground(ctx)
	defer svc.Close()

	if *mcpStdio {
		token := *mcpToken
		if token == "" {
			token = envOr("GATEWAY_MCP_STDIO_TOKEN", cfg.MCP.StdioToken)
		}
		if token == "" {
			return errors.New("-mcp-stdio requires -mcp-token or GATEWAY_MCP_STDIO_TOKEN")
		}
		return mcp.New(svc, cfg).ServeStdio(ctx, token, os.Stdin, os.Stdout)
	}

	modMgr := modules.New(svc, cfg)
	registerLocalPlugins(modMgr, svc, cfg)
	defer modMgr.ClosePlugins()
	browserMod := browser.New(modMgr)
	defer browserMod.Close()
	driveMod := drive.New(modMgr)
	var oauthSvc *oauth.Service
	if cfg.OAuth.Enabled {
		oauthSvc = oauth.New(svc, cfg.OAuth, cfg.Public.URL)
		go func() {
			t := time.NewTicker(10 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					oauthSvc.CleanupExpired(ctx)
				}
			}
		}()
	}

	adminAddr := net.JoinHostPort(cfg.Server.AdminHost, fmt.Sprint(cfg.Server.AdminPort))
	adminAPI := api.New(svc, cfg)
	adminAPI.SetModules(modMgr)
	if oauthSvc != nil {
		adminAPI.SetOAuth(oauthSvc)
	}
	adminSrv := &http.Server{
		Addr:              adminAddr,
		Handler:           adminAPI.Handler(),
		ReadHeaderTimeout: time.Duration(cfg.Server.ReadTimeoutSec) * time.Second,
		ReadTimeout:       time.Duration(cfg.Server.ReadTimeoutSec) * time.Second,
		WriteTimeout:      time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	var mcpSrv *http.Server
	if cfg.MCP.Enabled {
		mcpHost := "127.0.0.1"
		if cfg.MCP.RemoteAccess {
			mcpHost = cfg.Server.AdminHost
		}
		mcpSrv = &http.Server{
			Addr:              net.JoinHostPort(mcpHost, fmt.Sprint(cfg.Server.MCPPort)),
			Handler:           mcp.New(svc, cfg).HTTPHandler(),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    64 << 10,
		}
	}

	var publicSrv *http.Server
	if cfg.Public.Enabled {
		opts := publicapi.Options{Browser: browserMod.Handler(), Drive: driveMod.Handler(), Plugins: modMgr.PluginHandlers(), OAuth: oauthSvc}
		publicSrv = &http.Server{
			Addr:              cfg.Public.ListenAddr,
			Handler:           publicapi.New(svc, cfg, opts).Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    64 << 10,
		}
	}

	var statsSrv *http.Server
	if statsToken := strings.TrimSpace(os.Getenv("GATEWAY_BRIDGE_STATS_TOKEN")); statsToken != "" {
		statsAddr := envOr("GATEWAY_BRIDGE_STATS_LISTEN_ADDR", "127.0.0.1:8793")
		recv := bridgestats.NewReceiver(filepath.Join(cfg.Storage.DataDir, "bridge_stats.json"), statsToken)
		statsSrv = &http.Server{
			Addr:              statsAddr,
			Handler:           recv.Handler(),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       30 * time.Second,
			MaxHeaderBytes:    8 << 10,
		}
	}

	var relayClient *relay.Client
	if cfg.Relay.Enabled {
		if publicSrv == nil {
			return errors.New("relay.enabled requires public.enabled so the tunnel has a local public listener to bridge to")
		}
		endpoint := strings.TrimSpace(cfg.Relay.Endpoint)
		if endpoint == "" || strings.TrimSpace(cfg.Relay.PairingToken) == "" || strings.TrimSpace(cfg.Relay.CertFingerprint) == "" {
			return errors.New("relay.enabled requires relay.endpoint, relay.pairing_token and relay.cert_fingerprint")
		}
		rc, err := relay.NewClient(relay.ClientConfig{
			Endpoint:    endpoint,
			LocalAddr:   localDialAddr(cfg.Public.ListenAddr),
			Token:       cfg.Relay.PairingToken,
			Fingerprint: cfg.Relay.CertFingerprint,
		})
		if err != nil {
			return fmt.Errorf("relay client: %w", err)
		}
		relayClient = rc
	}

	errCh := make(chan error, 4)
	go func() {
		logStartup(cfg, adminAddr, mcpSrv)
		var serveErr error
		if cfg.Server.TLSCertFile != "" && cfg.Server.TLSKeyFile != "" {
			serveErr = adminSrv.ListenAndServeTLS(cfg.Server.TLSCertFile, cfg.Server.TLSKeyFile)
		} else {
			serveErr = adminSrv.ListenAndServe()
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin server: %w", serveErr)
		}
	}()
	if mcpSrv != nil {
		go func() {
			serveErr := mcpSrv.ListenAndServe()
			if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				errCh <- fmt.Errorf("mcp server: %w", serveErr)
			}
		}()
	}
	if publicSrv != nil {
		go func() {
			var serveErr error
			if cfg.Public.TLSCertFile != "" && cfg.Public.TLSKeyFile != "" {
				serveErr = publicSrv.ListenAndServeTLS(cfg.Public.TLSCertFile, cfg.Public.TLSKeyFile)
			} else {
				slog.Warn("public listener has no TLS certificate; terminate TLS in front of it before exposing it", "addr", publicSrv.Addr)
				serveErr = publicSrv.ListenAndServe()
			}
			if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				errCh <- fmt.Errorf("public server: %w", serveErr)
			}
		}()
	}
	if statsSrv != nil {
		go func() {
			slog.Info("bridge stats listener started", "addr", statsSrv.Addr)
			if serveErr := statsSrv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				errCh <- fmt.Errorf("bridge stats server: %w", serveErr)
			}
		}()
	}
	if relayClient != nil {
		go func() {
			if err := relayClient.Run(ctx); err != nil {
				errCh <- fmt.Errorf("relay tunnel: %w", err)
			}
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
		stop()
	}
	shutdownServers(adminSrv, mcpSrv, publicSrv, statsSrv)
	if runErr != nil {
		return runErr
	}
	slog.Info("gateway stopped")
	return nil
}

// localDialAddr turns a wildcard listen address into a loopback dial target
// for the relay client's local bridge.
func localDialAddr(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return listenAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func shutdownServers(servers ...*http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		if srv == nil {
			continue
		}
		if err := srv.Shutdown(ctx); err != nil {
			slog.Warn("server shutdown error", "addr", srv.Addr, "error", err)
		}
	}
}

func logStartup(cfg config.Config, adminAddr string, mcpSrv *http.Server) {
	log := slog.With("mode", cfg.Server.Mode, "admin", adminAddr, "sync", cfg.Synchronization.Mode,
		"encrypted", cfg.Storage.Encrypted, "tls", cfg.Server.TLSCertFile != "")
	if mcpSrv != nil {
		log = log.With("mcp", mcpSrv.Addr)
	}
	log.Info("gateway listening", "version", version)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
