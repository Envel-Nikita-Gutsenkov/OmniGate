// Package vk implements the official VK API adapter for community (group)
// bots using Bots Long Poll. It supports ordinary group conversations:
// reading conversations and history, sending text messages, and downloading
// photo/document attachments. Editing, deleting, reactions, forwarding and
// uploading attachments are not available for community bots.
package vk

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/adapters"
)

const (
	defaultAPIBase    = "https://api.vk.com/method"
	defaultAPIVersion = "5.199"
	defaultLongPoll   = 25
	maxBodyBytes      = 8 << 20
)

// Adapter connects one VK community bot through the official VK API.
type Adapter struct {
	adapters.BaseAdapter
	accountID  string
	token      string
	groupID    int64
	apiVersion string
	baseURL    string
	client     *http.Client
	pollClient *http.Client

	mu            sync.Mutex
	started       bool
	authState     adapters.AuthState
	info          adapters.AccountInfo
	groupName     string
	chatTitles    map[string]string
	observedChats []adapters.Chat
	observedMsgs  []adapters.Message
	ownerIDs      map[int64]bool
	fixedOwners   map[int64]bool
	cancel        context.CancelFunc
	wg            sync.WaitGroup
}

// New creates a VK community bot adapter. Required config keys are
// access_token (community token) and group_id (community id). Optional keys:
// api_version (default 5.199) and api_base (for tests/self-hosted proxies).
func New(accountID string, cfg map[string]string) (adapters.Adapter, error) {
	token := strings.TrimSpace(cfg["access_token"])
	if token == "" {
		return nil, errors.New("vk access_token is required")
	}
	if len(token) > 512 || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("vk access_token is invalid")
	}
	groupRaw := strings.TrimSpace(cfg["group_id"])
	if groupRaw == "" {
		return nil, errors.New("vk group_id is required")
	}
	groupID, err := strconv.ParseInt(groupRaw, 10, 64)
	if err != nil || groupID <= 0 {
		return nil, errors.New("vk group_id must be a positive integer")
	}
	version := strings.TrimSpace(cfg["api_version"])
	if version == "" {
		version = defaultAPIVersion
	}
	if !validVersion(version) {
		return nil, errors.New("vk api_version is invalid")
	}
	base := strings.TrimSpace(cfg["api_base"])
	if base == "" {
		base = defaultAPIBase
	}
	base = strings.TrimRight(base, "/")
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("vk api_base is invalid")
	}
	return &Adapter{
		accountID: accountID, token: token, groupID: groupID, apiVersion: version, baseURL: base,
		client:      &http.Client{Timeout: 30 * time.Second},
		pollClient:  &http.Client{Timeout: 40 * time.Second},
		authState:   adapters.AuthUnauthenticated,
		chatTitles:  map[string]string{},
		ownerIDs:    parseOwnerIDs(cfg["owner_ids"]),
		fixedOwners: parseOwnerIDs(cfg["owner_ids"]),
	}, nil
}

func parseOwnerIDs(raw string) map[int64]bool {
	out := map[int64]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && id > 0 {
			out[id] = true
		}
	}
	return out
}

func validVersion(v string) bool {
	if v == "" || len(v) > 16 {
		return false
	}
	dots := 0
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9':
		case r == '.':
			dots++
			if dots > 3 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (a *Adapter) Messenger() string { return "vk" }

func (a *Adapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"auth.bot_token":       adapters.CapSupported,
		"auth.personal_import": adapters.CapUnsupported,
		"chats.list":           adapters.CapSupported,
		"chats.read_metadata":  adapters.CapSupported,
		"chats.read_history":   adapters.CapSupported,
		"chats.search":         adapters.CapSupported,
		"chats.read_members":   adapters.CapUnsupported,
		"chats.mark_read":      adapters.CapSupported,
		"messages.read":        adapters.CapSupported,
		"messages.send":        adapters.CapSupported,
		"messages.reply":       adapters.CapSupported,
		"messages.edit_own":    adapters.CapUnsupported,
		"messages.delete_own":  adapters.CapUnsupported,
		"messages.forward":     adapters.CapUnsupported,
		"messages.react":       adapters.CapUnsupported,
		"messages.schedule":    adapters.CapUnsupported,
		"attachments.list":     adapters.CapSupported,
		"attachments.download": adapters.CapSupported,
		"attachments.send":     adapters.CapUnsupported,
		"contacts.list":        adapters.CapUnsupported,
		"export":               adapters.CapSupported,
	}
}

// Start validates the community token, resolves the community name and starts
// the Bots Long Poll loop. The poll loop uses its own background context so a
// short startup timeout does not stop it.
func (a *Adapter) Start(ctx context.Context) error {
	name, err := a.fetchGroupName(ctx)
	if err != nil {
		a.setAuthError()
		return err
	}
	srv, err := a.ensureLongPollServer(ctx)
	if err != nil {
		a.setAuthError()
		return err
	}
	a.mu.Lock()
	a.groupName = name
	if len(a.fixedOwners) > 0 {
		a.ownerIDs = a.fixedOwners
	}
	a.info = adapters.AccountInfo{
		ID: a.accountID, Messenger: "vk", DisplayName: name,
		Username: "club" + strconv.FormatInt(a.groupID, 10), IsBot: true,
	}
	a.started = true
	a.authState = adapters.AuthReady
	// Replace any previous poll loop.
	if a.cancel != nil {
		a.cancel()
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.wg.Add(1)
	a.mu.Unlock()
	a.fetchOwnerIDs(ctx)
	go a.pollLoop(loopCtx, srv)
	return nil
}

// fetchOwnerIDs resolves community managers so their messages can be marked as
// outgoing/owner even when VK delivers them with m.Out == 0 (common in chats).
// Best effort: failure keeps the configured owner_ids (possibly empty).
func (a *Adapter) fetchOwnerIDs(ctx context.Context) {
	if len(a.fixedOwners) > 0 {
		return
	}
	raw, err := a.call(ctx, "groups.getMembers", url.Values{
		"group_id": {strconv.FormatInt(a.groupID, 10)},
		"filter":   {"managers"},
		"count":    {"50"},
	})
	if err != nil {
		return
	}
	var resp struct {
		Items []json.RawMessage `json:"items"`
	}
	if json.Unmarshal(raw, &resp) != nil || len(resp.Items) == 0 {
		return
	}
	ids := map[int64]bool{}
	for _, item := range resp.Items {
		var n int64
		if json.Unmarshal(item, &n) == nil && n > 0 {
			ids[n] = true
			continue
		}
		var obj struct {
			ID   int64 `json:"id"`
			User int64 `json:"user_id"`
		}
		if json.Unmarshal(item, &obj) == nil {
			if obj.ID > 0 {
				ids[obj.ID] = true
			}
			if obj.User > 0 {
				ids[obj.User] = true
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	a.mu.Lock()
	if len(a.fixedOwners) == 0 {
		a.ownerIDs = ids
	}
	a.mu.Unlock()
}

func (a *Adapter) Stop() {
	a.mu.Lock()
	a.started = false
	cancel := a.cancel
	a.cancel = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
}

func (a *Adapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.authState
}

func (a *Adapter) setAuthError() {
	a.mu.Lock()
	a.authState = adapters.AuthError
	a.mu.Unlock()
}

func (a *Adapter) fetchGroupName(ctx context.Context) (string, error) {
	raw, err := a.call(ctx, "groups.getById", url.Values{"group_id": {strconv.FormatInt(a.groupID, 10)}})
	if err != nil {
		return "", err
	}
	var obj struct {
		Groups []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"groups"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		for _, g := range obj.Groups {
			if strings.TrimSpace(g.Name) != "" {
				return strings.TrimSpace(g.Name), nil
			}
		}
		if strings.TrimSpace(obj.Name) != "" {
			return strings.TrimSpace(obj.Name), nil
		}
	}
	var arr []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &arr); err == nil {
		for _, g := range arr {
			if strings.TrimSpace(g.Name) != "" {
				return strings.TrimSpace(g.Name), nil
			}
		}
	}
	return "VK community " + strconv.FormatInt(a.groupID, 10), nil
}

type lpServer struct {
	Key    string `json:"key"`
	Server string `json:"server"`
	TS     string `json:"-"`
}

// ensureLongPollServer returns an active Long Poll server. If the community
// has Long Poll API disabled, it first tries to enable it with the current
// community token (this works when the token has community management rights).
func (a *Adapter) ensureLongPollServer(ctx context.Context) (lpServer, error) {
	srv, err := a.getLongPollServer(ctx)
	if err == nil || !isLongPollDisabled(err) {
		return srv, err
	}
	if _, serr := a.call(ctx, "groups.setLongPollSettings", url.Values{
		"group_id":      {strconv.FormatInt(a.groupID, 10)},
		"enabled":       {"1"},
		"api_version":   {a.apiVersion},
		"message_new":   {"1"},
		"message_reply": {"1"},
		"message_edit":  {"1"},
	}); serr != nil {
		return lpServer{}, fmt.Errorf("%w (enabling Long Poll failed: %v)", err, serr)
	}
	return a.getLongPollServer(ctx)
}

func isLongPollDisabled(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "longpoll") && strings.Contains(msg, "not enabled")
}

func (a *Adapter) getLongPollServer(ctx context.Context) (lpServer, error) {
	raw, err := a.call(ctx, "groups.getLongPollServer", url.Values{"group_id": {strconv.FormatInt(a.groupID, 10)}})
	if err != nil {
		return lpServer{}, err
	}
	var wire struct {
		Key    string          `json:"key"`
		Server string          `json:"server"`
		TS     json.RawMessage `json:"ts"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return lpServer{}, errors.New("vk getLongPollServer: invalid response")
	}
	if wire.Key == "" || wire.Server == "" || len(wire.TS) == 0 {
		return lpServer{}, errors.New("vk getLongPollServer: incomplete response")
	}
	u, err := url.Parse(wire.Server)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return lpServer{}, errors.New("vk getLongPollServer: invalid server url")
	}
	return lpServer{Key: wire.Key, Server: wire.Server, TS: rawToString(wire.TS)}, nil
}

func rawToString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		var out string
		if err := json.Unmarshal(raw, &out); err == nil {
			return out
		}
		return ""
	}
	return s
}

// pollLoop repeatedly long-polls VK for updates and refreshes the long-poll
// server/key/ts when VK reports a failure.
func (a *Adapter) pollLoop(ctx context.Context, server lpServer) {
	defer a.wg.Done()
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		updates, newTS, failed, err := a.pollOnce(ctx, server)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if isAuthError(err) {
				a.setAuthError()
				return
			}
			if !sleepContext(ctx, backoff) {
				return
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			if srv, rerr := a.ensureLongPollServer(ctx); rerr == nil {
				server = srv
			} else if isAuthError(rerr) {
				a.setAuthError()
				return
			}
			continue
		}
		backoff = time.Second
		if failed != 0 {
			srv, rerr := a.ensureLongPollServer(ctx)
			if rerr != nil {
				if isAuthError(rerr) {
					a.setAuthError()
					return
				}
				if !sleepContext(ctx, backoff) {
					return
				}
				continue
			}
			server = srv
			continue
		}
		if newTS != "" {
			server.TS = newTS
		}
		a.processUpdates(updates)
	}
}

func (a *Adapter) pollOnce(ctx context.Context, server lpServer) ([]json.RawMessage, string, int, error) {
	u, err := url.Parse(server.Server)
	if err != nil {
		return nil, "", 0, errors.New("vk long poll invalid server")
	}
	q := u.Query()
	q.Set("act", "a_check")
	q.Set("key", server.Key)
	q.Set("ts", server.TS)
	q.Set("wait", strconv.Itoa(defaultLongPoll))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", 0, errors.New("vk long poll request build failed")
	}
	resp, err := a.pollClient.Do(req)
	if err != nil {
		// Do not leak the request URL: it contains the session key.
		var uerr *url.Error
		if errors.As(err, &uerr) && uerr.Err != nil {
			return nil, "", 0, fmt.Errorf("vk long poll request failed: %v", uerr.Err)
		}
		return nil, "", 0, errors.New("vk long poll request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, "", 0, errors.New("vk long poll read failed")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "", 0, &adapters.RateLimitError{RetryAfter: 5 * time.Second, Operation: "vk.long_poll", Reason: "vk long poll rate limited"}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", 0, adapters.ErrNotAuthenticated
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", 0, fmt.Errorf("vk long poll http %d", resp.StatusCode)
	}
	var wire struct {
		Failed  int               `json:"failed"`
		TS      json.RawMessage   `json:"ts"`
		Updates []json.RawMessage `json:"updates"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, "", 0, errors.New("vk long poll invalid response")
	}
	return wire.Updates, rawToString(wire.TS), wire.Failed, nil
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (a *Adapter) processUpdates(updates []json.RawMessage) {
	for _, raw := range updates {
		var u struct {
			Type   string          `json:"type"`
			Object json.RawMessage `json:"object"`
		}
		if json.Unmarshal(raw, &u) != nil {
			continue
		}
		switch u.Type {
		case "message_new", "message_reply", "message_edit":
			m, ok := decodeUpdateMessage(u.Object)
			if !ok {
				continue
			}
			a.observe(m)
		}
	}
}

func decodeUpdateMessage(obj json.RawMessage) (vkMessage, bool) {
	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(obj, &wrapper); err == nil {
		if inner, ok := wrapper["message"]; ok {
			var m vkMessage
			if json.Unmarshal(inner, &m) == nil && m.ID != 0 {
				return m, true
			}
		}
	}
	var m vkMessage
	if json.Unmarshal(obj, &m) == nil && m.ID != 0 {
		return m, true
	}
	return vkMessage{}, false
}

func (a *Adapter) observe(m vkMessage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	chatID := strconv.FormatInt(m.PeerID, 10)
	ch := adapters.Chat{
		ID: chatID, AccountID: a.accountID, Messenger: "vk",
		Type: peerType(m.PeerID), Title: a.chatTitleLocked(chatID),
	}
	a.observedChats = append(a.observedChats, ch)
	a.observedMsgs = append(a.observedMsgs, a.mapMessageLocked(m, nil))
}

func (a *Adapter) chatTitleLocked(chatID string) string {
	if title := strings.TrimSpace(a.chatTitles[chatID]); title != "" {
		return title
	}
	return chatID
}

// DrainObserved returns chats and messages observed via Long Poll since the
// previous drain. It is used by the core background ingestion loop.
func (a *Adapter) DrainObserved() ([]adapters.Chat, []adapters.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	chats, msgs := a.observedChats, a.observedMsgs
	a.observedChats, a.observedMsgs = nil, nil
	return chats, msgs
}

func (a *Adapter) GetAccountInfo(ctx context.Context) (adapters.AccountInfo, error) {
	a.mu.Lock()
	info := a.info
	a.mu.Unlock()
	if info.ID != "" {
		return info, nil
	}
	return adapters.AccountInfo{
		ID: a.accountID, Messenger: "vk", Username: "club" + strconv.FormatInt(a.groupID, 10), IsBot: true,
	}, nil
}

type vkMessage struct {
	ID                    int64          `json:"id"`
	ConversationMessageID int64          `json:"conversation_message_id"`
	Date                  int64          `json:"date"`
	PeerID                int64          `json:"peer_id"`
	FromID                int64          `json:"from_id"`
	Text                  string         `json:"text"`
	Out                   int            `json:"out"`
	ReplyMessage          *vkMessage     `json:"reply_message"`
	Attachments           []vkAttachment `json:"attachments"`
}

type vkAttachment struct {
	Type    string     `json:"type"`
	Photo   *vkPhoto   `json:"photo"`
	Doc     *vkDoc     `json:"doc"`
	Audio   *vkAudio   `json:"audio"`
	Video   *vkVideo   `json:"video"`
	Sticker *vkSticker `json:"sticker"`
}

type vkPhoto struct {
	ID      int64         `json:"id"`
	OwnerID int64         `json:"owner_id"`
	Sizes   []vkPhotoSize `json:"sizes"`
}

type vkPhotoSize struct {
	Type   string `json:"type"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type vkDoc struct {
	ID       int64  `json:"id"`
	OwnerID  int64  `json:"owner_id"`
	Title    string `json:"title"`
	Size     int64  `json:"size"`
	Ext      string `json:"ext"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
}

type vkAudio struct {
	ID       int64  `json:"id"`
	OwnerID  int64  `json:"owner_id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Duration int    `json:"duration"`
}

type vkVideo struct {
	ID       int64  `json:"id"`
	OwnerID  int64  `json:"owner_id"`
	Title    string `json:"title"`
	Duration int    `json:"duration"`
}

type vkSticker struct {
	ID      int64    `json:"id"`
	OwnerID int64    `json:"owner_id"`
	Width   int      `json:"width"`
	Height  int      `json:"height"`
	Photo   *vkPhoto `json:"photo"`
}

type vkProfile struct {
	ID         int64  `json:"id"`
	FirstName  string `json:"first_name"`
	LastName   string `json:"last_name"`
	ScreenName string `json:"screen_name"`
}

type vkGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (p vkProfile) name() string {
	n := strings.TrimSpace(p.FirstName + " " + p.LastName)
	if n == "" {
		n = p.ScreenName
	}
	if n == "" {
		n = strconv.FormatInt(p.ID, 10)
	}
	return n
}

func peerType(peerID int64) string {
	if peerID >= 2000000000 || peerID < 0 {
		return "group"
	}
	return "private"
}

func (a *Adapter) mapMessageLocked(m vkMessage, names map[int64]string) adapters.Message {
	chatID := strconv.FormatInt(m.PeerID, 10)
	out := adapters.Message{
		ID: strconv.FormatInt(m.ID, 10), ChatID: chatID,
		AccountID: a.accountID, Messenger: "vk",
		SenderID: strconv.FormatInt(m.FromID, 10),
		Date:     m.Date, Text: m.Text,
		IsOutgoing: m.Out == 1 || m.FromID == -a.groupID || (m.FromID > 0 && a.ownerIDs != nil && a.ownerIDs[m.FromID]),
	}
	if m.ReplyMessage != nil && m.ReplyMessage.ID != 0 {
		out.ReplyToID = strconv.FormatInt(m.ReplyMessage.ID, 10)
	}
	if out.IsOutgoing {
		out.SenderName = a.groupName
	} else if names != nil {
		if n, ok := names[m.FromID]; ok {
			out.SenderName = n
		}
	}
	for _, att := range m.Attachments {
		if a := mapAttachment(att); a.ID != "" {
			out.Attachments = append(out.Attachments, a)
		}
	}
	return out
}

func mapAttachment(att vkAttachment) adapters.Attachment {
	switch att.Type {
	case "photo":
		if att.Photo == nil {
			return adapters.Attachment{}
		}
		best := bestPhotoSize(att.Photo.Sizes)
		return adapters.Attachment{
			ID: fmt.Sprintf("photo_%d_%d", att.Photo.OwnerID, att.Photo.ID), Type: "photo",
			FileName: fmt.Sprintf("photo_%d.jpg", att.Photo.ID), MimeType: "image/jpeg",
			RemoteID: best.URL, Width: best.Width, Height: best.Height,
		}
	case "doc":
		if att.Doc == nil {
			return adapters.Attachment{}
		}
		d := att.Doc
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d.Ext)), ".")
		name := strings.TrimSpace(d.Title)
		if name == "" {
			name = fmt.Sprintf("doc_%d", d.ID)
		}
		if ext != "" && !strings.HasSuffix(strings.ToLower(name), "."+ext) {
			name += "." + ext
		}
		mimeType := strings.TrimSpace(d.MimeType)
		if mimeType == "" && ext != "" {
			mimeType = mime.TypeByExtension("." + ext)
		}
		if mimeType != "" {
			if parsed, _, err := mime.ParseMediaType(mimeType); err == nil {
				mimeType = parsed
			}
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		return adapters.Attachment{
			ID: fmt.Sprintf("doc_%d_%d", d.OwnerID, d.ID), Type: "document",
			FileName: name, MimeType: mimeType, SizeBytes: d.Size, RemoteID: d.URL,
		}
	case "audio":
		if att.Audio == nil {
			return adapters.Attachment{}
		}
		a := att.Audio
		name := strings.TrimSpace(a.Title)
		if name == "" {
			name = fmt.Sprintf("audio_%d", a.ID)
		}
		return adapters.Attachment{
			ID: fmt.Sprintf("audio_%d_%d", a.OwnerID, a.ID), Type: "audio",
			FileName: name + ".mp3", MimeType: "audio/mpeg", Duration: a.Duration,
		}
	case "video":
		if att.Video == nil {
			return adapters.Attachment{}
		}
		v := att.Video
		name := strings.TrimSpace(v.Title)
		if name == "" {
			name = fmt.Sprintf("video_%d", v.ID)
		}
		return adapters.Attachment{
			ID: fmt.Sprintf("video_%d_%d", v.OwnerID, v.ID), Type: "video",
			FileName: name + ".mp4", MimeType: "video/mp4", Duration: v.Duration,
		}
	case "sticker":
		if att.Sticker == nil {
			return adapters.Attachment{}
		}
		st := att.Sticker
		url := ""
		if st.Photo != nil {
			url = bestPhotoSize(st.Photo.Sizes).URL
		}
		return adapters.Attachment{
			ID: fmt.Sprintf("sticker_%d_%d", st.OwnerID, st.ID), Type: "sticker",
			FileName: fmt.Sprintf("sticker_%d.png", st.ID), MimeType: "image/png",
			RemoteID: url, Width: st.Width, Height: st.Height,
		}
	}
	return adapters.Attachment{}
}

func bestPhotoSize(sizes []vkPhotoSize) vkPhotoSize {
	var best vkPhotoSize
	bestArea := -1
	for _, s := range sizes {
		if strings.TrimSpace(s.URL) == "" {
			continue
		}
		area := s.Width * s.Height
		if area >= bestArea {
			best, bestArea = s, area
		}
	}
	return best
}

func namesFromProfiles(profiles []vkProfile, groups []vkGroup) map[int64]string {
	names := map[int64]string{}
	for _, p := range profiles {
		names[p.ID] = p.name()
	}
	for _, g := range groups {
		names[-g.ID] = g.Name
	}
	return names
}

// ListChats returns the community's conversations (groups and private chats
// with the community).
func (a *Adapter) ListChats(ctx context.Context, limit int, offset int) ([]adapters.Chat, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	raw, err := a.call(ctx, "messages.getConversations", url.Values{
		"group_id": {strconv.FormatInt(a.groupID, 10)},
		"count":    {strconv.Itoa(limit)},
		"offset":   {strconv.Itoa(offset)},
		"extended": {"1"},
	})
	if err != nil {
		return nil, err
	}
	var wire struct {
		Count int `json:"count"`
		Items []struct {
			Conversation struct {
				Peer struct {
					ID      int64  `json:"id"`
					Type    string `json:"type"`
					LocalID int64  `json:"local_id"`
				} `json:"peer"`
				ChatSettings *struct {
					Title string `json:"title"`
				} `json:"chat_settings"`
				LastMessage *vkMessage `json:"last_message"`
				UnreadCount int        `json:"unread_count"`
			} `json:"conversation"`
		} `json:"items"`
		Profiles []vkProfile `json:"profiles"`
		Groups   []vkGroup   `json:"groups"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, errors.New("vk getConversations: invalid response")
	}
	names := namesFromProfiles(wire.Profiles, wire.Groups)
	out := make([]adapters.Chat, 0, len(wire.Items))
	a.mu.Lock()
	for _, item := range wire.Items {
		conv := item.Conversation
		if conv.Peer.ID == 0 {
			continue
		}
		chatID := strconv.FormatInt(conv.Peer.ID, 10)
		title := ""
		if conv.ChatSettings != nil {
			title = strings.TrimSpace(conv.ChatSettings.Title)
		}
		if title == "" {
			if conv.Peer.Type == "user" {
				title = names[conv.Peer.ID]
			} else if conv.Peer.LocalID > 0 {
				title = names[-conv.Peer.LocalID]
			}
		}
		if title == "" {
			title = names[conv.Peer.ID]
		}
		if title == "" {
			title = "VK chat " + chatID
		}
		chatType := "group"
		if conv.Peer.Type == "user" {
			chatType = "private"
		}
		ch := adapters.Chat{
			ID: chatID, AccountID: a.accountID, Messenger: "vk",
			Type: chatType, Title: title, UnreadCount: conv.UnreadCount,
		}
		if conv.LastMessage != nil {
			ch.LastMessageDate = conv.LastMessage.Date
		}
		a.chatTitles[chatID] = title
		out = append(out, ch)
	}
	a.mu.Unlock()
	return out, nil
}

func (a *Adapter) GetChat(ctx context.Context, chatID string) (adapters.Chat, error) {
	chatID = strings.TrimSpace(chatID)
	if _, err := strconv.ParseInt(chatID, 10, 64); err != nil {
		return adapters.Chat{}, errors.New("chat not found")
	}
	chats, err := a.ListChats(ctx, 200, 0)
	if err != nil {
		return adapters.Chat{}, err
	}
	for _, c := range chats {
		if c.ID == chatID {
			return c, nil
		}
	}
	return adapters.Chat{}, errors.New("chat not found")
}

func (a *Adapter) GetHistory(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	chatID := strings.TrimSpace(req.ChatID)
	peerID, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil || peerID == 0 {
		return nil, errors.New("chat not found")
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	params := url.Values{
		"group_id": {strconv.FormatInt(a.groupID, 10)},
		"peer_id":  {strconv.FormatInt(peerID, 10)},
		"count":    {strconv.Itoa(limit)},
	}
	if req.BeforeID != "" {
		if _, err := strconv.ParseInt(req.BeforeID, 10, 64); err == nil {
			params.Set("start_message_id", req.BeforeID)
		}
	}
	raw, err := a.call(ctx, "messages.getHistory", params)
	if err != nil {
		return nil, err
	}
	var wire struct {
		Items    []vkMessage `json:"items"`
		Profiles []vkProfile `json:"profiles"`
		Groups   []vkGroup   `json:"groups"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, errors.New("vk getHistory: invalid response")
	}
	names := namesFromProfiles(wire.Profiles, wire.Groups)
	out := make([]adapters.Message, 0, len(wire.Items))
	a.mu.Lock()
	for _, m := range wire.Items {
		if !req.DateFrom.IsZero() && m.Date < req.DateFrom.Unix() {
			continue
		}
		if !req.DateTo.IsZero() && m.Date > req.DateTo.Unix() {
			continue
		}
		out = append(out, a.mapMessageLocked(m, names))
	}
	a.mu.Unlock()
	return out, nil
}

// SearchMessages filters recent VK history locally because the community bot
// API has no server-side text search endpoint.
func (a *Adapter) SearchMessages(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	query := strings.ToLower(strings.TrimSpace(req.Query))
	if query == "" {
		return a.GetHistory(ctx, req)
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	fetchReq := req
	fetchReq.Limit = 200
	fetchReq.Query = ""
	all, err := a.GetHistory(ctx, fetchReq)
	if err != nil {
		return nil, err
	}
	out := make([]adapters.Message, 0, limit)
	for _, m := range all {
		if !strings.Contains(strings.ToLower(m.Text), query) {
			continue
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (a *Adapter) GetMessage(ctx context.Context, chatID, messageID string) (adapters.Message, error) {
	mid, err := strconv.ParseInt(strings.TrimSpace(messageID), 10, 64)
	if err != nil || mid <= 0 {
		return adapters.Message{}, errors.New("message not found")
	}
	raw, err := a.call(ctx, "messages.getById", url.Values{
		"group_id":    {strconv.FormatInt(a.groupID, 10)},
		"message_ids": {strconv.FormatInt(mid, 10)},
	})
	if err != nil {
		return adapters.Message{}, err
	}
	items, profiles, groups, err := parseMessagesList(raw)
	if err != nil {
		return adapters.Message{}, err
	}
	if len(items) == 0 {
		return adapters.Message{}, errors.New("message not found")
	}
	names := namesFromProfiles(profiles, groups)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mapMessageLocked(items[0], names), nil
}

// parseMessagesList accepts both the newer object response
// ({items, profiles, groups}) and the legacy array response.
func parseMessagesList(raw json.RawMessage) ([]vkMessage, []vkProfile, []vkGroup, error) {
	var wire struct {
		Items    []vkMessage `json:"items"`
		Profiles []vkProfile `json:"profiles"`
		Groups   []vkGroup   `json:"groups"`
	}
	if err := json.Unmarshal(raw, &wire); err == nil && len(wire.Items) > 0 {
		return wire.Items, wire.Profiles, wire.Groups, nil
	}
	var arr []vkMessage
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil, nil, nil
	}
	return nil, nil, nil, errors.New("vk messages: invalid response")
}

func (a *Adapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	if req.AttachmentID != "" || req.AttachmentName != "" || req.AttachmentMime != "" || len(req.AttachmentData) > 0 {
		return adapters.Message{}, fmt.Errorf("%w: VK community bots support text messages only", adapters.ErrUnsupported)
	}
	chatID := strings.TrimSpace(req.ChatID)
	peerID, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil || peerID == 0 {
		return adapters.Message{}, errors.New("chat not found")
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return adapters.Message{}, errors.New("text is required")
	}
	params := url.Values{
		"group_id":  {strconv.FormatInt(a.groupID, 10)},
		"peer_id":   {strconv.FormatInt(peerID, 10)},
		"message":   {req.Text},
		"random_id": {strconv.FormatInt(randomID(req.IdempotencyKey), 10)},
	}
	if req.ReplyToID != "" {
		if rid, err := strconv.ParseInt(strings.TrimSpace(req.ReplyToID), 10, 64); err == nil && rid > 0 {
			params.Set("reply_to", strconv.FormatInt(rid, 10))
		}
	}
	raw, err := a.call(ctx, "messages.send", params)
	if err != nil {
		return adapters.Message{}, err
	}
	msgID := parseSentMessageID(raw)
	if msgID == 0 {
		return adapters.Message{}, errors.New("vk messages.send: unexpected response")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := adapters.Message{
		ID: strconv.FormatInt(msgID, 10), ChatID: chatID,
		AccountID: a.accountID, Messenger: "vk",
		SenderID: strconv.FormatInt(-a.groupID, 10), SenderName: a.groupName,
		Date: time.Now().Unix(), Text: req.Text, ReplyToID: req.ReplyToID,
		IsOutgoing: true,
	}
	return msg, nil
}

func parseSentMessageID(raw json.RawMessage) int64 {
	var id int64
	if err := json.Unmarshal(raw, &id); err == nil {
		return id
	}
	var obj struct {
		MessageID int64 `json:"message_id"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.MessageID
	}
	return 0
}

func randomID(key string) int64 {
	var n uint32
	if strings.TrimSpace(key) != "" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(key))
		n = h.Sum32()
	} else {
		var b [4]byte
		if _, err := rand.Read(b[:]); err == nil {
			n = binary.BigEndian.Uint32(b[:])
		}
	}
	n &= 0x7fffffff
	if n == 0 {
		n = 1
	}
	return int64(n)
}

func (a *Adapter) EditMessage(ctx context.Context, chatID, messageID, text string) (adapters.Message, error) {
	return adapters.Message{}, adapters.ErrUnsupported
}

func (a *Adapter) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	return adapters.ErrUnsupported
}

func (a *Adapter) ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (adapters.Message, error) {
	return adapters.Message{}, adapters.ErrUnsupported
}

func (a *Adapter) AddReaction(ctx context.Context, chatID, messageID, emoji string) error {
	return adapters.ErrUnsupported
}

func (a *Adapter) RemoveReaction(ctx context.Context, chatID, messageID string) error {
	return adapters.ErrUnsupported
}

func (a *Adapter) MarkAsRead(ctx context.Context, chatID string) error {
	peerID, err := strconv.ParseInt(strings.TrimSpace(chatID), 10, 64)
	if err != nil || peerID == 0 {
		return errors.New("chat not found")
	}
	_, err = a.call(ctx, "messages.markAsRead", url.Values{
		"group_id": {strconv.FormatInt(a.groupID, 10)},
		"peer_id":  {strconv.FormatInt(peerID, 10)},
	})
	return err
}

func (a *Adapter) GetChatMembers(ctx context.Context, chatID string, limit int) ([]adapters.Member, error) {
	return nil, adapters.ErrUnsupported
}

func (a *Adapter) GetContacts(ctx context.Context, limit int) ([]adapters.Contact, error) {
	return nil, adapters.ErrUnsupported
}

func (a *Adapter) DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, adapters.Attachment, error) {
	msg, err := a.GetMessage(ctx, chatID, messageID)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	var target adapters.Attachment
	found := false
	for _, att := range msg.Attachments {
		if att.ID == attachmentID {
			target = att
			found = true
			break
		}
	}
	if !found {
		return nil, adapters.Attachment{}, errors.New("attachment not found")
	}
	if strings.TrimSpace(target.RemoteID) == "" {
		return nil, adapters.Attachment{}, fmt.Errorf("%w: attachment has no downloadable url", adapters.ErrUnsupported)
	}
	u, err := url.Parse(target.RemoteID)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, adapters.Attachment{}, errors.New("attachment url is invalid")
	}
	if maxBytes <= 0 {
		maxBytes = 10 << 20
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, adapters.Attachment{}, errors.New("attachment url is invalid")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, adapters.Attachment{}, errors.New("attachment download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment download failed: http %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, adapters.Attachment{}, errors.New("attachment download failed")
	}
	if int64(len(data)) > maxBytes {
		return nil, adapters.Attachment{}, errors.New("attachment exceeds size limit")
	}
	if strings.TrimSpace(target.MimeType) == "" {
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			if parsed, _, err := mime.ParseMediaType(ct); err == nil {
				target.MimeType = parsed
			}
		}
	}
	if strings.TrimSpace(target.FileName) == "" {
		if name := path.Base(u.Path); name != "" && name != "." && name != "/" {
			target.FileName = name
		}
	}
	target.SizeBytes = int64(len(data))
	target.RemoteID = ""
	return data, target, nil
}

func (a *Adapter) Logout(ctx context.Context) error {
	a.Stop()
	a.mu.Lock()
	a.started = false
	a.authState = adapters.AuthUnauthenticated
	a.observedChats = nil
	a.observedMsgs = nil
	a.mu.Unlock()
	return nil
}

func (a *Adapter) HealthCheck(ctx context.Context) error {
	_, err := a.call(ctx, "groups.getById", url.Values{"group_id": {strconv.FormatInt(a.groupID, 10)}})
	return err
}

// call performs a VK API method request with access_token in the POST form
// body (never in the URL) and returns the raw "response" payload.
func (a *Adapter) call(ctx context.Context, method string, params url.Values) (json.RawMessage, error) {
	if params == nil {
		params = url.Values{}
	}
	params.Set("access_token", a.token)
	params.Set("v", a.apiVersion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/"+method, strings.NewReader(params.Encode()))
	if err != nil {
		return nil, fmt.Errorf("vk %s: request build failed", method)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vk %s: request failed", method)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("vk %s: read failed", method)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &adapters.RateLimitError{RetryAfter: 60 * time.Second, Operation: method, Reason: "vk rate limit"}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, adapters.ErrNotAuthenticated
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("vk %s: http %d", method, resp.StatusCode)
	}
	var env struct {
		Response json.RawMessage `json:"response"`
		Error    *struct {
			Code int    `json:"error_code"`
			Msg  string `json:"error_msg"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("vk %s: invalid response", method)
	}
	if env.Error != nil {
		code := env.Error.Code
		switch code {
		case 5, 15, 27, 28:
			return nil, fmt.Errorf("%w: vk %s: %s", adapters.ErrNotAuthenticated, method, env.Error.Msg)
		case 6, 9, 29:
			return nil, &adapters.RateLimitError{RetryAfter: 60 * time.Second, Operation: method, Reason: env.Error.Msg}
		}
		if strings.Contains(strings.ToLower(env.Error.Msg), "access_token") {
			return nil, fmt.Errorf("vk %s: error %d", method, code)
		}
		return nil, fmt.Errorf("vk %s: error %d: %s", method, code, env.Error.Msg)
	}
	if len(env.Response) == 0 || string(env.Response) == "null" {
		return nil, fmt.Errorf("vk %s: empty response", method)
	}
	return env.Response, nil
}

func isAuthError(err error) bool {
	return errors.Is(err, adapters.ErrNotAuthenticated)
}
