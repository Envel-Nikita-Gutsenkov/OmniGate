package viberlocal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Discovery is the non-secret result of probing the local machine for a
// personal Viber installation. It never contains the database hexkey.
type Discovery struct {
	ViberDirs    []ViberDirInfo `json:"viber_dirs"`
	SelectedDir  string         `json:"selected_dir,omitempty"`
	Phone        string         `json:"phone,omitempty"`
	Mount        string         `json:"mount,omitempty"`
	ViberRunning bool           `json:"viber_running"`
	ViberPID     int            `json:"viber_pid,omitempty"`
	Display      string         `json:"display"`
	WindowID     string         `json:"window_id,omitempty"`
	Windows      []WindowInfo   `json:"windows,omitempty"`
	Helpers      HelpersStatus  `json:"helpers"`
	KeyRequired  bool           `json:"key_required"`
}

// ViberDirInfo describes one ~/.ViberPC/<phone> database directory.
type ViberDirInfo struct {
	Dir         string `json:"dir"`
	Phone       string `json:"phone,omitempty"`
	DBSizeBytes int64  `json:"db_size_bytes"`
	ModifiedAt  int64  `json:"modified_at"`
}

// WindowInfo is an X11 window that looks like a Viber window.
type WindowInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Discover scans the machine for Viber databases, process, mount, X11 window
// and helper binaries. Only safe metadata is returned.
func Discover(ctx context.Context) Discovery {
	d := Discovery{
		Display:     defaultDisplay,
		KeyRequired: true,
		Mount:       findMount(),
		Helpers:     resolveHelpers(Config{}).status(Config{}),
	}
	d.ViberDirs, d.SelectedDir = discoverViberDirs()
	if d.SelectedDir != "" {
		d.Phone = filepath.Base(d.SelectedDir)
	}
	d.ViberRunning, d.ViberPID = discoverViberProcess()
	d.Windows, d.WindowID = discoverWindows(ctx, d.Display)
	return d
}

func discoverViberDirs() ([]ViberDirInfo, string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".ViberPC", "*", "viber.db"))
	var out []ViberDirInfo
	for _, db := range matches {
		fi, err := os.Stat(db)
		if err != nil || fi.IsDir() {
			continue
		}
		dir := filepath.Dir(db)
		var size int64
		for _, name := range []string{"viber.db", "viber.db-wal", "viber.db-shm"} {
			if sfi, err := os.Stat(filepath.Join(dir, name)); err == nil && !sfi.IsDir() {
				size += sfi.Size()
			}
		}
		out = append(out, ViberDirInfo{
			Dir:         dir,
			Phone:       filepath.Base(dir),
			DBSizeBytes: size,
			ModifiedAt:  fi.ModTime().Unix(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModifiedAt > out[j].ModifiedAt })
	selected := ""
	if len(out) > 0 {
		selected = out[0].Dir
	}
	return out, selected
}

// discoverViberProcess finds the running Viber desktop process without ever
// signalling it. Only the main binary is considered, not QtWebEngine helpers.
func discoverViberProcess() (bool, int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, 0
	}
	bestPID := 0
	found := false
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		parts := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(parts) == 0 {
			continue
		}
		base := filepath.Base(parts[0])
		if base != "Viber" || strings.Contains(parts[0], "QtWebEngine") {
			continue
		}
		found = true
		if bestPID == 0 || pid < bestPID {
			bestPID = pid
		}
	}
	return found, bestPID
}

// discoverWindows lists X11 windows on display using xdotool when available.
func discoverWindows(ctx context.Context, display string) ([]WindowInfo, string) {
	xdotool := findHelper("xdotool", "")
	if xdotool == "" {
		if p, err := exec.LookPath("xdotool"); err == nil {
			xdotool = p
		}
	}
	if xdotool == "" {
		return nil, ""
	}
	wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(wctx, xdotool, "search", "--name", "Viber")
	cmd.Env = withDisplay(os.Environ(), display)
	out, err := cmd.Output()
	if err != nil {
		return nil, ""
	}
	var wins []WindowInfo
	for _, id := range strings.Fields(string(out)) {
		nameCmd := exec.CommandContext(wctx, xdotool, "getwindowname", id)
		nameCmd.Env = withDisplay(os.Environ(), display)
		nb, err := nameCmd.Output()
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(nb))
		if name == "" {
			continue
		}
		wins = append(wins, WindowInfo{ID: id, Name: name})
	}
	selected := ""
	for _, w := range wins {
		if strings.Contains(w.Name, "Rakuten Viber") {
			selected = w.ID
			break
		}
	}
	if selected == "" {
		for _, w := range wins {
			if strings.Contains(w.Name, "Viber") && !strings.Contains(w.Name, "Selection Owner") {
				selected = w.ID
				break
			}
		}
	}
	return wins, selected
}

func withDisplay(env []string, display string) []string {
	if display == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "DISPLAY=") {
			out = append(out, kv)
		}
	}
	return append(out, "DISPLAY="+display)
}
