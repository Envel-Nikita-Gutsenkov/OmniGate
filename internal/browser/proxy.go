package browser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/modules"
	"private-gateway/internal/netguard"
)

var errProxyPolicy = errors.New("blocked by browser policy")

// localProxy is an internal HTTP proxy used by all browser traffic. It applies
// the configured host policy to every navigation/subresource request and
// selects the configured egress route (default server route or VPN bypass).
type localProxy struct {
	ln  net.Listener
	url string
	key string
	srv *http.Server

	mu  sync.RWMutex
	cfg modules.BrowserConfig

	connsMu sync.Mutex
	conns   map[net.Conn]struct{}
	closed  bool
	once    sync.Once
}

func startLocalProxy(bindHost, key string, cfg modules.BrowserConfig) (*localProxy, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, "0"))
	if err != nil {
		return nil, err
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	p := &localProxy{
		ln:    ln,
		url:   "http://" + net.JoinHostPort(bindHost, port),
		key:   key,
		conns: map[net.Conn]struct{}{},
	}
	p.setConfig(cfg)
	p.srv = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

func (p *localProxy) setConfig(cfg modules.BrowserConfig) {
	cfg.Hosts = append([]string(nil), cfg.Hosts...)
	cfg.AllowedHosts = append([]string(nil), cfg.AllowedHosts...)
	p.mu.Lock()
	p.cfg = cfg
	p.mu.Unlock()
}

func (p *localProxy) config() modules.BrowserConfig {
	p.mu.RLock()
	cfg := p.cfg
	p.mu.RUnlock()
	return cfg
}

func (p *localProxy) track(conn net.Conn) bool {
	p.connsMu.Lock()
	defer p.connsMu.Unlock()
	if p.closed {
		_ = conn.Close()
		return false
	}
	p.conns[conn] = struct{}{}
	return true
}

func (p *localProxy) untrack(conn net.Conn) {
	p.connsMu.Lock()
	delete(p.conns, conn)
	p.connsMu.Unlock()
}

func (p *localProxy) close() {
	p.once.Do(func() {
		_ = p.srv.Close()
		_ = p.ln.Close()
		p.connsMu.Lock()
		p.closed = true
		conns := make([]net.Conn, 0, len(p.conns))
		for c := range p.conns {
			conns = append(conns, c)
		}
		p.connsMu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
}

// ServeHTTP implements both CONNECT tunnels (HTTPS) and absolute-form HTTP
// forwarding for proxy clients.
func (p *localProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cfg := p.config()
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r, cfg)
		return
	}
	p.handleHTTP(w, r, cfg)
}

func (p *localProxy) handleConnect(w http.ResponseWriter, r *http.Request, cfg modules.BrowserConfig) {
	target := strings.TrimSpace(r.Host)
	if target == "" && r.URL != nil {
		target = strings.TrimSpace(r.URL.Host)
	}
	host, port, err := splitHostPortDefault(target, "")
	if err != nil || host == "" || !validPort(port) {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	upstream, err := p.dialDestination(ctx, cfg, host, port)
	cancel()
	if err != nil {
		writeProxyError(w, err)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "proxy does not support hijacking", http.StatusInternalServerError)
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	if !p.track(clientConn) {
		_ = upstream.Close()
		return
	}
	defer p.untrack(clientConn)

	if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = clientConn.Close()
		_ = upstream.Close()
		return
	}
	if err := rw.Flush(); err != nil {
		_ = clientConn.Close()
		_ = upstream.Close()
		return
	}
	tunnel(&readerConn{Conn: clientConn, r: rw.Reader}, upstream)
}

func (p *localProxy) handleHTTP(w http.ResponseWriter, r *http.Request, cfg modules.BrowserConfig) {
	if r.URL == nil || !r.URL.IsAbs() || !strings.EqualFold(r.URL.Scheme, "http") {
		http.Error(w, "proxy supports absolute http URLs only", http.StatusBadRequest)
		return
	}
	if r.URL.User != nil {
		http.Error(w, "URLs with embedded credentials are not allowed", http.StatusBadRequest)
		return
	}
	host, port, err := splitHostPortDefault(r.URL.Host, "80")
	if err != nil || host == "" || !validPort(port) {
		http.Error(w, "invalid proxy target", http.StatusBadRequest)
		return
	}
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		MaxIdleConns:      1,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return p.dialDestination(ctx, cfg, host, port)
		},
	}
	defer transport.CloseIdleConnections()

	var body io.Reader
	if r.Body != nil && r.Body != http.NoBody {
		body = r.Body
	}
	out, err := http.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), body)
	if err != nil {
		http.Error(w, "invalid proxy request", http.StatusBadRequest)
		return
	}
	out.ContentLength = r.ContentLength
	out.Host = r.Host
	if out.Host == "" {
		out.Host = r.URL.Host
	}
	copyProxyHeaders(out.Header, r.Header, true)

	resp, err := transport.RoundTrip(out)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	defer resp.Body.Close()
	copyProxyHeaders(w.Header(), resp.Header, false)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *localProxy) dialDestination(ctx context.Context, cfg modules.BrowserConfig, host, port string) (net.Conn, error) {
	host = normalizeHost(host)
	if host == "" {
		return nil, fmt.Errorf("%w: missing host", errProxyPolicy)
	}
	if !hostPolicyAllows(cfg, host) {
		if cfg.ListMode == "blacklist" {
			return nil, fmt.Errorf("%w: host is blocked by the module host list", errProxyPolicy)
		}
		return nil, fmt.Errorf("%w: host is not in the module allowlist", errProxyPolicy)
	}
	ips, err := resolveTargetIPs(ctx, cfg, host)
	if err != nil {
		return nil, err
	}
	if cfg.EgressMode == "direct" && cfg.DirectProxyURL != "" {
		return dialViaDirectProxy(ctx, cfg, host, port)
	}
	iface := ""
	if cfg.EgressMode == "direct" {
		iface = cfg.DirectInterface
	}
	return dialIPs(ctx, iface, ips, port)
}

func resolveTargetIPs(ctx context.Context, cfg modules.BrowserConfig, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if !cfg.AllowPrivateNetwork && netguard.IPBlocked(ip) {
			return nil, fmt.Errorf("%w: private, loopback and link-local addresses are blocked", errProxyPolicy)
		}
		return []net.IP{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, errors.New("could not resolve host")
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if !cfg.AllowPrivateNetwork && netguard.IPBlocked(a.IP) {
			return nil, fmt.Errorf("%w: host resolves to a private, loopback or link-local address", errProxyPolicy)
		}
		ips = append(ips, a.IP)
	}
	return ips, nil
}

func dialIPs(ctx context.Context, iface string, ips []net.IP, port string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   8 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   netguard.BindControl(iface),
	}
	var lastErr error
	for _, ip := range ips {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no destination address")
	}
	if iface != "" {
		return nil, fmt.Errorf("connect via interface %s failed: %w", iface, lastErr)
	}
	return nil, fmt.Errorf("connect failed: %w", lastErr)
}

func dialViaDirectProxy(ctx context.Context, cfg modules.BrowserConfig, host, port string) (net.Conn, error) {
	u, err := url.Parse(cfg.DirectProxyURL)
	if err != nil {
		return nil, fmt.Errorf("invalid direct_proxy_url: %w", err)
	}
	proxyAddr := u.Host
	if u.Port() == "" {
		proxyAddr = net.JoinHostPort(u.Hostname(), "80")
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("direct egress proxy unreachable: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()

	deadline := time.Now().Add(10 * time.Second)
	if d, has := ctx.Deadline(); has && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	target := net.JoinHostPort(host, port)
	var req strings.Builder
	fmt.Fprintf(&req, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: keep-alive\r\n", target, target)
	if cfg.DirectInterface != "" {
		fmt.Fprintf(&req, "X-Egress-Interface: %s\r\n", cfg.DirectInterface)
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		return nil, fmt.Errorf("direct egress proxy write: %w", err)
	}
	br := bufio.NewReaderSize(conn, 16<<10)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("direct egress proxy response: %w", err)
	}
	code, err := parseConnectStatus(statusLine)
	if err != nil {
		return nil, err
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("direct egress proxy response: %w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("direct egress proxy refused CONNECT (HTTP %d)", code)
	}
	_ = conn.SetDeadline(time.Time{})
	ok = true
	if br.Buffered() > 0 {
		return &readerConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func parseConnectStatus(line string) (int, error) {
	parts := strings.Fields(strings.TrimSpace(line))
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "HTTP/") {
		return 0, errors.New("direct egress proxy returned an invalid status line")
	}
	code, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, errors.New("direct egress proxy returned an invalid status code")
	}
	return code, nil
}

func writeProxyError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, errProxyPolicy) {
		status = http.StatusForbidden
	}
	http.Error(w, err.Error(), status)
}

func splitHostPortDefault(hostport, defaultPort string) (string, string, error) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", "", errors.New("empty host")
	}
	if host, port, err := net.SplitHostPort(hostport); err == nil {
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if port == "" {
			port = defaultPort
		}
		return host, port, nil
	}
	// No explicit port: strip IPv6 brackets if present.
	host := strings.TrimPrefix(strings.TrimSuffix(hostport, "]"), "[")
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if defaultPort == "" {
		return "", "", errors.New("missing port")
	}
	return host, defaultPort, nil
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	return host
}

func copyProxyHeaders(dst, src http.Header, request bool) {
	connectionTokens := map[string]bool{}
	for _, v := range src.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			connectionTokens[strings.ToLower(strings.TrimSpace(token))] = true
		}
	}
	for k, vals := range src {
		lk := strings.ToLower(k)
		if lk == "connection" || lk == "proxy-connection" || lk == "keep-alive" ||
			lk == "proxy-authenticate" || lk == "proxy-authorization" || lk == "te" ||
			lk == "trailer" || lk == "transfer-encoding" || lk == "upgrade" ||
			connectionTokens[lk] {
			continue
		}
		if request && lk == "host" {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

// readerConn lets a hijacked or upstream proxy connection consume bytes already
// buffered by a bufio.Reader before reading from the socket.
type readerConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *readerConn) Read(p []byte) (int, error) {
	if c.r != nil {
		return c.r.Read(p)
	}
	return c.Conn.Read(p)
}

func tunnel(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(b, a)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(a, b)
		done <- struct{}{}
	}()
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

// ---- module proxy lifecycle (called with m.mu held) ----

func (m *Module) ensureProxyLocked(cfg modules.BrowserConfig) error {
	bindHost, err := proxyBindHost(cfg)
	if err != nil {
		return err
	}
	key := bindHost + "|" + cfg.ProxyHost + "|"
	if cfg.CDPURL != "" {
		key += "external"
	} else {
		key += "local"
	}
	if m.proxy != nil && m.proxy.key == key {
		m.proxy.setConfig(cfg)
		return nil
	}
	if m.cdp != nil || m.proc != nil {
		m.teardownLocked()
	}
	m.stopProxyLocked()
	p, err := startLocalProxy(bindHost, key, cfg)
	if err != nil {
		return fmt.Errorf("start browser egress proxy: %w", err)
	}
	m.proxy = p
	return nil
}

func (m *Module) stopProxyLocked() {
	if m.proxy != nil {
		m.proxy.close()
		m.proxy = nil
	}
}

func (m *Module) proxyURL() string {
	if m.proxy == nil {
		return ""
	}
	return m.proxy.url
}

func proxyBindHost(cfg modules.BrowserConfig) (string, error) {
	// Local Chromium runs in the same process network namespace, so loopback is
	// always sufficient. External CDP browsers need a reachable non-loopback
	// address (normally the container/bridge IP or an explicitly configured one).
	if cfg.CDPURL == "" {
		return "127.0.0.1", nil
	}
	if cfg.ProxyHost != "" {
		return cfg.ProxyHost, nil
	}
	return autoAdvertiseHost()
}

func autoAdvertiseHost() (string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", errors.New("cannot inspect network interfaces; set proxy_host")
	}
	fallback := ""
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			if !strings.HasPrefix(iface.Name, "wg") {
				return ip4.String(), nil
			}
			if fallback == "" {
				fallback = ip4.String()
			}
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", errors.New("cannot determine a reachable address for external CDP; set proxy_host")
}
