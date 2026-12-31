// Package mcpbridge implements the small, isolated reverse proxy that runs on
// the VPS in front of the home OmniGate public listener. It forwards a fixed
// upstream (reached through a reverse SSH tunnel), enforces hard body and
// concurrency limits, exposes only non-sensitive counters, and never stores
// request content, credentials or client data.
package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// Version is the bridge version reported in stats.
const Version = "1.0.0"

// Defaults used when a Config field is left zero.
const (
	DefaultListenAddr    = "127.0.0.1:9443"
	DefaultMaxBody       = int64(1 << 20)
	DefaultMaxConns      = 64
	DefaultStatsInterval = 30 * time.Second
)

// Config configures the bridge. UpstreamURL is mandatory and fixed; there is
// no user-controlled routing.
type Config struct {
	ListenAddr    string
	UpstreamURL   string
	StatsURL      string
	StatsToken    string
	StatsInterval time.Duration
	MaxBody       int64
	MaxConns      int
}

func (c Config) withDefaults() Config {
	if strings.TrimSpace(c.ListenAddr) == "" {
		c.ListenAddr = DefaultListenAddr
	}
	if c.StatsInterval <= 0 {
		c.StatsInterval = DefaultStatsInterval
	}
	if c.MaxBody <= 0 {
		c.MaxBody = DefaultMaxBody
	}
	if c.MaxConns <= 0 {
		c.MaxConns = DefaultMaxConns
	}
	return c
}

func validateHTTPURL(raw string, required bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if required {
			return nil, errors.New("URL is required")
		}
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("URL scheme must be http or https")
	}
	if u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("URL must have a host and no userinfo or fragment")
	}
	return u, nil
}

// Validate checks the configuration without starting a server.
func (c Config) Validate() error {
	cfg := c.withDefaults()
	if _, err := net.ResolveTCPAddr("tcp", cfg.ListenAddr); err != nil {
		return fmt.Errorf("invalid listen address: %w", err)
	}
	if _, err := validateHTTPURL(cfg.UpstreamURL, true); err != nil {
		return fmt.Errorf("upstream: %w", err)
	}
	if _, err := validateHTTPURL(cfg.StatsURL, false); err != nil {
		return fmt.Errorf("stats: %w", err)
	}
	if strings.TrimSpace(cfg.StatsURL) != "" && strings.TrimSpace(cfg.StatsToken) == "" {
		return errors.New("stats token is required when stats URL is set")
	}
	return nil
}

// Snapshot is the non-sensitive counter payload reported upstream.
type Snapshot struct {
	Service           string `json:"service"`
	Version           string `json:"version"`
	UptimeSeconds     int64  `json:"uptime_seconds"`
	TotalRequests     int64  `json:"total_requests"`
	Status2xx         int64  `json:"status_2xx"`
	Status3xx         int64  `json:"status_3xx"`
	Status4xx         int64  `json:"status_4xx"`
	Status5xx         int64  `json:"status_5xx"`
	BytesIn           int64  `json:"bytes_in"`
	BytesOut          int64  `json:"bytes_out"`
	ActiveConnections int64  `json:"active_connections"`
	Rejected          int64  `json:"rejected"`
	UpstreamErrors    int64  `json:"upstream_errors"`
	ReportedAt        int64  `json:"reported_at"`
}

// Bridge is the running reverse proxy and its counters.
type Bridge struct {
	cfg     Config
	target  *url.URL
	proxy   *httputil.ReverseProxy
	stats   *http.Client
	logger  *slog.Logger
	started time.Time
	sem     chan struct{}

	total       atomic.Int64
	st2xx       atomic.Int64
	st3xx       atomic.Int64
	st4xx       atomic.Int64
	st5xx       atomic.Int64
	bytesIn     atomic.Int64
	bytesOut    atomic.Int64
	active      atomic.Int64
	rejected    atomic.Int64
	upstreamErr atomic.Int64
}

// New validates cfg and builds a bridge. The returned bridge is ready to
// serve via Handler.
func New(cfg Config, logger *slog.Logger) (*Bridge, error) {
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	target, err := validateHTTPURL(cfg.UpstreamURL, true)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	b := &Bridge{
		cfg:     cfg,
		target:  target,
		logger:  logger,
		started: time.Now(),
		sem:     make(chan struct{}, cfg.MaxConns),
		stats: &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
				MaxIdleConns:        2,
				IdleConnTimeout:     30 * time.Second,
				TLSHandshakeTimeout: 3 * time.Second,
			},
		},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 115 * time.Second,
		DisableCompression:    true,
	}
	b.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(b.target)
			pr.Out.Host = pr.In.Host
			ip := strings.TrimSpace(pr.In.Header.Get("X-Real-IP"))
			if ip == "" {
				ip = remoteIP(pr.In.RemoteAddr)
			}
			if ip != "" {
				pr.Out.Header.Set("X-Real-IP", ip)
				pr.Out.Header.Set("X-Forwarded-For", ip)
			}
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			// Drop forwarding headers a client could have injected; nginx and
			// the bridge above are the only trusted hops.
			pr.Out.Header.Del("Forwarded")
			pr.Out.Header.Del("X-Forwarded-Host")
		},
		Transport: transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			b.upstreamErr.Add(1)
			// Never log the error string: it may include request URLs/query.
			b.logger.Warn("upstream request failed")
			writeJSONError(w, http.StatusBadGateway, "upstream unavailable")
		},
	}
	return b, nil
}

// Handler returns the bridge HTTP handler.
func (b *Bridge) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			if !isLoopback(r.RemoteAddr) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		b.total.Add(1)
		select {
		case b.sem <- struct{}{}:
			defer func() { <-b.sem }()
		default:
			b.rejected.Add(1)
			w.Header().Set("Retry-After", "1")
			writeJSONError(w, http.StatusServiceUnavailable, "bridge busy")
			return
		}
		if r.ContentLength > b.cfg.MaxBody {
			b.st4xx.Add(1)
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		b.active.Add(1)
		defer b.active.Add(-1)

		r.Body = http.MaxBytesReader(w, r.Body, b.cfg.MaxBody)
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &countingBody{ReadCloser: r.Body, counter: &b.bytesIn}
		}
		tw := &trackingWriter{ResponseWriter: w, counter: &b.bytesOut}
		b.proxy.ServeHTTP(tw, r)
		status := tw.status
		if status == 0 {
			status = http.StatusOK
		}
		switch {
		case status >= 500:
			b.st5xx.Add(1)
		case status >= 400:
			b.st4xx.Add(1)
		case status >= 300:
			b.st3xx.Add(1)
		default:
			b.st2xx.Add(1)
		}
	})
}

// Snapshot returns the current counters.
func (b *Bridge) Snapshot() Snapshot {
	return Snapshot{
		Service:           "mcpbridge",
		Version:           Version,
		UptimeSeconds:     int64(time.Since(b.started).Seconds()),
		TotalRequests:     b.total.Load(),
		Status2xx:         b.st2xx.Load(),
		Status3xx:         b.st3xx.Load(),
		Status4xx:         b.st4xx.Load(),
		Status5xx:         b.st5xx.Load(),
		BytesIn:           b.bytesIn.Load(),
		BytesOut:          b.bytesOut.Load(),
		ActiveConnections: b.active.Load(),
		Rejected:          b.rejected.Load(),
		UpstreamErrors:    b.upstreamErr.Load(),
		ReportedAt:        time.Now().Unix(),
	}
}

// ReportOnce posts the current snapshot to the stats receiver. It is a no-op
// when stats reporting is not configured.
func (b *Bridge) ReportOnce(ctx context.Context) error {
	if strings.TrimSpace(b.cfg.StatsURL) == "" || strings.TrimSpace(b.cfg.StatsToken) == "" {
		return nil
	}
	body, err := json.Marshal(b.Snapshot())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.StatsURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.cfg.StatsToken)
	resp, err := b.stats.Do(req)
	if err != nil {
		return errors.New("stats request failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("stats receiver returned status %d", resp.StatusCode)
	}
	return nil
}

// RunReporter periodically reports counters until ctx is cancelled.
func (b *Bridge) RunReporter(ctx context.Context) {
	if strings.TrimSpace(b.cfg.StatsURL) == "" || strings.TrimSpace(b.cfg.StatsToken) == "" {
		return
	}
	t := time.NewTicker(b.cfg.StatsInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := b.ReportOnce(ctx); err != nil {
				b.logger.Warn("bridge stats report failed")
			}
		}
	}
}

// CheckHealth performs the Docker healthcheck against a local bridge.
func CheckHealth(ctx context.Context, listenAddr string) error {
	u, err := healthURL(listenAddr)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	return nil
}

func healthURL(listenAddr string) (string, error) {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = DefaultListenAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

func isLoopback(remoteAddr string) bool {
	ip := net.ParseIP(remoteIP(remoteAddr))
	return ip != nil && ip.IsLoopback()
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
}

type countingBody struct {
	io.ReadCloser
	counter *atomic.Int64
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	if n > 0 {
		c.counter.Add(int64(n))
	}
	return n, err
}

type trackingWriter struct {
	http.ResponseWriter
	status  int
	counter *atomic.Int64
}

func (t *trackingWriter) WriteHeader(code int) {
	if t.status == 0 {
		t.status = code
	}
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(p []byte) (int, error) {
	if t.status == 0 {
		t.status = http.StatusOK
	}
	n, err := t.ResponseWriter.Write(p)
	if n > 0 && t.counter != nil {
		t.counter.Add(int64(n))
	}
	return n, err
}

func (t *trackingWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (t *trackingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }
