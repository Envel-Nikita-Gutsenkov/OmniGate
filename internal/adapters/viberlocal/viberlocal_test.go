package viberlocal

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func withQuery(t *testing.T, fn func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error)) {
	t.Helper()
	old := queryRunner
	queryRunner = fn
	t.Cleanup(func() { queryRunner = old })
}

func TestParseConfigAndValidate(t *testing.T) {
	cfg := ParseConfig(map[string]string{"hexkey": testKey, "phone": "+1 (555) 555-0100"})
	if cfg.Display != ":2" || cfg.InputX != 550 || cfg.InputY != 752 || cfg.SendDelayMs != 2500 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	cases := []struct {
		name string
		cfg  map[string]string
		want string
	}{
		{"missing", map[string]string{}, "invalid hexkey: required"},
		{"badkey", map[string]string{"hexkey": "zz"}, "invalid hexkey format"},
		{"badx", map[string]string{"hexkey": testKey, "input_x": "x"}, "invalid input coordinates"},
		{"baddelay", map[string]string{"hexkey": testKey, "send_delay_ms": "x"}, "invalid send delay"},
	}
	for _, tc := range cases {
		err := ParseConfig(tc.cfg).Validate()
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v want %q", tc.name, err, tc.want)
		}
	}
	if fp := cfg.KeyFingerprint(); fp == "" || strings.Contains(fp, testKey) || len(fp) != 8 {
		t.Fatalf("bad fingerprint %q", fp)
	}
	if fp := ParseConfig(nil).KeyFingerprint(); fp != "" {
		t.Fatalf("expected empty fingerprint, got %q", fp)
	}
}

func TestCapabilities(t *testing.T) {
	a, err := New("viber-local-1", map[string]string{"hexkey": testKey})
	if err != nil {
		t.Fatal(err)
	}
	if a.Messenger() != "viber-local" {
		t.Fatalf("messenger %q", a.Messenger())
	}
	caps := a.Capabilities()
	for _, k := range []string{"chats.list", "chats.read_history", "messages.read", "messages.send", "attachments.list", "attachments.download", "attachments.send", "contacts.list", "export"} {
		if caps[k] != adapters.CapSupported {
			t.Errorf("%s = %s", k, caps[k])
		}
	}
	for _, k := range []string{"messages.edit_own", "messages.delete_own", "messages.forward", "messages.react", "chats.mark_read"} {
		if caps[k] != adapters.CapUnsupported {
			t.Errorf("%s = %s", k, caps[k])
		}
	}
	if _, err := New("x", map[string]string{"hexkey": "bad"}); err == nil || !strings.HasPrefix(err.Error(), "invalid") {
		t.Fatalf("expected invalid error, got %v", err)
	}
}

func TestNoSecretInDiscoveryOrStatsJSON(t *testing.T) {
	withQuery(t, func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
		return []row{{"Chats": "1", "Contacts": "2", "Incoming": "1", "Outgoing": "1", "Photos": "0", "Last24h": "2"}}, nil
	})
	cfg := map[string]string{"hexkey": testKey, "display": ":99", "window_id": "123"}
	for name, v := range map[string]any{
		"discover": Discover(context.Background()),
		"stats":    CollectStats(context.Background(), cfg),
	} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), testKey) {
			t.Fatalf("%s JSON leaks hexkey", name)
		}
	}
	st := CollectStats(context.Background(), cfg)
	if !st.Configured || st.KeyFingerprint == "" || st.Chats != 1 {
		t.Fatalf("unexpected stats %+v", st)
	}
}

func TestListChatsAndMessagesMapping(t *testing.T) {
	withQuery(t, func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
		switch {
		case strings.Contains(sql, "FROM Contact WHERE ContactID"):
			return []row{{"ContactID": "1"}}, nil
		case strings.Contains(sql, "FROM ChatInfo ci"):
			return []row{{"ChatID": "1", "PeerName": "\u2068Alex\u2069", "ChatName": "", "Members": "2", "LastTs": "1700000000000"}}, nil
		case strings.Contains(sql, "FROM Events e WHERE e.ChatID = 1 AND e.EventID"):
			return []row{{"EventID": "4", "ChatID": "1", "ContactID": "2", "Direction": "1", "MessageType": "2", "Body": "", "TimeStamp": "1700000000000", "PayloadPath": "/home/u/.ViberPC/1/Temporary/SentFiles//clipboard_paste_1.png", "Info": `{"fileInfo":{"ContentType":"PIC","FileName":"clip.png","FileSize":21072,"mediaInfo":{"Width":480,"Height":270}}}`, "SenderName": "\u2068Alex\u2069"}}, nil
		case strings.Contains(sql, "FROM Events e WHERE e.ChatID = 1"):
			return []row{
				{"EventID": "1", "ChatID": "1", "ContactID": "2", "Direction": "0", "MessageType": "1", "Body": "Hi", "TimeStamp": "1700000000000", "PayloadPath": "", "Info": "", "SenderName": "\u2068Alex\u2069"},
			}, nil
		default:
			return nil, nil
		}
	})
	a := &Adapter{accountID: "viber-local-1", cfg: ParseConfig(map[string]string{"hexkey": testKey}), authState: adapters.AuthReady}
	chats, err := a.ListChats(context.Background(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 || chats[0].Title != "Alex" || chats[0].Type != "private" || chats[0].LastMessageDate != 1700000000 {
		t.Fatalf("unexpected chats %+v", chats)
	}
	msgs, err := a.GetHistory(context.Background(), adapters.HistoryRequest{ChatID: "1", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Text != "Hi" || msgs[0].IsOutgoing {
		t.Fatalf("unexpected history %+v", msgs)
	}
	msg, err := a.GetMessage(context.Background(), "1", "4")
	if err != nil {
		t.Fatal(err)
	}
	if !msg.IsOutgoing || msg.SenderID != "1" || len(msg.Attachments) != 1 {
		t.Fatalf("unexpected message %+v", msg)
	}
	att := msg.Attachments[0]
	if att.Type != "image" || att.MimeType != "image/png" || att.FileName != "clip.png" || att.Width != 480 || att.Height != 270 || att.ID != "4" || att.RemoteID != "viber:1:4" {
		t.Fatalf("unexpected attachment %+v", att)
	}
	if att.LocalPath == "" || strings.Contains(string(mustJSON(t, msg)), "LocalPath") {
		t.Fatalf("LocalPath must be internal only: %s", mustJSON(t, msg))
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDownloadAttachmentSafety(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Temporary", "SentFiles"), 0o700); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "Temporary", "SentFiles", "img.png")
	data := []byte("PNGDATA")
	if err := os.WriteFile(img, data, 0o600); err != nil {
		t.Fatal(err)
	}
	payload := strings.Replace(img, "/Temporary", "//Temporary", 1)
	info := `{"fileInfo":{"ContentType":"PIC","FileName":"img.png","FileSize":7,"mediaInfo":{"Width":10,"Height":5}}}`
	withQuery(t, func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
		return []row{{"EventID": "7", "ChatID": "1", "ContactID": "2", "Direction": "1", "MessageType": "2", "Body": "", "TimeStamp": "1", "PayloadPath": payload, "Info": info, "SenderName": ""}}, nil
	})
	a := &Adapter{accountID: "viber-local-1", cfg: ParseConfig(map[string]string{"hexkey": testKey, "viber_dir": dir})}
	got, att, err := a.DownloadAttachment(context.Background(), "1", "7", "7", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) || att.FileName != "img.png" || att.LocalPath != "" || att.SizeBytes != 7 {
		t.Fatalf("unexpected download %q %+v", got, att)
	}
	if _, _, err := a.DownloadAttachment(context.Background(), "1", "7", "7", 3); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size error, got %v", err)
	}
	if _, _, err := a.DownloadAttachment(context.Background(), "1", "7", "999", 1<<20); err == nil || !strings.Contains(err.Error(), "attachment not found") {
		t.Fatalf("expected attachment not found, got %v", err)
	}
	// path outside the Viber data tree must be rejected
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	withQuery(t, func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
		return []row{{"EventID": "8", "ChatID": "1", "ContactID": "2", "Direction": "1", "MessageType": "2", "Body": "", "TimeStamp": "1", "PayloadPath": outside, "Info": "", "SenderName": ""}}, nil
	})
	if _, _, err := a.DownloadAttachment(context.Background(), "1", "8", "8", 1<<20); err == nil || !strings.Contains(err.Error(), "attachment not found") {
		t.Fatalf("expected path rejection, got %v", err)
	}
}

type fakeInjector struct {
	out  sendOutcome
	err  error
	last struct {
		text  string
		name  string
		mime  string
		bytes int
	}
}

func (f *fakeInjector) Send(ctx context.Context, cfg Config, chatID, text, attName, attMime string, attData []byte) (sendOutcome, error) {
	f.last.text = text
	f.last.name = attName
	f.last.mime = attMime
	f.last.bytes = len(attData)
	return f.out, f.err
}

func TestSendMessage(t *testing.T) {
	fake := &fakeInjector{out: sendOutcome{Found: true, Event: row{
		"EventID": "9", "ChatID": "1", "ContactID": "2", "Direction": "1", "MessageType": "1",
		"Body": "hello", "TimeStamp": "1700000000000", "PayloadPath": "", "Info": "", "SenderName": "",
	}}}
	old := newInjector
	newInjector = func(cfg Config, h helpers) injector { return fake }
	t.Cleanup(func() { newInjector = old })
	withQuery(t, func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
		if strings.Contains(sql, "FROM Contact WHERE ContactID") {
			return []row{{"ContactID": "1"}}, nil
		}
		return []row{{"ChatID": "1"}}, nil
	})
	a := &Adapter{accountID: "viber-local-1", cfg: ParseConfig(map[string]string{"hexkey": testKey}), authState: adapters.AuthReady}
	msg, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "1", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if msg.ID != "9" || !msg.IsOutgoing || msg.Text != "hello" || msg.Messenger != "viber-local" {
		t.Fatalf("unexpected sent message %+v", msg)
	}
	if fake.last.text != "hello" {
		t.Fatalf("injector got %+v", fake.last)
	}
	// image send
	png := []byte("\x89PNG\r\n\x1a\n....")
	if _, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "1", AttachmentName: "pic.png", AttachmentMime: "image/png", AttachmentData: png}); err != nil {
		t.Fatal(err)
	}
	if fake.last.bytes != len(png) || fake.last.mime != "image/png" {
		t.Fatalf("injector got %+v", fake.last)
	}
	// validation errors
	if _, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "1"}); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("expected required error, got %v", err)
	}
	if _, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "x", Text: "hi"}); err == nil || err.Error() != "chat not found" {
		t.Fatalf("expected chat not found, got %v", err)
	}
	if _, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "1", AttachmentName: "a.exe", AttachmentMime: "application/x-msdownload", AttachmentData: png}); err == nil || !strings.Contains(err.Error(), "unsupported attachment type") {
		t.Fatalf("expected unsupported type, got %v", err)
	}
	// unauthenticated
	a.setState(adapters.AuthUnauthenticated)
	if _, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "1", Text: "hi"}); err != adapters.ErrNotAuthenticated {
		t.Fatalf("expected not authenticated, got %v", err)
	}
	_ = fake.err
}

func TestStartHealthLogout(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "viber.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	withQuery(t, func(ctx context.Context, cfg Config, sql string, limit int) ([]row, error) {
		return []row{{"n": "2"}}, nil
	})
	a := &Adapter{accountID: "viber-local-1", cfg: ParseConfig(map[string]string{"hexkey": testKey, "viber_dir": dir, "phone": "+15555550100"}), authState: adapters.AuthUnauthenticated}
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if a.AuthState() != adapters.AuthReady {
		t.Fatalf("state %s", a.AuthState())
	}
	if err := a.Logout(context.Background()); err != nil || a.AuthState() != adapters.AuthUnauthenticated {
		t.Fatalf("logout %v %s", err, a.AuthState())
	}
	info, err := a.GetAccountInfo(context.Background())
	if err != nil || info.Messenger != "viber-local" || info.Phone == "" {
		t.Fatalf("info %+v err %v", info, err)
	}
}
