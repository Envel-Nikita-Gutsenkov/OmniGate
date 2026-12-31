// Command relay runs the optional opaque VPS relay. It forwards raw TCP
// bytes between public clients and the gateway's outbound tunnel and cannot
// read application traffic when the gateway terminates TLS end-to-end.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"private-gateway/internal/relay"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "relay:", err)
		os.Exit(1)
	}
}

func run() error {
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	publicListen := fs.String("public-listen", ":443", "public TCP passthrough listener (TLS terminates at the gateway)")
	tunnelListen := fs.String("tunnel-listen", ":4443", "TLS listener for the gateway outbound tunnel")
	certFile := fs.String("cert", "relay-data/relay.crt", "relay TLS certificate file (generated if missing)")
	keyFile := fs.String("key", "relay-data/relay.key", "relay TLS key file (generated if missing)")
	pairingToken := fs.String("pairing-token", os.Getenv("GATEWAY_RELAY_PAIRING_TOKEN"), "pairing token shared with the gateway (min 8 chars)")
	fingerprint := fs.String("client-fingerprint", os.Getenv("GATEWAY_RELAY_FINGERPRINT"), "optional SHA-256 fingerprint of the gateway client certificate")
	maxPending := fs.Int("max-pending", 32, "maximum queued tunnel connections")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}
	if *pairingToken == "" {
		return fmt.Errorf("-pairing-token or GATEWAY_RELAY_PAIRING_TOKEN is required")
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))

	srv, err := relay.NewServer(relay.ServerConfig{
		PublicListen: *publicListen, TunnelListen: *tunnelListen,
		CertFile: *certFile, KeyFile: *keyFile,
		PairingToken: *pairingToken, Fingerprint: *fingerprint,
		MaxPending: *maxPending,
	})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := srv.Start(ctx); err != nil {
		return err
	}
	fp, err := relay.CertFingerprintFromFile(*certFile)
	if err == nil {
		slog.Info("relay listening", "public", srv.PublicAddr(), "tunnel", srv.TunnelAddr(), "cert_fingerprint", fp,
			"client_cert_required", *fingerprint != "")
	}
	<-ctx.Done()
	srv.Close()
	srv.Wait()
	return nil
}
