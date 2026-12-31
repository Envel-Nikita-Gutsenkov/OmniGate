package relay

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newCertPaths(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
}

func startEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 4096)
				for {
					n, rerr := conn.Read(buf)
					if n > 0 {
						if _, werr := conn.Write(buf[:n]); werr != nil {
							return
						}
					}
					if rerr != nil {
						return
					}
				}
			}(c)
		}
	}()
	return ln.Addr().String()
}

func startRelayServer(t *testing.T, cfg ServerConfig) (*Server, context.CancelFunc) {
	t.Helper()
	if cfg.PublicListen == "" {
		cfg.PublicListen = "127.0.0.1:0"
	}
	if cfg.TunnelListen == "" {
		cfg.TunnelListen = "127.0.0.1:0"
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		cert, key := newCertPaths(t)
		cfg.CertFile, cfg.KeyFile = cert, key
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := srv.Start(ctx); err != nil {
		cancel()
		t.Fatalf("Server.Start: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		srv.Close()
	})
	return srv, cancel
}

func startRelayClient(t *testing.T, cfg ClientConfig) context.CancelFunc {
	t.Helper()
	if cfg.Workers == 0 {
		cfg.Workers = 1
	}
	if cfg.RetryInterval == 0 {
		cfg.RetryInterval = 50 * time.Millisecond
	}
	if cfg.DialTimeout == 0 {
		cfg.DialTimeout = 2 * time.Second
	}
	cl, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- cl.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Errorf("relay client did not stop within timeout")
		}
	})
	return cancel
}

// sendAndReadEcho drives one public TCP connection through the relay and
// verifies the payload comes back byte-for-byte.
func sendAndReadEcho(t *testing.T, srv *Server, payload string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", srv.PublicAddr(), time.Second)
	if err != nil {
		t.Fatalf("dial public addr: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(got) != payload {
		t.Fatalf("echo payload = %q, want %q", string(got), payload)
	}
}

func expectNoEcho(t *testing.T, srv *Server, payload string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", srv.PublicAddr(), time.Second)
	if err != nil {
		t.Fatalf("dial public addr: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := conn.Write([]byte(payload)); err != nil {
		return
	}
	buf := make([]byte, len(payload))
	n, err := conn.Read(buf)
	if n > 0 {
		t.Fatalf("unexpected echoed data %q (err=%v); tunnel should not have authenticated", buf[:n], err)
	}
}

func TestEnsureSelfSignedAndFingerprint(t *testing.T) {
	certPath, keyPath := newCertPaths(t)
	pair, err := EnsureSelfSigned(certPath, keyPath, []string{"localhost", "127.0.0.1"}, time.Hour)
	if err != nil {
		t.Fatalf("EnsureSelfSigned: %v", err)
	}
	if len(pair.Certificate) == 0 {
		t.Fatalf("expected generated certificate")
	}
	for _, p := range []string{certPath, keyPath} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if info.Size() == 0 {
			t.Fatalf("%s is empty", p)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("%s permissions = %o, want 600", p, perm)
		}
	}
	fp, err := CertFingerprintFromFile(certPath)
	if err != nil {
		t.Fatalf("CertFingerprintFromFile: %v", err)
	}
	if len(fp) != 64 {
		t.Fatalf("fingerprint length = %d, want 64 hex chars", len(fp))
	}
	if got := Fingerprint(pair.Certificate[0]); got != fp {
		t.Fatalf("fingerprint mismatch: in-memory=%s file=%s", got, fp)
	}

	// Loading existing files yields the same certificate.
	reloaded, err := EnsureSelfSigned(certPath, keyPath, []string{"localhost"}, time.Hour)
	if err != nil {
		t.Fatalf("EnsureSelfSigned reload: %v", err)
	}
	if got := Fingerprint(reloaded.Certificate[0]); got != fp {
		t.Fatalf("reloaded certificate fingerprint changed: %s != %s", got, fp)
	}

	// Invalid PEM is rejected.
	if _, err := CertFingerprint([]byte("not a certificate")); err == nil {
		t.Fatalf("expected error for invalid PEM")
	}
}

func TestConfigValidation(t *testing.T) {
	if _, err := NewServer(ServerConfig{TunnelListen: "127.0.0.1:0", PairingToken: "12345678"}); err == nil {
		t.Fatalf("expected error for missing public listen")
	}
	if _, err := NewServer(ServerConfig{PublicListen: "127.0.0.1:0", TunnelListen: "127.0.0.1:0", PairingToken: "short"}); err == nil {
		t.Fatalf("expected error for short pairing token")
	}
	if _, err := NewClient(ClientConfig{LocalAddr: "127.0.0.1:1", Token: "12345678", Fingerprint: "x"}); err == nil {
		t.Fatalf("expected error for missing endpoint")
	}
	if _, err := NewClient(ClientConfig{Endpoint: "127.0.0.1:1", LocalAddr: "127.0.0.1:2", Token: "short", Fingerprint: "x"}); err == nil {
		t.Fatalf("expected error for short token")
	}
	if _, err := NewClient(ClientConfig{Endpoint: "127.0.0.1:1", LocalAddr: "127.0.0.1:2", Token: "12345678"}); err == nil {
		t.Fatalf("expected error for missing fingerprint")
	}
}

func TestServerRejectsWrongPairingToken(t *testing.T) {
	const token = "correct-pairing-token"
	srv, _ := startRelayServer(t, ServerConfig{
		PairingToken: token,
		PairTimeout:  300 * time.Millisecond,
	})

	// Wrong token: server closes without sending OK.
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", srv.TunnelAddr(), &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
	})
	if err != nil {
		t.Fatalf("tls dial tunnel: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(conn, "PAIR wrong-token-123\n"); err == nil {
		line, rerr := bufio.NewReader(conn).ReadString('\n')
		if rerr == nil && strings.TrimSpace(line) == "OK" {
			t.Fatalf("server accepted wrong pairing token")
		}
	}
	_ = conn.Close()

	// Correct token is accepted (sanity check for the raw protocol).
	good, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", srv.TunnelAddr(), &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
	})
	if err != nil {
		t.Fatalf("tls dial tunnel (good): %v", err)
	}
	defer good.Close()
	_ = good.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(good, "PAIR "+token+"\n"); err != nil {
		t.Fatalf("write pair: %v", err)
	}
	line, err := bufio.NewReader(good).ReadString('\n')
	if err != nil {
		t.Fatalf("read pair response: %v", err)
	}
	if strings.TrimSpace(line) != "OK" {
		t.Fatalf("pair response = %q, want OK", strings.TrimSpace(line))
	}
}

func TestServerRejectsClientWrongPairingTokenEndToEnd(t *testing.T) {
	const token = "correct-pairing-token"
	echoAddr := startEchoServer(t)
	srv, _ := startRelayServer(t, ServerConfig{
		PairingToken: token,
		PairTimeout:  300 * time.Millisecond,
	})
	fp, err := CertFingerprintFromFile(srv.cfg.CertFile)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	startRelayClient(t, ClientConfig{
		Endpoint:    srv.TunnelAddr(),
		LocalAddr:   echoAddr,
		Token:       "wrong-pairing-token",
		Fingerprint: fp,
	})
	expectNoEcho(t, srv, "hello")
}

func TestRelayForwardsPublicTraffic(t *testing.T) {
	const token = "pairing-token-123"
	echoAddr := startEchoServer(t)
	srv, _ := startRelayServer(t, ServerConfig{
		PairingToken: token,
		PairTimeout:  2 * time.Second,
	})
	fp, err := CertFingerprintFromFile(srv.cfg.CertFile)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	if srv.PublicAddr() == "" || srv.TunnelAddr() == "" {
		t.Fatalf("addresses not reported: public=%q tunnel=%q", srv.PublicAddr(), srv.TunnelAddr())
	}
	startRelayClient(t, ClientConfig{
		Endpoint:    srv.TunnelAddr(),
		LocalAddr:   echoAddr,
		Token:       token,
		Fingerprint: fp,
	})
	sendAndReadEcho(t, srv, "hello through the relay")
}

func TestClientRejectsWrongRelayFingerprint(t *testing.T) {
	const token = "pairing-token-123"
	echoAddr := startEchoServer(t)
	srv, _ := startRelayServer(t, ServerConfig{
		PairingToken: token,
		PairTimeout:  300 * time.Millisecond,
	})
	fp, err := CertFingerprintFromFile(srv.cfg.CertFile)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	wrong := strings.Repeat("0", len(fp))
	if wrong == fp {
		t.Fatalf("unexpected fingerprint collision in test")
	}
	startRelayClient(t, ClientConfig{
		Endpoint:    srv.TunnelAddr(),
		LocalAddr:   echoAddr,
		Token:       token,
		Fingerprint: wrong,
	})
	expectNoEcho(t, srv, "hello")
}

func TestServerClientCertificateRequirement(t *testing.T) {
	const token = "pairing-token-123"

	t.Run("missing client cert fails", func(t *testing.T) {
		echoAddr := startEchoServer(t)
		clientCert, clientKey := newCertPaths(t)
		if _, err := EnsureSelfSigned(clientCert, clientKey, []string{"localhost"}, 0); err != nil {
			t.Fatalf("EnsureSelfSigned client cert: %v", err)
		}
		clientFP, err := CertFingerprintFromFile(clientCert)
		if err != nil {
			t.Fatalf("client fingerprint: %v", err)
		}
		serverCert, serverKey := newCertPaths(t)
		srv, _ := startRelayServer(t, ServerConfig{
			CertFile:     serverCert,
			KeyFile:      serverKey,
			PairingToken: token,
			Fingerprint:  clientFP,
			PairTimeout:  300 * time.Millisecond,
		})
		serverFP, err := CertFingerprintFromFile(serverCert)
		if err != nil {
			t.Fatalf("server fingerprint: %v", err)
		}
		startRelayClient(t, ClientConfig{
			Endpoint:    srv.TunnelAddr(),
			LocalAddr:   echoAddr,
			Token:       token,
			Fingerprint: serverFP,
			// No ClientCert/ClientKey: tunnel must be rejected.
		})
		expectNoEcho(t, srv, "hello")
	})

	t.Run("matching client cert succeeds", func(t *testing.T) {
		echoAddr := startEchoServer(t)
		clientCert, clientKey := newCertPaths(t)
		if _, err := EnsureSelfSigned(clientCert, clientKey, []string{"localhost"}, 0); err != nil {
			t.Fatalf("EnsureSelfSigned client cert: %v", err)
		}
		clientFP, err := CertFingerprintFromFile(clientCert)
		if err != nil {
			t.Fatalf("client fingerprint: %v", err)
		}
		serverCert, serverKey := newCertPaths(t)
		srv, _ := startRelayServer(t, ServerConfig{
			CertFile:     serverCert,
			KeyFile:      serverKey,
			PairingToken: token,
			Fingerprint:  clientFP,
			PairTimeout:  2 * time.Second,
		})
		serverFP, err := CertFingerprintFromFile(serverCert)
		if err != nil {
			t.Fatalf("server fingerprint: %v", err)
		}
		startRelayClient(t, ClientConfig{
			Endpoint:    srv.TunnelAddr(),
			LocalAddr:   echoAddr,
			Token:       token,
			Fingerprint: serverFP,
			ClientCert:  clientCert,
			ClientKey:   clientKey,
		})
		sendAndReadEcho(t, srv, "mtls echo payload")
	})
}
