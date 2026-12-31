package api

import (
	"net/http/httptest"
	"testing"

	"private-gateway/internal/config"
)

func TestSessionsAllowedExactHostMatch(t *testing.T) {
	cfg := config.Default()
	cfg.Server.PublicAdmin = false
	cfg.Server.PublicTLSHost = ""
	cfg.Server.AllowedOrigins = []string{
		"https://admin.example",
		"https://192.0.2.10:8791",
	}
	s := &Server{cfg: cfg}

	cases := []struct {
		host string
		want bool
	}{
		{"admin.example", true},
		{"admin.example:443", true},
		{"192.0.2.10:8791", true},
		{"localhost:8791", true},
		// Lookalike hosts must not match by substring.
		{"admin.example.evil.com", false},
		{"evil.com", false},
		{"notadmin.example", false},
		{"192.0.2.10.evil.com", false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", "https://"+tc.host+"/api/health", nil)
		r.Host = tc.host
		if got := s.sessionsAllowed(r); got != tc.want {
			t.Errorf("sessionsAllowed(Host=%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestInlineSafeMime(t *testing.T) {
	safe := []string{
		"image/png", "image/jpeg", "image/gif", "image/webp", "text/plain",
		"text/plain; charset=utf-8", "IMAGE/PNG",
	}
	for _, ct := range safe {
		if !inlineSafeMime(ct) {
			t.Errorf("inlineSafeMime(%q) = false, want true", ct)
		}
	}
	unsafe := []string{
		"", "text/html", "text/html; charset=utf-8", "image/svg+xml",
		"application/xhtml+xml", "application/xml", "text/xml",
		"application/javascript", "text/javascript", "application/pdf",
		"application/octet-stream", "image/png\r\nX-Evil: 1",
	}
	for _, ct := range unsafe {
		if inlineSafeMime(ct) {
			t.Errorf("inlineSafeMime(%q) = true, want false", ct)
		}
	}
}

func TestSanitizeDownloadName(t *testing.T) {
	cases := map[string]string{
		"report.csv":              "report.csv",
		"../../etc/passwd":        "passwd",
		"a\"b\r\nc.csv":           "abc.csv",
		"bad\x00name.txt":         "badname.txt",
		"  spaced name.tar.gz  ":  "spaced name.tar.gz",
		"..":                      "",
		".":                       "",
		"dir/sub/file.json":       "file.json",
		"windows\\path\\file.txt": "file.txt",
	}
	for in, want := range cases {
		if got := sanitizeDownloadName(in); got != want {
			t.Errorf("sanitizeDownloadName(%q) = %q, want %q", in, got, want)
		}
	}
}
