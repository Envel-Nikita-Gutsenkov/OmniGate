// egressproxy is a tiny HTTP CONNECT proxy that runs on the host network
// namespace and sends outbound connections through a chosen Linux interface
// (SO_BINDTODEVICE). It is used by the optional browser module to bypass a
// WireGuard/default VPN route and leave through the home router's IP instead.
//
// The proxy only accepts CONNECT, only dials public destinations (private,
// loopback, link-local and multicast addresses are always rejected), and picks
// the interface from the X-Egress-Interface request header or the -interface
// fallback flag. It is intended to listen on a Docker bridge address reachable
// by the gateway container and nothing else.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"private-gateway/internal/netguard"
)

var (
	ifaceRe   = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)
	errPolicy = errors.New("blocked by egress proxy policy")
)

type egressProxy struct {
	defaultIface string
}

func main() {
	listen := flag.String("listen", "172.17.0.1:8898", "listen address (docker bridge IP and port)")
	iface := flag.String("interface", "", "fallback egress interface when X-Egress-Interface is absent")
	flag.Parse()

	defaultIface := strings.TrimSpace(*iface)
	if defaultIface != "" && !validIface(defaultIface) {
		log.Fatalf("invalid -interface %q: expected a Linux interface name (max 15 chars)", defaultIface)
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("listen %s: %v", *listen, err)
	}
	srv := &http.Server{
		Handler:           &egressProxy{defaultIface: defaultIface},
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()

	log.Printf("egress proxy listening on %s (fallback interface %q)", ln.Addr(), defaultIface)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
}

func (p *egressProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "only CONNECT is supported", http.StatusMethodNotAllowed)
		return
	}
	target := strings.TrimSpace(r.Host)
	if target == "" && r.URL != nil {
		target = strings.TrimSpace(r.URL.Host)
	}
	host, port, err := splitTarget(target)
	if err != nil || host == "" || !validPort(port) {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		return
	}
	if !validHost(host) {
		http.Error(w, "invalid CONNECT host", http.StatusBadRequest)
		return
	}

	iface := strings.TrimSpace(r.Header.Get("X-Egress-Interface"))
	if iface == "" {
		iface = p.defaultIface
	}
	if iface != "" && !validIface(iface) {
		http.Error(w, "invalid egress interface", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	upstream, err := dialTarget(ctx, iface, host, port)
	cancel()
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errPolicy) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijacking is not supported", http.StatusInternalServerError)
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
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

func dialTarget(ctx context.Context, iface, host, port string) (net.Conn, error) {
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("could not resolve host")
		}
		ips = make([]net.IP, 0, len(addrs))
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if netguard.IPBlocked(ip) {
			return nil, fmt.Errorf("%w: private, loopback and link-local addresses are not allowed", errPolicy)
		}
	}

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

func splitTarget(target string) (string, string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", "", errors.New("empty target")
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), "."), port, nil
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func validIface(name string) bool {
	return ifaceRe.MatchString(name) && name != "." && name != ".."
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// readerConn consumes bytes already buffered by a bufio.Reader before reading
// from the underlying socket.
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
