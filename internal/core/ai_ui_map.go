package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	aiUIMapFileID         = "builtin-launcher-ui-map"
	aiUIMapSeedMeta       = "seed.launcher_ui_map.v4"
	aiUIMapV3SeedMeta     = "seed.launcher_ui_map.v3"
	aiUIMapV2SeedMeta     = "seed.launcher_ui_map.v2"
	aiUIMapLegacySeedMeta = "seed.launcher_ui_map.v1"
	aiUIMapFileTitle      = "ExampleApp interface map"
)

// aiUIMapContent is a small built-in demo memory file. Replace it with your
// own product notes in Admin UI → AI Assistant → Memory files.
const aiUIMapContent = `ExampleApp interface map (demo).

Main screen:
- Top bar: profile menu and notifications.
- Bottom bar: current workspace, primary action button, screenshots, links, data folder and Settings.

Settings:
- Account: sign in, choose account, add account, sign out.
- General: language, theme, fullscreen mode and startup options.
- Performance: memory limits, executable path and automatic selection.
- Updates: release channel, version, check for updates and download.
- Reset: reset all settings, confirmation dialog and restart.

Errors:
- Startup error: ask for a screenshot and the error code.
- Low memory: open Settings → Performance and check memory limits.
- Download failure: ask for a screenshot of the error window.

Rule: use short step-by-step instructions, refer to interface labels instead of internal IDs, and do not ask customers to edit files or folders directly.`

// EnsureAIMemoryFiles seeds idempotent builtin memory files. A deleted builtin
// file is not recreated because a marker is stored in ai_meta. Existing
// databases from earlier seeds are upgraded in place only when the owner never
// edited the builtin file.
func (s *Service) EnsureAIMemoryFiles(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	var marker string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, aiUIMapSeedMeta).Scan(&marker); err == nil && strings.TrimSpace(marker) != "" {
		return
	}
	now := time.Now().Unix()
	var source string
	var created, updated int64
	var content string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT source, created_at, updated_at, content FROM ai_memory_files WHERE id=?`, aiUIMapFileID).
		Scan(&source, &created, &updated, &content)
	switch {
	case err == nil:
		// Upgrade the builtin content only if the owner never edited it.
		if source == "builtin" && updated == created && content != aiUIMapContent {
			_, _ = s.Store.DB.ExecContext(ctx,
				`UPDATE ai_memory_files SET title=?, content=? WHERE id=?`,
				aiUIMapFileTitle, aiUIMapContent, aiUIMapFileID)
		}
	case errors.Is(err, sql.ErrNoRows):
		// Never resurrect a builtin file deleted while an earlier seed was active.
		legacyExists := false
		for _, key := range []string{aiUIMapLegacySeedMeta, aiUIMapV2SeedMeta, aiUIMapV3SeedMeta} {
			var legacy string
			if s.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, key).Scan(&legacy) == nil && strings.TrimSpace(legacy) != "" {
				legacyExists = true
				break
			}
		}
		if !legacyExists {
			_, _ = s.Store.DB.ExecContext(ctx,
				`INSERT OR IGNORE INTO ai_memory_files(id, title, content, scope, account_id, chat_id, group_id, active, source, created_at, updated_at)
				 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
				aiUIMapFileID, aiUIMapFileTitle, aiUIMapContent, "global", "", "", "", 1, "builtin", now, now)
		}
	}
	_, _ = s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		aiUIMapSeedMeta, "1")
}
