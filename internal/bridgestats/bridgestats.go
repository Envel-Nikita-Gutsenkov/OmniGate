// Package bridgestats receives lightweight, non-sensitive statistics from the
// external MCP bridge running on the VPS and stores them in the local data
// directory for the admin API. No request bodies, headers, tokens, client IPs
// or message contents are ever accepted or stored here.
package bridgestats

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxBody is the largest stats payload accepted from the bridge.
const MaxBody = 64 << 10

// Snapshot is the non-secret counter payload posted by the bridge.
type Snapshot struct {
	Service           string `json:"service"`
	Version           string `json:"version,omitempty"`
	UptimeSeconds     int64  `json:"uptime_seconds"`
	TotalRequests     int64  `json:"total_requests"`
	Status2xx         int64  `json:"status_2xx"`
	Status3xx         int64  `json:"status_3xx"`
	Status4xx         int64  `json:"status_4xx"`
	Status5xx         int64  `json:"status_5xx"`
	BytesIn           int64  `json:"bytes_in"`
	BytesOut          int64  `json:"bytes_out"`
	ActiveConnections int64  `json:"active_connections"`
	Rejected          int64  `json:"rejected"`
	UpstreamErrors    int64  `json:"upstream_errors"`
	ReportedAt        int64  `json:"reported_at,omitempty"`
	ReceivedAt        int64  `json:"received_at"`
}

// Receiver accepts POST /stats with a shared bearer token and atomically
// persists the validated snapshot to a file.
type Receiver struct {
	path  string
	token string
	now   func() time.Time
}

// NewReceiver creates a stats receiver that writes to path. token must be a
// high-entropy shared secret.
func NewReceiver(path, token string) *Receiver {
	return &Receiver{path: path, token: strings.TrimSpace(token), now: time.Now}
}

// SetClock overrides the clock; used by tests.
func (rc *Receiver) SetClock(fn func() time.Time) {
	if fn != nil {
		rc.now = fn
	}
}

// Handler serves the stats ingestion endpoint.
func (rc *Receiver) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /stats", rc.handleStats)
	return mux
}

func (rc *Receiver) handleStats(w http.ResponseWriter, r *http.Request) {
	if rc.token == "" || !bearerMatches(r.Header.Get("Authorization"), rc.token) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body := http.MaxBytesReader(w, r.Body, MaxBody)
	defer body.Close()
	dec := json.NewDecoder(body)
	var snap Snapshot
	if err := dec.Decode(&snap); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	// Reject trailing garbage after the JSON object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	snap.Service = strings.TrimSpace(snap.Service)
	if len(snap.Service) > 64 || len(snap.Version) > 64 {
		http.Error(w, "invalid fields", http.StatusBadRequest)
		return
	}
	snap.ReceivedAt = rc.now().Unix()
	raw, err := json.Marshal(snap)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := WriteAtomic(rc.path, raw); err != nil {
		http.Error(w, "could not store stats", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func bearerMatches(header, token string) bool {
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return false
	}
	got := strings.TrimSpace(header[len(prefix):])
	if len(got) == 0 || len(got) != len(token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

// WriteAtomic writes data to path via a temporary file and rename, with mode
// 0600 so only the gateway user can read it.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create stats dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".bridge_stats-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// Read loads and validates the stored snapshot from path.
func Read(path string) (*Snapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("decode bridge stats: %w", err)
	}
	return &snap, nil
}
