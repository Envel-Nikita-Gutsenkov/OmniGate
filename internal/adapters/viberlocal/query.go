package viberlocal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// row is a single SQLite result row with all values normalized to strings.
type row map[string]string

func (r row) str(k string) string {
	if r == nil {
		return ""
	}
	return r[k]
}

// queryRunner is swappable in tests so no live Viber database or helper binary
// is required.
var queryRunner = defaultRunQuery

func runQuery(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
	return queryRunner(ctx, cfg, sql, limit)
}

func defaultRunQuery(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	h := resolveHelpers(cfg)
	if h.ViberQuery == "" {
		return nil, fmt.Errorf("viber_query helper not found")
	}
	mount := effectiveMount(cfg)
	if mount == "" {
		return nil, fmt.Errorf("viber mount not found")
	}
	if cfg.ViberDir == "" || !hasViberDB(cfg.ViberDir) {
		return nil, fmt.Errorf("viber database not found")
	}
	if limit <= 0 {
		limit = 500
	}
	tmp, err := copyViberDB(cfg.ViberDir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dbPath := filepath.Join(tmp, "viber.db")

	qctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(qctx, h.ViberQuery, sql, strconv.Itoa(limit))
	env := os.Environ()
	env = append(env,
		"VIBER_HEXKEY="+cfg.HexKey,
		"VIBER_DB_PATH="+dbPath,
		"LD_LIBRARY_PATH="+joinPathList(filepath.Join(mount, "usr", "lib"), os.Getenv("LD_LIBRARY_PATH")),
		"QT_PLUGIN_PATH="+filepath.Join(mount, "usr", "plugins"),
		"QT_QPA_PLATFORM=offscreen",
	)
	cmd.Env = env
	out, runErr := cmd.Output()

	var resp struct {
		Rows  []map[string]any `json:"rows"`
		Error string           `json:"error"`
	}
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		if runErr != nil {
			return nil, fmt.Errorf("viber query failed: %v", runErr)
		}
		return nil, fmt.Errorf("viber query returned no output")
	}
	if jerr := json.Unmarshal(trimmed, &resp); jerr != nil {
		if runErr != nil {
			return nil, fmt.Errorf("viber query failed: %v", runErr)
		}
		return nil, fmt.Errorf("viber query returned invalid JSON")
	}
	if resp.Error != "" {
		return nil, fmt.Errorf("viber database: %s", resp.Error)
	}
	if runErr != nil {
		return nil, fmt.Errorf("viber query failed: %v", runErr)
	}
	rows := make([]row, 0, len(resp.Rows))
	for _, m := range resp.Rows {
		r := row{}
		for k, v := range m {
			switch x := v.(type) {
			case nil:
				// keep missing so r.str returns ""
			case string:
				r[k] = x
			default:
				r[k] = fmt.Sprint(x)
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func joinPathList(first, rest string) string {
	if rest == "" {
		return first
	}
	return first + string(os.PathListSeparator) + rest
}

// copyViberDB copies viber.db and its WAL/SHM companions into a private temp
// directory so the live database is never opened by the gateway.
func copyViberDB(dir string) (string, error) {
	if !hasViberDB(dir) {
		return "", fmt.Errorf("viber database not found")
	}
	tmp, err := os.MkdirTemp("", "omnigate-viber-*")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o700); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	for _, name := range []string{"viber.db", "viber.db-wal", "viber.db-shm"} {
		src := filepath.Join(dir, name)
		fi, err := os.Stat(src)
		if err != nil || fi.IsDir() {
			continue
		}
		if err := copyFile(src, filepath.Join(tmp, name)); err != nil {
			os.RemoveAll(tmp)
			return "", err
		}
	}
	return tmp, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func isNumericID(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func sqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
