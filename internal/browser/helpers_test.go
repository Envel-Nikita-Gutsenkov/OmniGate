package browser

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/modules"
)

func TestHostPolicyHelpers(t *testing.T) {
	if !hostAllowed("example.com", []string{"EXAMPLE.com"}) {
		t.Fatal("exact host should match")
	}
	if !hostAllowed("sub.example.com", []string{".example.com"}) {
		t.Fatal("dot-prefixed suffix should match")
	}
	if hostAllowed("badexample.com", []string{"example.com"}) {
		t.Fatal("suffix must respect label boundary")
	}
	if hostAllowed("example.com", []string{"", " . "}) {
		t.Fatal("empty entries must not match")
	}

	cfg := modules.BrowserConfig{ListMode: "blacklist", AllowedHosts: []string{"blocked.test"}}
	if hostPolicyAllows(cfg, "blocked.test") || hostPolicyAllows(cfg, "x.blocked.test") {
		t.Fatal("blacklisted hosts must be denied")
	}
	if !hostPolicyAllows(cfg, "allowed.test") {
		t.Fatal("non-blacklisted host must be allowed")
	}
	cfg = modules.BrowserConfig{ListMode: "allowlist", AllowedHosts: []string{"allowed.test"}}
	if !hostPolicyAllows(cfg, "sub.allowed.test") || hostPolicyAllows(cfg, "allowed.test.evil") {
		t.Fatal("allowlist matching is wrong")
	}
	if !hostPolicyAllows(modules.BrowserConfig{ListMode: "allowlist"}, "anything.test") {
		t.Fatal("empty allowlist means unrestricted")
	}

	if got := hostOnly("https://Example.COM:8443/path"); got != "Example.COM" {
		t.Fatalf("hostOnly = %q", got)
	}
	if got := hostOnly("://bad"); got != "" {
		t.Fatalf("invalid URL hostOnly = %q", got)
	}
	u, _ := url.Parse("https://example.com/")
	if hostOnly(u.String()) != "example.com" {
		t.Fatalf("unexpected parsed host")
	}
}

func TestBrowserLimitHelpers(t *testing.T) {
	if got := maxResponseBytes(modules.BrowserConfig{}); got != 512*1024 {
		t.Fatalf("default maxResponseBytes = %d", got)
	}
	if got := maxResponseBytes(modules.BrowserConfig{MaxResponseKB: 10}); got != 10*1024 {
		t.Fatalf("custom maxResponseBytes = %d", got)
	}
	if got := maxResponseBytes(modules.BrowserConfig{MaxResponseKB: 99999}); got != 4096*1024 {
		t.Fatalf("clamped maxResponseBytes = %d", got)
	}
	if got := minDuration(time.Second, 2*time.Second); got != time.Second {
		t.Fatalf("minDuration = %s", got)
	}
	if got := minDuration(2*time.Second, time.Second); got != time.Second {
		t.Fatalf("minDuration reversed = %s", got)
	}
}

func TestProxyHelpers(t *testing.T) {
	host, port, err := splitHostPortDefault("Example.COM.:8443", "443")
	if err != nil || host != "example.com" || port != "8443" {
		t.Fatalf("split hostport = %q %q %v", host, port, err)
	}
	host, port, err = splitHostPortDefault("[::1]", "80")
	if err != nil || host != "::1" || port != "80" {
		t.Fatalf("split IPv6 = %q %q %v", host, port, err)
	}
	if _, _, err := splitHostPortDefault("", "80"); err == nil {
		t.Fatal("empty host should fail")
	}
	if _, _, err := splitHostPortDefault("example.com", ""); err == nil {
		t.Fatal("missing default port should fail")
	}
	for _, port := range []string{"1", "443", "65535"} {
		if !validPort(port) {
			t.Errorf("validPort(%q) = false", port)
		}
	}
	for _, port := range []string{"0", "65536", "abc", ""} {
		if validPort(port) {
			t.Errorf("validPort(%q) = true", port)
		}
	}
	if normalizeHost(" Example.COM. ") != "example.com" {
		t.Fatal("normalizeHost mismatch")
	}
	if code, err := parseConnectStatus("HTTP/1.1 200 Connection Established"); err != nil || code != 200 {
		t.Fatalf("parse status = %d %v", code, err)
	}
	if _, err := parseConnectStatus("garbage"); err == nil {
		t.Fatal("invalid status line should fail")
	}
	if _, err := parseConnectStatus("HTTP/1.1 nope"); err == nil {
		t.Fatal("invalid status code should fail")
	}

	src := http.Header{
		"Connection":          {"keep-alive, X-Drop"},
		"X-Drop":              {"secret"},
		"Proxy-Authorization": {"Basic abc"},
		"Host":                {"example.com"},
		"X-Keep":              {"one", "two"},
	}
	dst := http.Header{}
	copyProxyHeaders(dst, src, true)
	if dst.Get("X-Keep") != "one" || len(dst.Values("X-Keep")) != 2 {
		t.Fatalf("expected X-Keep preserved, got %v", dst)
	}
	for _, key := range []string{"Connection", "X-Drop", "Proxy-Authorization", "Host"} {
		if dst.Get(key) != "" {
			t.Errorf("header %s should be stripped, got %q", key, dst.Get(key))
		}
	}
	responseDst := http.Header{}
	copyProxyHeaders(responseDst, http.Header{"Host": {"upstream.test"}}, false)
	if responseDst.Get("Host") != "upstream.test" {
		t.Fatal("response Host header should be preserved")
	}
}

func TestHandlerAuthAndBearer(t *testing.T) {
	if bearer("Bearer token") != "token" || bearer("bearer a b ") != "a b" || bearer("Basic x") != "" || bearer("Bearer") != "" {
		t.Fatal("bearer parsing mismatch")
	}
	rec := httptest.NewRecorder()
	writeErr(rec, http.StatusTeapot, "oops")
	if rec.Code != http.StatusTeapot || !strings.Contains(rec.Body.String(), `"oops"`) || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("writeErr = %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil || decoded["status"].(float64) != 418 {
		t.Fatalf("writeErr JSON invalid: %v %v", decoded, err)
	}
}
