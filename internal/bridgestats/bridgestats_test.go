package bridgestats

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiverAuthAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bridge_stats.json")
	rc := NewReceiver(path, "s3cr3t-token")
	h := rc.Handler()

	body := `{"service":"mcpbridge","total_requests":3,"status_2xx":2,"status_4xx":1}`
	req := func(auth, payload string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/stats", strings.NewReader(payload))
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := req("", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth status = %d, want 401", w.Code)
	}
	if w := req("Bearer wrong", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong auth status = %d, want 401", w.Code)
	}
	if w := req("Bearer s3cr3t-token", `{not json`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid json status = %d, want 400", w.Code)
	}
	big := `{"service":"` + strings.Repeat("a", MaxBody) + `"}`
	if w := req("Bearer s3cr3t-token", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", w.Code)
	}
	if w := req("Bearer s3cr3t-token", body); w.Code != http.StatusNoContent {
		t.Fatalf("valid status = %d body=%s", w.Code, w.Body.String())
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("stats file mode = %o, want 600", info.Mode().Perm())
	}
	snap, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if snap.Service != "mcpbridge" || snap.TotalRequests != 3 || snap.Status2xx != 2 || snap.Status4xx != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if snap.ReceivedAt == 0 {
		t.Fatal("received_at was not set")
	}
	raw, _ := os.ReadFile(path)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
}

func TestReceiverRejectsEmptyToken(t *testing.T) {
	rc := NewReceiver(filepath.Join(t.TempDir(), "s.json"), "")
	r := httptest.NewRequest(http.MethodPost, "/stats", strings.NewReader(`{}`))
	r.Header.Set("Authorization", "Bearer ")
	w := httptest.NewRecorder()
	rc.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestReceiverRejectsTrailingGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	rc := NewReceiver(path, "tok")
	r := httptest.NewRequest(http.MethodPost, "/stats", strings.NewReader(`{"service":"a"}{"service":"b"}`))
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	rc.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file should not have been written: %v", err)
	}
}
