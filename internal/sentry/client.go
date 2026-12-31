// Package sentry is a small read-only client for the Sentry REST API.
// It only performs GET requests and never exposes the auth token in errors or
// logs.
package sentry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Options configures the read-only Sentry client.
type Options struct {
	BaseURL   string
	Org       string
	Project   string
	ProjectID string
	Region    string
	Token     string
	Timeout   time.Duration
}

// Client performs read-only Sentry API queries.
type Client struct {
	baseURL   string
	org       string
	project   string
	projectID string
	token     string
	http      *http.Client
}

// New builds a client. BaseURL defaults to https://sentry.io/api/0/.
func New(o Options) *Client {
	base := strings.TrimSpace(o.BaseURL)
	if base == "" {
		base = "https://sentry.io/api/0/"
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{
		baseURL:   base,
		org:       strings.TrimSpace(o.Org),
		project:   strings.TrimSpace(o.Project),
		projectID: strings.TrimSpace(o.ProjectID),
		token:     strings.TrimSpace(o.Token),
		http:      &http.Client{Timeout: timeout},
	}
}

// Configured reports whether org, project and token are present.
func (c *Client) Configured() bool {
	return c != nil && c.org != "" && c.token != "" && c.project != ""
}

// Error is a sanitized API error (never includes the auth token).
type Error struct {
	Status int
	Path   string
	Body   string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("sentry API %s returned HTTP %d", e.Path, e.Status)
	if b := strings.TrimSpace(e.Body); b != "" {
		if len(b) > 200 {
			b = b[:200]
		}
		msg += ": " + b
	}
	return msg
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	if !c.Configured() {
		return fmt.Errorf("sentry is not configured")
	}
	u := strings.TrimRight(c.baseURL, "/") + "/" + strings.TrimLeft(path, "/")
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("sentry request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "omnigate-sentry-readonly/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sentry request failed: %v", sanitizeErr(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &Error{Status: resp.StatusCode, Path: path, Body: string(body)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("sentry decode: %v", err)
	}
	return nil
}

func sanitizeErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// Issue is the subset of a Sentry issue used for support analysis.
type Issue struct {
	ID        string         `json:"id"`
	ShortID   string         `json:"shortId"`
	Title     string         `json:"title"`
	Culprit   string         `json:"culprit"`
	Level     string         `json:"level"`
	Status    string         `json:"status"`
	Count     string         `json:"count"`
	UserCount int            `json:"userCount"`
	FirstSeen string         `json:"firstSeen"`
	LastSeen  string         `json:"lastSeen"`
	Permalink string         `json:"permalink"`
	Metadata  map[string]any `json:"metadata"`
	Project   struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"project"`
}

// Release is the subset of a Sentry release used for version checks.
type Release struct {
	Version      string `json:"version"`
	DateCreated  string `json:"dateCreated"`
	DateReleased string `json:"dateReleased"`
	Projects     []struct {
		Slug string `json:"slug"`
	} `json:"projects"`
}

// ReleaseFile is one artifact attached to a release.
type ReleaseFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ListIssues returns issues matching query, sorted by frequency.
func (c *Client) ListIssues(ctx context.Context, query string, period string, limit int) ([]Issue, error) {
	if strings.TrimSpace(query) == "" {
		query = "is:unresolved"
	}
	if period == "" {
		period = "14d"
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	q := url.Values{}
	q.Set("query", query)
	q.Set("statsPeriod", period)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("sort", "freq")
	if c.projectID != "" {
		q.Set("project", c.projectID)
	}
	var out []Issue
	if err := c.get(ctx, "organizations/"+url.PathEscape(c.org)+"/issues/", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetIssue returns one issue by its numeric issue ID.
func (c *Client) GetIssue(ctx context.Context, issueID string) (Issue, error) {
	var out Issue
	path := "organizations/" + url.PathEscape(c.org) + "/issues/" + url.PathEscape(strings.TrimSpace(issueID)) + "/"
	if err := c.get(ctx, path, nil, &out); err != nil {
		return out, err
	}
	return out, nil
}

// IssueEvents returns the latest events of an issue as generic JSON objects
// (full event bodies include entries/exceptions/contexts).
func (c *Client) IssueEvents(ctx context.Context, issueID string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	q := url.Values{}
	q.Set("full", "true")
	q.Set("limit", strconv.Itoa(limit))
	var out []map[string]any
	path := "organizations/" + url.PathEscape(c.org) + "/issues/" + url.PathEscape(strings.TrimSpace(issueID)) + "/events/"
	if err := c.get(ctx, path, q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// LatestEvent returns the latest event of an issue.
func (c *Client) LatestEvent(ctx context.Context, issueID string) (map[string]any, error) {
	var out map[string]any
	path := "organizations/" + url.PathEscape(c.org) + "/issues/" + url.PathEscape(strings.TrimSpace(issueID)) + "/events/latest/"
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetEvent returns one event by event ID from the configured project.
func (c *Client) GetEvent(ctx context.Context, eventID string) (map[string]any, error) {
	var out map[string]any
	path := "projects/" + url.PathEscape(c.org) + "/" + url.PathEscape(c.project) + "/events/" + url.PathEscape(strings.TrimSpace(eventID)) + "/"
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListReleases returns the most recent releases of the organization.
func (c *Client) ListReleases(ctx context.Context, perPage int) ([]Release, error) {
	if perPage <= 0 || perPage > 100 {
		perPage = 15
	}
	q := url.Values{}
	q.Set("per_page", strconv.Itoa(perPage))
	var out []Release
	if err := c.get(ctx, "organizations/"+url.PathEscape(c.org)+"/releases/", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReleaseFiles returns artifacts (source maps etc.) of one release.
func (c *Client) ReleaseFiles(ctx context.Context, version string) ([]ReleaseFile, error) {
	var out []ReleaseFile
	path := "projects/" + url.PathEscape(c.org) + "/" + url.PathEscape(c.project) + "/releases/" + url.PathEscape(strings.TrimSpace(version)) + "/files/"
	if err := c.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// EventSummary extracts a compact safe summary from a generic Sentry event.
func EventSummary(ev map[string]any) string {
	if len(ev) == 0 {
		return ""
	}
	parts := []string{}
	if t, _ := ev["title"].(string); strings.TrimSpace(t) != "" {
		parts = append(parts, strings.TrimSpace(t))
	}
	if m, _ := ev["message"].(string); strings.TrimSpace(m) != "" && !strings.Contains(strings.Join(parts, " "), strings.TrimSpace(m)) {
		parts = append(parts, strings.TrimSpace(m))
	}
	if c, _ := ev["culprit"].(string); strings.TrimSpace(c) != "" {
		parts = append(parts, "at "+strings.TrimSpace(c))
	}
	if d, _ := ev["dateCreated"].(string); strings.TrimSpace(d) != "" {
		parts = append(parts, strings.TrimSpace(d))
	}
	return strings.Join(parts, " | ")
}
