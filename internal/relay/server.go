package relay

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
)

// ServerConfig configures the relay's two listeners.
type ServerConfig struct {
	PublicListen  string // raw TCP passthrough for public clients
	TunnelListen  string // TLS listener for the gateway's outbound tunnel
	CertFile      string
	KeyFile       string
	PairingToken  string // shared secret required from the gateway tunnel
	Fingerprint   string // optional expected SHA-256 fingerprint of gateway client cert
	PairTimeout   time.Duration
	DialTimeout   time.Duration
	MaxPending    int
	IdleKeepalive time.Duration
}

// Server pairs public TCP connections with pre-established gateway tunnels.
type Server struct {
	cfg       ServerConfig
	cert      tls.Certificate
	pool      chan net.Conn
	publicSem chan struct{}
	pub       net.Listener
	tun       net.Listener
	mu        sync.Mutex
	closed    bool
	doneCh    chan struct{}
	wg        sync.WaitGroup
}

// NewServer loads/generates the TLS certificate and creates the server.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.PublicListen == "" || cfg.TunnelListen == "" {
		return nil, errors.New("relay: public and tunnel listen addresses are required")
	}
	if len(cfg.PairingToken) < 8 {
		return nil, errors.New("relay: pairing token must be at least 8 characters")
	}
	if cfg.MaxPending <= 0 {
		cfg.MaxPending = 32
	}
	if cfg.PairTimeout <= 0 {
		cfg.PairTimeout = 10 * time.Second
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 20 * time.Second
	}
	if cfg.IdleKeepalive <= 0 {
		cfg.IdleKeepalive = 60 * time.Second
	}
	hosts := []string{"localhost", "127.0.0.1"}
	if h, _, err := net.SplitHostPort(cfg.TunnelListen); err == nil {
		hosts = append(hosts, strings.Trim(h, "[]"))
	}
	cert, err := EnsureSelfSigned(cfg.CertFile, cfg.KeyFile, hosts, 0)
	if err != nil {
		return nil, fmt.Errorf("relay certificate: %w", err)
	}
	return &Server{
		cfg:       cfg,
		cert:      cert,
		pool:      make(chan net.Conn, cfg.MaxPending),
		publicSem: make(chan struct{}, 512),
		doneCh:    make(chan struct{}),
	}, nil
}

// Start binds both listeners and serves until ctx is canceled.
// It returns once listeners are bound and running in background goroutines.
func (s *Server) Start(ctx context.Context) error {
	pub, err := net.Listen("tcp", s.cfg.PublicListen)
	if err != nil {
		return fmt.Errorf("relay public listen: %w", err)
	}
	tun, err := net.Listen("tcp", s.cfg.TunnelListen)
	if err != nil {
		_ = pub.Close()
		return fmt.Errorf("relay tunnel listen: %w", err)
	}
	s.pub, s.tun = pub, tun
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		s.acceptPublic()
	}()
	go func() {
		defer s.wg.Done()
		s.acceptTunnel()
	}()
	return nil
}

// PublicAddr and TunnelAddr report bound addresses (useful with port 0 in tests).
func (s *Server) PublicAddr() string {
	if s.pub == nil {
		return ""
	}
	return s.pub.Addr().String()
}

func (s *Server) TunnelAddr() string {
	if s.tun == nil {
		return ""
	}
	return s.tun.Addr().String()
}

// Close stops the listeners and closes pending tunnel connections.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.doneCh)
	if s.pub != nil {
		_ = s.pub.Close()
	}
	if s.tun != nil {
		_ = s.tun.Close()
	}
	s.mu.Unlock()
	for {
		select {
		case c := <-s.pool:
			_ = c.Close()
		default:
			s.wg.Wait()
			return
		}
	}
}

// Wait blocks until serving goroutines finish (after Close).
func (s *Server) Wait() { s.wg.Wait() }

func (s *Server) acceptTunnel() {
	for {
		c, err := s.tun.Accept()
		if err != nil {
			if s.isClosed() {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func(raw net.Conn) {
			defer s.wg.Done()
			conn, ok := s.authenticateTunnel(raw)
			if !ok {
				_ = raw.Close()
				return
			}
			select {
			case s.pool <- conn:
			default:
				_ = conn.Close()
			}
		}(c)
	}
}

func (s *Server) authenticateTunnel(raw net.Conn) (net.Conn, bool) {
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{s.cert},
	}
	expected := strings.TrimSpace(s.cfg.Fingerprint)
	if expected != "" {
		tlsCfg.ClientAuth = tls.RequireAnyClientCert
		tlsCfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("client certificate required")
			}
			if subtle.ConstantTimeCompare([]byte(Fingerprint(rawCerts[0])), []byte(strings.ToLower(expected))) != 1 {
				return errors.New("client certificate fingerprint mismatch")
			}
			return nil
		}
	}
	_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
	conn := tls.Server(raw, tlsCfg)
	if err := conn.Handshake(); err != nil {
		slog.Warn("relay tunnel handshake failed", "error", err)
		return nil, false
	}
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil || len(line) > 256 {
		return nil, false
	}
	line = strings.TrimSpace(line)
	const prefix = "PAIR "
	if !strings.HasPrefix(line, prefix) {
		return nil, false
	}
	got := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	wantHash := sha256Hex(s.cfg.PairingToken)
	gotHash := sha256Hex(got)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(wantHash)) != 1 {
		return nil, false
	}
	if _, err := io.WriteString(conn, "OK\n"); err != nil {
		return nil, false
	}
	_ = conn.SetDeadline(time.Time{})
	return &bufferedConn{Conn: conn, r: br}, true
}

func (s *Server) acceptPublic() {
	for {
		c, err := s.pub.Accept()
		if err != nil {
			if s.isClosed() {
				return
			}
			continue
		}
		select {
		case s.publicSem <- struct{}{}:
			go s.servePublic(c)
		default:
			// Too many concurrently pending public connections: shed load.
			_ = c.Close()
		}
	}
}

func (s *Server) servePublic(public net.Conn) {
	defer func() { <-s.publicSem }()
	defer public.Close()
	var tunnel net.Conn
	timer := time.NewTimer(s.cfg.PairTimeout)
	defer timer.Stop()
	select {
	case tunnel = <-s.pool:
	case <-timer.C:
		return
	case <-s.done():
		return
	}
	defer tunnel.Close()
	bridge(public, tunnel)
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) done() <-chan struct{} { return s.doneCh }

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func bridge(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		if tc, ok := dst.(*tls.Conn); ok {
			_ = tc.CloseWrite()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
