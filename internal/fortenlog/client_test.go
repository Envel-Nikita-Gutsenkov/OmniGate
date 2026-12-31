package fortenlog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientConfiguredAndBaseURL(t *testing.T) {
	if (&Client{}).Configured() {
		t.Fatal("empty client must not be configured")
	}
	if New(Options{BaseURL: "https://fl.example"}).Configured() {
		t.Fatal("client without token must not be configured")
	}
	c := New(Options{BaseURL: "https://fl.example/", Token: "flpat_x"})
	if !c.Configured() {
		t.Fatal("expected configured client")
	}
	if c.baseURL != "https://fl.example/v1" {
		t.Fatalf("unexpected base url %q", c.baseURL)
	}
	c2 := New(Options{BaseURL: "https://fl.example/v1/", Token: "flpat_x"})
	if c2.baseURL != "https://fl.example/v1" {
		t.Fatalf("unexpected base url %q", c2.baseURL)
	}
}

func TestClientReadOnlyRequestAndPagination(t *testing.T) {
	var gotMethod, gotAuth, gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":1,"limit":500,"offset":0,"items":[{"id":42,"title":"boom","culprit":"main.go","status":"unhandled","count":3,"users_affected":2,"first_seen":"2026-01-01T00:00:00Z","last_seen":1767225600,"project_id":7}]}`))
	}))
	defer srv.Close()

	c := New(Options{BaseURL: srv.URL, Token: "flpat_secret", Timeout: 2 * time.Second})
	page, err := c.ListIssues(context.Background(), "7", IssueQuery{Status: "unhandled", Q: "boom", Sort: "count", Limit: 9999, Offset: -5})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Fatalf("method = %q, want GET", gotMethod)
	}
	if gotAuth != "Bearer flpat_secret" {
		t.Fatalf("unexpected auth header %q", gotAuth)
	}
	if gotPath != "/v1/projects/7/issues" {
		t.Fatalf("unexpected path %q", gotPath)
	}
	for _, want := range []string{"limit=500", "offset=0", "status=unhandled", "q=boom", "sort=count"} {
		if !strings.Contains(gotQuery, want) {
			t.Fatalf("query %q missing %q", gotQuery, want)
		}
	}
	if len(page.Items) != 1 || page.Items[0].ID.String() != "42" || page.Items[0].UsersAffected != 2 {
		t.Fatalf("unexpected page %+v", page)
	}
	if page.Total != 1 || page.Items[0].LastSeen.String() != "1767225600" {
		t.Fatalf("unexpected flex fields %+v", page.Items[0])
	}
}

func TestClientDefaultProjectAndReleases(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/9/releases" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"project_id":9,"releases":["1.2.3","1.2.2"],"total":2}`))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Token: "flpat_secret", ProjectID: "9"})
	rels, err := c.ListReleases(context.Background(), "")
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	if len(rels.Releases) != 2 || rels.Releases[0] != "1.2.3" {
		t.Fatalf("unexpected releases %+v", rels)
	}
}

func TestClientEventPayloadPreviewTruncated(t *testing.T) {
	long := strings.Repeat("x", maxPreviewLine+50)
	many := make([]string, 0, maxPreviewLines+5)
	for i := 0; i < maxPreviewLines+5; i++ {
		many = append(many, `"`+long+`"`)
	}
	body := `{"id":55,"issue_id":42,"timestamp":"2026-01-01T00:00:00Z","event_type":"exception","os":"Windows","browser":"","region":"RU","release_version":"1.0.0","environment":"production","hwid":"abc","payload":[` + strings.Join(many, ",") + `],"payload_size_original":999999,"payload_size_compressed":12345}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/7/issues/42/events/55" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Token: "flpat_secret", ProjectID: "7"})
	ev, err := c.GetEvent(context.Background(), "", "42", "55")
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if !ev.PayloadTruncated {
		t.Fatal("expected truncated payload preview")
	}
	if len(ev.Payload) > maxPreviewLines {
		t.Fatalf("preview has %d lines, want <= %d", len(ev.Payload), maxPreviewLines)
	}
	total := 0
	for _, l := range ev.Payload {
		total += len(l)
		if len(l) > maxPreviewLine+4 {
			t.Fatalf("preview line too long: %d", len(l))
		}
	}
	if total > maxPreviewTotal+8 {
		t.Fatalf("preview too large: %d", total)
	}
	if ev.PayloadSizeOriginal != 999999 || ev.PayloadSizeCompressed != 12345 {
		t.Fatalf("unexpected sizes %+v", ev)
	}
}

func TestClientErrorDoesNotLeakToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Token: "flpat_supersecret"})
	_, err := c.ListProjects(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "flpat_supersecret") {
		t.Fatalf("error leaked token: %v", err)
	}
	if !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestClientUnconfigured(t *testing.T) {
	c := New(Options{})
	if _, err := c.System(context.Background()); err == nil {
		t.Fatal("expected error for unconfigured client")
	}
}

func TestListProjectsShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"projects":[{"id":1,"name":"App","created_at":1700000000,"retention_days":30}],"total":1}`))
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL, Token: "flpat_x"})
	pl, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	b, _ := json.Marshal(pl)
	if !strings.Contains(string(b), `"id":"1"`) {
		t.Fatalf("unexpected json %s", b)
	}
	if len(pl.Projects) != 1 || pl.Projects[0].Name != "App" || pl.Projects[0].CreatedAt.String() != "1700000000" {
		t.Fatalf("unexpected projects %+v", pl)
	}
}
