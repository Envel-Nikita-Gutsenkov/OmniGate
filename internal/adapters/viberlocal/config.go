// Package viberlocal implements a non-invasive adapter for a personal Viber
// account: it reads a copy of the local Viber desktop database and injects
// outgoing texts and images through the already running Viber window.
package viberlocal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// Messenger is the adapter identifier used by the gateway registry.
	Messenger = "viber-local"

	defaultDisplay     = ":2"
	defaultInputX      = 550
	defaultInputY      = 752
	defaultSendDelayMs = 2500
)

// Config describes one personal Viber account. It is parsed from the encrypted
// account config map; HexKey is never exposed through discovery or stats.
type Config struct {
	HexKey      string
	Phone       string
	ViberDir    string
	Display     string
	Mount       string
	WindowID    string
	InputX      int
	InputY      int
	SendDelayMs int
	ViberQuery  string
	Xclipset    string
	Xsend       string
	Xdotool     string
}

var hexKeyRE = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// ParseConfig converts the decrypted account configuration into a Config with
// sensible defaults. Invalid numeric values are preserved as negative numbers
// so Validate reports them instead of silently falling back.
func ParseConfig(cfg map[string]string) Config {
	c := Config{
		HexKey:      strings.TrimSpace(cfg["hexkey"]),
		Phone:       strings.TrimSpace(firstNonEmpty(cfg["phone"], cfg["phone_number"])),
		ViberDir:    expandHome(strings.TrimSpace(cfg["viber_dir"])),
		Display:     strings.TrimSpace(cfg["display"]),
		Mount:       expandHome(strings.TrimSpace(firstNonEmpty(cfg["viber_mount"], cfg["mount"]))),
		WindowID:    strings.TrimSpace(cfg["window_id"]),
		InputX:      defaultInputX,
		InputY:      defaultInputY,
		SendDelayMs: defaultSendDelayMs,
		ViberQuery:  expandHome(strings.TrimSpace(cfg["viber_query"])),
		Xclipset:    expandHome(strings.TrimSpace(cfg["xclipset"])),
		Xsend:       expandHome(strings.TrimSpace(firstNonEmpty(cfg["xsend2"], cfg["xsend"]))),
		Xdotool:     expandHome(strings.TrimSpace(cfg["xdotool"])),
	}
	if v := strings.TrimSpace(cfg["input_x"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.InputX = n
		} else {
			c.InputX = -1
		}
	}
	if v := strings.TrimSpace(cfg["input_y"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.InputY = n
		} else {
			c.InputY = -1
		}
	}
	if v := strings.TrimSpace(cfg["send_delay_ms"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.SendDelayMs = n
		} else {
			c.SendDelayMs = -1
		}
	}
	if c.Display == "" {
		c.Display = defaultDisplay
	}
	if c.ViberDir == "" {
		c.ViberDir = defaultViberDir(c.Phone)
	}
	if c.Mount == "" {
		c.Mount = findMount()
	}
	return c
}

// Validate checks the minimum required configuration.
func (c Config) Validate() error {
	if c.HexKey == "" {
		return fmt.Errorf("invalid hexkey: required")
	}
	if !hexKeyRE.MatchString(c.HexKey) {
		return fmt.Errorf("invalid hexkey format")
	}
	if c.InputX < 0 || c.InputY < 0 {
		return fmt.Errorf("invalid input coordinates")
	}
	if c.SendDelayMs < 0 {
		return fmt.Errorf("invalid send delay")
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func expandHome(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hasViberDB(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, "viber.db"))
	return err == nil && !fi.IsDir()
}

// defaultViberDir picks ~/.ViberPC/<phone> when it exists, otherwise the most
// recently modified ~/.ViberPC/*/viber.db directory.
func defaultViberDir(phone string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	root := filepath.Join(home, ".ViberPC")
	if d := digitsOnly(phone); d != "" {
		p := filepath.Join(root, d)
		if hasViberDB(p) {
			return p
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(root, "*", "viber.db"))
	type cand struct {
		dir string
		mod int64
	}
	var cands []cand
	for _, db := range dirs {
		fi, err := os.Stat(db)
		if err != nil {
			continue
		}
		cands = append(cands, cand{dir: filepath.Dir(db), mod: fi.ModTime().UnixNano()})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod > cands[j].mod })
	return cands[0].dir
}

func mounts() []string {
	matches, _ := filepath.Glob("/tmp/.mount_viber.*")
	return matches
}

func isMount(dir string) bool {
	if dir == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, "usr", "plugins", "sqldrivers", "libqsqlite.so"))
	return err == nil && !fi.IsDir()
}

// findMount locates the newest Viber AppImage mount containing Qt SQLite.
func findMount() string {
	type cand struct {
		dir string
		mod int64
	}
	var cands []cand
	for _, d := range mounts() {
		if !isMount(d) {
			continue
		}
		var mod int64
		if fi, err := os.Stat(filepath.Join(d, "usr", "plugins", "sqldrivers", "libqsqlite.so")); err == nil {
			mod = fi.ModTime().UnixNano()
		}
		cands = append(cands, cand{dir: d, mod: mod})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod > cands[j].mod })
	return cands[0].dir
}

func effectiveMount(c Config) string {
	if c.Mount != "" && isMount(c.Mount) {
		return c.Mount
	}
	return findMount()
}

func isExecutable(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

// findHelper resolves a helper binary. Explicit config paths win; otherwise
// look next to the gateway binary, then bin/viber-local, bin/ and /tmp.
func findHelper(name, explicit string) string {
	if explicit != "" {
		if isExecutable(explicit) {
			return explicit
		}
		return ""
	}
	dirs := []string{filepath.Join("bin", "viber-local"), "bin", "/tmp"}
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append([]string{filepath.Join(d, "bin", "viber-local"), filepath.Join(d, "bin"), d}, dirs...)
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if isExecutable(p) {
			return p
		}
	}
	return ""
}

type helpers struct {
	ViberQuery string
	Xclipset   string
	Xsend      string
	Xdotool    string
}

func resolveHelpers(c Config) helpers {
	return helpers{
		ViberQuery: findHelper("viber_query", c.ViberQuery),
		Xclipset:   findHelper("xclipset", c.Xclipset),
		Xsend:      findHelper("xsend2", c.Xsend),
		Xdotool:    findHelper("xdotool", c.Xdotool),
	}
}

func (h helpers) status(c Config) HelpersStatus {
	return HelpersStatus{
		ViberQuery: h.ViberQuery != "",
		Xclipset:   h.Xclipset != "",
		Xsend:      h.Xsend != "",
		Xdotool:    h.Xdotool != "",
	}
}

// HelpersStatus reports which local helper binaries are discoverable.
type HelpersStatus struct {
	ViberQuery bool `json:"viber_query"`
	Xclipset   bool `json:"xclipset"`
	Xsend      bool `json:"xsend"`
	Xdotool    bool `json:"xdotool"`
}

// KeyFingerprint returns a short non-reversible identifier for the hexkey so
// operators can confirm a key change without revealing the secret.
func (c Config) KeyFingerprint() string {
	if c.HexKey == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(c.HexKey))
	return hex.EncodeToString(sum[:4])
}
