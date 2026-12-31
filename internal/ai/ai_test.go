package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConfigDefaultsValidationAndPublicMap(t *testing.T) {
	cfg, err := ParseConfig(nil)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.Provider != ProviderCommandCode || cfg.BaseURL != defaultCommandCodeBase {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Model != DefaultModel {
		t.Fatalf("expected default model %q, got %q", DefaultModel, cfg.Model)
	}
	if !cfg.VerifyReply || !cfg.VerifySystemErrors || !cfg.VerifyHallucinations || !cfg.VerifyUnsafe || !cfg.VerifyLeaks || !cfg.VerifyStructure || !cfg.VerifyRework {
		t.Fatalf("reply verification policies must be enabled by default: %+v", cfg)
	}
	if cfg.MonthlyTokenLimit != DefaultMonthlyTokenLimit {
		t.Fatalf("expected default monthly token limit %d, got %d", DefaultMonthlyTokenLimit, cfg.MonthlyTokenLimit)
	}
	// Command Code with a deepseek model uses Anthropic messages format.
	if cfg.ResolveFormat() != FormatAnthropicMessages {
		t.Fatalf("expected messages format for default deepseek model, got %s", cfg.ResolveFormat())
	}
	cfg.Model = "gpt-oss-120b"
	if cfg.ResolveFormat() != FormatChatCompletions {
		t.Fatalf("expected chat format for non-anthropic model, got %s", cfg.ResolveFormat())
	}
	cfg.Model = "claude-sonnet-4"
	if cfg.ResolveFormat() != FormatAnthropicMessages {
		t.Fatalf("expected messages format for claude model")
	}
	if cfg.MessagesURL(FormatAnthropicMessages) != defaultCommandCodeBase+"/messages" {
		t.Fatalf("unexpected messages URL %s", cfg.MessagesURL(FormatAnthropicMessages))
	}

	pub := cfg.PublicMap()
	if _, ok := pub["api_key"]; ok {
		t.Fatalf("public map must not contain api_key")
	}
	if pub["has_api_key"] != false {
		t.Fatalf("expected has_api_key false, got %v", pub["has_api_key"])
	}

	for _, prov := range Providers() {
		c, err := ParseConfig(map[string]any{"provider": prov, "api_key": "k", "base_url": map[string]string{ProviderOpenAICompatible: "https://api.example.test/v1"}[prov], "model": "m"})
		if err != nil {
			t.Fatalf("provider %s should parse: %v", prov, err)
		}
		if !c.PublicMap()["has_api_key"].(bool) {
			t.Fatalf("provider %s should report api key presence", prov)
		}
	}
	if _, err := ParseConfig(map[string]any{"provider": "bogus"}); err == nil {
		t.Fatalf("expected invalid provider error")
	}
	if _, err := ParseConfig(map[string]any{"provider": ProviderOpenAICompatible}); err == nil {
		t.Fatalf("expected missing base_url error")
	}
	if _, err := ParseConfig(map[string]any{"base_url": "https://user:pass@example.test"}); err == nil {
		t.Fatalf("expected credential URL rejection")
	}
	if _, err := ParseConfig(map[string]any{"timeout_sec": 2}); err == nil {
		t.Fatalf("expected timeout validation error")
	}
	if _, err := ParseConfig(map[string]any{"timeout_sec": 86401}); err == nil {
		t.Fatalf("expected timeout upper-bound validation error")
	}
	if _, err := ParseConfig(map[string]any{"timeout_sec": 86400, "max_tokens": 1000000}); err != nil {
		t.Fatalf("expected large timeout/max_tokens to be accepted: %v", err)
	}
	if _, err := ParseConfig(map[string]any{"max_tokens": 1000001}); err == nil {
		t.Fatalf("expected max_tokens validation error")
	}
}

func TestEffectiveMaxTokensPassesLargeOverrides(t *testing.T) {
	if got := effectiveMaxTokens(Config{MaxTokens: 900}, CompletionOptions{MaxTokens: 200000}); got != 200000 {
		t.Fatalf("expected large override to pass through, got %d", got)
	}
	if got := effectiveMaxTokens(Config{MaxTokens: 500000}, CompletionOptions{}); got != 500000 {
		t.Fatalf("expected configured max_tokens to be used, got %d", got)
	}
}

func TestOpenCodeEndpoints(t *testing.T) {
	goCfg, _ := ParseConfig(map[string]any{"provider": ProviderOpenCodeGo, "api_key": "k", "model": "deepseek-v3"})
	if goCfg.MessagesURL(FormatChatCompletions) != defaultOpenCodeGoBase+"/chat/completions" {
		t.Fatalf("unexpected Go endpoint: %s", goCfg.MessagesURL(FormatChatCompletions))
	}
	if goCfg.ModelsURL() != defaultOpenCodeGoBase+"/models" {
		t.Fatalf("unexpected Go models endpoint: %s", goCfg.ModelsURL())
	}
	consoleCfg, _ := ParseConfig(map[string]any{"provider": ProviderOpenCodeConsole, "api_key": "k", "model": "claude-sonnet-4"})
	if consoleCfg.ResolveFormat() != FormatAnthropicMessages {
		t.Fatalf("console claude model should use messages format")
	}
	if consoleCfg.MessagesURL(FormatAnthropicMessages) != defaultOpenCodeConsoleBase+"/anthropic/v1/messages" {
		t.Fatalf("unexpected Console anthropic endpoint: %s", consoleCfg.MessagesURL(FormatAnthropicMessages))
	}
	if consoleCfg.MessagesURL(FormatChatCompletions) != defaultOpenCodeConsoleBase+"/openai/v1/chat/completions" {
		t.Fatalf("unexpected Console openai endpoint: %s", consoleCfg.MessagesURL(FormatChatCompletions))
	}
	if consoleCfg.ModelsURL() != defaultOpenCodeConsoleBase+"/v1/models" {
		t.Fatalf("unexpected Console models endpoint: %s", consoleCfg.ModelsURL())
	}
}

func TestCommandCodeRequestHeadersAndResponse(t *testing.T) {
	var gotPath, gotAuth, gotSession, gotZDR, gotUA, gotVersion, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotSession = r.Header.Get("CommandCode-Session-Id")
		gotZDR = r.Header.Get("x-cmd-zdr")
		gotUA = r.Header.Get("User-Agent")
		gotVersion = r.Header.Get("anthropic-version")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		if strings.HasSuffix(r.URL.Path, "/messages") {
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":" hello "}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi there"}}]}`))
	}))
	defer srv.Close()
	cfg, _ := ParseConfig(map[string]any{
		"provider": ProviderCommandCode, "base_url": srv.URL, "api_key": "secret-key",
		"model": "claude-sonnet-4", "zdr": true, "api_format": FormatAnthropicMessages,
	})
	client := NewClient(cfg)
	text, err := client.Complete(context.Background(), "sess-123", []Message{
		{Role: "system", Content: "be nice"}, {Role: "user", Content: "hi"},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if text != "hello" {
		t.Fatalf("unexpected text %q", text)
	}
	if gotPath != "/messages" || gotAuth != "Bearer secret-key" || gotSession != "sess-123" || gotZDR != "1" {
		t.Fatalf("headers/path mismatch: path=%s auth=%s session=%s zdr=%s", gotPath, gotAuth, gotSession, gotZDR)
	}
	if gotUA != defaultUserAgent || gotVersion != "2023-06-01" {
		t.Fatalf("unexpected UA/version: %s / %s", gotUA, gotVersion)
	}
	if !strings.Contains(gotBody, `"system":"be nice"`) || !strings.Contains(gotBody, `"max_tokens":900`) {
		t.Fatalf("unexpected anthropic body: %s", gotBody)
	}

	chatCfg, _ := ParseConfig(map[string]any{
		"provider": ProviderCommandCode, "base_url": srv.URL, "api_key": "secret-key",
		"model": "gpt-4.1", "api_format": FormatChatCompletions,
	})
	text, err = NewClient(chatCfg).Complete(context.Background(), "sess-456", []Message{{Role: "user", Content: "hi"}})
	if err != nil || text != "hi there" {
		t.Fatalf("chat completion failed: %q %v", text, err)
	}
	if gotPath != "/chat/completions" {
		t.Fatalf("unexpected chat path %s", gotPath)
	}
}

func TestOpenCodeSessionHeaderAndErrorSanitization(t *testing.T) {
	var gotSession, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSession = r.Header.Get("x-opencode-session")
		gotUA = r.Header.Get("User-Agent")
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"oc-model-1"}]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key secret-key-xyz","type":"auth_error"}}`))
	}))
	defer srv.Close()
	cfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenCodeGo, "base_url": srv.URL, "api_key": "secret-key-xyz",
		"model": "oc-model-1", "user_agent": "custom-client/2.0",
	})
	client := NewClient(cfg)
	_, err := client.Complete(context.Background(), "sess-789", []Message{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatalf("expected provider error")
	}
	if strings.Contains(err.Error(), "secret-key-xyz") {
		t.Fatalf("api key leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotSession != "sess-789" || gotUA != "custom-client/2.0" {
		t.Fatalf("unexpected headers: session=%s ua=%s", gotSession, gotUA)
	}
	res := client.Test(context.Background())
	if res["ok"] != true {
		t.Fatalf("Test should succeed via models endpoint: %+v", res)
	}
	if gotSession == "" {
		t.Fatalf("models request must include session header")
	}
}

func TestSessionIDStableAndPrintable(t *testing.T) {
	a := SessionIDFor("acc", "chat-1")
	b := SessionIDFor("acc", "chat-1")
	c := SessionIDFor("acc", "chat-2")
	if a != b || a == c {
		t.Fatalf("session id must be deterministic per conversation: %s %s %s", a, b, c)
	}
	if cleanSessionID("bad session\nid") != "badsessionid" {
		t.Fatalf("unexpected cleaned session id %q", cleanSessionID("bad session\nid"))
	}
}

func TestParseExportJSON(t *testing.T) {
	export := map[string]any{
		"personal_information": map[string]any{"user_id": 100000001},
		"chats": map[string]any{"list": []any{
			map[string]any{
				"name": "Support chat", "type": "personal_chat", "id": 12345,
				"messages": []any{
					map[string]any{
						"id": 1, "type": "message", "date": "2024-05-01T10:00:00",
						"date_unixtime": "1714557600", "from": "Client", "from_id": "user777",
						"text":                []any{"Hello ", map[string]any{"type": "bold", "text": "world"}, "!"},
						"reply_to_message_id": 9, "forwarded_from": "Channel",
						"media_type": "document", "file": "files/report.tar.gz",
						"file_name": "report.tar.gz", "mime_type": "application/gzip", "file_size": "2048",
					},
					map[string]any{
						"id": 2, "type": "message", "date_unixtime": "1714557700",
						"from": "Owner", "from_id": "user100000001",
						"text": "Ответ с эмодзи 😀",
					},
					map[string]any{"id": 3, "type": "service", "text": "ignored"},
				},
			},
			map[string]any{
				"name": "News", "type": "public_channel", "id": 99,
				"messages": []any{
					map[string]any{"id": 10, "type": "message", "date": "2024-05-02T11:00:00", "from": "News", "text": "Post"},
				},
			},
		}},
	}
	data, _ := json.Marshal(export)
	parsed, err := ParseExport("result.json", data)
	if err != nil {
		t.Fatalf("ParseExport: %v", err)
	}
	if len(parsed.Chats) != 2 {
		t.Fatalf("expected 2 chats, got %d", len(parsed.Chats))
	}
	ch := parsed.Chats[0]
	if ch.Title != "Support chat" || ch.Type != "private" || len(ch.Messages) != 2 {
		t.Fatalf("unexpected chat: %+v", ch)
	}
	m := ch.Messages[0]
	if m.Text != "Hello world!" || m.SenderID != "777" || m.ReplyToID != "9" || m.ForwardedFrom != "Channel" {
		t.Fatalf("unexpected message: %+v", m)
	}
	if m.Date != 1714557600 || m.IsOutgoing {
		t.Fatalf("unexpected date/outgoing: %+v", m)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].FileName != "report.tar.gz" || m.Attachments[0].SizeBytes != 2048 {
		t.Fatalf("unexpected attachments: %+v", m.Attachments)
	}
	if !ch.Messages[1].IsOutgoing || ch.Messages[1].Text != "Ответ с эмодзи 😀" {
		t.Fatalf("expected outgoing unicode message: %+v", ch.Messages[1])
	}
	if parsed.Chats[1].Type != "channel" {
		t.Fatalf("expected channel type, got %s", parsed.Chats[1].Type)
	}
}

func TestParseExportSingleAndErrors(t *testing.T) {
	single := map[string]any{
		"name": "Saved", "type": "saved_messages", "id": 7,
		"messages": []any{map[string]any{"id": 1, "type": "message", "date": "2024-01-01", "from": "Me", "text": "Hi"}},
	}
	data, _ := json.Marshal(single)
	export, err := ParseExport("result.json", data)
	if err != nil {
		t.Fatalf("single export: %v", err)
	}
	if len(export.Chats) != 1 || export.Chats[0].Type != "saved" || len(export.Chats[0].Messages) != 1 {
		t.Fatalf("unexpected single export: %+v", export)
	}
	if _, err := ParseExport("result.json", nil); err == nil {
		t.Fatalf("empty file must fail")
	}
	if _, err := ParseExport("result.json", []byte("not json")); err == nil {
		t.Fatalf("garbage must fail")
	}
	if _, err := ParseExport("result.json", []byte(`{"chats":{"list":[]}}`)); err == nil {
		t.Fatalf("empty chat list must fail")
	}
}

func TestParseExportHTMLMultilineHeader(t *testing.T) {
	doc := `<!DOCTYPE html><html><body>
<div class="page_header">

    <div class="content">

     <div class="text bold">
Support &amp; Help
     </div>

    </div>

   </div>
<div class="message default clearfix" id="message1"><div class="from_name">Alice</div>
<div class="text">Hi</div></div>
</body></html>`
	export, err := ParseExport("messages.html", []byte(doc))
	if err != nil {
		t.Fatalf("HTML parse: %v", err)
	}
	if got := export.Chats[0].Title; got != "Support & Help" {
		t.Fatalf("unexpected title: %q", got)
	}
}

func TestParseExportHTMLFallback(t *testing.T) {
	doc := `<!DOCTYPE html><html><body>
<div class="page_header"><div class="content">Test Dialog</div></div>
<div class="message default clearfix" id="message101"><div class="from_name">Alice</div>
<div class="pull_right date details" title="01.05.2024 10:20:30 UTC+03:00"></div>
<div class="text">Hello &lt;b&gt;HTML&lt;/b&gt;</div></div>
<div class="message default clearfix" id="message102"><div class="from_name">Bob</div>
<div class="text">Second line</div></div>
</body></html>`
	export, err := ParseExport("messages.html", []byte(doc))
	if err != nil {
		t.Fatalf("HTML parse: %v", err)
	}
	if len(export.Chats) != 1 || export.Chats[0].Title != "Test Dialog" || len(export.Chats[0].Messages) != 2 {
		t.Fatalf("unexpected HTML export: %+v", export.Chats)
	}
	if export.Chats[0].Messages[0].Text != "Hello <b>HTML</b>" {
		t.Fatalf("unexpected text: %q", export.Chats[0].Messages[0].Text)
	}
}

func TestParseExportHTMLJoinedServiceAndNested(t *testing.T) {
	doc := `<!DOCTYPE html><html><body>
<div class="page_header"><div class="content">Support &amp; Help</div></div>
<div class="message service" id="message1"><div class="body"><div class="text">Alice joined</div></div></div>
<div class="message default clearfix" id="message2"><div class="body">
<div class="pull_right date details" title="01.05.2024 10:20:30 UTC+03:00"></div>
<div class="from_name">Alice</div>
<div class="text">First <strong>bold</strong><br>second</div></div></div>
<div class="message default clearfix joined" id="message3"><div class="body">
<div class="pull_right date details" title="01.05.2024 10:21:00 UTC+03:00"></div>
<div class="reply_to details">In reply to <a href="#go_to_message2">this</a></div>
<div class="text">Follow up</div></div></div>
<div class="message default clearfix" id="message4"><div class="body">
<div class="from_name">Bob</div>
<div class="media_wrap"><a class="media clearfix pull_left block_link media_file" href="files/report.tar.gz">file</a></div>
<div class="text">See file</div></div></div>
</body></html>`
	export, err := ParseExport("messages.html", []byte(doc))
	if err != nil {
		t.Fatalf("HTML parse: %v", err)
	}
	ch := export.Chats[0]
	if ch.Title != "Support & Help" {
		t.Fatalf("unexpected title: %q", ch.Title)
	}
	if len(ch.Messages) != 3 {
		t.Fatalf("expected 3 messages (service skipped), got %d: %+v", len(ch.Messages), ch.Messages)
	}
	if ch.Messages[0].SenderName != "Alice" || ch.Messages[0].Text != "First bold\nsecond" {
		t.Fatalf("unexpected msg0: %+v", ch.Messages[0])
	}
	if ch.Messages[0].Date == 0 {
		t.Fatalf("expected parsed date: %+v", ch.Messages[0])
	}
	if ch.Messages[1].SenderName != "Alice" || ch.Messages[1].ReplyToID != "2" {
		t.Fatalf("expected joined sender inheritance and reply id: %+v", ch.Messages[1])
	}
	if ch.Messages[2].SenderName != "Bob" || len(ch.Messages[2].Attachments) != 1 || ch.Messages[2].Attachments[0].FileName != "report.tar.gz" {
		t.Fatalf("expected attachment preserved: %+v", ch.Messages[2])
	}
}

func TestParseExportHTMLMediaNotIncludedPlaceholder(t *testing.T) {
	doc := `<!DOCTYPE html><html><body>
<div class="page_header"><div class="content">Support</div></div>
<div class="message default clearfix joined" id="message7"><div class="body">
<div class="pull_right date details" title="01.05.2024 10:20:30 UTC+03:00">10:20</div>
<div class="media_wrap clearfix"><div class="media clearfix pull_left media_photo"><div class="body">
<div class="title bold">Photo</div>
<div class="description">Not included, change data exporting settings to download.</div>
<div class="status details">968×548, 87.9 KB</div>
</div></div></div></div></div>
<div class="message default clearfix" id="message8"><div class="body">
<div class="from_name">Alice</div>
<div class="media_wrap clearfix"><div class="media clearfix pull_left media_file"><div class="body">
<div class="title bold">report.pdf</div>
<div class="description">Not included, change data exporting settings to download.</div>
<div class="status details">7.9 MB</div>
</div></div></div></div></div>
</body></html>`
	export, err := ParseExport("messages.html", []byte(doc))
	if err != nil {
		t.Fatalf("HTML parse: %v", err)
	}
	msgs := export.Chats[0].Messages
	if len(msgs) != 2 {
		t.Fatalf("expected media placeholders kept, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Text != "[Media not included: Photo, 968×548, 87.9 KB]" {
		t.Fatalf("unexpected photo placeholder: %q", msgs[0].Text)
	}
	if msgs[1].SenderName != "Alice" || msgs[1].Text != "[Media not included: report.pdf, 7.9 MB]" {
		t.Fatalf("unexpected file placeholder: %+v", msgs[1])
	}
}

func TestGitHubSyncAndKnowledgeSelection(t *testing.T) {
	oldBase := githubAPIBase
	defer func() { githubAPIBase = oldBase }()
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/repos/acme/docs":
			_, _ = w.Write([]byte(`{"default_branch":"trunk"}`))
		case r.URL.Path == "/repos/acme/docs/git/trees/trunk":
			_, _ = w.Write([]byte(`{"tree":[
				{"path":"README.md","type":"blob","size":100},
				{"path":"docs/auth.md","type":"blob","size":100},
				{"path":"node_modules/pkg/readme.md","type":"blob","size":100},
				{"path":"src/main.go","type":"blob","size":100}
			]}`))
		case r.URL.Path == "/repos/acme/docs/contents/README.md":
			_, _ = w.Write([]byte("# Project\nOverview of gateway."))
		case r.URL.Path == "/repos/acme/docs/contents/docs/auth.md":
			_, _ = w.Write([]byte("# Auth\nOAuth token rotation and CSRF protection explained."))
		case r.URL.Path == "/repos/acme/docs/contents/src/main.go":
			_, _ = w.Write([]byte("package main\nfunc main() { rotateOAuthToken() }"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	githubAPIBase = srv.URL
	docs, err := SyncRepo(context.Background(), "ghp_secret_token", "acme/docs", "")
	if err != nil {
		t.Fatalf("SyncRepo: %v", err)
	}
	if gotAuth != "Bearer ghp_secret_token" {
		t.Fatalf("expected auth header, got %q", gotAuth)
	}
	if len(docs) != 3 {
		t.Fatalf("expected 2 docs + 1 code file, got %+v", docs)
	}
	if docs[0].Path != "README.md" || docs[1].Path != "docs/auth.md" || docs[2].Path != "src/main.go" {
		t.Fatalf("unexpected doc order: %+v", docs)
	}
	for _, d := range docs {
		if d.Branch != "trunk" {
			t.Fatalf("expected branch trunk on doc, got %+v", d)
		}
		if !strings.Contains(d.URL, "/blob/trunk/") {
			t.Fatalf("expected blob URL with trunk branch, got %+v", d)
		}
	}
	selected := SelectKnowledge(docs, "how does oauth token rotation work", 1, 4000)
	if len(selected) != 1 || selected[0].Path != "docs/auth.md" {
		t.Fatalf("expected auth doc selected, got %+v", selected)
	}
	codeSel := SelectKnowledge(docs, "rotateOAuthToken package main", 1, 4000)
	if len(codeSel) != 1 || codeSel[0].Path != "src/main.go" {
		t.Fatalf("expected code file selected for code query, got %+v", codeSel)
	}
	if _, err := ValidateRepo("bad"); err == nil {
		t.Fatalf("bad repo must fail")
	}
	if repo, err := ValidateRepo(" acme/docs "); err != nil || repo != "acme/docs" {
		t.Fatalf("unexpected repo validation: %q %v", repo, err)
	}
}

func TestSelectKnowledgePrefersNamedFile(t *testing.T) {
	docs := []KnowledgeDoc{
		{Repo: "acme/app", Path: "README.md", Title: "README", Content: "index of things in the project"},
		{Repo: "acme/app", Path: "public/index.html", Title: "index.html", Content: "<html>index page index</html>"},
		{Repo: "acme/app", Path: "src/index.js", Title: "index.js", Content: "module.exports = { index: true };"},
		{Repo: "acme/app", Path: "package.json", Title: "package.json", Content: `{"dependencies":{"electron":"^30"}}`},
	}
	sel := SelectKnowledge(docs, "Что делает файл index.js в проекте?", 1, 4000)
	if len(sel) != 1 || sel[0].Path != "src/index.js" {
		t.Fatalf("expected src/index.js selected for filename query, got %+v", sel)
	}
	sel = SelectKnowledge(docs, "Какие зависимости в package.json?", 1, 4000)
	if len(sel) != 1 || sel[0].Path != "package.json" {
		t.Fatalf("expected package.json selected for filename query, got %+v", sel)
	}
}

func TestGitHubSyncErrorsDoNotLeakToken(t *testing.T) {
	oldBase := githubAPIBase
	defer func() { githubAPIBase = oldBase }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"bad token ghp_leak_me"}`))
	}))
	defer srv.Close()
	githubAPIBase = srv.URL
	_, err := SyncRepo(context.Background(), "ghp_leak_me", "acme/private", "main")
	if err == nil {
		t.Fatalf("expected error")
	}
	if strings.Contains(err.Error(), "ghp_leak_me") {
		t.Fatalf("token leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestImportDateParsing(t *testing.T) {
	if got := parseExportDate("2024-05-01T10:00:00", ""); got != time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("unexpected parsed date %d", got)
	}
	if got := parseExportDate("bad", "1714557600"); got != 1714557600 {
		t.Fatalf("unix priority failed: %d", got)
	}
}

func TestParseConfigVisionUsePrimary(t *testing.T) {
	cfg, err := ParseConfig(map[string]any{
		"provider":           ProviderOpenAICompatible,
		"base_url":           "https://api.example.test/v1",
		"model":              "main-model",
		"vision_enabled":     true,
		"vision_use_primary": true,
		"vision_model":       "separate-vision-model",
	})
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.EffectiveVisionModel() != "main-model" {
		t.Fatalf("expected primary model for vision, got %q", cfg.EffectiveVisionModel())
	}
	if cfg.PublicMap()["vision_use_primary"] != true {
		t.Fatalf("expected vision_use_primary in public map")
	}

	cfg2, err := ParseConfig(map[string]any{
		"provider":           ProviderOpenAICompatible,
		"base_url":           "https://api.example.test/v1",
		"model":              "main-model",
		"vision_enabled":     false,
		"vision_use_primary": true,
		"vision_model":       "separate-vision-model",
	})
	if err != nil {
		t.Fatalf("ParseConfig disabled: %v", err)
	}
	if cfg2.EffectiveVisionModel() != "" || cfg2.PublicMap()["vision_use_primary"] != false {
		t.Fatalf("disabled vision must clear model and use-primary flag: %q %+v", cfg2.EffectiveVisionModel(), cfg2.PublicMap()["vision_use_primary"])
	}
}

func TestParseConfigFallback(t *testing.T) {
	// All providers accept a valid fallback with sensible defaults.
	for _, prov := range Providers() {
		in := map[string]any{
			"provider": ProviderCommandCode, "api_key": "pk", "model": "m",
			"fallback_provider": prov, "fallback_model": "fm",
		}
		if prov == ProviderOpenAICompatible {
			in["fallback_base_url"] = "https://fallback.example.test/v1"
		}
		c, err := ParseConfig(in)
		if err != nil {
			t.Fatalf("fallback provider %s should parse: %v", prov, err)
		}
		if c.FallbackProvider != prov || c.FallbackModel != "fm" {
			t.Fatalf("fallback not retained: %+v", c)
		}
		if c.FallbackAPIFormat != FormatAuto {
			t.Fatalf("expected auto fallback format, got %q", c.FallbackAPIFormat)
		}
		fc, ok := c.FallbackConfig()
		if !ok || fc.Provider != prov || fc.Model != "fm" || fc.APIKey != "pk" {
			t.Fatalf("FallbackConfig = %+v, %v", fc, ok)
		}
	}
	// Missing fallback_model is rejected.
	if _, err := ParseConfig(map[string]any{"fallback_provider": ProviderOpenCodeGo}); err == nil {
		t.Fatalf("expected fallback_model required error")
	}
	// Unknown fallback provider is rejected.
	if _, err := ParseConfig(map[string]any{"fallback_provider": "bogus", "fallback_model": "fm"}); err == nil {
		t.Fatalf("expected invalid fallback provider error")
	}
	// OpenAI-compatible fallback requires a base URL.
	if _, err := ParseConfig(map[string]any{"fallback_provider": ProviderOpenAICompatible, "fallback_model": "fm"}); err == nil {
		t.Fatalf("expected fallback_base_url required error")
	}
	// Credentials in fallback URL are rejected.
	if _, err := ParseConfig(map[string]any{
		"fallback_provider": ProviderOpenAICompatible, "fallback_model": "fm",
		"fallback_base_url": "https://u:p@fallback.example.test",
	}); err == nil {
		t.Fatalf("expected fallback credential URL rejection")
	}
	// Empty provider clears every fallback field.
	c, err := ParseConfig(map[string]any{
		"provider": ProviderOpenCodeGo, "api_key": "k", "model": "m",
		"fallback_provider": "", "fallback_model": "fm", "fallback_base_url": "https://x.test",
	})
	if err != nil {
		t.Fatalf("empty fallback provider should parse: %v", err)
	}
	if c.FallbackProvider != "" || c.FallbackModel != "" || c.FallbackBaseURL != "" || c.FallbackAPIFormat != "" {
		t.Fatalf("empty fallback provider must clear fallback: %+v", c)
	}
	if _, ok := c.FallbackConfig(); ok {
		t.Fatalf("no fallback expected")
	}
	// Explicit fallback format is validated and retained.
	c, err = ParseConfig(map[string]any{
		"provider": ProviderOpenCodeGo, "api_key": "k", "model": "m",
		"fallback_provider": ProviderCommandCode, "fallback_model": "claude-sonnet-4",
		"fallback_api_format": FormatAnthropicMessages,
	})
	if err != nil {
		t.Fatalf("explicit fallback format: %v", err)
	}
	fc, ok := c.FallbackConfig()
	if !ok || fc.ResolveFormat() != FormatAnthropicMessages {
		t.Fatalf("fallback format not applied: %+v", fc)
	}
	if fc.MessagesURL(fc.ResolveFormat()) != defaultCommandCodeBase+"/messages" {
		t.Fatalf("unexpected fallback endpoint %s", fc.MessagesURL(fc.ResolveFormat()))
	}
	if _, err := ParseConfig(map[string]any{
		"fallback_provider": ProviderCommandCode, "fallback_model": "m", "fallback_api_format": "bogus",
	}); err == nil {
		t.Fatalf("expected invalid fallback format error")
	}
}

func TestFallbackConfigInheritsPrimaryKey(t *testing.T) {
	c, err := ParseConfig(map[string]any{
		"provider": ProviderOpenCodeGo, "api_key": "primary-key", "model": "m",
		"fallback_provider": ProviderOpenCodeGo, "fallback_model": "fm",
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	fc, ok := c.FallbackConfig()
	if !ok || fc.APIKey != "primary-key" {
		t.Fatalf("blank fallback key must inherit primary key: %+v", fc)
	}
	// Explicit fallback key wins.
	c, _ = ParseConfig(map[string]any{
		"provider": ProviderOpenCodeGo, "api_key": "primary-key", "model": "m",
		"fallback_provider": ProviderOpenCodeGo, "fallback_model": "fm", "fallback_api_key": "fallback-key",
	})
	fc, _ = c.FallbackConfig()
	if fc.APIKey != "fallback-key" {
		t.Fatalf("explicit fallback key must win, got %q", fc.APIKey)
	}
	pub := c.PublicMap()
	if _, leaked := pub["fallback_api_key"]; leaked {
		t.Fatalf("public map leaks fallback key")
	}
	if pub["has_fallback_api_key"] != true {
		t.Fatalf("expected has_fallback_api_key true, got %v", pub["has_fallback_api_key"])
	}
	// No fallback configured.
	c, _ = ParseConfig(map[string]any{"provider": ProviderOpenCodeGo, "api_key": "k", "model": "m"})
	if pub := c.PublicMap(); pub["has_fallback_api_key"] != false {
		t.Fatalf("expected has_fallback_api_key false")
	}
	if _, ok := c.FallbackConfig(); ok {
		t.Fatalf("fallback should be disabled")
	}
}
