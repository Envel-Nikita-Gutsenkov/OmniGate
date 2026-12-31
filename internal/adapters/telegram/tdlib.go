//go:build tdlib

// Package telegram contains an optional TDLib JSON adapter built only with
// `-tags tdlib` and libtdjson available (third_party/tdlib/lib). It is not
// part of the default lightweight build.
package telegram

/*
#cgo LDFLAGS: -L${SRCDIR}/../../../third_party/tdlib/lib -ltdjson -Wl,-rpath,${SRCDIR}/../../../third_party/tdlib/lib
#include <stdlib.h>
typedef void td_json_client;
td_json_client* td_json_client_create();
void td_json_client_send(td_json_client* client, const char* request);
const char* td_json_client_receive(td_json_client* client, double timeout);
const char* td_json_client_execute(td_json_client* client, const char* request);
void td_json_client_destroy(td_json_client* client);
static void* og_td_create() { return (void*)td_json_client_create(); }
static void og_td_send(void* c, const char* r) { td_json_client_send((td_json_client*)c, r); }
static const char* og_td_receive(void* c, double t) { return td_json_client_receive((td_json_client*)c, t); }
static void og_td_destroy(void* c) { td_json_client_destroy((td_json_client*)c); }
*/
import "C"

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"private-gateway/internal/adapters"
)

type TDLibConfig struct {
	APIID          int
	APIHash        string
	PhoneNumber    string
	DatabaseKey    string
	DatabaseDir    string
	FilesDir       string
	UseQR          bool
	SystemLanguage string
	DeviceModel    string
}

type userCache struct {
	Name     string
	Username string
	Phone    string
	IsBot    bool
}

type TDLibAdapter struct {
	adapters.BaseAdapter
	accountID string
	cfg       TDLibConfig

	mu       sync.Mutex
	client   unsafe.Pointer
	pending  map[string]chan map[string]any
	started  bool
	loopDone chan struct{}

	closed    atomic.Bool
	authState adapters.AuthState
	qrLink    string
	qrSent    bool
	phoneSent bool
	emailAuth bool

	me    adapters.AccountInfo
	users map[int64]userCache
	chats map[int64]adapters.Chat
}

// NewTDLib creates a TDLib adapter (available only with -tags tdlib).
// Config keys: api_id, api_hash, phone_number (optional), use_qr, database_dir,
// database_encryption_key, tdlib_dir, system_language, device_model.
func NewTDLib(accountID string, cfgMap map[string]string) (adapters.Adapter, error) {
	cfg := TDLibConfig{
		APIHash:        strings.TrimSpace(cfgMap["api_hash"]),
		PhoneNumber:    strings.TrimSpace(cfgMap["phone_number"]),
		DatabaseKey:    strings.TrimSpace(cfgMap["database_encryption_key"]),
		DatabaseDir:    strings.TrimSpace(cfgMap["database_dir"]),
		SystemLanguage: strings.TrimSpace(cfgMap["system_language"]),
		DeviceModel:    strings.TrimSpace(cfgMap["device_model"]),
	}
	if raw := strings.TrimSpace(cfgMap["api_id"]); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			return nil, errors.New("tdlib: api_id must be a positive integer")
		}
		cfg.APIID = id
	}
	if cfg.APIID <= 0 || cfg.APIHash == "" {
		return nil, errors.New("tdlib requires api_id and api_hash (create an application at my.telegram.org)")
	}
	switch strings.ToLower(strings.TrimSpace(cfgMap["use_qr"])) {
	case "1", "true", "yes":
		cfg.UseQR = true
	}
	if cfg.SystemLanguage == "" {
		cfg.SystemLanguage = "en"
	}
	if cfg.DeviceModel == "" {
		cfg.DeviceModel = "OmniGate"
	}
	if cfg.DatabaseDir == "" {
		base := strings.TrimSpace(cfgMap["tdlib_dir"])
		if base == "" {
			base = filepath.Join("data", "tdlib")
		}
		cfg.DatabaseDir = filepath.Join(base, accountID)
	}
	if abs, err := filepath.Abs(cfg.DatabaseDir); err == nil {
		cfg.DatabaseDir = abs
	}
	cfg.FilesDir = filepath.Join(cfg.DatabaseDir, "files")
	if err := os.MkdirAll(cfg.DatabaseDir, 0o700); err != nil {
		return nil, fmt.Errorf("tdlib: create database directory: %w", err)
	}
	if err := os.MkdirAll(cfg.FilesDir, 0o700); err != nil {
		return nil, fmt.Errorf("tdlib: create files directory: %w", err)
	}
	return &TDLibAdapter{
		accountID: accountID,
		cfg:       cfg,
		pending:   map[string]chan map[string]any{},
		authState: adapters.AuthUnauthenticated,
		users:     map[int64]userCache{},
		chats:     map[int64]adapters.Chat{},
	}, nil
}

func (a *TDLibAdapter) Messenger() string { return "telegram" }

func (a *TDLibAdapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"auth.personal_tdlib":  adapters.CapSupported,
		"chats.list":           adapters.CapSupported,
		"chats.read_metadata":  adapters.CapSupported,
		"chats.read_history":   adapters.CapSupported,
		"chats.search":         adapters.CapSupported,
		"chats.read_members":   adapters.CapSupported,
		"chats.mark_read":      adapters.CapSupported,
		"messages.read":        adapters.CapSupported,
		"messages.send":        adapters.CapSupported,
		"messages.reply":       adapters.CapSupported,
		"messages.edit_own":    adapters.CapSupported,
		"messages.delete_own":  adapters.CapSupported,
		"messages.forward":     adapters.CapSupported,
		"messages.react":       adapters.CapSupported,
		"messages.schedule":    adapters.CapUnsupported,
		"attachments.list":     adapters.CapSupported,
		"attachments.download": adapters.CapSupported,
		"attachments.send":     adapters.CapSupported,
		"contacts.list":        adapters.CapSupported,
		"contacts.read":        adapters.CapSupported,
		"export":               adapters.CapSupported,
		"secret_chats":         adapters.CapDisabledByPolicy,
	}
}

func (a *TDLibAdapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return nil
	}
	a.closed.Store(false)
	a.client = C.og_td_create()
	if a.client == nil {
		a.mu.Unlock()
		return errors.New("tdlib: failed to create client")
	}
	a.started = true
	a.loopDone = make(chan struct{})
	cl := a.client
	done := a.loopDone
	a.mu.Unlock()
	go a.readLoop(cl, done)
	return nil
}

func (a *TDLibAdapter) Stop() {
	a.mu.Lock()
	if !a.started && a.client == nil {
		a.mu.Unlock()
		return
	}
	a.closed.Store(true)
	cl := a.client
	done := a.loopDone
	a.client = nil
	a.loopDone = nil
	a.started = false
	a.mu.Unlock()
	if cl != nil && done != nil {
		// Ask TDLib to close, then wait for the read loop to exit.
		raw, _ := json.Marshal(map[string]any{"@type": "close"})
		cs := C.CString(string(raw))
		C.og_td_send(cl, cs)
		C.free(unsafe.Pointer(cs))
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	if cl != nil {
		C.og_td_destroy(cl)
	}
}

func (a *TDLibAdapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.authState
}

func (a *TDLibAdapter) setState(s adapters.AuthState) {
	a.mu.Lock()
	a.authState = s
	if s != adapters.AuthAwaitingQR {
		a.qrLink = ""
		a.qrSent = false
	}
	switch s {
	case adapters.AuthUnauthenticated:
		a.phoneSent = false
		a.emailAuth = false
	}
	a.mu.Unlock()
}

func (a *TDLibAdapter) readLoop(cl unsafe.Pointer, done chan struct{}) {
	defer close(done)
	for {
		if a.closed.Load() {
			return
		}
		res := C.og_td_receive(cl, 0.5)
		if res == nil {
			continue
		}
		raw := C.GoString(res)
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			continue
		}
		a.dispatch(obj)
	}
}

func (a *TDLibAdapter) dispatch(obj map[string]any) {
	if extra, ok := obj["@extra"].(string); ok && extra != "" {
		a.mu.Lock()
		ch := a.pending[extra]
		delete(a.pending, extra)
		a.mu.Unlock()
		if ch != nil {
			select {
			case ch <- obj:
			default:
			}
		}
		return
	}
	switch str(obj["@type"]) {
	case "updateAuthorizationState":
		a.handleAuthUpdate(obj)
	case "updateNewChat":
		if c := asMap(obj["chat"]); c != nil {
			ac := a.mapChat(c)
			id, _ := strconv.ParseInt(ac.ID, 10, 64)
			a.mu.Lock()
			a.chats[id] = ac
			a.mu.Unlock()
		}
	case "updateChatTitle":
		id := int64(num(obj["chat_id"]))
		a.mu.Lock()
		if c, ok := a.chats[id]; ok {
			c.Title = str(obj["title"])
			a.chats[id] = c
		}
		a.mu.Unlock()
	case "updateChatLastMessage":
		id := int64(num(obj["chat_id"]))
		a.mu.Lock()
		if c, ok := a.chats[id]; ok {
			if lm := asMap(obj["last_message"]); lm != nil {
				c.LastMessageDate = int64(num(lm["date"]))
			}
			a.chats[id] = c
		}
		a.mu.Unlock()
	case "updateChatPosition":
		id := int64(num(obj["chat_id"]))
		if p := asMap(obj["position"]); p != nil {
			a.mu.Lock()
			if c, ok := a.chats[id]; ok {
				c.Pinned = boolean(p["is_pinned"])
				if l := asMap(p["list"]); l != nil && str(l["@type"]) == "chatListArchive" {
					c.Archived = true
				}
				a.chats[id] = c
			}
			a.mu.Unlock()
		}
	case "updateUser":
		if u := asMap(obj["user"]); u != nil {
			uc := parseUser(u)
			id := int64(num(u["id"]))
			a.mu.Lock()
			a.users[id] = uc
			a.mu.Unlock()
		}
	}
}

func (a *TDLibAdapter) handleAuthUpdate(obj map[string]any) {
	as := asMap(obj["authorization_state"])
	if as == nil {
		return
	}
	typ := str(as["@type"])
	switch typ {
	case "authorizationStateWaitTdlibParameters":
		a.setState(adapters.AuthUnauthenticated)
		go a.sendTdlibParameters()
	case "authorizationStateWaitPhoneNumber":
		a.setState(adapters.AuthUnauthenticated)
		go a.startLogin()
	case "authorizationStateWaitEmailAddress":
		a.setState(adapters.AuthAwaitingCode)
	case "authorizationStateWaitEmailCode":
		a.mu.Lock()
		a.emailAuth = true
		a.mu.Unlock()
		a.setState(adapters.AuthAwaitingCode)
	case "authorizationStateWaitCode":
		a.mu.Lock()
		a.emailAuth = false
		a.mu.Unlock()
		a.setState(adapters.AuthAwaitingCode)
	case "authorizationStateWaitPassword":
		a.setState(adapters.AuthAwaitingPassword)
	case "authorizationStateWaitOtherDeviceConfirmation":
		a.mu.Lock()
		a.authState = adapters.AuthAwaitingQR
		a.qrLink = str(as["link"])
		a.mu.Unlock()
	case "authorizationStateWaitPremiumPurchase", "authorizationStateWaitRegistration":
		a.setState(adapters.AuthUnauthenticated)
	case "authorizationStateReady":
		a.setState(adapters.AuthReady)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = a.loadMe(ctx)
		}()
	case "authorizationStateLoggingOut", "authorizationStateClosing", "authorizationStateClosed":
		a.setState(adapters.AuthUnauthenticated)
	}
}

func (a *TDLibAdapter) sendTdlibParameters() {
	rawKey := []byte(a.cfg.DatabaseKey)
	req := map[string]any{
		"@type":                   "setTdlibParameters",
		"use_test_dc":             false,
		"database_directory":      a.cfg.DatabaseDir,
		"files_directory":         a.cfg.FilesDir,
		"database_encryption_key": rawKey,
		"use_file_database":       true,
		"use_chat_info_database":  true,
		"use_message_database":    true,
		"use_secret_chats":        false,
		"api_id":                  a.cfg.APIID,
		"api_hash":                a.cfg.APIHash,
		"system_language_code":    a.cfg.SystemLanguage,
		"device_model":            a.cfg.DeviceModel,
		"system_version":          "Linux",
		"application_version":     "OmniGate 1.0",
	}
	if _, err := a.send(req, 15*time.Second); err != nil {
		a.setState(adapters.AuthError)
	}
}

func (a *TDLibAdapter) startLogin() {
	a.mu.Lock()
	phone := a.cfg.PhoneNumber
	useQR := a.cfg.UseQR || phone == ""
	phoneSent := a.phoneSent
	qrSent := a.qrSent
	a.mu.Unlock()
	if !useQR && !phoneSent {
		a.mu.Lock()
		a.phoneSent = true
		a.mu.Unlock()
		_, err := a.send(map[string]any{
			"@type":        "setAuthenticationPhoneNumber",
			"phone_number": phone,
			"settings": map[string]any{
				"@type":                            "phoneNumberAuthenticationSettings",
				"allow_flash_call":                 false,
				"allow_missed_call":                true,
				"is_current_phone_number":          true,
				"has_unknown_phone_number":         false,
				"allow_sms_retriever_api":          false,
				"firebase_authentication_settings": nil,
				"authentication_tokens":            []string{},
			},
		}, 15*time.Second)
		if err != nil {
			a.mu.Lock()
			a.phoneSent = false
			a.mu.Unlock()
		}
		return
	}
	if useQR && !qrSent {
		a.mu.Lock()
		a.qrSent = true
		a.mu.Unlock()
		_, _ = a.send(map[string]any{
			"@type":          "requestQrCodeAuthentication",
			"other_user_ids": []int64{},
		}, 15*time.Second)
	}
}

func (a *TDLibAdapter) send(req map[string]any, timeout time.Duration) (map[string]any, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	extraBytes := make([]byte, 8)
	_, _ = rand.Read(extraBytes)
	extra := hex.EncodeToString(extraBytes)
	req["@extra"] = extra
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ch := make(chan map[string]any, 1)
	a.mu.Lock()
	if a.closed.Load() || a.client == nil {
		a.mu.Unlock()
		return nil, errors.New("tdlib not started")
	}
	cl := a.client
	a.pending[extra] = ch
	cs := C.CString(string(data))
	C.og_td_send(cl, cs)
	C.free(unsafe.Pointer(cs))
	a.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if str(resp["@type"]) == "error" {
			code := int(num(resp["code"]))
			msg := str(resp["message"])
			if code == 420 {
				wait := 30 * time.Second
				if p := asMap(resp["parameters"]); p != nil {
					if ra, ok := p["retry_after"].(float64); ok && ra > 0 {
						wait = time.Duration(ra) * time.Second
					}
				}
				return nil, &adapters.RateLimitError{RetryAfter: wait, Operation: str(req["@type"]), Reason: msg}
			}
			if code == 401 {
				return nil, adapters.ErrNotAuthenticated
			}
			return nil, fmt.Errorf("tdlib %s: %d %s", str(req["@type"]), code, msg)
		}
		return resp, nil
	case <-timer.C:
		a.mu.Lock()
		delete(a.pending, extra)
		a.mu.Unlock()
		return nil, fmt.Errorf("tdlib %s: timeout", str(req["@type"]))
	}
}

// --- JSON helpers ---

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	}
	return 0
}

func boolean(v any) bool {
	b, _ := v.(bool)
	return b
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func parseUser(u map[string]any) userCache {
	name := strings.TrimSpace(str(u["first_name"]) + " " + str(u["last_name"]))
	if name == "" {
		name = "User " + strconv.FormatInt(int64(num(u["id"])), 10)
	}
	uc := userCache{Name: name, Phone: str(u["phone_number"])}
	if us := asMap(u["usernames"]); us != nil {
		if active := list(us["active_usernames"]); len(active) > 0 {
			uc.Username = str(active[0])
		}
	}
	if typ := asMap(u["type"]); typ != nil && str(typ["@type"]) == "userTypeBot" {
		uc.IsBot = true
	}
	return uc
}

// --- Auth ---

func (a *TDLibAdapter) SubmitCode(ctx context.Context, code string) error {
	code = strings.TrimSpace(code)
	a.mu.Lock()
	email := a.emailAuth
	a.mu.Unlock()
	var req map[string]any
	if email {
		req = map[string]any{
			"@type": "checkAuthenticationEmailCode",
			"code": map[string]any{
				"@type": "emailAddressAuthenticationCode",
				"code":  code,
			},
		}
	} else {
		req = map[string]any{"@type": "checkAuthenticationCode", "code": code}
	}
	_, err := a.send(req, 20*time.Second)
	return err
}

func (a *TDLibAdapter) SubmitPassword(ctx context.Context, password string) error {
	_, err := a.send(map[string]any{"@type": "checkAuthenticationPassword", "password": password}, 20*time.Second)
	return err
}

func (a *TDLibAdapter) RequestQR(ctx context.Context) (string, error) {
	a.mu.Lock()
	link := a.qrLink
	state := a.authState
	sent := a.qrSent
	a.mu.Unlock()
	if link != "" {
		return link, nil
	}
	if state == adapters.AuthReady {
		return "", errors.New("account is already authorized")
	}
	if !sent {
		a.mu.Lock()
		a.qrSent = true
		a.mu.Unlock()
		if _, err := a.send(map[string]any{
			"@type":          "requestQrCodeAuthentication",
			"other_user_ids": []int64{},
		}, 15*time.Second); err != nil {
			a.mu.Lock()
			a.qrSent = false
			a.mu.Unlock()
			return "", err
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		a.mu.Lock()
		link = a.qrLink
		a.mu.Unlock()
		if link != "" {
			return link, nil
		}
	}
	return "", errors.New("telegram did not return a QR link; check the account status and try again")
}

func (a *TDLibAdapter) SubmitQR(ctx context.Context, token string) error {
	return errors.New("QR login is confirmed on the phone; scan the link or open it on the phone")
}

func (a *TDLibAdapter) Logout(ctx context.Context) error {
	_, err := a.send(map[string]any{"@type": "logOut"}, 15*time.Second)
	if err == nil {
		a.setState(adapters.AuthUnauthenticated)
	}
	return err
}

func (a *TDLibAdapter) HealthCheck(ctx context.Context) error {
	if a.AuthState() != adapters.AuthReady {
		return adapters.ErrNotAuthenticated
	}
	_, err := a.send(map[string]any{"@type": "getMe"}, 8*time.Second)
	return err
}

// --- Account / users ---

func (a *TDLibAdapter) loadMe(ctx context.Context) (adapters.AccountInfo, error) {
	res, err := a.send(map[string]any{"@type": "getMe"}, 10*time.Second)
	if err != nil {
		return adapters.AccountInfo{}, err
	}
	uc := parseUser(res)
	info := adapters.AccountInfo{
		ID:          a.accountID,
		Messenger:   "telegram",
		DisplayName: uc.Name,
		Username:    uc.Username,
		Phone:       uc.Phone,
		IsBot:       uc.IsBot,
	}
	a.mu.Lock()
	a.me = info
	a.users[int64(num(res["id"]))] = uc
	a.mu.Unlock()
	return info, nil
}

func (a *TDLibAdapter) GetAccountInfo(ctx context.Context) (adapters.AccountInfo, error) {
	a.mu.Lock()
	me := a.me
	a.mu.Unlock()
	if me.ID != "" {
		return me, nil
	}
	if a.AuthState() != adapters.AuthReady {
		return adapters.AccountInfo{}, adapters.ErrNotAuthenticated
	}
	return a.loadMe(ctx)
}

func (a *TDLibAdapter) userName(uid int64) string {
	if uid == 0 {
		return ""
	}
	a.mu.Lock()
	uc, ok := a.users[uid]
	a.mu.Unlock()
	if ok {
		return uc.Name
	}
	return ""
}

func (a *TDLibAdapter) prefetchUsers(ids map[int64]bool) {
	count := 0
	for uid := range ids {
		if uid == 0 || count >= 20 {
			continue
		}
		a.mu.Lock()
		_, ok := a.users[uid]
		a.mu.Unlock()
		if ok {
			continue
		}
		count++
		res, err := a.send(map[string]any{"@type": "getUser", "user_id": uid}, 8*time.Second)
		if err != nil {
			continue
		}
		uc := parseUser(res)
		a.mu.Lock()
		a.users[uid] = uc
		a.mu.Unlock()
	}
}

func (a *TDLibAdapter) chatTitle(cid int64) string {
	a.mu.Lock()
	c, ok := a.chats[cid]
	a.mu.Unlock()
	if ok && c.Title != "" {
		return c.Title
	}
	return strconv.FormatInt(cid, 10)
}

// --- Chats ---

func (a *TDLibAdapter) mapChat(m map[string]any) adapters.Chat {
	id := int64(num(m["id"]))
	chat := adapters.Chat{
		ID:        strconv.FormatInt(id, 10),
		AccountID: a.accountID,
		Messenger: "telegram",
		Title:     str(m["title"]),
		Type:      "chat",
	}
	if typ := asMap(m["type"]); typ != nil {
		switch str(typ["@type"]) {
		case "chatTypePrivate":
			chat.Type = "private"
			uid := int64(num(typ["user_id"]))
			a.mu.Lock()
			if uc, ok := a.users[uid]; ok {
				if chat.Title == "" {
					chat.Title = uc.Name
				}
				chat.Username = uc.Username
			}
			a.mu.Unlock()
		case "chatTypeBasicGroup":
			chat.Type = "basic_group"
		case "chatTypeSupergroup":
			chat.Type = "supergroup"
			if boolean(typ["is_channel"]) {
				chat.Type = "channel"
			}
		case "chatTypeSecret":
			chat.Type = "secret"
		default:
			chat.Type = strings.ToLower(strings.TrimPrefix(str(typ["@type"]), "chatType"))
		}
	}
	chat.UnreadCount = int(num(m["unread_count"]))
	if lm := asMap(m["last_message"]); lm != nil {
		chat.LastMessageDate = int64(num(lm["date"]))
	}
	for _, raw := range list(m["positions"]) {
		if p := asMap(raw); p != nil && boolean(p["is_pinned"]) {
			chat.Pinned = true
		}
	}
	for _, raw := range list(m["chat_lists"]) {
		if l := asMap(raw); l != nil && str(l["@type"]) == "chatListArchive" {
			chat.Archived = true
		}
	}
	return chat
}

func (a *TDLibAdapter) GetChat(ctx context.Context, chatID string) (adapters.Chat, error) {
	id, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return adapters.Chat{}, fmt.Errorf("invalid chat id")
	}
	full, err := a.send(map[string]any{"@type": "getChat", "chat_id": id}, 10*time.Second)
	if err != nil {
		return adapters.Chat{}, err
	}
	chat := a.mapChat(full)
	// A private chat title is the user's display name; fetch it if needed.
	if typ := asMap(full["type"]); typ != nil && str(typ["@type"]) == "chatTypePrivate" && chat.Title == "" {
		uid := int64(num(typ["user_id"]))
		a.prefetchUsers(map[int64]bool{uid: true})
		chat.Title = a.userName(uid)
	}
	a.mu.Lock()
	a.chats[id] = chat
	a.mu.Unlock()
	return chat, nil
}

func (a *TDLibAdapter) ListChats(ctx context.Context, limit int, offset int) ([]adapters.Chat, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	want := limit + offset
	if want > 100 {
		want = 100
	}
	_, _ = a.send(map[string]any{
		"@type":     "loadChats",
		"chat_list": map[string]any{"@type": "chatListMain"},
		"limit":     want,
	}, 10*time.Second)
	res, err := a.send(map[string]any{
		"@type":     "getChats",
		"chat_list": map[string]any{"@type": "chatListMain"},
		"limit":     want,
	}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	ids := list(res["chat_ids"])
	if offset >= len(ids) {
		return []adapters.Chat{}, nil
	}
	ids = ids[offset:]
	if len(ids) > limit {
		ids = ids[:limit]
	}
	out := make([]adapters.Chat, 0, len(ids))
	unknownUsers := map[int64]bool{}
	for _, rawID := range ids {
		chatID := int64(num(rawID))
		var full map[string]any
		a.mu.Lock()
		if cached, ok := a.chats[chatID]; ok && cached.Title != "" {
			out = append(out, cached)
			a.mu.Unlock()
			continue
		}
		a.mu.Unlock()
		var err error
		full, err = a.send(map[string]any{"@type": "getChat", "chat_id": chatID}, 10*time.Second)
		if err != nil || full == nil {
			continue
		}
		if typ := asMap(full["type"]); typ != nil && str(typ["@type"]) == "chatTypePrivate" {
			uid := int64(num(typ["user_id"]))
			if a.userName(uid) == "" && uid != 0 {
				unknownUsers[uid] = true
			}
		}
		chat := a.mapChat(full)
		a.mu.Lock()
		a.chats[chatID] = chat
		a.mu.Unlock()
		out = append(out, chat)
	}
	if len(unknownUsers) > 0 {
		a.prefetchUsers(unknownUsers)
		for i := range out {
			if out[i].Type == "private" && out[i].Title == "" {
				id, _ := strconv.ParseInt(out[i].ID, 10, 64)
				if full, err := a.send(map[string]any{"@type": "getChat", "chat_id": id}, 5*time.Second); err == nil {
					// Title was empty in cache; try again after user prefetch.
					_ = full
				}
			}
		}
	}
	return out, nil
}

// --- Messages ---

func (a *TDLibAdapter) mapMessage(chatID string, m map[string]any) adapters.Message {
	id := int64(num(m["id"]))
	msg := adapters.Message{
		ID:         strconv.FormatInt(id, 10),
		ChatID:     chatID,
		AccountID:  a.accountID,
		Messenger:  "telegram",
		Date:       int64(num(m["date"])),
		EditDate:   int64(num(m["edit_date"])),
		IsOutgoing: boolean(m["is_outgoing"]),
		Pinned:     boolean(m["is_pinned"]),
	}
	if sc := asMap(m["sender_id"]); sc != nil {
		switch str(sc["@type"]) {
		case "messageSenderUser":
			uid := int64(num(sc["user_id"]))
			msg.SenderID = strconv.FormatInt(uid, 10)
			if msg.IsOutgoing {
				a.mu.Lock()
				if a.me.DisplayName != "" {
					msg.SenderName = a.me.DisplayName
				}
				a.mu.Unlock()
			}
			if msg.SenderName == "" {
				msg.SenderName = a.userName(uid)
			}
		case "messageSenderChat":
			cid := int64(num(sc["chat_id"]))
			msg.SenderID = strconv.FormatInt(cid, 10)
			msg.SenderName = a.chatTitle(cid)
		}
	}
	if rt := asMap(m["reply_to"]); rt != nil {
		if rid := int64(num(rt["message_id"])); rid != 0 {
			msg.ReplyToID = strconv.FormatInt(rid, 10)
		}
	}
	if fi := asMap(m["forward_info"]); fi != nil {
		if origin := asMap(fi["origin"]); origin != nil {
			switch str(origin["@type"]) {
			case "messageOriginUser":
				uid := int64(num(origin["sender_user_id"]))
				msg.ForwardedFrom = a.userName(uid)
				if msg.ForwardedFrom == "" {
					msg.ForwardedFrom = strconv.FormatInt(uid, 10)
				}
			case "messageOriginHiddenUser":
				msg.ForwardedFrom = str(origin["sender_name"])
			case "messageOriginChat":
				msg.ForwardedFrom = a.chatTitle(int64(num(origin["sender_chat_id"])))
			case "messageOriginChannel":
				msg.ForwardedFrom = a.chatTitle(int64(num(origin["chat_id"])))
			}
		}
	}
	if topic := asMap(m["topic_id"]); topic != nil {
		switch str(topic["@type"]) {
		case "messageTopicForum":
			msg.TopicID = strconv.FormatInt(int64(num(topic["forum_topic_id"])), 10)
		case "messageTopicThread":
			msg.TopicID = strconv.FormatInt(int64(num(topic["message_thread_id"])), 10)
		}
	}
	if content := asMap(m["content"]); content != nil {
		switch str(content["@type"]) {
		case "messageText":
			if ft := asMap(content["text"]); ft != nil {
				msg.Text = str(ft["text"])
			}
		case "messagePhoto":
			msg.Text = captionText(content)
			if photo := asMap(content["photo"]); photo != nil {
				var best map[string]any
				bestArea := -1
				for _, raw := range list(photo["sizes"]) {
					sz := asMap(raw)
					if sz == nil {
						continue
					}
					area := int(num(sz["width"])) * int(num(sz["height"]))
					if area > bestArea {
						bestArea = area
						best = sz
					}
				}
				if best != nil {
					if att, ok := fileAtt(asMap(best["photo"]), "photo", "", "image/jpeg", int(num(best["width"])), int(num(best["height"]))); ok {
						msg.Attachments = append(msg.Attachments, att)
					}
				}
			}
		case "messageDocument":
			msg.Text = captionText(content)
			if doc := asMap(content["document"]); doc != nil {
				if att, ok := fileAtt(asMap(doc["document"]), "document", str(doc["file_name"]), str(doc["mime_type"]), 0, 0); ok {
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		case "messageAnimation":
			msg.Text = captionText(content)
			if an := asMap(content["animation"]); an != nil {
				if att, ok := fileAtt(asMap(an["animation"]), "animation", str(an["file_name"]), str(an["mime_type"]), int(num(an["width"])), int(num(an["height"]))); ok {
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		case "messageVideo":
			msg.Text = captionText(content)
			if v := asMap(content["video"]); v != nil {
				if att, ok := fileAtt(asMap(v["video"]), "video", str(v["file_name"]), str(v["mime_type"]), int(num(v["width"])), int(num(v["height"]))); ok {
					att.Duration = int(num(v["duration"]))
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		case "messageAudio":
			msg.Text = captionText(content)
			if au := asMap(content["audio"]); au != nil {
				if att, ok := fileAtt(asMap(au["audio"]), "audio", str(au["file_name"]), str(au["mime_type"]), 0, 0); ok {
					att.Duration = int(num(au["duration"]))
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		case "messageVoiceNote":
			msg.Text = captionText(content)
			if vn := asMap(content["voice_note"]); vn != nil {
				if att, ok := fileAtt(asMap(vn["voice"]), "voice", "voice.ogg", str(vn["mime_type"]), 0, 0); ok {
					att.Duration = int(num(vn["duration"]))
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		case "messageVideoNote":
			if vn := asMap(content["video_note"]); vn != nil {
				if att, ok := fileAtt(asMap(vn["video"]), "video_note", "video_note.mp4", "video/mp4", int(num(vn["length"])), int(num(vn["length"]))); ok {
					att.Duration = int(num(vn["duration"]))
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		case "messageSticker":
			if st := asMap(content["sticker"]); st != nil {
				if att, ok := fileAtt(asMap(st["sticker"]), "sticker", "sticker.webp", "image/webp", int(num(st["width"])), int(num(st["height"]))); ok {
					msg.Attachments = append(msg.Attachments, att)
				}
			}
		default:
			// Unknown content types still expose text when a caption-like field exists.
			msg.Text = captionText(content)
		}
	}
	if ii := asMap(m["interaction_info"]); ii != nil {
		if rr := asMap(ii["reactions"]); rr != nil {
			for _, raw := range list(rr["reactions"]) {
				r := asMap(raw)
				if r == nil {
					continue
				}
				if emoji := reactionEmoji(asMap(r["type"])); emoji != "" {
					msg.Reactions = append(msg.Reactions, adapters.Reaction{Emoji: emoji, Count: int(num(r["total_count"]))})
				}
			}
		}
	}
	return msg
}

func captionText(content map[string]any) string {
	if c := asMap(content["caption"]); c != nil {
		return str(c["text"])
	}
	return ""
}

func reactionEmoji(rt map[string]any) string {
	if rt == nil {
		return ""
	}
	switch str(rt["@type"]) {
	case "reactionTypeEmoji":
		return str(rt["emoji"])
	case "reactionTypeCustomEmoji":
		return str(rt["custom_emoji_id"])
	case "reactionTypePaid":
		return "⭐"
	}
	return ""
}

func fileAtt(f map[string]any, typ, fileName, mime string, w, h int) (adapters.Attachment, bool) {
	if f == nil {
		return adapters.Attachment{}, false
	}
	id := int64(num(f["id"]))
	if id == 0 {
		return adapters.Attachment{}, false
	}
	sid := strconv.FormatInt(id, 10)
	if fileName == "" {
		fileName = typ + "_" + sid
	}
	if mime == "" {
		mime = "application/octet-stream"
	}
	return adapters.Attachment{
		ID:        sid,
		Type:      typ,
		FileName:  fileName,
		MimeType:  mime,
		SizeBytes: int64(num(f["size"])),
		RemoteID:  sid,
		Width:     w,
		Height:    h,
	}, true
}

func (a *TDLibAdapter) collectUnknownSenders(raws []any) map[int64]bool {
	unknown := map[int64]bool{}
	for _, raw := range raws {
		m := asMap(raw)
		if m == nil {
			continue
		}
		sc := asMap(m["sender_id"])
		if sc != nil && str(sc["@type"]) == "messageSenderUser" {
			uid := int64(num(sc["user_id"]))
			if uid != 0 && a.userName(uid) == "" {
				unknown[uid] = true
			}
		}
	}
	return unknown
}

func (a *TDLibAdapter) mapMessageList(chatID string, raws []any) []adapters.Message {
	unknown := a.collectUnknownSenders(raws)
	if len(unknown) > 0 {
		a.prefetchUsers(unknown)
	}
	out := make([]adapters.Message, 0, len(raws))
	for _, raw := range raws {
		m := asMap(raw)
		if m == nil {
			continue
		}
		out = append(out, a.mapMessage(chatID, m))
	}
	return out
}

func (a *TDLibAdapter) GetHistory(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	id, err := strconv.ParseInt(req.ChatID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid chat id")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	fromID := int64(0)
	if req.BeforeID != "" {
		if parsed, err := strconv.ParseInt(req.BeforeID, 10, 64); err == nil {
			fromID = parsed
		}
	}
	res, err := a.send(map[string]any{
		"@type":           "getChatHistory",
		"chat_id":         id,
		"from_message_id": fromID,
		"offset":          0,
		"limit":           limit,
		"only_local":      false,
	}, 20*time.Second)
	if err != nil {
		return nil, err
	}
	msgs := a.mapMessageList(req.ChatID, list(res["messages"]))
	if !req.DateFrom.IsZero() || !req.DateTo.IsZero() {
		filtered := msgs[:0]
		for _, m := range msgs {
			ts := time.Unix(m.Date, 0)
			if !req.DateFrom.IsZero() && ts.Before(req.DateFrom) {
				continue
			}
			if !req.DateTo.IsZero() && ts.After(req.DateTo) {
				continue
			}
			filtered = append(filtered, m)
		}
		msgs = filtered
	}
	return msgs, nil
}

func (a *TDLibAdapter) SearchMessages(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	id, err := strconv.ParseInt(req.ChatID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid chat id")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	res, err := a.send(map[string]any{
		"@type":           "searchChatMessages",
		"chat_id":         id,
		"topic_id":        nil,
		"query":           req.Query,
		"sender_id":       nil,
		"from_message_id": int64(0),
		"offset":          0,
		"limit":           limit,
		"filter":          map[string]any{"@type": "searchMessagesFilterEmpty"},
	}, 20*time.Second)
	if err != nil {
		return nil, err
	}
	return a.mapMessageList(req.ChatID, list(res["messages"])), nil
}

func (a *TDLibAdapter) GetMessage(ctx context.Context, chatID, messageID string) (adapters.Message, error) {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid chat id")
	}
	mid, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid message id")
	}
	res, err := a.send(map[string]any{"@type": "getMessage", "chat_id": cid, "message_id": mid}, 15*time.Second)
	if err != nil {
		return adapters.Message{}, err
	}
	a.mapMessageList(chatID, []any{res}) // prefetch sender name if unknown
	return a.mapMessage(chatID, res), nil
}

// --- Sending ---

func formattedText(text string) map[string]any {
	return map[string]any{"@type": "formattedText", "text": text, "entities": []any{}}
}

func (a *TDLibAdapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	chatID, err := strconv.ParseInt(req.ChatID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid chat id")
	}
	var content map[string]any
	var cleanup string
	if len(req.AttachmentData) == 0 {
		content = map[string]any{
			"@type":                "inputMessageText",
			"text":                 formattedText(req.Text),
			"link_preview_options": nil,
			"clear_draft":          true,
		}
	} else {
		mime := strings.ToLower(strings.TrimSpace(req.AttachmentMime))
		if mime == "" {
			mime = http.DetectContentType(req.AttachmentData)
		}
		mime = strings.Split(mime, ";")[0]
		ext := guessExt(mime, req.AttachmentName)
		tmpDir := filepath.Join(a.cfg.DatabaseDir, "outgoing")
		if err := os.MkdirAll(tmpDir, 0o700); err != nil {
			return adapters.Message{}, err
		}
		f, err := os.CreateTemp(tmpDir, "send-*"+ext)
		if err != nil {
			return adapters.Message{}, err
		}
		tmpPath := f.Name()
		cleanup = tmpPath
		_ = os.Chmod(tmpPath, 0o600)
		if _, err := f.Write(req.AttachmentData); err != nil {
			f.Close()
			os.Remove(tmpPath)
			return adapters.Message{}, err
		}
		if err := f.Close(); err != nil {
			os.Remove(tmpPath)
			return adapters.Message{}, err
		}
		inputFile := map[string]any{"@type": "inputFileLocal", "path": tmpPath}
		caption := formattedText(req.Text)
		isPhoto := strings.HasPrefix(mime, "image/") && mime != "image/gif"
		if isPhoto {
			content = map[string]any{
				"@type": "inputMessagePhoto",
				"photo": map[string]any{
					"@type":                  "inputPhoto",
					"photo":                  inputFile,
					"thumbnail":              nil,
					"video":                  nil,
					"added_sticker_file_ids": []int32{},
					"width":                  0,
					"height":                 0,
				},
				"caption":                  caption,
				"show_caption_above_media": false,
				"self_destruct_type":       nil,
				"has_spoiler":              false,
			}
		} else {
			content = map[string]any{
				"@type": "inputMessageDocument",
				"document": map[string]any{
					"@type":                          "inputDocument",
					"document":                       inputFile,
					"thumbnail":                      nil,
					"disable_content_type_detection": false,
				},
				"caption": caption,
			}
		}
	}
	if cleanup != "" {
		defer os.Remove(cleanup)
	}
	params := map[string]any{
		"@type":                 "sendMessage",
		"chat_id":               chatID,
		"topic_id":              nil,
		"reply_to":              nil,
		"options":               nil,
		"reply_markup":          nil,
		"input_message_content": content,
	}
	if req.ReplyToID != "" {
		if rid, err := strconv.ParseInt(req.ReplyToID, 10, 64); err == nil && rid != 0 {
			params["reply_to"] = map[string]any{
				"@type":             "inputMessageReplyToMessage",
				"message_id":        rid,
				"quote":             nil,
				"checklist_task_id": 0,
				"poll_option_id":    "",
			}
		}
	}
	res, err := a.send(params, 30*time.Second)
	if err != nil {
		return adapters.Message{}, err
	}
	msg := a.mapMessage(req.ChatID, res)
	if msg.Text == "" && len(msg.Attachments) == 0 && req.Text != "" {
		msg.Text = req.Text
	}
	msg.ChatID = req.ChatID
	msg.IsOutgoing = true
	if msg.ID == "0" && cleanup == "" && req.Text != "" {
		msg.Text = req.Text
	}
	return msg, nil
}

func guessExt(mime, name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 && len(name)-i <= 6 {
		return strings.ToLower(name[i:])
	}
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	return ".bin"
}

func (a *TDLibAdapter) EditMessage(ctx context.Context, chatID, messageID, text string) (adapters.Message, error) {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid chat id")
	}
	mid, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid message id")
	}
	res, err := a.send(map[string]any{
		"@type":        "editMessageText",
		"chat_id":      cid,
		"message_id":   mid,
		"reply_markup": nil,
		"input_message_content": map[string]any{
			"@type":                "inputMessageText",
			"text":                 formattedText(text),
			"link_preview_options": nil,
			"clear_draft":          false,
		},
	}, 15*time.Second)
	if err != nil {
		return adapters.Message{}, err
	}
	msg := a.mapMessage(chatID, res)
	if msg.ID == "0" {
		msg = adapters.Message{ID: messageID, ChatID: chatID, AccountID: a.accountID, Messenger: "telegram", Text: text}
	}
	return msg, nil
}

func (a *TDLibAdapter) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid chat id")
	}
	mid, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid message id")
	}
	_, err = a.send(map[string]any{
		"@type":       "deleteMessages",
		"chat_id":     cid,
		"message_ids": []int64{mid},
		"revoke":      true,
	}, 15*time.Second)
	return err
}

func (a *TDLibAdapter) ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (adapters.Message, error) {
	from, err := strconv.ParseInt(fromChatID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid chat id")
	}
	to, err := strconv.ParseInt(toChatID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid chat id")
	}
	mid, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return adapters.Message{}, fmt.Errorf("invalid message id")
	}
	res, err := a.send(map[string]any{
		"@type":          "forwardMessages",
		"chat_id":        to,
		"topic_id":       nil,
		"from_chat_id":   from,
		"message_ids":    []int64{mid},
		"options":        nil,
		"send_copy":      false,
		"remove_caption": false,
	}, 20*time.Second)
	if err != nil {
		return adapters.Message{}, err
	}
	if msgs := list(res["messages"]); len(msgs) > 0 {
		if first := asMap(msgs[0]); first != nil {
			return a.mapMessage(toChatID, first), nil
		}
	}
	return adapters.Message{}, errors.New("tdlib forwardMessages returned no message")
}

func (a *TDLibAdapter) AddReaction(ctx context.Context, chatID, messageID, emoji string) error {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid chat id")
	}
	mid, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid message id")
	}
	emoji = strings.TrimSpace(emoji)
	if emoji == "" {
		return errors.New("emoji required")
	}
	_, err = a.send(map[string]any{
		"@type":                   "addMessageReaction",
		"chat_id":                 cid,
		"message_id":              mid,
		"reaction_type":           map[string]any{"@type": "reactionTypeEmoji", "emoji": emoji},
		"is_big":                  false,
		"update_recent_reactions": true,
	}, 15*time.Second)
	return err
}

func (a *TDLibAdapter) RemoveReaction(ctx context.Context, chatID, messageID string) error {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid chat id")
	}
	mid, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid message id")
	}
	res, err := a.send(map[string]any{"@type": "getMessage", "chat_id": cid, "message_id": mid}, 10*time.Second)
	if err != nil {
		return err
	}
	ii := asMap(res["interaction_info"])
	if ii == nil {
		return nil
	}
	rr := asMap(ii["reactions"])
	if rr == nil {
		return nil
	}
	var chosen map[string]any
	for _, raw := range list(rr["reactions"]) {
		r := asMap(raw)
		if r != nil && boolean(r["is_chosen"]) {
			chosen = r
			break
		}
	}
	if chosen == nil {
		return nil
	}
	rt := asMap(chosen["type"])
	if rt == nil {
		return nil
	}
	if str(rt["@type"]) != "reactionTypeEmoji" {
		return adapters.ErrUnsupported
	}
	_, err = a.send(map[string]any{
		"@type":         "removeMessageReaction",
		"chat_id":       cid,
		"message_id":    mid,
		"reaction_type": map[string]any{"@type": "reactionTypeEmoji", "emoji": str(rt["emoji"])},
	}, 15*time.Second)
	return err
}

func (a *TDLibAdapter) MarkAsRead(ctx context.Context, chatID string) error {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid chat id")
	}
	full, err := a.send(map[string]any{"@type": "getChat", "chat_id": cid}, 10*time.Second)
	if err != nil {
		return err
	}
	lm := asMap(full["last_message"])
	if lm == nil {
		return nil
	}
	lastID := int64(num(lm["id"]))
	if lastID == 0 {
		return nil
	}
	_, err = a.send(map[string]any{
		"@type":       "viewMessages",
		"chat_id":     cid,
		"message_ids": []int64{lastID},
		"source":      map[string]any{"@type": "messageSourceChatHistory"},
		"force_read":  true,
	}, 10*time.Second)
	return err
}

// --- Members / contacts ---

func (a *TDLibAdapter) GetChatMembers(ctx context.Context, chatID string, limit int) ([]adapters.Member, error) {
	cid, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid chat id")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	full, err := a.send(map[string]any{"@type": "getChat", "chat_id": cid}, 10*time.Second)
	if err != nil {
		return nil, err
	}
	typ := asMap(full["type"])
	if typ == nil {
		return nil, adapters.ErrUnsupported
	}
	switch str(typ["@type"]) {
	case "chatTypePrivate":
		uid := int64(num(typ["user_id"]))
		res, err := a.send(map[string]any{"@type": "getUser", "user_id": uid}, 10*time.Second)
		if err != nil {
			return nil, err
		}
		uc := parseUser(res)
		a.mu.Lock()
		a.users[uid] = uc
		a.mu.Unlock()
		return []adapters.Member{{ID: strconv.FormatInt(uid, 10), Name: uc.Name, Role: "member", Status: "member"}}, nil
	case "chatTypeSupergroup":
		sgID := int64(num(typ["supergroup_id"]))
		res, err := a.send(map[string]any{
			"@type":         "getSupergroupMembers",
			"supergroup_id": sgID,
			"filter":        map[string]any{"@type": "supergroupMembersFilterRecent"},
			"offset":        0,
			"limit":         limit,
		}, 15*time.Second)
		if err != nil {
			return nil, err
		}
		raws := list(res["members"])
		unknown := map[int64]bool{}
		for _, raw := range raws {
			m := asMap(raw)
			if m == nil {
				continue
			}
			mid := asMap(m["member_id"])
			if mid != nil && str(mid["@type"]) == "messageSenderUser" {
				uid := int64(num(mid["user_id"]))
				if a.userName(uid) == "" && uid != 0 {
					unknown[uid] = true
				}
			}
		}
		if len(unknown) > 0 {
			a.prefetchUsers(unknown)
		}
		out := make([]adapters.Member, 0, len(raws))
		for _, raw := range raws {
			m := asMap(raw)
			if m == nil {
				continue
			}
			member := adapters.Member{}
			if mid := asMap(m["member_id"]); mid != nil {
				switch str(mid["@type"]) {
				case "messageSenderUser":
					uid := int64(num(mid["user_id"]))
					member.ID = strconv.FormatInt(uid, 10)
					member.Name = a.userName(uid)
				case "messageSenderChat":
					mc := int64(num(mid["chat_id"]))
					member.ID = strconv.FormatInt(mc, 10)
					member.Name = a.chatTitle(mc)
				}
			}
			if st := asMap(m["status"]); st != nil {
				statusType := strings.TrimPrefix(str(st["@type"]), "chatMemberStatus")
				role := strings.ToLower(statusType)
				if role == "" {
					role = "member"
				}
				member.Role = role
				member.Status = statusType
			}
			if member.Name == "" {
				member.Name = member.ID
			}
			out = append(out, member)
		}
		return out, nil
	default:
		return nil, adapters.ErrUnsupported
	}
}

func (a *TDLibAdapter) GetContacts(ctx context.Context, limit int) ([]adapters.Contact, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	res, err := a.send(map[string]any{"@type": "getContacts"}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	ids := list(res["user_ids"])
	out := make([]adapters.Contact, 0, len(ids))
	for _, raw := range ids {
		if len(out) >= limit {
			break
		}
		uid := int64(num(raw))
		if uid == 0 {
			continue
		}
		res, err := a.send(map[string]any{"@type": "getUser", "user_id": uid}, 8*time.Second)
		if err != nil {
			continue
		}
		uc := parseUser(res)
		a.mu.Lock()
		a.users[uid] = uc
		a.mu.Unlock()
		out = append(out, adapters.Contact{
			ID:       strconv.FormatInt(uid, 10),
			Name:     uc.Name,
			Username: uc.Username,
			Phone:    uc.Phone,
		})
	}
	return out, nil
}

// --- Attachments ---

func (a *TDLibAdapter) DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, adapters.Attachment, error) {
	fileID64, err := strconv.ParseInt(strings.TrimSpace(attachmentID), 10, 32)
	if err != nil || fileID64 <= 0 {
		return nil, adapters.Attachment{}, fmt.Errorf("invalid attachment id")
	}
	fileID := int32(fileID64)
	att := adapters.Attachment{ID: attachmentID, Type: "file", FileName: "attachment_" + attachmentID, MimeType: "application/octet-stream", RemoteID: attachmentID}
	if msg, err := a.GetMessage(ctx, chatID, messageID); err == nil {
		for _, candidate := range msg.Attachments {
			if candidate.ID == attachmentID {
				att = candidate
				break
			}
		}
	}
	res, err := a.send(map[string]any{
		"@type":       "downloadFile",
		"file_id":     fileID,
		"priority":    1,
		"offset":      0,
		"limit":       0,
		"synchronous": true,
	}, 60*time.Second)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if res == nil {
		return nil, adapters.Attachment{}, errors.New("tdlib downloadFile returned no file")
	}
	// Poll via getFile if the synchronous response is not complete yet.
	local := asMap(res["local"])
	if local == nil || !boolean(local["is_downloading_completed"]) || str(local["path"]) == "" {
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return nil, adapters.Attachment{}, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			fres, ferr := a.send(map[string]any{"@type": "getFile", "file_id": fileID}, 10*time.Second)
			if ferr != nil || fres == nil {
				continue
			}
			res = fres
			local = asMap(res["local"])
			if local != nil && boolean(local["is_downloading_completed"]) && str(local["path"]) != "" {
				break
			}
		}
	}
	if local == nil || !boolean(local["is_downloading_completed"]) {
		return nil, adapters.Attachment{}, errors.New("tdlib: attachment download did not complete")
	}
	path := str(local["path"])
	if path == "" {
		return nil, adapters.Attachment{}, errors.New("tdlib: attachment has no local path")
	}
	root := filepath.Clean(a.cfg.FilesDir)
	clean := filepath.Clean(path)
	if rel, err := filepath.Rel(root, clean); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil, adapters.Attachment{}, errors.New("tdlib: attachment path outside files directory")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, adapters.Attachment{}, errors.New("attachment exceeds size limit")
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, adapters.Attachment{}, errors.New("attachment exceeds size limit")
	}
	if att.SizeBytes == 0 {
		att.SizeBytes = int64(len(data))
	}
	if att.FileName == "" {
		att.FileName = filepath.Base(clean)
	}
	return data, att, nil
}
