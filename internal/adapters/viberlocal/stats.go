package viberlocal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Stats is a read-only summary of the local Viber account for the admin
// dashboard. It never contains the hexkey or absolute message payload paths.
type Stats struct {
	Configured     bool          `json:"configured"`
	Chats          int           `json:"chats"`
	Contacts       int           `json:"contacts"`
	Incoming       int           `json:"incoming"`
	Outgoing       int           `json:"outgoing"`
	Photos         int           `json:"photos"`
	Last24h        int           `json:"last_24h"`
	LastMessage    *LastMessage  `json:"last_message,omitempty"`
	ViberRunning   bool          `json:"viber_running"`
	ViberPID       int           `json:"viber_pid,omitempty"`
	Display        string        `json:"display,omitempty"`
	WindowID       string        `json:"window_id,omitempty"`
	DBSizeBytes    int64         `json:"db_size_bytes"`
	Mount          string        `json:"mount,omitempty"`
	Helpers        HelpersStatus `json:"helpers"`
	KeyFingerprint string        `json:"key_fingerprint,omitempty"`
	Error          string        `json:"error,omitempty"`
}

// LastMessage is a compact preview of the newest local message.
type LastMessage struct {
	ID            string `json:"id"`
	ChatID        string `json:"chat_id"`
	Date          int64  `json:"date"`
	Text          string `json:"text"`
	IsOutgoing    bool   `json:"is_outgoing"`
	HasAttachment bool   `json:"has_attachment"`
}

// CollectStats gathers dashboard statistics from a copied database. Errors are
// reported in the Error field so the dashboard can still show local metadata.
func CollectStats(ctx context.Context, raw map[string]string) Stats {
	cfg := ParseConfig(raw)
	st := Stats{
		Display:        cfg.Display,
		WindowID:       cfg.WindowID,
		Mount:          effectiveMount(cfg),
		Helpers:        resolveHelpers(cfg).status(cfg),
		KeyFingerprint: cfg.KeyFingerprint(),
	}
	st.ViberRunning, st.ViberPID = discoverViberProcess()
	if st.WindowID == "" {
		_, st.WindowID = discoverWindows(ctx, cfg.Display)
	}
	if cfg.ViberDir != "" {
		for _, name := range []string{"viber.db", "viber.db-wal", "viber.db-shm"} {
			if fi, err := os.Stat(filepath.Join(cfg.ViberDir, name)); err == nil && !fi.IsDir() {
				st.DBSizeBytes += fi.Size()
			}
		}
	}
	if err := cfg.Validate(); err != nil {
		st.Error = err.Error()
		return st
	}
	st.Configured = true
	now := time.Now().UnixMilli()
	countSQL := fmt.Sprintf(`SELECT
		(SELECT COUNT(*) FROM ChatInfo) AS Chats,
		(SELECT COUNT(*) FROM Contact) AS Contacts,
		(SELECT COUNT(*) FROM Events WHERE Direction = 0) AS Incoming,
		(SELECT COUNT(*) FROM Events WHERE Direction = 1) AS Outgoing,
		(SELECT COUNT(*) FROM Events WHERE MessageType = 2) AS Photos,
		(SELECT COUNT(*) FROM Events WHERE TimeStamp >= %d) AS Last24h`, now-24*3600*1000)
	rows, err := runQuery(ctx, cfg, countSQL, 1)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	if len(rows) > 0 {
		r := rows[0]
		st.Chats = int(atoi64(r.str("Chats")))
		st.Contacts = int(atoi64(r.str("Contacts")))
		st.Incoming = int(atoi64(r.str("Incoming")))
		st.Outgoing = int(atoi64(r.str("Outgoing")))
		st.Photos = int(atoi64(r.str("Photos")))
		st.Last24h = int(atoi64(r.str("Last24h")))
	}
	lastSQL := "SELECT EventID, ChatID, Direction, MessageType, Body, TimeStamp, COALESCE(PayloadPath,'') AS PayloadPath FROM Events ORDER BY TimeStamp DESC, EventID DESC LIMIT 1"
	if lrows, err := runQuery(ctx, cfg, lastSQL, 1); err == nil && len(lrows) > 0 {
		r := lrows[0]
		text := cleanBidi(r.str("Body"))
		if runes := []rune(text); len(runes) > 80 {
			text = string(runes[:80]) + "…"
		}
		st.LastMessage = &LastMessage{
			ID:            r.str("EventID"),
			ChatID:        r.str("ChatID"),
			Date:          atoi64(r.str("TimeStamp")) / 1000,
			Text:          text,
			IsOutgoing:    r.str("Direction") == "1",
			HasAttachment: r.str("MessageType") == "2" || strings.TrimSpace(r.str("PayloadPath")) != "",
		}
	}
	return st
}
