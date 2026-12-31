package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestBridge(t *testing.T, upstream string, mutate func(*Config)) (*Bridge, *httptest.Server) {
	t.Helper()
	cfg := Config{
		UpstreamURL: upstream,
		MaxBody:     1024,
		MaxConns:    8,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	b, err := New(cfg, quietLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv := httptest.NewServer(b.Handler())
	t.Cleanup(srv.Close)
	return b, srv
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{name: "ok", cfg: Config{UpstreamURL: "http://10.0.0.1:8789"}},
		{name: "missing upstream", cfg: Config{}, wantErr: true},
		{name: "bad scheme", cfg: Config{UpstreamURL: "ftp://x"}, wantErr: true},
		{name: "userinfo", cfg: Config{UpstreamURL: "http://u:p@x"}, wantErr: true},
		{name: "fragment", cfg: Config{UpstreamURL: "http://x/#f"}, wantErr: true},
		{name: "no host", cfg: Config{UpstreamURL: "http:///path"}, wantErr: true},
		{name: "stats without token", cfg: Config{UpstreamURL: "http://x", StatsURL: "http://y/stats"}, wantErr: true},
		{name: "stats with token", cfg: Config{UpstreamURL: "http://x", StatsURL: "http://y/stats", StatsToken: "t"}},
		{name: "bad stats url", cfg: Config{UpstreamURL: "http://x", StatsURL: "nope", StatsToken: "t"}, wantErr: true},
		{name: "bad listen", cfg: Config{UpstreamURL: "http://x", ListenAddr: "not-an-addr"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestForwardingPreservesHostAndSanitizesHeaders(t *testing.T) {
	var got *http.Request
	var body []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	_, srv := newTestBridge(t, upstream.URL, nil)

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp?x=1&y=2", strings.NewReader(`{"hello":"world"}`))
	req.Host = "mcp.example.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer abc")
	req.Header.Set("X-Real-IP", "203.0.113.9")
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.Header.Set("Forwarded", "for=evil")
	req.Header.Set("X-Forwarded-Host", "evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got == nil {
		t.Fatal("upstream not called")
	}
	if got.Method != http.MethodPost {
		t.Errorf("method = %s", got.Method)
	}
	if got.URL.Path != "/mcp" || got.URL.RawQuery != "x=1&y=2" {
		t.Errorf("url = %s?%s", got.URL.Path, got.URL.RawQuery)
	}
	if got.Host != "mcp.example.com" {
		t.Errorf("host = %q", got.Host)
	}
	if string(body) != `{"hello":"world"}` {
		t.Errorf("body = %q", body)
	}
	if got.Header.Get("Authorization") != "Bearer abc" {
		t.Errorf("auth header lost")
	}
	if got.Header.Get("X-Real-IP") != "203.0.113.9" {
		t.Errorf("X-Real-IP = %q", got.Header.Get("X-Real-IP"))
	}
	if got.Header.Get("X-Forwarded-For") != "203.0.113.9" {
		t.Errorf("X-Forwarded-For = %q", got.Header.Get("X-Forwarded-For"))
	}
	if got.Header.Get("X-Forwarded-Proto") != "https" {
		t.Errorf("X-Forwarded-Proto = %q", got.Header.Get("X-Forwarded-Proto"))
	}
	if got.Header.Get("Forwarded") != "" {
		t.Errorf("Forwarded not stripped: %q", got.Header.Get("Forwarded"))
	}
	if got.Header.Get("X-Forwarded-Host") != "" {
		t.Errorf("X-Forwarded-Host not stripped")
	}
}

func TestForwardingUsesRemoteAddrWhenNoRealIP(t *testing.T) {
	var gotRealIP string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRealIP = r.Header.Get("X-Real-IP")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	_, srv := newTestBridge(t, upstream.URL, nil)
	resp, err := http.Get(srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if gotRealIP != "127.0.0.1" {
		t.Errorf("X-Real-IP = %q, want 127.0.0.1", gotRealIP)
	}
}

func TestHealthzLoopbackOnly(t *testing.T) {
	b, err := New(Config{UpstreamURL: "http://127.0.0.1:1"}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	h := b.Handler()

	loop := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	loop.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, loop)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback healthz = %d", rec.Code)
	}

	ext := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	ext.RemoteAddr = "203.0.113.7:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ext)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("external healthz = %d, want 404", rec.Code)
	}
}

func TestOversizedContentLengthRejected(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	b, srv := newTestBridge(t, upstream.URL, func(c *Config) { c.MaxBody = 16 })

	big := strings.Repeat("a", 64)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(big))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", resp.StatusCode)
	}
	if called {
		t.Fatal("upstream should not be called")
	}
	if snap := b.Snapshot(); snap.Status4xx != 1 || snap.TotalRequests != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestOversizedChunkedBodyRejected(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	b, err := New(Config{UpstreamURL: upstream.URL, MaxBody: 16}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/mcp", io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("a"), 256))))
	req.ContentLength = -1 // simulate chunked transfer
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	b.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body=%s)", rec.Code, rec.Body.String())
	}
	snap := b.Snapshot()
	if snap.Status4xx != 1 {
		t.Fatalf("4xx = %d, want 1", snap.Status4xx)
	}
	if snap.UpstreamErrors != 0 {
		t.Fatalf("upstream errors should not be counted for client body limit: %d", snap.UpstreamErrors)
	}
}

func TestConcurrencyLimitReturns503(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	b, srv := newTestBridge(t, upstream.URL, func(c *Config) { c.MaxConns = 1 })

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		resp, err := http.Get(srv.URL + "/mcp")
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-entered

	resp, err := http.Get(srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
	close(release)
	wg.Wait()
	if snap := b.Snapshot(); snap.Rejected != 1 {
		t.Fatalf("rejected = %d, want 1", snap.Rejected)
	}
}

func TestUpstreamErrorsAndStatusBuckets(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		case "/404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("nope"))
		case "/302":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello"))
		}
	}))
	defer upstream.Close()
	b, srv := newTestBridge(t, upstream.URL, nil)

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, p := range []string{"/ok", "/404", "/302", "/500"} {
		resp, err := client.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	snap := b.Snapshot()
	if snap.Status2xx != 1 || snap.Status3xx != 1 || snap.Status4xx != 1 || snap.Status5xx != 1 {
		t.Fatalf("buckets = %+v", snap)
	}
	if snap.BytesOut == 0 {
		t.Fatalf("bytesOut = 0, expected response bytes counted")
	}
	if snap.Service != "mcpbridge" || snap.Version != Version {
		t.Fatalf("identity = %q %q", snap.Service, snap.Version)
	}

	// Upstream down: 502 + upstream_errors counter.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	downURL := down.URL
	down.Close()
	b2, err := New(Config{UpstreamURL: downURL}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:1111"
	rec := httptest.NewRecorder()
	b2.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	s2 := b2.Snapshot()
	if s2.UpstreamErrors != 1 || s2.Status5xx != 1 {
		t.Fatalf("snapshot = %+v", s2)
	}
}

func TestReportOnce(t *testing.T) {
	var mu sync.Mutex
	var gotAuth string
	var gotSnap Snapshot
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/stats" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotSnap)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer recv.Close()

	b, err := New(Config{
		UpstreamURL: "http://127.0.0.1:1",
		StatsURL:    recv.URL + "/stats",
		StatsToken:  "secret-token",
	}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ReportOnce(context.Background()); err != nil {
		t.Fatalf("ReportOnce: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotAuth != "Bearer secret-token" {
		t.Errorf("auth = %q", gotAuth)
	}
	if gotSnap.Service != "mcpbridge" {
		t.Errorf("service = %q", gotSnap.Service)
	}
}

func TestReportOnceNoopWhenUnconfigured(t *testing.T) {
	b, err := New(Config{UpstreamURL: "http://127.0.0.1:1"}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ReportOnce(context.Background()); err != nil {
		t.Fatalf("expected no-op, got %v", err)
	}
}

func TestReportOnceNon2xx(t *testing.T) {
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer recv.Close()
	b, err := New(Config{UpstreamURL: "http://127.0.0.1:1", StatsURL: recv.URL + "/stats", StatsToken: "t"}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ReportOnce(context.Background()); err == nil {
		t.Fatal("expected error on non-2xx")
	}
}

func TestCheckHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if err := CheckHealth(context.Background(), addr); err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := CheckHealth(ctx, "127.0.0.1:1"); err == nil {
		t.Fatal("expected failure for dead listener")
	}
}

func TestHealthURLWildcard(t *testing.T) {
	u, err := healthURL("0.0.0.0:9443")
	if err != nil {
		t.Fatal(err)
	}
	if u != "http://127.0.0.1:9443/healthz" {
		t.Fatalf("url = %s", u)
	}
}
