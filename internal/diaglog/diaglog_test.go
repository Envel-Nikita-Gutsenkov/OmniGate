package diaglog

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type line struct {
	TS         string         `json:"ts"`
	Level      string         `json:"level"`
	Msg        string         `json:"msg"`
	Count      int            `json:"count"`
	Since      string         `json:"since"`
	Attrs      map[string]any `json:"attrs"`
	FirstAttrs map[string]any `json:"first_attrs"`
}

func readLines(t *testing.T, path string) []line {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out []line
	for _, raw := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var l line
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			t.Fatalf("invalid json line %q: %v", raw, err)
		}
		out = append(out, l)
	}
	return out
}

func TestRecorderAggregatesBurstWithCount(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_800_000_000, 0)
	rec, err := New(Options{
		Path: filepath.Join(dir, "diag.log"), Window: 10 * time.Minute, IdleFlush: 30 * time.Second,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		attrs := map[string]any{"account": "vk", "error": "first"}
		if i > 0 {
			attrs["error"] = "later"
		}
		rec.Record(slog.LevelWarn, "ai generation failed", attrs)
		now = now.Add(2 * time.Second)
	}
	if err := rec.FlushDue(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rec.Path()); !os.IsNotExist(err) {
		t.Fatalf("active burst must not be flushed before idle/window, stat err=%v", err)
	}
	now = now.Add(31 * time.Second)
	if err := rec.FlushDue(); err != nil {
		t.Fatal(err)
	}
	lines := readLines(t, rec.Path())
	if len(lines) != 1 {
		t.Fatalf("want 1 aggregated line, got %d", len(lines))
	}
	l := lines[0]
	if l.Count != 5 || l.Msg != "ai generation failed" || l.Level != "WARN" {
		t.Fatalf("unexpected aggregate: %+v", l)
	}
	if l.Since == "" {
		t.Fatal("aggregate must include since timestamp")
	}
	if l.FirstAttrs["error"] != "first" || l.Attrs["error"] != "later" {
		t.Fatalf("first/last attrs lost: first=%v last=%v", l.FirstAttrs, l.Attrs)
	}
}

func TestRecorderWindowStartsNewAggregate(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_800_000_000, 0)
	rec, err := New(Options{
		Path: filepath.Join(dir, "diag.log"), Window: 10 * time.Minute, IdleFlush: 30 * time.Second,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		rec.Record(slog.LevelError, "same failure", nil)
		now = now.Add(time.Second)
	}
	now = now.Add(10 * time.Minute)
	if err := rec.FlushDue(); err != nil {
		t.Fatal(err)
	}
	rec.Record(slog.LevelError, "same failure", nil)
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	lines := readLines(t, rec.Path())
	if len(lines) != 2 {
		t.Fatalf("want 2 window lines, got %d", len(lines))
	}
	if lines[0].Count != 3 || lines[1].Count != 1 {
		t.Fatalf("counts = %d,%d", lines[0].Count, lines[1].Count)
	}
}

func TestRecorderRotationBoundsDisk(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_800_000_000, 0)
	const maxBytes = 640
	rec, err := New(Options{
		Path: filepath.Join(dir, "diag.log"), MaxBytes: maxBytes, MaxFiles: 2,
		Window: time.Second, IdleFlush: time.Second,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		rec.Record(slog.LevelWarn, "worker iteration failed", map[string]any{"detail": strings.Repeat("x", 90)})
		now = now.Add(2 * time.Second)
		if err := rec.FlushDue(); err != nil {
			t.Fatal(err)
		}
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("want current + 2 backups, got %d files", len(entries))
	}
	for _, ent := range entries {
		info, err := ent.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > maxBytes {
			t.Fatalf("%s size %d exceeds max %d", ent.Name(), info.Size(), maxBytes)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "diag.log.3")); !os.IsNotExist(err) {
		t.Fatalf("oldest backup must be removed, stat err=%v", err)
	}
}

func TestRecorderRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	rec, err := New(Options{Path: filepath.Join(dir, "diag.log")})
	if err != nil {
		t.Fatal(err)
	}
	rec.Record(slog.LevelError, "request failed for vk1.a.secretSuffix", map[string]any{
		"auth_token": "super-secret",
		"dsn":        "https://key@host/1",
		"error":      "sntryu_abc123 Bearer tokenvalue token=queryvalue",
		"password":   "hunter2",
		"account":    "vk-1",
	})
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{"secretSuffix", "super-secret", "sntryu_abc123", "tokenvalue", "queryvalue", "hunter2", "key@host"} {
		if strings.Contains(text, secret) {
			t.Fatalf("diagnostics log leaked %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "[redacted]") {
		t.Fatalf("expected redaction markers: %s", text)
	}
	if !strings.Contains(text, `"account":"vk-1"`) {
		t.Fatalf("non-secret attrs must remain: %s", text)
	}
}

func TestHandlerMirrorsWarningsAndErrorsOnly(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_800_000_000, 0)
	rec, err := New(Options{Path: filepath.Join(dir, "diag.log"), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	var baseBuf bytes.Buffer
	base := slog.NewJSONHandler(&baseBuf, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(NewHandler(base, rec, slog.LevelWarn))

	logger.Info("info stays out of diagnostics", "token", "secret-token")
	logger.Warn("loop failed", "account", "vk", "token", "secret-token")
	logger.With("component", "ai").Error("job crashed", slog.Group("work", "attempts", 3, "active", true))
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	lines := readLines(t, rec.Path())
	if len(lines) != 2 {
		t.Fatalf("want 2 diagnostics entries, got %d", len(lines))
	}
	byMsg := map[string]line{}
	for _, l := range lines {
		byMsg[l.Msg] = l
	}
	loop, okLoop := byMsg["loop failed"]
	crash, okCrash := byMsg["job crashed"]
	if !okLoop || !okCrash {
		t.Fatalf("unexpected entries: %+v", lines)
	}
	if loop.Attrs["token"] != "[redacted]" || loop.Attrs["account"] != "vk" {
		t.Fatalf("attrs = %#v", loop.Attrs)
	}
	if crash.Attrs["component"] != "ai" || crash.Attrs["work.attempts"] != float64(3) || crash.Attrs["work.active"] != true {
		t.Fatalf("grouped attrs = %#v", crash.Attrs)
	}
	if !strings.Contains(baseBuf.String(), "info stays out of diagnostics") {
		t.Fatal("base handler must still receive info records")
	}
}

func TestStartFlushesOnClose(t *testing.T) {
	dir := t.TempDir()
	rec, err := New(Options{Path: filepath.Join(dir, "diag.log"), IdleFlush: 20 * time.Millisecond, Window: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec.Start(ctx)
	rec.Record(slog.LevelWarn, "started loop warning", nil)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(rec.Path()); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Start did not flush idle entry")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
}
