// Package diaglog keeps a small, rotating diagnostics log for the gateway.
//
// Repeating warnings/errors are aggregated in memory: identical messages are
// written once per window (or after a burst becomes idle) with a count, so
// loop failures and per-second errors do not flood the disk. Files are rotated
// by size and secret-looking attributes/values are redacted.
package diaglog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultMaxBytes   = 256 << 10
	defaultMaxFiles   = 3
	defaultWindow     = 10 * time.Minute
	defaultIdleFlush  = 30 * time.Second
	defaultMaxPending = 512
	maxAttrValueRunes = 500
	maxMessageRunes   = 300
	maxAttrs          = 16
)

// Options configures a Recorder. Zero values select safe defaults.
type Options struct {
	Path       string
	MaxBytes   int64
	MaxFiles   int
	Window     time.Duration
	IdleFlush  time.Duration
	MaxPending int
	Now        func() time.Time
}

type entry struct {
	key        string
	level      string
	msg        string
	first      time.Time
	last       time.Time
	count      int
	attrs      map[string]any
	firstAttrs map[string]any
}

// Recorder aggregates repeat records and appends them to a rotating file.
type Recorder struct {
	opts Options

	mu      sync.Mutex
	entries map[string]*entry
	closed  bool
}

// New validates options and prepares a Recorder. No file is opened until the
// first aggregate is flushed.
func New(opts Options) (*Recorder, error) {
	opts.Path = strings.TrimSpace(opts.Path)
	if opts.Path == "" {
		return nil, errors.New("diaglog path is required")
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultMaxBytes
	}
	if opts.MaxBytes < 512 {
		return nil, errors.New("diaglog max_bytes must be at least 512")
	}
	if opts.MaxFiles == 0 {
		opts.MaxFiles = defaultMaxFiles
	}
	if opts.MaxFiles < 0 || opts.MaxFiles > 20 {
		return nil, errors.New("diaglog max_files must be between 0 and 20")
	}
	if opts.Window <= 0 {
		opts.Window = defaultWindow
	}
	if opts.IdleFlush <= 0 {
		opts.IdleFlush = defaultIdleFlush
	}
	if opts.MaxPending <= 0 {
		opts.MaxPending = defaultMaxPending
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Recorder{opts: opts, entries: make(map[string]*entry)}, nil
}

// Path returns the active diagnostics log path.
func (r *Recorder) Path() string { return r.opts.Path }

// Start runs periodic flushes until ctx is canceled. Calling Close also
// flushes everything that remains.
func (r *Recorder) Start(ctx context.Context) {
	interval := r.opts.IdleFlush / 2
	if r.opts.Window/2 < interval {
		interval = r.opts.Window / 2
	}
	if interval > 15*time.Second {
		interval = 15 * time.Second
	}
	if interval < time.Second {
		interval = time.Second
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = r.FlushDue()
			}
		}
	}()
}

// Record adds one message. Identical messages are counted together within the
// aggregation window instead of being written one by one.
func (r *Recorder) Record(level slog.Level, msg string, attrs map[string]any) {
	now := r.opts.Now()
	lvl := levelLabel(level)
	msg = truncateRunes(sanitizeString(msg), maxMessageRunes)
	if msg == "" {
		msg = "(empty message)"
	}
	clean := sanitizeAttrs(attrs)
	key := lvl + "\x00" + msg

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if existing, ok := r.entries[key]; ok {
		if now.Sub(existing.first) >= r.opts.Window {
			_ = r.flushLocked([]*entry{existing})
			delete(r.entries, key)
		} else {
			existing.count++
			existing.last = now
			existing.attrs = clean
			return
		}
	}
	if len(r.entries) >= r.opts.MaxPending {
		all := make([]*entry, 0, len(r.entries))
		for _, e := range r.entries {
			all = append(all, e)
		}
		_ = r.flushLocked(all)
		r.entries = make(map[string]*entry)
	}
	r.entries[key] = &entry{
		key: key, level: lvl, msg: msg, first: now, last: now,
		count: 1, attrs: clean, firstAttrs: cloneAttrs(clean),
	}
}

// FlushDue writes entries whose window ended or whose burst has become idle.
// It returns the first write error, if any.
func (r *Recorder) FlushDue() error {
	now := r.opts.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	var due []*entry
	for key, e := range r.entries {
		if now.Sub(e.first) >= r.opts.Window || now.Sub(e.last) >= r.opts.IdleFlush {
			due = append(due, e)
			delete(r.entries, key)
		}
	}
	return r.flushLocked(due)
}

// Close flushes all pending entries and stops accepting new ones.
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	all := make([]*entry, 0, len(r.entries))
	for _, e := range r.entries {
		all = append(all, e)
	}
	r.entries = nil
	return r.flushLocked(all)
}

func (r *Recorder) flushLocked(entries []*entry) error {
	if len(entries) == 0 {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].first.Equal(entries[j].first) {
			return entries[i].key < entries[j].key
		}
		return entries[i].first.Before(entries[j].first)
	})
	var raw []byte
	for _, e := range entries {
		raw = append(raw, r.formatEntry(e)...)
	}
	return r.writeBatches(raw)
}

func (r *Recorder) formatEntry(e *entry) []byte {
	out := struct {
		TS         string         `json:"ts"`
		Level      string         `json:"level"`
		Msg        string         `json:"msg"`
		Count      int            `json:"count"`
		Since      string         `json:"since,omitempty"`
		Attrs      map[string]any `json:"attrs,omitempty"`
		FirstAttrs map[string]any `json:"first_attrs,omitempty"`
	}{
		TS:    e.last.UTC().Format(time.RFC3339),
		Level: e.level,
		Msg:   e.msg,
		Count: e.count,
		Attrs: e.attrs,
	}
	if e.count > 1 {
		out.Since = e.first.UTC().Format(time.RFC3339)
		out.FirstAttrs = e.firstAttrs
		if attrsEqual(e.firstAttrs, e.attrs) {
			out.FirstAttrs = nil
		}
	}
	b, _ := json.Marshal(out)
	return append(b, '\n')
}

func (r *Recorder) writeBatches(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	if dir := filepath.Dir(r.opts.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	limit := int(r.opts.MaxBytes)
	if limit <= 0 {
		limit = defaultMaxBytes
	}
	for len(raw) > 0 {
		cut := len(raw)
		if cut > limit {
			cut = limit
			if idx := lastNewline(raw[:limit]); idx > 0 {
				cut = idx + 1
			}
		}
		chunk := raw[:cut]
		raw = raw[cut:]
		if err := r.appendChunk(chunk); err != nil {
			return err
		}
	}
	return nil
}

func lastNewline(b []byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == '\n' {
			return i
		}
	}
	return -1
}

func (r *Recorder) appendChunk(chunk []byte) error {
	if len(chunk) == 0 {
		return nil
	}
	info, err := os.Stat(r.opts.Path)
	if err == nil && info.Size() > 0 && info.Size()+int64(len(chunk)) > r.opts.MaxBytes {
		if err := r.rotate(); err != nil {
			return err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(r.opts.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(chunk); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (r *Recorder) rotate() error {
	if r.opts.MaxFiles <= 0 {
		if err := os.Remove(r.opts.Path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	oldest := fmt.Sprintf("%s.%d", r.opts.Path, r.opts.MaxFiles)
	if err := os.Remove(oldest); err != nil && !os.IsNotExist(err) {
		return err
	}
	for i := r.opts.MaxFiles - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", r.opts.Path, i)
		dst := fmt.Sprintf("%s.%d", r.opts.Path, i+1)
		if err := os.Rename(src, dst); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := os.Rename(r.opts.Path, r.opts.Path+".1"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func levelLabel(level slog.Level) string {
	switch {
	case level >= slog.LevelError:
		return "ERROR"
	case level >= slog.LevelWarn:
		return "WARN"
	default:
		return strings.ToUpper(level.String())
	}
}

func sanitizeAttrs(attrs map[string]any) map[string]any {
	if len(attrs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]any, len(attrs))
	for _, rawKey := range keys {
		key := cleanKey(rawKey)
		if key == "" {
			continue
		}
		if len(out) >= maxAttrs {
			break
		}
		if sensitiveKey(key) {
			out[key] = "[redacted]"
			continue
		}
		v := sanitizeValue(attrs[rawKey])
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		out[key] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case slog.Value:
		return sanitizeValue(x.Resolve())
	case string:
		return truncateRunes(sanitizeString(x), maxAttrValueRunes)
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return x
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	default:
		return truncateRunes(sanitizeString(fmt.Sprint(x)), maxAttrValueRunes)
	}
}

func cleanKey(k string) string {
	k = strings.TrimSpace(k)
	if k == "" {
		return ""
	}
	if utf8.RuneCountInString(k) > 64 {
		k = truncateRunes(k, 64)
	}
	k = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, k)
	return k
}

func sensitiveKey(k string) bool {
	lower := strings.ToLower(k)
	for _, needle := range []string{
		"token", "secret", "password", "passwd", "authorization",
		"cookie", "dsn", "api_key", "apikey", "private_key", "credential",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

var (
	secretBareRe = regexp.MustCompile(`(?i)\b(?:sntryu_[A-Za-z0-9]+|vk1\.[A-Za-z0-9._-]+|gh[pousr]_[A-Za-z0-9]{16,}|sk-[A-Za-z0-9_-]{16,})\b`)
	bearerRe     = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`)
	querySecret  = regexp.MustCompile(`(?i)([?&](?:token|access_token|api_key|key|secret|password)=)[^&\s]+`)
	kvSecret     = regexp.MustCompile(`(?i)((?:token|secret|password|api_key|authorization)\s*[=:]\s*)["']?[^\s"',;]+`)
)

func sanitizeString(s string) string {
	s = strings.TrimSpace(s)
	s = secretBareRe.ReplaceAllString(s, "[redacted]")
	s = bearerRe.ReplaceAllString(s, "${1}[redacted]")
	s = querySecret.ReplaceAllString(s, "${1}[redacted]")
	s = kvSecret.ReplaceAllString(s, "${1}[redacted]")
	return s
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	if max == 1 {
		return string(r[:1])
	}
	return string(r[:max-1]) + "…"
}

func cloneAttrs(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func attrsEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Handler forwards records to the base slog handler and mirrors warnings and
// errors into the diagnostics Recorder.
type Handler struct {
	base     slog.Handler
	rec      *Recorder
	minLevel slog.Level
	attrs    []slog.Attr
	groups   []string
}

// NewHandler wraps base so records at or above minLevel are recorded.
func NewHandler(base slog.Handler, rec *Recorder, minLevel slog.Level) slog.Handler {
	if rec == nil {
		return base
	}
	return &Handler{base: base, rec: rec, minLevel: minLevel}
}

func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.base.Handle(ctx, r)
	if r.Level >= h.minLevel {
		attrs := make(map[string]any)
		for _, a := range h.attrs {
			collectAttr(attrs, a, h.groups)
		}
		r.Attrs(func(a slog.Attr) bool {
			collectAttr(attrs, a, h.groups)
			return true
		})
		h.rec.Record(r.Level, r.Message, attrs)
	}
	return err
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cp := *h
	cp.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	cp.base = h.base.WithAttrs(attrs)
	return &cp
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	cp := *h
	cp.groups = append(append([]string(nil), h.groups...), name)
	cp.base = h.base.WithGroup(name)
	return &cp
}

func collectAttr(dst map[string]any, a slog.Attr, groups []string) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		for _, child := range a.Value.Group() {
			collectAttr(dst, child, append(append([]string(nil), groups...), a.Key))
		}
		return
	}
	key := a.Key
	if len(groups) > 0 {
		key = strings.Join(groups, ".") + "." + key
	}
	dst[key] = a.Value.Any()
}
