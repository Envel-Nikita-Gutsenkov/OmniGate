package browser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/modules"
)

// stubConn is a minimal net.Conn used to exercise connection tracking and
// reader wrappers without opening real sockets.
type stubConn struct {
	r      io.Reader
	closed bool
}

func (c *stubConn) Read(p []byte) (int, error) {
	if c.r == nil {
		return 0, io.EOF
	}
	return c.r.Read(p)
}

func (c *stubConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *stubConn) Close() error                     { c.closed = true; return nil }
func (c *stubConn) LocalAddr() net.Addr              { return stubAddr("local") }
func (c *stubConn) RemoteAddr() net.Addr             { return stubAddr("remote") }
func (c *stubConn) SetDeadline(time.Time) error      { return nil }
func (c *stubConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stubConn) SetWriteDeadline(time.Time) error { return nil }

type stubAddr string

func (a stubAddr) Network() string { return string(a) }
func (a stubAddr) String() string  { return string(a) }

func TestBrowserNewAndDetailOr(t *testing.T) {
	m := New(nil)
	if m == nil || m.now == nil || m.pages == nil {
		t.Fatalf("New produced incomplete Module: %+v", m)
	}
	if detailOr("", "fallback") != "fallback" {
		t.Fatal("empty detail should use fallback")
	}
	if detailOr("   \t", "fallback") != "fallback" {
		t.Fatal("whitespace detail should use fallback")
	}
	if got := detailOr(" kept ", "fallback"); got != " kept " {
		t.Fatalf("detailOr preserved %q", got)
	}
}

func TestBrowserHostPolicyExtras(t *testing.T) {
	if !hostAllowed("example.com", []string{"*.example.com"}) {
		t.Fatal("*.example.com should include the apex host")
	}
	if !hostAllowed("sub.example.com", []string{" *.example.com "}) {
		t.Fatal("wildcard entries should match subdomains after trimming")
	}
	if !hostAllowed("example.com", []string{".example.com"}) {
		t.Fatal("dot-prefixed entry should match the apex host")
	}
	if hostAllowed("notexample.com", []string{".example.com"}) {
		t.Fatal("suffix must respect label boundaries")
	}
	if hostAllowed("example.com", nil) {
		t.Fatal("nil host list must not match")
	}
	if hostAllowed("example.com", []string{".", "*.", " "}) {
		t.Fatal("empty normalized entries must not match")
	}
	if hostAllowed("example.com", []string{"other.test"}) {
		t.Fatal("unrelated host must not match")
	}

	cfg := modules.BrowserConfig{Hosts: []string{"only.test"}, AllowedHosts: []string{"legacy.test"}}
	if !hostPolicyAllows(cfg, "only.test") {
		t.Fatal("Hosts should take precedence over AllowedHosts")
	}
	if hostPolicyAllows(cfg, "legacy.test") {
		t.Fatal("AllowedHosts should be ignored when Hosts is set")
	}
	cfg = modules.BrowserConfig{AllowedHosts: []string{"legacy.test"}}
	if !hostPolicyAllows(cfg, "legacy.test") {
		t.Fatal("AllowedHosts should be used when Hosts is empty")
	}
	cfg = modules.BrowserConfig{ListMode: "BlackList", Hosts: []string{"blocked.test"}}
	if hostPolicyAllows(cfg, "blocked.test") || hostPolicyAllows(cfg, "sub.blocked.test") {
		t.Fatal("blacklist matching should be case-insensitive on ListMode")
	}
	if !hostPolicyAllows(cfg, "other.test") {
		t.Fatal("non-blacklisted host should be allowed")
	}
	if !hostPolicyAllows(modules.BrowserConfig{ListMode: "blacklist"}, "anything.test") {
		t.Fatal("empty host list should be unrestricted")
	}

	if got := effectiveHosts(modules.BrowserConfig{Hosts: []string{"a"}, AllowedHosts: []string{"b"}}); len(got) != 1 || got[0] != "a" {
		t.Fatalf("effectiveHosts precedence = %v", got)
	}
	if got := effectiveHosts(modules.BrowserConfig{AllowedHosts: []string{"b"}}); len(got) != 1 || got[0] != "b" {
		t.Fatalf("effectiveHosts fallback = %v", got)
	}
	if got := effectiveHosts(modules.BrowserConfig{}); len(got) != 0 {
		t.Fatalf("effectiveHosts empty = %v", got)
	}
}

func TestBrowserValidateURLEdges(t *testing.T) {
	ctx := context.Background()
	cfg := modules.DefaultBrowserConfig()
	cfg.AllowPrivateNetwork = true

	if _, err := validateURL(ctx, cfg, "  HTTPS://8.8.8.8/path  "); err != nil {
		t.Fatalf("trimmed uppercase scheme URL rejected: %v", err)
	}
	if _, err := validateURL(ctx, cfg, "https:///path"); err == nil {
		t.Fatal("URL without host must fail")
	}
	if _, err := validateURL(ctx, cfg, "https://"); err == nil {
		t.Fatal("empty host URL must fail")
	}
	if _, err := validateURL(ctx, cfg, "https://user:pw@8.8.8.8/"); err == nil {
		t.Fatal("URL with credentials must fail")
	}
	if _, err := validateURL(ctx, cfg, " \t\n "); err == nil {
		t.Fatal("empty URL must fail")
	}
	if _, err := validateURL(ctx, cfg, "http+unix://%2Ftmp%2Fsock/path"); err == nil {
		t.Fatal("non-http scheme must fail")
	}

	prefix := "https://8.8.8.8/"
	if _, err := validateURL(ctx, cfg, prefix+strings.Repeat("a", 2049-len(prefix))); err == nil {
		t.Fatal("URL longer than 2048 bytes must fail")
	}
	if _, err := validateURL(ctx, cfg, prefix+strings.Repeat("a", 2048-len(prefix))); err != nil {
		t.Fatalf("URL of exactly 2048 bytes rejected: %v", err)
	}

	// Host policy is evaluated on the normalized hostname.
	cfg = modules.DefaultBrowserConfig()
	cfg.AllowPrivateNetwork = true
	cfg.ListMode = "allowlist"
	cfg.Hosts = []string{"example.com"}
	if _, err := validateURL(ctx, cfg, "https://EXAMPLE.com.:8443/x"); err != nil {
		t.Fatalf("normalized hostname rejected: %v", err)
	}
	if _, err := validateURL(ctx, cfg, "https://sub.example.com/x"); err != nil {
		t.Fatalf("subdomain rejected: %v", err)
	}
	if _, err := validateURL(ctx, cfg, "https://other.test/x"); err == nil {
		t.Fatal("host outside allowlist must fail")
	}

	cfg = modules.DefaultBrowserConfig()
	cfg.AllowPrivateNetwork = true
	cfg.ListMode = "allowlist"
	cfg.Hosts = []string{"*.example.com"}
	if _, err := validateURL(ctx, cfg, "https://example.com/"); err != nil {
		t.Fatalf("wildcard apex rejected: %v", err)
	}
	if _, err := validateURL(ctx, cfg, "https://a.example.com/"); err != nil {
		t.Fatalf("wildcard subdomain rejected: %v", err)
	}

	cfg = modules.DefaultBrowserConfig()
	cfg.AllowPrivateNetwork = true
	cfg.ListMode = "BLACKLIST"
	cfg.Hosts = []string{"blocked.test"}
	if _, err := validateURL(ctx, cfg, "https://blocked.test/"); err == nil {
		t.Fatal("blacklisted host must fail")
	}
	if _, err := validateURL(ctx, cfg, "https://sub.blocked.test/"); err == nil {
		t.Fatal("blacklisted subdomain must fail")
	}

	// Literal IP addresses do not need DNS resolution.
	cfg = modules.DefaultBrowserConfig()
	if _, err := validateURL(ctx, cfg, "https://8.8.8.8:443/"); err != nil {
		t.Fatalf("public literal IP rejected: %v", err)
	}
	if _, err := validateURL(ctx, cfg, "https://8.8.8.8./"); err != nil {
		t.Fatalf("public literal IP with trailing dot rejected: %v", err)
	}
	for _, raw := range []string{
		"https://0.0.0.0/",
		"https://255.255.255.255/",
		"https://100.64.0.1/",
		"https://198.18.0.1/",
		"https://[2001:db8::1]/",
		"https://[64:ff9b::1]/",
		"https://[ff02::1]/",
	} {
		if _, err := validateURL(ctx, cfg, raw); err == nil {
			t.Errorf("validateURL(%q) should be blocked", raw)
		}
	}
}

func TestBrowserIPBlockedExtras(t *testing.T) {
	blocked := []string{
		"100.64.0.1", "198.18.0.1", "192.0.0.1", "240.0.0.1",
		"255.255.255.255", "224.0.0.1", "64:ff9b::1", "2001:db8::1", "ff02::1",
	}
	for _, raw := range blocked {
		if ip := net.ParseIP(raw); ip == nil || !ipBlocked(ip) {
			t.Errorf("ip %s should be blocked", raw)
		}
	}
	if !ipBlocked(nil) {
		t.Fatal("nil IP should be blocked")
	}
	for _, raw := range []string{"8.8.4.4", "1.0.0.1", "2606:4700:4700::1111"} {
		if ip := net.ParseIP(raw); ip == nil || ipBlocked(ip) {
			t.Errorf("ip %s should be allowed", raw)
		}
	}
}

func TestBrowserLimitsAndHostOnlyExtras(t *testing.T) {
	for _, kb := range []int{-10, 0} {
		if got := maxResponseBytes(modules.BrowserConfig{MaxResponseKB: kb}); got != 512*1024 {
			t.Errorf("maxResponseBytes(%d) = %d", kb, got)
		}
	}
	if got := maxResponseBytes(modules.BrowserConfig{MaxResponseKB: 4096}); got != 4096*1024 {
		t.Fatalf("maxResponseBytes(4096) = %d", got)
	}
	if got := maxResponseBytes(modules.BrowserConfig{MaxResponseKB: 4097}); got != 4096*1024 {
		t.Fatalf("maxResponseBytes(4097) = %d", got)
	}
	if got := maxResponseBytes(modules.BrowserConfig{MaxResponseKB: 1}); got != 1024 {
		t.Fatalf("maxResponseBytes(1) = %d", got)
	}
	if got := minDuration(time.Second, time.Second); got != time.Second {
		t.Fatalf("minDuration equal = %s", got)
	}

	if got := hostOnly("https://[::1]:443/path"); got != "::1" {
		t.Fatalf("hostOnly IPv6 = %q", got)
	}
	if got := hostOnly("not a url"); got != "" {
		t.Fatalf("hostOnly relative = %q", got)
	}
}

func TestBrowserProxyParsingAndHeadersExtra(t *testing.T) {
	if code, err := parseConnectStatus("  HTTP/1.0 403 Forbidden  "); err != nil || code != 403 {
		t.Fatalf("parse status = %d %v", code, err)
	}
	if code, err := parseConnectStatus("HTTP/2 200"); err != nil || code != 200 {
		t.Fatalf("parse HTTP/2 status = %d %v", code, err)
	}
	if code, err := parseConnectStatus("HTTP/1.1 200"); err != nil || code != 200 {
		t.Fatalf("parse status without reason = %d %v", code, err)
	}
	for _, line := range []string{"HTTP/1.1", "SMTP/1.1 200", "http/1.1 200", ""} {
		if _, err := parseConnectStatus(line); err == nil {
			t.Errorf("parseConnectStatus(%q) should fail", line)
		}
	}

	host, port, err := splitHostPortDefault("  [2001:db8::1]:443  ", "80")
	if err != nil || host != "2001:db8::1" || port != "443" {
		t.Fatalf("split IPv6 with port = %q %q %v", host, port, err)
	}
	host, port, err = splitHostPortDefault("[2001:db8::1]", "443")
	if err != nil || host != "2001:db8::1" || port != "443" {
		t.Fatalf("split IPv6 no port = %q %q %v", host, port, err)
	}
	host, port, err = splitHostPortDefault("example.com:", "80")
	if err != nil || host != "example.com" || port != "80" {
		t.Fatalf("split empty explicit port = %q %q %v", host, port, err)
	}
	host, port, err = splitHostPortDefault("Example.COM.:abc", "80")
	if err != nil || host != "example.com" || port != "abc" {
		t.Fatalf("split non-numeric port = %q %q %v", host, port, err)
	}
	if _, _, err := splitHostPortDefault("   ", "80"); err == nil {
		t.Fatal("blank hostport should fail")
	}
	if validPort(" 80") || validPort("-1") || validPort("0") || validPort("65536") {
		t.Fatal("validPort accepted invalid range")
	}

	src := http.Header{
		"Connection":          {"X-One, x-two", "X-Three"},
		"X-One":               {"1"},
		"X-Two":               {"2"},
		"X-Three":             {"3"},
		"Proxy-Connection":    {"close"},
		"Keep-Alive":          {"timeout=5"},
		"Proxy-Authenticate":  {"Basic"},
		"Proxy-Authorization": {"Basic abc"},
		"TE":                  {"trailers"},
		"Trailer":             {"X-Foo"},
		"Transfer-Encoding":   {"chunked"},
		"Upgrade":             {"websocket"},
		"Host":                {"example.com"},
		"Content-Length":      {"4"},
		"X-Keep":              {"new"},
	}
	dst := http.Header{"X-Keep": {"existing"}}
	copyProxyHeaders(dst, src, true)
	if vals := dst.Values("X-Keep"); len(vals) != 2 || vals[0] != "existing" || vals[1] != "new" {
		t.Fatalf("X-Keep values = %v", vals)
	}
	if dst.Get("Content-Length") != "4" {
		t.Fatalf("Content-Length should be preserved, got %q", dst.Get("Content-Length"))
	}
	for _, key := range []string{
		"Connection", "X-One", "X-Two", "X-Three", "Proxy-Connection",
		"Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "TE",
		"Trailer", "Transfer-Encoding", "Upgrade", "Host",
	} {
		if dst.Get(key) != "" {
			t.Errorf("header %s should be stripped, got %q", key, dst.Get(key))
		}
	}
	resp := http.Header{}
	copyProxyHeaders(resp, http.Header{"Host": {"upstream.test"}, "X-Keep": {"a", "b"}}, false)
	if resp.Get("Host") != "upstream.test" || len(resp.Values("X-Keep")) != 2 {
		t.Fatalf("response headers copied incorrectly: %v", resp)
	}
}

func TestBrowserProxyErrorAndConfigHelpers(t *testing.T) {
	rec := httptest.NewRecorder()
	writeProxyError(rec, fmt.Errorf("blocked: %w", errProxyPolicy))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "blocked") {
		t.Fatalf("policy error = %d %q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	writeProxyError(rec, errors.New("dial failed"))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "dial failed") {
		t.Fatalf("generic proxy error = %d %q", rec.Code, rec.Body.String())
	}

	p := &localProxy{conns: map[net.Conn]struct{}{}}
	in := modules.BrowserConfig{Hosts: []string{"a.test"}, AllowedHosts: []string{"b.test"}}
	p.setConfig(in)
	in.Hosts[0] = "mutated"
	in.AllowedHosts[0] = "mutated"
	cfg := p.config()
	if len(cfg.Hosts) != 1 || cfg.Hosts[0] != "a.test" || len(cfg.AllowedHosts) != 1 || cfg.AllowedHosts[0] != "b.test" {
		t.Fatalf("setConfig did not copy slices: %+v", cfg)
	}

	conn := &stubConn{}
	if !p.track(conn) {
		t.Fatal("track should accept a live connection")
	}
	if len(p.conns) != 1 {
		t.Fatalf("tracked connections = %d", len(p.conns))
	}
	p.untrack(conn)
	if len(p.conns) != 0 {
		t.Fatalf("untrack left %d connections", len(p.conns))
	}
	p.connsMu.Lock()
	p.closed = true
	p.connsMu.Unlock()
	rejected := &stubConn{}
	if p.track(rejected) || !rejected.closed {
		t.Fatal("track after close should reject and close the connection")
	}
}

func TestBrowserProxyBindHost(t *testing.T) {
	host, err := proxyBindHost(modules.BrowserConfig{ProxyHost: "192.0.2.5"})
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("local bind host = %q %v", host, err)
	}
	host, err = proxyBindHost(modules.BrowserConfig{CDPURL: "http://example.test:9222", ProxyHost: "192.0.2.5"})
	if err != nil || host != "192.0.2.5" {
		t.Fatalf("external bind host = %q %v", host, err)
	}
}

func TestBrowserProxyInvalidRequests(t *testing.T) {
	p := &localProxy{}
	cfg := modules.DefaultBrowserConfig()

	httpCases := []struct {
		name string
		u    *url.URL
		mode string
	}{
		{"relative", &url.URL{Path: "/relative"}, "absolute http"},
		{"https", &url.URL{Scheme: "https", Host: "example.test", Path: "/"}, "absolute http"},
		{"credentials", &url.URL{Scheme: "http", Host: "example.test", User: url.UserPassword("u", "p"), Path: "/"}, "embedded credentials"},
		{"missing host", &url.URL{Scheme: "http", Path: "/"}, "invalid proxy target"},
		{"zero port", &url.URL{Scheme: "http", Host: "example.test:0", Path: "/"}, "invalid proxy target"},
		{"bad port", &url.URL{Scheme: "http", Host: "example.test:abc", Path: "/"}, "invalid proxy target"},
		{"too large port", &url.URL{Scheme: "http", Host: "example.test:65536", Path: "/"}, "invalid proxy target"},
	}
	for _, tc := range httpCases {
		rec := httptest.NewRecorder()
		r := &http.Request{Method: http.MethodGet, URL: tc.u}
		p.handleHTTP(rec, r, cfg)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.mode) {
			t.Errorf("handleHTTP %s = %d %q", tc.name, rec.Code, rec.Body.String())
		}
	}

	connectCases := []string{"", "example.test", "example.test:0", "example.test:abc", "example.test:65536", "[::1]", "   "}
	for _, host := range connectCases {
		rec := httptest.NewRecorder()
		r := &http.Request{Method: http.MethodConnect, Host: host}
		p.handleConnect(rec, r, cfg)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("handleConnect %q = %d %q", host, rec.Code, rec.Body.String())
		}
	}

	// CONNECT can also fall back to the request URL host.
	rec := httptest.NewRecorder()
	r := &http.Request{Method: http.MethodConnect, URL: &url.URL{Host: "example.test:0"}}
	p.handleConnect(rec, r, cfg)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("handleConnect URL host = %d", rec.Code)
	}

	// ServeHTTP dispatches CONNECT and HTTP requests to the validators.
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, &http.Request{Method: http.MethodConnect, Host: "example.test:0"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ServeHTTP CONNECT = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, &http.Request{Method: http.MethodGet, URL: &url.URL{Path: "/x"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ServeHTTP HTTP = %d", rec.Code)
	}
}

func TestBrowserProxyDestinationErrors(t *testing.T) {
	ctx := context.Background()
	p := &localProxy{}
	cfg := modules.DefaultBrowserConfig()
	if _, err := p.dialDestination(ctx, cfg, "   ", "443"); !errors.Is(err, errProxyPolicy) {
		t.Fatalf("missing host error = %v", err)
	}
	if _, err := dialViaDirectProxy(ctx, modules.BrowserConfig{DirectProxyURL: "://bad"}, "example.test", "443"); err == nil || !strings.Contains(err.Error(), "invalid direct_proxy_url") {
		t.Fatalf("invalid direct proxy URL error = %v", err)
	}

	ips, err := resolveTargetIPs(ctx, cfg, "8.8.8.8")
	if err != nil || len(ips) != 1 || !ips[0].Equal(net.ParseIP("8.8.8.8")) {
		t.Fatalf("resolveTargetIPs public = %v %v", ips, err)
	}
	if _, err := resolveTargetIPs(ctx, cfg, "127.0.0.1"); !errors.Is(err, errProxyPolicy) {
		t.Fatalf("resolveTargetIPs loopback = %v", err)
	}
	if _, err := resolveTargetIPs(ctx, cfg, "10.0.0.1"); !errors.Is(err, errProxyPolicy) {
		t.Fatalf("resolveTargetIPs private = %v", err)
	}
	if _, err := resolveTargetIPs(ctx, cfg, "::1"); !errors.Is(err, errProxyPolicy) {
		t.Fatalf("resolveTargetIPs IPv6 loopback = %v", err)
	}
	cfg.AllowPrivateNetwork = true
	ips, err = resolveTargetIPs(ctx, cfg, "127.0.0.1")
	if err != nil || len(ips) != 1 || !ips[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("resolveTargetIPs opt-in loopback = %v %v", ips, err)
	}
}

func TestBrowserReaderConnAndTunnel(t *testing.T) {
	underlying := &stubConn{r: strings.NewReader("underlying")}
	rc := &readerConn{Conn: underlying}
	buf := make([]byte, 4)
	n, err := rc.Read(buf)
	if err != nil || string(buf[:n]) != "unde" {
		t.Fatalf("readerConn fallback read = %q %v", buf[:n], err)
	}

	prefixed := &readerConn{Conn: &stubConn{r: strings.NewReader("never")}, r: bufio.NewReader(strings.NewReader("buffered"))}
	buf = make([]byte, 4)
	n, err = prefixed.Read(buf)
	if err != nil || string(buf[:n]) != "buff" {
		t.Fatalf("readerConn buffered read = %q %v", buf[:n], err)
	}

	aClient, aServer := net.Pipe()
	bClient, bServer := net.Pipe()
	deadline := time.Now().Add(2 * time.Second)
	_ = aClient.SetDeadline(deadline)
	_ = bClient.SetDeadline(deadline)
	done := make(chan struct{})
	go func() {
		tunnel(aServer, bServer)
		close(done)
	}()

	if _, err := aClient.Write([]byte("ping")); err != nil {
		t.Fatalf("tunnel write a->b: %v", err)
	}
	buf = make([]byte, 4)
	if _, err := io.ReadFull(bClient, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("tunnel read b = %q %v", buf, err)
	}
	if _, err := bClient.Write([]byte("pong")); err != nil {
		t.Fatalf("tunnel write b->a: %v", err)
	}
	if _, err := io.ReadFull(aClient, buf); err != nil || string(buf) != "pong" {
		t.Fatalf("tunnel read a = %q %v", buf, err)
	}
	_ = aClient.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tunnel did not finish after connection close")
	}
	_ = bClient.Close()
}

func TestBrowserEnvIsolation(t *testing.T) {
	t.Setenv("PATH", "/custom/bin")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XAUTHORITY", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("PGW_SECRET_TOKEN", "must-not-leak")

	env := browserEnv("/tmp/pgw-profile")
	got := map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed env entry %q", kv)
		}
		got[k] = v
	}
	if got["PATH"] != "/custom/bin" || got["HOME"] != "/tmp/pgw-profile" || got["TMPDIR"] != os.TempDir() || got["LANG"] != "C.UTF-8" {
		t.Fatalf("browserEnv = %v", got)
	}
	if _, ok := got["PGW_SECRET_TOKEN"]; ok {
		t.Fatal("browserEnv must not inherit unrelated secrets")
	}
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR"} {
		if _, ok := got[k]; ok {
			t.Errorf("empty %s should be omitted", k)
		}
	}

	t.Setenv("PATH", "")
	t.Setenv("DISPLAY", ":99")
	env = browserEnv("/tmp/other")
	got = map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	if got["PATH"] != "/usr/local/bin:/usr/bin:/bin" {
		t.Fatalf("default PATH = %q", got["PATH"])
	}
	if got["DISPLAY"] != ":99" {
		t.Fatalf("DISPLAY should be forwarded, got %q", got["DISPLAY"])
	}
}

func TestBrowserDiscoverCDPInvalidBase(t *testing.T) {
	if _, err := discoverCDP(context.Background(), "://bad", time.Second); err == nil || !strings.Contains(err.Error(), "invalid cdp_url") {
		t.Fatalf("invalid cdp base error = %v", err)
	}
	if _, err := discoverCDP(context.Background(), "https://example.test/%zz", time.Second); err == nil {
		t.Fatal("malformed URL should fail")
	}
}

func TestBrowserDialWSInvalidURL(t *testing.T) {
	for _, raw := range []string{"", "://bad", "http://[::1"} {
		if _, err := dialWS(context.Background(), raw, time.Second); err == nil {
			t.Errorf("dialWS(%q) should fail", raw)
		}
	}
}

func TestBrowserCatalogToolsAndArgumentValidation(t *testing.T) {
	m := New(nil)
	c := m.catalog(modules.DefaultBrowserConfig())
	names := c.Names()
	want := []string{
		"browser_open", "browser_navigate", "browser_snapshot", "browser_screenshot",
		"browser_click", "browser_type", "browser_close",
	}
	if len(names) != len(want) {
		t.Fatalf("catalog tools = %v", names)
	}
	for i, name := range want {
		if names[i] != name {
			t.Fatalf("catalog tool[%d] = %q, want %q", i, names[i], name)
		}
	}

	ctx := context.Background()
	cases := []struct {
		name string
		args map[string]any
	}{
		{"browser_open", map[string]any{"url": float64(1)}},
		{"browser_navigate", map[string]any{"page_id": "p1", "url": float64(1)}},
		{"browser_screenshot", map[string]any{"page_id": "p1", "format": "gif"}},
		{"browser_click", map[string]any{"page_id": "p1", "selector": strings.Repeat("a", maxSelectorLen+1)}},
		{"browser_click", map[string]any{"page_id": "p1"}},
		{"browser_type", map[string]any{"page_id": "p1", "selector": "#a", "text": strings.Repeat("a", maxTypeLen+1)}},
		{"browser_close", map[string]any{"page_id": float64(1)}},
	}
	for _, tc := range cases {
		if _, err := c.CallTool(ctx, tc.name, tc.args); err == nil {
			t.Errorf("%s(%v) should fail validation", tc.name, tc.args)
		}
	}
}

func TestBrowserCDPClosedAndMarshalErrors(t *testing.T) {
	closed := &cdpConn{pending: map[int64]chan cdpMessage{}, closed: true, done: make(chan struct{})}
	if _, err := closed.callRaw(context.Background(), "", "Test.method", nil); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("closed callRaw error = %v", err)
	}
	if err := closed.Call(context.Background(), "", "Test.method", nil, nil); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("closed Call error = %v", err)
	}
	open := &cdpConn{pending: map[int64]chan cdpMessage{}}
	if _, err := open.callRaw(context.Background(), "", "Test.method", func() {}); err == nil {
		t.Fatal("unmarshalable params should fail before touching the websocket")
	}
}
