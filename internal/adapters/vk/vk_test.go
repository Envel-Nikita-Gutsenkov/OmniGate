package vk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"private-gateway/internal/adapters"
)

type mockVK struct {
	t      *testing.T
	server *httptest.Server

	mu               sync.Mutex
	sendForm         url.Values
	setLongPollForm  url.Values
	apiQueries       []string
	failAuth         bool
	failPoll         bool
	longPollDisabled bool
	pollServed       int
	imageServed      int
}

func newMockVK(t *testing.T) *mockVK {
	m := &mockVK{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc("/groups.getById", m.handleAPI(func(r *http.Request) string {
		if m.getFailAuth() {
			return `{"error":{"error_code":5,"error_msg":"User authorization failed"}}`
		}
		return `{"response":{"groups":[{"id":123,"name":"Test Community"}]}}`
	}))
	mux.HandleFunc("/groups.getLongPollServer", m.handleAPI(func(r *http.Request) string {
		m.mu.Lock()
		disabled := m.longPollDisabled
		m.mu.Unlock()
		if disabled {
			return `{"error":{"error_code":100,"error_msg":"One of the parameters specified was missing or invalid: longpoll for this group is not enabled."}}`
		}
		return fmt.Sprintf(`{"response":{"key":"lp-key","server":%q,"ts":"41"}}`, m.server.URL+"/poll")
	}))
	mux.HandleFunc("/groups.setLongPollSettings", m.handleAPI(func(r *http.Request) string {
		m.mu.Lock()
		m.setLongPollForm = r.PostForm
		m.longPollDisabled = false
		m.mu.Unlock()
		return `{"response":1}`
	}))
	mux.HandleFunc("/messages.getConversations", m.handleAPI(func(r *http.Request) string {
		return `{"response":{"count":2,"items":[
			{"conversation":{"peer":{"id":2000000005,"type":"chat"},"chat_settings":{"title":"Friends"},"last_message":{"id":10,"date":1700000100},"unread_count":2}},
			{"conversation":{"peer":{"id":1001,"type":"user"},"last_message":{"id":11,"date":1700000200},"unread_count":0}}
		],"profiles":[{"id":1001,"first_name":"Ivan","last_name":"Petrov"}],"groups":[]}}`
	}))
	mux.HandleFunc("/messages.getHistory", m.handleAPI(func(r *http.Request) string {
		return m.historyJSON()
	}))
	mux.HandleFunc("/messages.getById", m.handleAPI(func(r *http.Request) string {
		return `{"response":{"items":[` + m.messageJSON() + `],"profiles":[{"id":42,"first_name":"Anna","last_name":"Smirnova"}],"groups":[]}}`
	}))
	mux.HandleFunc("/messages.send", m.handleAPI(func(r *http.Request) string {
		m.mu.Lock()
		m.sendForm = r.PostForm
		m.mu.Unlock()
		return `{"response":555}`
	}))
	mux.HandleFunc("/messages.markAsRead", m.handleAPI(func(r *http.Request) string {
		return `{"response":1}`
	}))
	mux.HandleFunc("/poll", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		first := m.pollServed == 0
		m.pollServed++
		fail := m.failPoll
		m.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if first {
			ts := r.URL.Query().Get("ts")
			_, _ = io.WriteString(w, `{"ts":"42","updates":[
				{"type":"message_new","object":{"message":{"id":900,"date":1700000300,"peer_id":2000000005,"from_id":42,"text":"hello from vk"}}}
			]}`)
			_ = ts
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Millisecond):
			_, _ = io.WriteString(w, `{"ts":"42","updates":[]}`)
		}
	})
	mux.HandleFunc("/img.jpg", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.imageServed++
		m.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	})
	// Route method names without slash prefix via the custom handler below.
	root := http.NewServeMux()
	root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		// Normalize "/groups.getById" style paths for the mux above.
		if !strings.HasPrefix(r.URL.Path, "/poll") && !strings.HasPrefix(r.URL.Path, "/img.jpg") {
			m.mu.Lock()
			m.apiQueries = append(m.apiQueries, r.URL.RawQuery)
			m.mu.Unlock()
		}
		mux.ServeHTTP(w, r2)
	})
	m.server = httptest.NewServer(root)
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockVK) getFailAuth() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failAuth
}

func (m *mockVK) handleAPI(body func(r *http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.FormValue("access_token") == "" || r.FormValue("v") == "" {
			m.t.Errorf("API call %s missing access_token or v in form body", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body(r))
	}
}

func (m *mockVK) messageJSON() string {
	return fmt.Sprintf(`{"id":10,"date":1700000100,"peer_id":2000000005,"from_id":42,"text":"look","attachments":[
		{"type":"photo","photo":{"id":77,"owner_id":42,"sizes":[
			{"type":"s","url":%q,"width":100,"height":100},
			{"type":"x","url":%q,"width":800,"height":600}
		]}},
		{"type":"doc","doc":{"id":88,"owner_id":42,"title":"report","size":5,"ext":"txt","url":%q}}
	]}`, m.server.URL+"/img.jpg", m.server.URL+"/img.jpg", m.server.URL+"/img.jpg")
}

func (m *mockVK) historyJSON() string {
	return `{"response":{"count":1,"items":[` + m.messageJSON() + `],"profiles":[{"id":42,"first_name":"Anna","last_name":"Smirnova"}],"groups":[]}}`
}

func newTestAdapter(t *testing.T, m *mockVK) adapters.Adapter {
	t.Helper()
	a, err := New("vk-test", map[string]string{
		"access_token": "secret-token", "group_id": "123", "api_base": m.server.URL,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a
}

func TestOwnerManagerMessagesMarkedOutgoing(t *testing.T) {
	a := &Adapter{accountID: "vk-1", groupID: 100, groupName: "ai", ownerIDs: map[int64]bool{42: true}}
	ownerMsg := a.mapMessageLocked(vkMessage{ID: 1, PeerID: 2000000001, FromID: 42, Text: "ответ"}, nil)
	if !ownerMsg.IsOutgoing {
		t.Fatalf("manager message must be outgoing/owner: %+v", ownerMsg)
	}
	customerMsg := a.mapMessageLocked(vkMessage{ID: 2, PeerID: 2000000001, FromID: 99, Text: "вопрос"}, nil)
	if customerMsg.IsOutgoing {
		t.Fatalf("customer message must not be owner: %+v", customerMsg)
	}
	botMsg := a.mapMessageLocked(vkMessage{ID: 3, PeerID: 2000000001, FromID: -100, Text: "ответ бота"}, nil)
	if !botMsg.IsOutgoing {
		t.Fatalf("bot message must remain outgoing: %+v", botMsg)
	}
}

func TestParseOwnerIDs(t *testing.T) {
	ids := parseOwnerIDs("42, 77;bad 99")
	if !ids[42] || !ids[77] || !ids[99] || len(ids) != 3 {
		t.Fatalf("parseOwnerIDs = %v", ids)
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []map[string]string{
		{},
		{"access_token": "t"},
		{"access_token": "t", "group_id": "0"},
		{"access_token": "t", "group_id": "abc"},
		{"access_token": "t", "group_id": "1", "api_version": "5.x"},
		{"access_token": "t", "group_id": "1", "api_base": "ftp://example.com"},
	}
	for i, cfg := range cases {
		if _, err := New("acc", cfg); err == nil {
			t.Errorf("case %d: expected validation error for %v", i, cfg)
		}
	}
}

func TestStartListChatsHistorySendDownload(t *testing.T) {
	m := newMockVK(t)
	a := newTestAdapter(t, m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := a.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer a.Stop()
	if got := a.AuthState(); got != adapters.AuthReady {
		t.Fatalf("auth state = %s, want ready", got)
	}
	info, err := a.GetAccountInfo(ctx)
	if err != nil || info.DisplayName != "Test Community" || !info.IsBot {
		t.Fatalf("GetAccountInfo = %+v, %v", info, err)
	}

	chats, err := a.ListChats(ctx, 20, 0)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if len(chats) != 2 {
		t.Fatalf("chats = %d, want 2", len(chats))
	}
	if chats[0].ID != "2000000005" || chats[0].Type != "group" || chats[0].Title != "Friends" || chats[0].UnreadCount != 2 {
		t.Errorf("unexpected group chat: %+v", chats[0])
	}
	if chats[1].ID != "1001" || chats[1].Type != "private" || chats[1].Title != "Ivan Petrov" {
		t.Errorf("unexpected private chat: %+v", chats[1])
	}

	hist, err := a.GetHistory(ctx, adapters.HistoryRequest{ChatID: "2000000005", Limit: 10})
	if err != nil {
		t.Fatalf("GetHistory: %v", err)
	}
	if len(hist) != 1 || hist[0].SenderName != "Anna Smirnova" || len(hist[0].Attachments) != 2 {
		t.Fatalf("unexpected history: %+v", hist)
	}
	var photoID string
	for _, att := range hist[0].Attachments {
		if att.Type == "photo" {
			photoID = att.ID
			if att.Width != 800 || att.Height != 600 || att.MimeType != "image/jpeg" {
				t.Errorf("unexpected photo attachment: %+v", att)
			}
		}
		if att.Type == "document" && (att.FileName != "report.txt" || att.MimeType != "text/plain") {
			t.Errorf("unexpected doc attachment: %+v", att)
		}
	}
	if photoID != "photo_42_77" {
		t.Errorf("photo id = %q", photoID)
	}

	sent, err := a.SendMessage(ctx, adapters.SendRequest{ChatID: "2000000005", Text: "hi"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if sent.ID != "555" || !sent.IsOutgoing || sent.SenderID != "-123" {
		t.Errorf("unexpected sent message: %+v", sent)
	}
	m.mu.Lock()
	form := m.sendForm
	m.mu.Unlock()
	if form.Get("peer_id") != "2000000005" || form.Get("group_id") != "123" || form.Get("message") != "hi" {
		t.Errorf("unexpected send form: %v", form)
	}
	if form.Get("random_id") == "" || form.Get("random_id") == "0" {
		t.Errorf("expected non-zero random_id, got %q", form.Get("random_id"))
	}

	data, att, err := a.DownloadAttachment(ctx, "2000000005", "10", photoID, 1024)
	if err != nil {
		t.Fatalf("DownloadAttachment: %v", err)
	}
	if string(data) != "fake-jpeg-bytes" || att.RemoteID != "" || att.MimeType != "image/jpeg" {
		t.Errorf("unexpected download: %q %+v", string(data), att)
	}

	if _, _, err := a.DownloadAttachment(ctx, "2000000005", "10", photoID, 4); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("expected size limit error, got %v", err)
	}

	if _, err := a.SendMessage(ctx, adapters.SendRequest{ChatID: "2000000005", Text: "x", AttachmentName: "a.png", AttachmentData: []byte("x")}); !errors.Is(err, adapters.ErrUnsupported) {
		t.Errorf("expected unsupported attachment send, got %v", err)
	}

	if err := a.MarkAsRead(ctx, "2000000005"); err != nil {
		t.Errorf("MarkAsRead: %v", err)
	}

	// Observed update from Long Poll.
	deadline := time.Now().Add(2 * time.Second)
	var observed []adapters.Message
	for time.Now().Before(deadline) {
		_, msgs := a.(adapters.ObservedAdapter).DrainObserved()
		if len(msgs) > 0 {
			observed = msgs
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(observed) != 1 || observed[0].Text != "hello from vk" || observed[0].ChatID != "2000000005" || observed[0].ID != "900" {
		t.Fatalf("unexpected observed messages: %+v", observed)
	}

	// Token must never appear in API request URLs.
	m.mu.Lock()
	queries := append([]string(nil), m.apiQueries...)
	m.mu.Unlock()
	for _, q := range queries {
		if strings.Contains(q, "secret-token") || strings.Contains(q, "access_token") {
			t.Errorf("access_token leaked into URL query: %q", q)
		}
	}
}

func TestStartEnablesLongPollWhenDisabled(t *testing.T) {
	m := newMockVK(t)
	m.mu.Lock()
	m.longPollDisabled = true
	m.mu.Unlock()
	a := newTestAdapter(t, m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer a.Stop()
	if got := a.AuthState(); got != adapters.AuthReady {
		t.Fatalf("auth state = %s, want ready", got)
	}
	m.mu.Lock()
	form := m.setLongPollForm
	m.mu.Unlock()
	if form == nil {
		t.Fatal("expected groups.setLongPollSettings call")
	}
	if form.Get("group_id") != "123" || form.Get("enabled") != "1" ||
		form.Get("message_new") != "1" || form.Get("message_reply") != "1" ||
		form.Get("message_edit") != "1" || form.Get("api_version") == "" {
		t.Fatalf("unexpected setLongPollSettings form: %v", form)
	}
}

func TestStartAuthError(t *testing.T) {
	m := newMockVK(t)
	m.mu.Lock()
	m.failAuth = true
	m.mu.Unlock()
	a := newTestAdapter(t, m)
	err := a.Start(context.Background())
	if !errors.Is(err, adapters.ErrNotAuthenticated) {
		t.Fatalf("Start error = %v, want ErrNotAuthenticated", err)
	}
	if got := a.AuthState(); got != adapters.AuthError {
		t.Fatalf("auth state = %s, want error", got)
	}
}

func TestSearchMessagesLocal(t *testing.T) {
	m := newMockVK(t)
	a := newTestAdapter(t, m)
	if err := a.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer a.Stop()
	got, err := a.SearchMessages(context.Background(), adapters.HistoryRequest{ChatID: "2000000005", Query: "LOOK"})
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if len(got) != 1 || got[0].ID != "10" {
		t.Fatalf("unexpected search result: %+v", got)
	}
	none, err := a.SearchMessages(context.Background(), adapters.HistoryRequest{ChatID: "2000000005", Query: "absent"})
	if err != nil || len(none) != 0 {
		t.Fatalf("expected empty search, got %+v, %v", none, err)
	}
}
