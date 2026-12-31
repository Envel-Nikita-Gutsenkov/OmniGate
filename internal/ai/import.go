package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

// ExportMessage is one normalized message from a Telegram export.
type ExportMessage struct {
	ID            string
	SenderID      string
	SenderName    string
	Date          int64
	Text          string
	ReplyToID     string
	ForwardedFrom string
	Attachments   []adapters.Attachment
	IsOutgoing    bool
}

// ExportChat is one dialog parsed from a Telegram export file.
type ExportChat struct {
	ID        string
	Title     string
	Type      string
	Username  string
	Messages  []ExportMessage
	FirstDate int64
	LastDate  int64
}

// Export is the parsed result of a Telegram Desktop export file.
type Export struct {
	Chats       []ExportChat
	OwnerUserID string
}

// ApplyOwner marks messages from ownerName (matched by sender name or sender id,
// case-insensitively) as outgoing. HTML exports carry no outgoing flag, so the
// owner has to be named explicitly.
func (e *Export) ApplyOwner(ownerName string) {
	owner := strings.TrimSpace(ownerName)
	if e == nil || owner == "" {
		return
	}
	for ci := range e.Chats {
		msgs := e.Chats[ci].Messages
		for mi := range msgs {
			if strings.EqualFold(strings.TrimSpace(msgs[mi].SenderName), owner) ||
				strings.EqualFold(strings.TrimSpace(msgs[mi].SenderID), owner) {
				msgs[mi].IsOutgoing = true
			}
		}
	}
}

type rawExport struct {
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	ID       json.RawMessage   `json:"id"`
	Username string            `json:"username"`
	Messages []json.RawMessage `json:"messages"`
	Chats    *struct {
		List []json.RawMessage `json:"list"`
	} `json:"chats"`
	PersonalInformation *struct {
		UserID json.RawMessage `json:"user_id"`
	} `json:"personal_information"`
}

type rawMessage struct {
	ID               json.RawMessage `json:"id"`
	Type             string          `json:"type"`
	Date             string          `json:"date"`
	DateUnixtime     json.RawMessage `json:"date_unixtime"`
	From             json.RawMessage `json:"from"`
	FromID           string          `json:"from_id"`
	Actor            string          `json:"actor"`
	Text             json.RawMessage `json:"text"`
	ReplyToMessageID json.RawMessage `json:"reply_to_message_id"`
	ForwardedFrom    json.RawMessage `json:"forwarded_from"`
	MediaType        string          `json:"media_type"`
	File             json.RawMessage `json:"file"`
	FileName         string          `json:"file_name"`
	MimeType         string          `json:"mime_type"`
	Photo            string          `json:"photo"`
	FileSize         json.RawMessage `json:"file_size"`
}

// ParseExport parses a Telegram Desktop result.json (single chat or full
// account export) or a lightweight messages.html fallback.
// MergeExports merges src into dst: chats with the same ID (e.g. pages of one
// VK chat export) get their messages concatenated and deduplicated by message
// ID, then sorted chronologically. Other chats are appended.
func MergeExports(dst, src *Export) {
	if dst == nil || src == nil {
		return
	}
	if dst.OwnerUserID == "" {
		dst.OwnerUserID = src.OwnerUserID
	}
	for _, sc := range src.Chats {
		idx := -1
		for i := range dst.Chats {
			if dst.Chats[i].ID != "" && dst.Chats[i].ID == sc.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			dst.Chats = append(dst.Chats, sc)
			continue
		}
		dc := &dst.Chats[idx]
		seen := make(map[string]bool, len(dc.Messages))
		for _, m := range dc.Messages {
			seen[m.ID] = true
		}
		for _, m := range sc.Messages {
			if m.ID != "" && seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			dc.Messages = append(dc.Messages, m)
		}
		sort.SliceStable(dc.Messages, func(i, j int) bool {
			if dc.Messages[i].Date != dc.Messages[j].Date {
				return dc.Messages[i].Date < dc.Messages[j].Date
			}
			return dc.Messages[i].ID < dc.Messages[j].ID
		})
		for _, m := range dc.Messages {
			if m.Date > 0 {
				if dc.FirstDate == 0 || m.Date < dc.FirstDate {
					dc.FirstDate = m.Date
				}
				if m.Date > dc.LastDate {
					dc.LastDate = m.Date
				}
			}
		}
	}
}

func ParseExport(filename string, data []byte) (*Export, error) {
	if len(data) == 0 {
		return nil, errors.New("export file is empty")
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, errors.New("export file is empty")
	}
	if strings.HasPrefix(trimmed, "{") {
		return parseJSONExport(data)
	}
	if IsVKExportHTML(data) {
		return parseVKHTML(data)
	}
	if strings.Contains(strings.ToLower(filename), ".html") || strings.HasPrefix(strings.ToLower(trimmed), "<!doctype html") || strings.HasPrefix(trimmed, "<html") {
		return parseHTMLExport(trimmed)
	}
	return nil, errors.New("unsupported export format: upload result.json (or messages.html) from a Telegram Desktop export")
}

func parseJSONExport(data []byte) (*Export, error) {
	var raw rawExport
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid Telegram JSON export: %v", err)
	}
	out := &Export{}
	if raw.PersonalInformation != nil {
		out.OwnerUserID = rawJSONString(raw.PersonalInformation.UserID)
	}
	if raw.Chats != nil && len(raw.Chats.List) == 0 {
		return nil, errors.New("export contains no chats")
	}
	if raw.Chats != nil && len(raw.Chats.List) > 0 {
		for idx, chatRaw := range raw.Chats.List {
			var chat rawExport
			if err := json.Unmarshal(chatRaw, &chat); err != nil {
				continue
			}
			parsed := buildExportChat(chat, out.OwnerUserID, idx)
			if len(parsed.Messages) > 0 || parsed.Title != "" {
				out.Chats = append(out.Chats, parsed)
			}
		}
		if len(out.Chats) == 0 {
			return nil, errors.New("no chats with messages found in export")
		}
		return out, nil
	}
	parsed := buildExportChat(raw, out.OwnerUserID, 0)
	if parsed.Title == "" && len(parsed.Messages) == 0 {
		return nil, errors.New("no messages found in export")
	}
	out.Chats = append(out.Chats, parsed)
	return out, nil
}

func buildExportChat(raw rawExport, ownerID string, index int) ExportChat {
	ch := ExportChat{
		ID:       rawJSONString(raw.ID),
		Title:    strings.TrimSpace(raw.Name),
		Type:     mapExportChatType(raw.Type),
		Username: strings.TrimPrefix(strings.TrimSpace(raw.Username), "@"),
	}
	if ch.Title == "" {
		ch.Title = "Imported chat"
		if ch.ID == "" {
			ch.Title = fmt.Sprintf("Imported chat %d", index+1)
		}
	}
	if ch.ID == "" {
		sum := sha256.Sum256([]byte(ch.Title + "#" + strconv.Itoa(index)))
		ch.ID = "export-" + hex.EncodeToString(sum[:4])
	}
	owner := strings.TrimSpace(ownerID)
	for _, rawMsg := range raw.Messages {
		var rm rawMessage
		if err := json.Unmarshal(rawMsg, &rm); err != nil {
			continue
		}
		if rm.Type != "" && rm.Type != "message" {
			continue
		}
		text := flattenExportText(rm.Text)
		senderName := rawJSONString(rm.From)
		if senderName == "" {
			senderName = strings.TrimSpace(rm.Actor)
		}
		senderID := cleanFromID(rm.FromID)
		if senderID == "" {
			senderID = cleanFromID(cleanFromID(rm.FromID))
		}
		var attachments []adapters.Attachment
		if rm.MediaType != "" || len(rm.File) > 0 || rm.Photo != "" {
			fileName := rm.FileName
			if fileName == "" {
				fileName = rawJSONString(rm.File)
			}
			if fileName == "" && rm.Photo != "" {
				fileName = rm.Photo
			}
			typ := rm.MediaType
			if typ == "" {
				typ = "file"
			}
			var size int64
			if n, err := strconv.ParseInt(rawJSONString(rm.FileSize), 10, 64); err == nil {
				size = n
			}
			attachments = append(attachments, adapters.Attachment{
				ID: cleanAttachmentRef(fileName), Type: typ, FileName: baseName(fileName),
				MimeType: rm.MimeType, SizeBytes: size, RemoteID: cleanAttachmentRef(fileName),
			})
		}
		if text == "" && len(attachments) == 0 {
			continue
		}
		id := rawJSONString(rm.ID)
		if id == "" {
			id = strconv.Itoa(len(ch.Messages) + 1)
		}
		msg := ExportMessage{
			ID:            id,
			SenderID:      senderID,
			SenderName:    senderName,
			Date:          parseExportDate(rm.Date, rawJSONString(rm.DateUnixtime)),
			Text:          text,
			ReplyToID:     rawJSONString(rm.ReplyToMessageID),
			ForwardedFrom: rawJSONString(rm.ForwardedFrom),
			Attachments:   attachments,
		}
		if owner != "" && strings.EqualFold(senderID, owner) {
			msg.IsOutgoing = true
		}
		if msg.Date > 0 {
			if ch.FirstDate == 0 || msg.Date < ch.FirstDate {
				ch.FirstDate = msg.Date
			}
			if msg.Date > ch.LastDate {
				ch.LastDate = msg.Date
			}
		}
		ch.Messages = append(ch.Messages, msg)
	}
	return ch
}

func mapExportChatType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "personal_chat", "private_chat", "bot_chat":
		return "private"
	case "private_group", "public_group", "private_supergroup", "public_supergroup":
		return "group"
	case "personal_channel", "public_channel", "private_channel", "channel":
		return "channel"
	case "saved_messages":
		return "saved"
	}
	return "private"
}

func cleanFromID(v string) string {
	v = strings.TrimSpace(v)
	for _, prefix := range []string{"user", "channel", "chat", "bot"} {
		if strings.HasPrefix(v, prefix) {
			rest := strings.TrimPrefix(v, prefix)
			if rest != "" && (rest[0] >= '0' && rest[0] <= '9' || rest[0] == '-') {
				return rest
			}
		}
	}
	return v
}

func cleanAttachmentRef(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "\\", "/")
	if len(p) > 200 {
		p = p[:200]
	}
	return p
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// flattenExportText converts Telegram's string-or-entities text field into a
// plain string, preserving line breaks and embedded links.
func flattenExportText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return ""
	}
	var sb strings.Builder
	for _, item := range items {
		var str string
		if json.Unmarshal(item, &str) == nil {
			sb.WriteString(str)
			continue
		}
		var ent struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(item, &ent) == nil {
			if ent.Text != "" {
				sb.WriteString(ent.Text)
			}
		}
	}
	return strings.TrimSpace(sb.String())
}

func rawJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

func parseExportDate(dateStr, unixStr string) int64 {
	if n, err := strconv.ParseInt(strings.TrimSpace(unixStr), 10, 64); err == nil && n > 0 {
		return n
	}
	dateStr = strings.TrimSpace(dateStr)
	if dateStr == "" {
		return 0
	}
	for _, layout := range []string{
		time.RFC3339, "2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02",
	} {
		if t, err := time.Parse(layout, dateStr); err == nil {
			return t.Unix()
		}
	}
	return 0
}

var (
	htmlMsgStartRe     = regexp.MustCompile(`(?is)<div\s+class="message([^"]*)"[^>]*id="message(\d+)"[^>]*>`)
	htmlDateRe         = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*pull_right[^"]*date[^"]*"[^>]*title="([^"]+)"`)
	htmlReplyRe        = regexp.MustCompile(`(?is)class="reply_to[^"]*"[^>]*>.*?href="#go_to_message(\d+)"`)
	htmlAnchorRe       = regexp.MustCompile(`(?is)<a\b[^>]*>`)
	htmlHrefRe         = regexp.MustCompile(`(?i)href="([^"]+)"`)
	htmlClassRe        = regexp.MustCompile(`(?i)class="([^"]+)"`)
	htmlTagRe          = regexp.MustCompile(`(?s)<[^>]+>`)
	htmlBrRe           = regexp.MustCompile(`(?is)<br\s*/?>`)
	htmlHeaderRe       = regexp.MustCompile(`(?is)<div class="page_header">\s*<div class="content">\s*<div class="text[^"]*">(.*?)</div>`)
	htmlHeaderLegacyRe = regexp.MustCompile(`(?is)<div class="page_header"><div class="content">(.*?)</div>`)
	htmlDivTagRe       = regexp.MustCompile(`(?is)<div\b[^>]*>|</div\s*>`)
)

// htmlDivContent returns the inner HTML of the first <div class="... class ...">
// block, balancing nested <div> tags so nested markup does not truncate the
// content. Empty class means any div.
func htmlDivContent(body, class string) (string, bool) {
	open := regexp.MustCompile(`(?is)<div[^>]*class="(?:[^"]*\s)?` + regexp.QuoteMeta(class) + `(?:\s[^"]*)?"[^>]*>`)
	loc := open.FindStringIndex(body)
	if loc == nil {
		return "", false
	}
	rest := body[loc[1]:]
	depth := 1
	pos := 0
	for {
		m := htmlDivTagRe.FindStringIndex(rest[pos:])
		if m == nil {
			break
		}
		tag := rest[pos+m[0] : pos+m[1]]
		if strings.HasPrefix(strings.ToLower(tag), "</div") {
			depth--
		} else {
			depth++
		}
		if depth == 0 {
			return rest[:pos+m[0]], true
		}
		pos += m[1]
	}
	return rest, true
}

func htmlTextContent(raw string) string {
	raw = htmlBrRe.ReplaceAllString(raw, "\n")
	raw = htmlTagRe.ReplaceAllString(raw, "")
	return strings.TrimSpace(html.UnescapeString(raw))
}

func parseHTMLDate(rawDate string) int64 {
	rawDate = strings.TrimSpace(html.UnescapeString(rawDate))
	if len(rawDate) < 19 {
		return 0
	}
	for _, layout := range []string{"02.01.2006 15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, rawDate[:19]); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func htmlAttachments(body string) []adapters.Attachment {
	var out []adapters.Attachment
	seen := map[string]bool{}
	for _, tag := range htmlAnchorRe.FindAllString(body, -1) {
		cm := htmlClassRe.FindStringSubmatch(tag)
		if len(cm) != 2 {
			continue
		}
		cls := strings.ToLower(cm[1])
		if !strings.Contains(cls, "media") && !strings.Contains(cls, "photo") {
			continue
		}
		hm := htmlHrefRe.FindStringSubmatch(tag)
		if len(hm) != 2 {
			continue
		}
		href := html.UnescapeString(strings.TrimSpace(hm[1]))
		if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "http") {
			continue
		}
		if seen[href] {
			continue
		}
		seen[href] = true
		name := baseName(href)
		if name == "" {
			name = href
		}
		lower := strings.ToLower(name)
		typ := "file"
		if strings.Contains(cls, "photo") || strings.Contains(lower, "photo") {
			typ = "photo"
		}
		out = append(out, adapters.Attachment{
			ID: cleanAttachmentRef(href), Type: typ, FileName: name, RemoteID: cleanAttachmentRef(href),
		})
	}
	return out
}

// htmlMediaPlaceholder turns a Telegram "Not included" media block into a
// text marker. Such messages have no text and no downloadable href, so the
// parser used to drop them, leaving gaps in imported history.
func htmlMediaPlaceholder(body string) string {
	if !strings.Contains(body, `class="media_wrap`) {
		return ""
	}
	title := ""
	if raw, ok := htmlDivContent(body, "title"); ok {
		title = htmlTextContent(raw)
	}
	desc := ""
	if raw, ok := htmlDivContent(body, "description"); ok {
		desc = htmlTextContent(raw)
	}
	if !strings.Contains(strings.ToLower(desc), "not included") {
		return ""
	}
	status := ""
	if raw, ok := htmlDivContent(body, "status"); ok {
		status = htmlTextContent(raw)
	}
	parts := make([]string, 0, 2)
	if title != "" {
		parts = append(parts, title)
	}
	if status != "" {
		parts = append(parts, status)
	}
	label := strings.Join(parts, ", ")
	if label == "" {
		label = "Media"
	}
	return "[Media not included: " + label + "]"
}

func parseHTMLExport(doc string) (*Export, error) {
	starts := htmlMsgStartRe.FindAllStringSubmatchIndex(doc, 50000)
	if len(starts) == 0 {
		return nil, errors.New("no messages found in HTML export")
	}
	type htmlMatch struct{ id, class, body string }
	matches := make([]htmlMatch, 0, len(starts))
	for i, idx := range starts {
		end := len(doc)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		matches = append(matches, htmlMatch{
			class: strings.ToLower(doc[idx[2]:idx[3]]),
			id:    doc[idx[4]:idx[5]],
			body:  doc[idx[1]:end],
		})
	}
	ch := ExportChat{Title: "Imported chat", Type: "private"}
	if m := htmlHeaderRe.FindStringSubmatch(doc); len(m) == 2 {
		if title := htmlTextContent(m[1]); title != "" {
			ch.Title = title
		}
	} else if m := htmlHeaderLegacyRe.FindStringSubmatch(doc); len(m) == 2 {
		if title := htmlTextContent(m[1]); title != "" {
			ch.Title = title
		}
	}
	if ch.Title == "Imported chat" {
		if m := htmlHeaderLegacyRe.FindStringSubmatch(doc); len(m) == 2 {
			if title := htmlTextContent(m[1]); title != "" {
				ch.Title = title
			}
		}
	}
	sum := sha256.Sum256([]byte(ch.Title))
	ch.ID = "html-" + hex.EncodeToString(sum[:4])
	lastSender := ""
	for _, m := range matches {
		if strings.Contains(m.class, "service") {
			continue
		}
		body := m.body
		text := ""
		if raw, ok := htmlDivContent(body, "text"); ok {
			text = htmlTextContent(raw)
		}
		attachments := htmlAttachments(body)
		sender := ""
		if raw, ok := htmlDivContent(body, "from_name"); ok {
			sender = htmlTextContent(raw)
		}
		if sender == "" {
			sender = lastSender
		} else {
			lastSender = sender
		}
		var date int64
		if dm := htmlDateRe.FindStringSubmatch(body); len(dm) == 2 {
			date = parseHTMLDate(dm[1])
		}
		replyTo := ""
		if rm := htmlReplyRe.FindStringSubmatch(body); len(rm) == 2 {
			replyTo = rm[1]
		}
		if text == "" && len(attachments) == 0 {
			text = htmlMediaPlaceholder(body)
		}
		if text == "" && len(attachments) == 0 {
			continue
		}
		msg := ExportMessage{ID: m.id, SenderName: sender, SenderID: sender, Date: date, Text: text, ReplyToID: replyTo, Attachments: attachments}
		ch.Messages = append(ch.Messages, msg)
		if date > 0 {
			if ch.FirstDate == 0 || date < ch.FirstDate {
				ch.FirstDate = date
			}
			if date > ch.LastDate {
				ch.LastDate = date
			}
		}
	}
	if len(ch.Messages) == 0 {
		return nil, errors.New("no text messages found in HTML export")
	}
	return &Export{Chats: []ExportChat{ch}}, nil
}
