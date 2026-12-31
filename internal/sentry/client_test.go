package sentry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestClient(t *testing.T, h http.HandlerFunc) (*Client, *httptest.Server, *[]string) {
	t.Helper()
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c := New(Options{
		BaseURL:   srv.URL + "/api/0/",
		Org:       "org-test",
		Project:   "node",
		ProjectID: "42",
		Token:     "secret-token-value",
	})
	return c, srv, &methods
}

func TestListIssuesAndReadOnly(t *testing.T) {
	c, _, methods := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/0/organizations/org-test/issues/" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret-token-value" {
			t.Errorf("missing bearer auth")
		}
		if r.URL.Query().Get("project") != "42" {
			t.Errorf("project filter missing: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[{"id":"1","shortId":"NODE-AA","title":"Boom","count":"12","userCount":3}]`))
	})
	issues, err := c.ListIssues(context.Background(), "is:unresolved", "14d", 5)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 1 || issues[0].ShortID != "NODE-AA" || issues[0].Title != "Boom" || issues[0].Count != "12" {
		t.Fatalf("unexpected issues: %+v", issues)
	}
	for _, m := range *methods {
		if m != http.MethodGet {
			t.Fatalf("client must be GET-only, saw %s", m)
		}
	}
}

func TestErrorsDoNotLeakToken(t *testing.T) {
	c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	})
	_, err := c.ListReleases(context.Background(), 5)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "secret-token-value") {
		t.Fatalf("token leaked in error: %v", err)
	}
	var apiErr *Error
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected HTTP status in error, got %v", err)
	}
	_ = apiErr
}

func TestUnconfigured(t *testing.T) {
	c := New(Options{Org: "org"})
	if c.Configured() {
		t.Fatal("client without token must not be configured")
	}
	if _, err := c.ListIssues(context.Background(), "", "", 0); err == nil {
		t.Fatal("expected error for unconfigured client")
	}
}

func TestReleasesAndEventSummary(t *testing.T) {
	c, _, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/"):
			_, _ = w.Write([]byte(`[{"version":"ExampleApp@3.2.10+206d5f3"}]`))
		case strings.Contains(r.URL.Path, "/events/latest/"):
			_, _ = w.Write([]byte(`{"title":"Crash","message":"java unreachable","culprit":"GameService.start","dateCreated":"2026-12-20T10:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	})
	rels, err := c.ListReleases(context.Background(), 1)
	if err != nil || len(rels) != 1 || rels[0].Version != "ExampleApp@3.2.10+206d5f3" {
		t.Fatalf("releases: %+v err=%v", rels, err)
	}
	ev, err := c.LatestEvent(context.Background(), "123")
	if err != nil {
		t.Fatalf("LatestEvent: %v", err)
	}
	sum := EventSummary(ev)
	for _, want := range []string{"Crash", "java unreachable", "GameService.start"} {
		if !strings.Contains(sum, want) {
			t.Fatalf("summary %q missing %q", sum, want)
		}
	}
}
