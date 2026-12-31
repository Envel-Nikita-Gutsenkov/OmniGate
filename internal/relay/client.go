package relay

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
)

// ClientConfig configures the gateway's outbound tunnel to a relay.
type ClientConfig struct {
	Endpoint      string // relay tunnel address (host:port)
	LocalAddr     string // local gateway admin listener to forward to
	Token         string // pairing token shared with the relay
	Fingerprint   string // expected SHA-256 fingerprint of the relay certificate
	ClientCert    string // optional client certificate file (PEM)
	ClientKey     string // optional client key file (PEM)
	Workers       int    // concurrent tunnel connections (default 8)
	RetryInterval time.Duration
	DialTimeout   time.Duration
	ServerName    string
}

// Client maintains a pool of outbound tunnel connections to the relay.
type Client struct {
	cfg ClientConfig
	tls *tls.Config

	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	stopped bool
}

// NewClient validates config and prepares the TLS configuration.
func NewClient(cfg ClientConfig) (*Client, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" || strings.TrimSpace(cfg.LocalAddr) == "" {
		return nil, errors.New("relay client: endpoint and local_addr are required")
	}
	if len(cfg.Token) < 8 {
		return nil, errors.New("relay client: pairing token must be at least 8 characters")
	}
	if cfg.Fingerprint == "" {
		return nil, errors.New("relay client: relay certificate fingerprint is required")
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 8
	}
	if cfg.RetryInterval <= 0 {
		cfg.RetryInterval = 2 * time.Second
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 15 * time.Second
	}
	expected := strings.ToLower(strings.TrimSpace(cfg.Fingerprint))
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The relay uses a self-signed certificate pinned by SHA-256 fingerprint.
		InsecureSkipVerify: true,
		ServerName:         cfg.ServerName,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("relay presented no certificate")
			}
			if subtle.ConstantTimeCompare([]byte(Fingerprint(rawCerts[0])), []byte(expected)) != 1 {
				return errors.New("relay certificate fingerprint mismatch")
			}
			return nil
		},
	}
	if cfg.ClientCert != "" && cfg.ClientKey != "" {
		pair, err := tls.LoadX509KeyPair(cfg.ClientCert, cfg.ClientKey)
		if err != nil {
			return nil, fmt.Errorf("relay client certificate: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{pair}
	}
	return &Client{cfg: cfg, tls: tlsCfg, conns: map[net.Conn]struct{}{}}, nil
}

// Run connects workers to the relay and forwards tunneled connections to the
// local gateway until ctx is canceled. It reconnects with backoff on failures.
func (c *Client) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for i := 0; i < c.cfg.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.worker(ctx)
		}()
	}
	<-ctx.Done()
	c.mu.Lock()
	c.stopped = true
	for conn := range c.conns {
		_ = conn.Close()
	}
	c.mu.Unlock()
	wg.Wait()
	return nil
}

func (c *Client) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		err := c.serveOnce(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Debug("relay tunnel worker reconnecting", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.cfg.RetryInterval):
		}
	}
}

func (c *Client) track(conn net.Conn, add bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return false
	}
	if add {
		c.conns[conn] = struct{}{}
	} else {
		delete(c.conns, conn)
	}
	return true
}

// serveOnce opens one tunnel connection, waits for public traffic to arrive,
// then bridges it to the local gateway listener.
func (c *Client) serveOnce(ctx context.Context) error {
	dialer := &net.Dialer{Timeout: c.cfg.DialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", c.cfg.Endpoint)
	if err != nil {
		return err
	}
	conn := tls.Client(raw, c.tls)
	hsCtx, cancel := context.WithTimeout(ctx, c.cfg.DialTimeout)
	err = conn.HandshakeContext(hsCtx)
	cancel()
	if err != nil {
		_ = raw.Close()
		return fmt.Errorf("tunnel handshake: %w", err)
	}
	if !c.track(conn, true) {
		_ = conn.Close()
		return context.Canceled
	}
	defer func() {
		c.track(conn, false)
		_ = conn.Close()
	}()
	_ = conn.SetDeadline(time.Now().Add(c.cfg.DialTimeout))
	if _, err := fmt.Fprintf(conn, "PAIR %s\n", c.cfg.Token); err != nil {
		return err
	}
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	if strings.TrimSpace(line) != "OK" {
		return fmt.Errorf("relay rejected pairing: %q", strings.TrimSpace(line))
	}
	_ = conn.SetDeadline(time.Time{})

	// Wait for the first byte from the paired public client before dialing
	// the local gateway, so idle tunnel connections hold no local resources.
	var first [1]byte
	if _, err := io.ReadFull(br, first[:]); err != nil {
		return err
	}
	local, err := dialer.DialContext(ctx, "tcp", c.cfg.LocalAddr)
	if err != nil {
		return err
	}
	defer local.Close()
	if _, err := local.Write(first[:]); err != nil {
		return err
	}
	bridgeStreams(ctx, conn, br, local)
	return nil
}

func bridgeStreams(ctx context.Context, remote net.Conn, remoteR *bufio.Reader, local net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(local, remoteR)
		closeWrite(local)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(remote, local)
		closeWrite(remote)
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		_ = remote.Close()
		_ = local.Close()
		<-done
	}
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}
