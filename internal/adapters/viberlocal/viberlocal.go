package viberlocal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/adapters"
)

const maxSendAttachmentBytes = 20 << 20 // 20 MiB sanity limit; service enforces config

// Adapter exposes a personal Viber account backed by the local desktop app.
type Adapter struct {
	adapters.BaseAdapter
	accountID string
	cfg       Config

	mu        sync.Mutex
	started   bool
	authState adapters.AuthState
	selfID    string
	info      adapters.AccountInfo
}

// New creates the adapter from the decrypted account config.
func New(accountID string, raw map[string]string) (adapters.Adapter, error) {
	cfg := ParseConfig(raw)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Adapter{
		accountID: accountID,
		cfg:       cfg,
		authState: adapters.AuthUnauthenticated,
	}, nil
}

func (a *Adapter) Messenger() string { return Messenger }

func (a *Adapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"auth.bot_token":       adapters.CapUnsupported,
		"auth.personal_import": adapters.CapRequiresAuthorization,
		"chats.list":           adapters.CapSupported,
		"chats.read_metadata":  adapters.CapSupported,
		"chats.read_history":   adapters.CapSupported,
		"chats.search":         adapters.CapSupported,
		"chats.read_members":   adapters.CapSupported,
		"chats.mark_read":      adapters.CapUnsupported,
		"messages.read":        adapters.CapSupported,
		"messages.send":        adapters.CapSupported,
		"messages.reply":       adapters.CapUnsupported,
		"messages.edit_own":    adapters.CapUnsupported,
		"messages.delete_own":  adapters.CapUnsupported,
		"messages.forward":     adapters.CapUnsupported,
		"messages.react":       adapters.CapUnsupported,
		"messages.schedule":    adapters.CapUnsupported,
		"attachments.list":     adapters.CapSupported,
		"attachments.download": adapters.CapSupported,
		"attachments.send":     adapters.CapSupported,
		"contacts.list":        adapters.CapSupported,
		"contacts.read":        adapters.CapSupported,
		"export":               adapters.CapSupported,
	}
}

// Start validates the local Viber setup and verifies the hexkey against a
// copied database. It never opens the live database and never starts Viber.
func (a *Adapter) Start(ctx context.Context) error {
	if err := a.cfg.Validate(); err != nil {
		a.setState(adapters.AuthError)
		return err
	}
	if _, err := runQuery(ctx, a.cfg, "SELECT COUNT(*) AS n FROM Contact", 1); err != nil {
		a.setState(adapters.AuthError)
		return err
	}
	a.mu.Lock()
	a.started = true
	a.authState = adapters.AuthReady
	a.mu.Unlock()
	return nil
}

func (a *Adapter) Stop() {
	a.mu.Lock()
	a.started = false
	a.mu.Unlock()
}

func (a *Adapter) setState(s adapters.AuthState) {
	a.mu.Lock()
	a.authState = s
	a.mu.Unlock()
}

func (a *Adapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.authState
}

func (a *Adapter) Logout(ctx context.Context) error {
	a.mu.Lock()
	a.started = false
	a.authState = adapters.AuthUnauthenticated
	a.mu.Unlock()
	return nil
}

func (a *Adapter) HealthCheck(ctx context.Context) error {
	if err := a.cfg.Validate(); err != nil {
		return err
	}
	if h := resolveHelpers(a.cfg); h.ViberQuery == "" {
		return fmt.Errorf("viber_query helper not found")
	}
	if effectiveMount(a.cfg) == "" {
		return fmt.Errorf("viber mount not found")
	}
	if a.cfg.ViberDir == "" || !hasViberDB(a.cfg.ViberDir) {
		return fmt.Errorf("viber database not found")
	}
	if a.AuthState() != adapters.AuthReady {
		return adapters.ErrNotAuthenticated
	}
	return nil
}

func (a *Adapter) selfContactID(ctx context.Context) string {
	a.mu.Lock()
	if a.selfID != "" {
		id := a.selfID
		a.mu.Unlock()
		return id
	}
	a.mu.Unlock()
	id := "1"
	var sql string
	if d := digitsOnly(a.cfg.Phone); d != "" {
		sql = fmt.Sprintf("SELECT ContactID FROM Contact WHERE replace(replace(replace(Number,'+',''),' ',''),'-','') LIKE '%%%s%%' ORDER BY ContactID LIMIT 1", d)
	} else {
		sql = "SELECT ContactID FROM Contact WHERE ContactID = 1 LIMIT 1"
	}
	if rows, err := runQuery(ctx, a.cfg, sql, 1); err == nil && len(rows) > 0 && isNumericID(rows[0].str("ContactID")) {
		id = rows[0].str("ContactID")
	}
	a.mu.Lock()
	a.selfID = id
	a.mu.Unlock()
	return id
}

func (a *Adapter) GetAccountInfo(ctx context.Context) (adapters.AccountInfo, error) {
	self := a.selfContactID(ctx)
	var name, phone string
	sql := fmt.Sprintf("SELECT ContactID, COALESCE(NULLIF(Name,''), NULLIF(ClientName,''), '') AS Name, COALESCE(Number,'') AS Number FROM Contact WHERE ContactID = %s LIMIT 1", self)
	if rows, err := runQuery(ctx, a.cfg, sql, 1); err == nil && len(rows) > 0 {
		name = cleanBidi(rows[0].str("Name"))
		phone = cleanBidi(rows[0].str("Number"))
	}
	if phone == "" {
		phone = a.cfg.Phone
	}
	if name == "" {
		name = phone
	}
	if name == "" {
		name = "Viber"
	}
	info := adapters.AccountInfo{
		ID:          a.accountID,
		Messenger:   Messenger,
		DisplayName: name,
		Phone:       phone,
		IsBot:       false,
	}
	a.mu.Lock()
	a.info = info
	a.mu.Unlock()
	return info, nil
}

const chatSelectCols = `ci.ChatID AS ChatID, COALESCE(ci.Name,'') AS ChatName,
	COALESCE((SELECT COALESCE(NULLIF(c.Name,''), NULLIF(c.ClientName,''), c.Number, '')
	          FROM ChatRelation cr JOIN Contact c ON c.ContactID = cr.ContactID
	          WHERE cr.ChatID = ci.ChatID AND cr.ContactID <> %s LIMIT 1), '') AS PeerName,
	(SELECT COUNT(*) FROM ChatRelation cr WHERE cr.ChatID = ci.ChatID) AS Members,
	COALESCE((SELECT MAX(e.TimeStamp) FROM Events e WHERE e.ChatID = ci.ChatID), 0) AS LastTs`

func (a *Adapter) ListChats(ctx context.Context, limit int, offset int) ([]adapters.Chat, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	self := a.selfContactID(ctx)
	sql := fmt.Sprintf("SELECT %s FROM ChatInfo ci ORDER BY LastTs DESC, ci.ChatID LIMIT %d OFFSET %d",
		fmt.Sprintf(chatSelectCols, sqlLiteral(self)), limit, offset)
	rows, err := runQuery(ctx, a.cfg, sql, limit)
	if err != nil {
		return nil, err
	}
	out := make([]adapters.Chat, 0, len(rows))
	for _, r := range rows {
		out = append(out, a.chatFromRow(r))
	}
	return out, nil
}

func (a *Adapter) chatFromRow(r row) adapters.Chat {
	chatID := r.str("ChatID")
	title := cleanBidi(r.str("PeerName"))
	if title == "" {
		title = cleanBidi(r.str("ChatName"))
	}
	if title == "" {
		title = "Viber " + chatID
	}
	typ := "private"
	if atoi64(r.str("Members")) > 2 {
		typ = "group"
	}
	ts := atoi64(r.str("LastTs")) / 1000
	return adapters.Chat{
		ID:              chatID,
		AccountID:       a.accountID,
		Messenger:       Messenger,
		Type:            typ,
		Title:           title,
		UnreadCount:     0,
		LastMessageDate: ts,
		AccessAllowed:   true,
	}
}

func (a *Adapter) GetChat(ctx context.Context, chatID string) (adapters.Chat, error) {
	if !isNumericID(chatID) {
		return adapters.Chat{}, fmt.Errorf("chat not found")
	}
	self := a.selfContactID(ctx)
	sql := fmt.Sprintf("SELECT %s FROM ChatInfo ci WHERE ci.ChatID = %s LIMIT 1",
		fmt.Sprintf(chatSelectCols, sqlLiteral(self)), strings.TrimSpace(chatID))
	rows, err := runQuery(ctx, a.cfg, sql, 1)
	if err != nil {
		return adapters.Chat{}, err
	}
	if len(rows) == 0 {
		return adapters.Chat{}, fmt.Errorf("chat not found")
	}
	return a.chatFromRow(rows[0]), nil
}

const eventSelectCols = `e.EventID AS EventID, e.ChatID AS ChatID, COALESCE(e.ContactID,'') AS ContactID,
	e.Direction AS Direction, COALESCE(e.MessageType,1) AS MessageType, COALESCE(e.Body,'') AS Body,
	e.TimeStamp AS TimeStamp, COALESCE(e.PayloadPath,'') AS PayloadPath, COALESCE(e.Info,'') AS Info,
	COALESCE((SELECT COALESCE(NULLIF(c.Name,''), NULLIF(c.ClientName,''), c.Number, '')
	          FROM Contact c WHERE c.ContactID = e.ContactID), '') AS SenderName`

func (a *Adapter) GetHistory(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	return a.queryEvents(ctx, req, false)
}

func (a *Adapter) SearchMessages(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	if strings.TrimSpace(req.Query) == "" {
		return nil, fmt.Errorf("query required")
	}
	return a.queryEvents(ctx, req, true)
}

func (a *Adapter) queryEvents(ctx context.Context, req adapters.HistoryRequest, search bool) ([]adapters.Message, error) {
	chatID := strings.TrimSpace(req.ChatID)
	if !isNumericID(chatID) {
		return nil, fmt.Errorf("chat not found")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	var where []string
	where = append(where, "e.ChatID = "+chatID)
	if b := strings.TrimSpace(req.BeforeID); isNumericID(b) {
		where = append(where, "e.EventID < "+b)
	}
	if !req.DateFrom.IsZero() {
		where = append(where, fmt.Sprintf("e.TimeStamp >= %d", req.DateFrom.UnixMilli()))
	}
	if !req.DateTo.IsZero() {
		where = append(where, fmt.Sprintf("e.TimeStamp <= %d", req.DateTo.UnixMilli()))
	}
	if search {
		q := strings.TrimSpace(req.Query)
		where = append(where, "lower(COALESCE(e.Body,'')) LIKE lower("+sqlLiteral("%"+q+"%")+")")
	}
	sql := fmt.Sprintf("SELECT %s FROM Events e WHERE %s ORDER BY e.EventID DESC LIMIT %d",
		eventSelectCols, strings.Join(where, " AND "), limit)
	rows, err := runQuery(ctx, a.cfg, sql, limit)
	if err != nil {
		return nil, err
	}
	self := a.selfContactID(ctx)
	out := make([]adapters.Message, 0, len(rows))
	for _, r := range rows {
		out = append(out, a.messageFromRow(r, self))
	}
	return out, nil
}

func (a *Adapter) GetMessage(ctx context.Context, chatID, messageID string) (adapters.Message, error) {
	if !isNumericID(chatID) {
		return adapters.Message{}, fmt.Errorf("chat not found")
	}
	if !isNumericID(messageID) {
		return adapters.Message{}, fmt.Errorf("message not found")
	}
	sql := fmt.Sprintf("SELECT %s FROM Events e WHERE e.ChatID = %s AND e.EventID = %s LIMIT 1",
		eventSelectCols, strings.TrimSpace(chatID), strings.TrimSpace(messageID))
	rows, err := runQuery(ctx, a.cfg, sql, 1)
	if err != nil {
		return adapters.Message{}, err
	}
	if len(rows) == 0 {
		return adapters.Message{}, fmt.Errorf("message not found")
	}
	return a.messageFromRow(rows[0], a.selfContactID(ctx)), nil
}

func (a *Adapter) messageFromRow(r row, selfID string) adapters.Message {
	out := adapters.Message{
		ID:         r.str("EventID"),
		ChatID:     r.str("ChatID"),
		AccountID:  a.accountID,
		Messenger:  Messenger,
		Date:       atoi64(r.str("TimeStamp")) / 1000,
		Text:       r.str("Body"),
		IsOutgoing: r.str("Direction") == "1",
		SenderName: cleanBidi(r.str("SenderName")),
	}
	if out.IsOutgoing {
		out.SenderID = selfID
	} else {
		out.SenderID = r.str("ContactID")
	}
	if att := attachmentFromRow(r, out.ChatID); att != nil {
		out.Attachments = []adapters.Attachment{*att}
	}
	return out
}

func cleanBidi(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 0x2066 && r <= 0x2069:
			return -1
		case r >= 0x202A && r <= 0x202E:
			return -1
		case r == 0x200E || r == 0x200F:
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func attachmentFromRow(r row, chatID string) *adapters.Attachment {
	msgType := r.str("MessageType")
	payload := strings.TrimSpace(r.str("PayloadPath"))
	if msgType == "1" {
		return nil
	}
	if msgType == "" && payload == "" {
		return nil
	}
	eventID := r.str("EventID")
	if eventID == "" {
		return nil
	}
	att := &adapters.Attachment{
		ID:       eventID,
		Type:     "file",
		RemoteID: fmt.Sprintf("viber:%s:%s", chatID, eventID),
	}
	if payload != "" {
		att.LocalPath = filepath.Clean(payload)
		att.FileName = filepath.Base(att.LocalPath)
	}
	if info := parseInfo(r.str("Info")); info != nil {
		if info.FileName != "" {
			att.FileName = info.FileName
		}
		if info.FileSize > 0 {
			att.SizeBytes = info.FileSize
		}
		if info.Width > 0 {
			att.Width = int(info.Width)
		}
		if info.Height > 0 {
			att.Height = int(info.Height)
		}
		if info.ContentType != "" && strings.EqualFold(info.ContentType, "PIC") {
			att.Type = "image"
			att.MimeType = "image/png"
		} else if info.ContentType != "" {
			if strings.HasPrefix(strings.ToLower(info.ContentType), "image/") {
				att.Type = "image"
				att.MimeType = strings.ToLower(info.ContentType)
			} else if info.FileExt != "" || info.FileName != "" {
				att.MimeType = mimeFromName(firstNonEmpty(info.FileName, info.FileExt))
			}
		}
	}
	if att.MimeType == "" {
		att.MimeType = mimeFromName(att.FileName)
	}
	if strings.HasPrefix(att.MimeType, "image/") {
		att.Type = "image"
	}
	return att
}

type eventInfo struct {
	ContentType string
	FileExt     string
	FileName    string
	FileSize    int64
	Width       int64
	Height      int64
}

func parseInfo(raw string) *eventInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var doc struct {
		FileInfo map[string]any `json:"fileInfo"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || len(doc.FileInfo) == 0 {
		return nil
	}
	fi := doc.FileInfo
	out := &eventInfo{
		ContentType: stringField(fi, "ContentType"),
		FileExt:     stringField(fi, "FileExt"),
		FileName:    stringField(fi, "FileName"),
		FileSize:    intField(fi, "FileSize"),
	}
	if media, ok := fi["mediaInfo"].(map[string]any); ok {
		out.Width = intField(media, "Width")
		out.Height = intField(media, "Height")
	}
	return out
}

func stringField(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func intField(m map[string]any, k string) int64 {
	v, ok := m[k]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		n, _ := strconv.ParseInt(fmt.Sprint(x), 10, 64)
		return n
	}
}

func mimeFromName(name string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(name)), "."))
	switch ext {
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	case "bmp":
		return "image/bmp"
	case "pdf":
		return "application/pdf"
	case "mp4":
		return "video/mp4"
	case "mp3":
		return "audio/mpeg"
	case "ogg", "opus":
		return "audio/ogg"
	case "webm":
		return "audio/webm"
	case "txt":
		return "text/plain"
	}
	return "application/octet-stream"
}

func extFromMime(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	}
	return ".bin"
}

func allowedImageMime(mime string) bool {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png", "image/jpeg", "image/jpg", "image/webp", "image/gif":
		return true
	}
	return false
}

func (a *Adapter) GetContacts(ctx context.Context, limit int) ([]adapters.Contact, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	sql := fmt.Sprintf("SELECT ContactID, COALESCE(NULLIF(Name,''), NULLIF(ClientName,''), '') AS Name, COALESCE(Number,'') AS Number FROM Contact ORDER BY ContactID LIMIT %d", limit)
	rows, err := runQuery(ctx, a.cfg, sql, limit)
	if err != nil {
		return nil, err
	}
	out := make([]adapters.Contact, 0, len(rows))
	for _, r := range rows {
		id := r.str("ContactID")
		name := cleanBidi(r.str("Name"))
		phone := cleanBidi(r.str("Number"))
		if name == "" {
			name = phone
		}
		if name == "" {
			name = "Contact " + id
		}
		out = append(out, adapters.Contact{ID: id, Name: name, Phone: phone})
	}
	return out, nil
}

func (a *Adapter) GetChatMembers(ctx context.Context, chatID string, limit int) ([]adapters.Member, error) {
	if !isNumericID(chatID) {
		return nil, fmt.Errorf("chat not found")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	self := a.selfContactID(ctx)
	sql := fmt.Sprintf(`SELECT c.ContactID AS ContactID, COALESCE(NULLIF(c.Name,''), NULLIF(c.ClientName,''), c.Number, '') AS Name,
		COALESCE(cr.PGRole, 0) AS PGRole
		FROM ChatRelation cr JOIN Contact c ON c.ContactID = cr.ContactID
		WHERE cr.ChatID = %s ORDER BY c.ContactID LIMIT %d`, strings.TrimSpace(chatID), limit)
	rows, err := runQuery(ctx, a.cfg, sql, limit)
	if err != nil {
		return nil, err
	}
	out := make([]adapters.Member, 0, len(rows))
	for _, r := range rows {
		id := r.str("ContactID")
		name := cleanBidi(r.str("Name"))
		role := "member"
		if id == self {
			role = "owner"
		}
		out = append(out, adapters.Member{ID: id, Name: name, Role: role, Status: "active"})
	}
	return out, nil
}

func (a *Adapter) DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, adapters.Attachment, error) {
	if !isNumericID(chatID) {
		return nil, adapters.Attachment{}, fmt.Errorf("chat not found")
	}
	if !isNumericID(messageID) {
		return nil, adapters.Attachment{}, fmt.Errorf("message not found")
	}
	sql := fmt.Sprintf("SELECT %s FROM Events e WHERE e.ChatID = %s AND e.EventID = %s LIMIT 1",
		eventSelectCols, strings.TrimSpace(chatID), strings.TrimSpace(messageID))
	rows, err := runQuery(ctx, a.cfg, sql, 1)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if len(rows) == 0 {
		return nil, adapters.Attachment{}, fmt.Errorf("message not found")
	}
	att := attachmentFromRow(rows[0], strings.TrimSpace(chatID))
	if att == nil {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment not found")
	}
	attID := strings.TrimSpace(attachmentID)
	if attID != "" && attID != att.ID && attID != att.RemoteID {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment not found")
	}
	path, err := a.safeAttachmentPath(att.LocalPath)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment not found")
	}
	if maxBytes > 0 && fi.Size() > maxBytes {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment exceeds size limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment not found")
	}
	defer f.Close()
	var r io.Reader = f
	if maxBytes > 0 {
		r = io.LimitReader(f, maxBytes+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment exceeds size limit")
	}
	if att.SizeBytes == 0 {
		att.SizeBytes = int64(len(data))
	}
	att.LocalPath = ""
	return data, *att, nil
}

// safeAttachmentPath ensures a payload path stays inside the local Viber data
// tree, resolving symlinks before the prefix check.
func (a *Adapter) safeAttachmentPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("attachment not found")
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("attachment not found")
	}
	roots := []string{}
	if a.cfg.ViberDir != "" {
		roots = append(roots, a.cfg.ViberDir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".ViberPC"))
	}
	resolved := clean
	if rp, err := filepath.EvalSymlinks(clean); err == nil {
		resolved = rp
	}
	for _, root := range roots {
		rroot := filepath.Clean(root)
		if rr, err := filepath.EvalSymlinks(rroot); err == nil {
			rroot = rr
		}
		if withinDir(resolved, rroot) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("attachment not found")
}

func withinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func (a *Adapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	if a.AuthState() != adapters.AuthReady {
		return adapters.Message{}, adapters.ErrNotAuthenticated
	}
	chatID := strings.TrimSpace(req.ChatID)
	if !isNumericID(chatID) {
		return adapters.Message{}, fmt.Errorf("chat not found")
	}
	text := req.Text
	data := req.AttachmentData
	attName := strings.TrimSpace(req.AttachmentName)
	mime := strings.TrimSpace(req.AttachmentMime)
	if len(data) == 0 && strings.TrimSpace(text) == "" {
		return adapters.Message{}, fmt.Errorf("text or attachment required")
	}
	if len(data) > 0 {
		if mime == "" {
			mime = mimeFromName(attName)
		}
		if mime == "application/octet-stream" {
			mime = "image/png"
		}
		if !allowedImageMime(mime) {
			return adapters.Message{}, fmt.Errorf("unsupported attachment type: %s", mime)
		}
		if len(data) > maxSendAttachmentBytes {
			return adapters.Message{}, fmt.Errorf("attachment exceeds size limit")
		}
		if attName == "" {
			attName = "image" + extFromMime(mime)
		}
	}
	rows, err := runQuery(ctx, a.cfg, fmt.Sprintf("SELECT ChatID FROM ChatInfo WHERE ChatID = %s LIMIT 1", chatID), 1)
	if err != nil {
		return adapters.Message{}, err
	}
	if len(rows) == 0 {
		return adapters.Message{}, fmt.Errorf("chat not found")
	}
	h := resolveHelpers(a.cfg)
	inj := newInjector(a.cfg, h)
	out, err := inj.Send(ctx, a.cfg, chatID, text, attName, mime, data)
	if err != nil {
		return adapters.Message{}, err
	}
	if out.Found {
		msg := a.messageFromRow(out.Event, a.selfContactID(ctx))
		if msg.ID != "" {
			if msg.ChatID == "" {
				msg.ChatID = chatID
			}
			msg.AccountID = a.accountID
			msg.Messenger = Messenger
			msg.IsOutgoing = true
			return msg, nil
		}
	}
	now := time.Now().Unix()
	msg := adapters.Message{
		ChatID:     chatID,
		AccountID:  a.accountID,
		Messenger:  Messenger,
		Date:       now,
		Text:       text,
		IsOutgoing: true,
	}
	if len(data) > 0 {
		msg.Attachments = []adapters.Attachment{{
			ID:        "pending",
			Type:      "image",
			FileName:  attName,
			MimeType:  mime,
			SizeBytes: int64(len(data)),
		}}
	}
	return msg, nil
}
