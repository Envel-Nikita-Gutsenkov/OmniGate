// Package fortenlog is a small read-only client for the FortenLog REST API
// (https://github.com/Envel-Nikita-Gutsenkov/FortenLog). It only performs GET
// requests and never exposes the API token in errors or logs.
package fortenlog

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

const (
	// DefaultLimit is the page size used when no limit is supplied.
	DefaultLimit = 50
	// MaxLimit is the largest page size accepted by FortenLog.
	MaxLimit = 500

	maxPreviewLines = 20
	maxPreviewLine  = 600
	maxPreviewTotal = 6000
)

// Options configures the read-only FortenLog client.
type Options struct {
	BaseURL   string
	Token     string
	ProjectID string
	Timeout   time.Duration
}

// Client performs read-only FortenLog API queries.
type Client struct {
	baseURL   string
	token     string
	projectID string
	http      *http.Client
}

// New builds a client. BaseURL must be the FortenLog origin (optionally
// already ending in /v1); a trailing /v1 is appended when missing.
func New(o Options) *Client {
	base := strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	if base != "" && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	return &Client{
		baseURL:   base,
		token:     strings.TrimSpace(o.Token),
		projectID: strings.TrimSpace(o.ProjectID),
		http:      &http.Client{Timeout: timeout},
	}
}

// Configured reports whether base URL and token are present.
func (c *Client) Configured() bool {
	return c != nil && c.baseURL != "" && c.token != ""
}

// DefaultProjectID returns the project configured for the client (may be empty).
func (c *Client) DefaultProjectID() string {
	if c == nil {
		return ""
	}
	return c.projectID
}

// Error is a sanitized API error (never includes the auth token).
type Error struct {
	Status int
	Path   string
	Body   string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("fortenlog API %s returned HTTP %d", e.Path, e.Status)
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
		return fmt.Errorf("fortenlog is not configured")
	}
	u := c.baseURL + "/" + strings.TrimLeft(path, "/")
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("fortenlog request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "omnigate-fortenlog-readonly/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("fortenlog request failed: %v", sanitizeErr(err))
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
		return fmt.Errorf("fortenlog decode: %v", err)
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

// FlexString unmarshals a JSON string, number, bool or null into a string.
// FortenLog uses numeric ids and mixed timestamp formats across endpoints.
type FlexString string

func (f *FlexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexString(v)
		return nil
	}
	*f = FlexString(s)
	return nil
}

func (f FlexString) MarshalJSON() ([]byte, error) { return json.Marshal(string(f)) }

func (f FlexString) String() string { return string(f) }

// System is the response of GET /v1/system.
type System struct {
	Version            string     `json:"version"`
	APIVersion         string     `json:"api_version"`
	Server             string     `json:"server"`
	AccessibleProjects FlexString `json:"accessible_projects"`
	ProjectCount       int        `json:"project_count"`
}

// Project is one FortenLog project.
type Project struct {
	ID            FlexString `json:"id"`
	Name          string     `json:"name"`
	CreatedAt     FlexString `json:"created_at"`
	RetentionDays int        `json:"retention_days"`
	ProjectID     FlexString `json:"project_id"`
}

// ProjectList is the paginated response of GET /v1/projects.
type ProjectList struct {
	Projects []Project `json:"projects"`
	Total    int       `json:"total"`
}

// ReleaseList is the response of GET /v1/projects/:id/releases.
type ReleaseList struct {
	ProjectID FlexString `json:"project_id"`
	Releases  []string   `json:"releases"`
	Total     int        `json:"total"`
}

// Issue is one FortenLog issue.
type Issue struct {
	ID                FlexString `json:"id"`
	Title             string     `json:"title"`
	Culprit           string     `json:"culprit"`
	Status            string     `json:"status"`
	Count             int        `json:"count"`
	UsersAffected     int        `json:"users_affected"`
	FirstSeen         FlexString `json:"first_seen"`
	LastSeen          FlexString `json:"last_seen"`
	IsSuppressed      bool       `json:"is_suppressed"`
	ResolvedInVersion string     `json:"resolved_in_version"`
	ProjectID         FlexString `json:"project_id"`
}

// IssuePage is the paginated response of the issues endpoints.
type IssuePage struct {
	Total  int     `json:"total"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
	Items  []Issue `json:"items"`
}

// Event is one FortenLog event (summary, without payload).
type Event struct {
	ID             FlexString `json:"id"`
	IssueID        FlexString `json:"issue_id"`
	Timestamp      FlexString `json:"timestamp"`
	EventType      string     `json:"event_type"`
	OS             string     `json:"os"`
	Browser        string     `json:"browser"`
	Region         string     `json:"region"`
	ReleaseVersion string     `json:"release_version"`
	Environment    string     `json:"environment"`
	HWID           string     `json:"hwid"`
}

// EventPage is the paginated response of the events endpoints.
type EventPage struct {
	Total  int     `json:"total"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
	Items  []Event `json:"items"`
}

// EventDetail is a single event with an aggressively truncated payload preview.
type EventDetail struct {
	Event
	Payload               []string
	PayloadTruncated      bool
	PayloadSizeOriginal   int64
	PayloadSizeCompressed int64
}

// IssueQuery selects one page of issues.
type IssueQuery struct {
	Status string // unhandled | resolved
	Q      string
	Sort   string // last_seen | first_seen | count | users_affected
	Limit  int
	Offset int
}

// EventQuery selects one page of events.
type EventQuery struct {
	EventType   string
	Environment string
	Release     string
	Since       string
	Until       string
	Limit       int
	Offset      int
}

// ClampLimit bounds a requested page size to 1..MaxLimit, defaulting to
// DefaultLimit when unset.
func ClampLimit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	if n > MaxLimit {
		return MaxLimit
	}
	return n
}

// ClampOffset normalizes a negative offset to zero.
func ClampOffset(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

func projectPath(projectID, suffix string) string {
	return "projects/" + url.PathEscape(strings.TrimSpace(projectID)) + suffix
}

// System returns server metadata.
func (c *Client) System(ctx context.Context) (System, error) {
	var out System
	if err := c.get(ctx, "system", nil, &out); err != nil {
		return out, err
	}
	return out, nil
}

// ListProjects returns accessible projects.
func (c *Client) ListProjects(ctx context.Context) (ProjectList, error) {
	var out ProjectList
	if err := c.get(ctx, "projects", nil, &out); err != nil {
		return out, err
	}
	if out.Projects == nil {
		out.Projects = []Project{}
	}
	return out, nil
}

// GetProject returns one project.
func (c *Client) GetProject(ctx context.Context, projectID string) (Project, error) {
	var out Project
	if err := c.get(ctx, projectPath(projectID, ""), nil, &out); err != nil {
		return out, err
	}
	return out, nil
}

// ListReleases returns release names of a project (FortenLog caps the list at
// 500 strings).
func (c *Client) ListReleases(ctx context.Context, projectID string) (ReleaseList, error) {
	var out ReleaseList
	if strings.TrimSpace(projectID) == "" {
		projectID = c.projectID
	}
	if err := c.get(ctx, projectPath(projectID, "/releases"), nil, &out); err != nil {
		return out, err
	}
	if out.Releases == nil {
		out.Releases = []string{}
	}
	return out, nil
}

func issueQueryValues(q IssueQuery) url.Values {
	v := url.Values{}
	v.Set("limit", strconv.Itoa(ClampLimit(q.Limit)))
	v.Set("offset", strconv.Itoa(ClampOffset(q.Offset)))
	switch strings.ToLower(strings.TrimSpace(q.Status)) {
	case "unhandled", "resolved":
		v.Set("status", strings.ToLower(strings.TrimSpace(q.Status)))
	}
	if s := strings.TrimSpace(q.Q); s != "" {
		if len(s) > 200 {
			s = s[:200]
		}
		v.Set("q", s)
	}
	switch strings.ToLower(strings.TrimSpace(q.Sort)) {
	case "first_seen", "count", "users_affected", "last_seen":
		v.Set("sort", strings.ToLower(strings.TrimSpace(q.Sort)))
	}
	return v
}

// ListIssues returns one page of project issues.
func (c *Client) ListIssues(ctx context.Context, projectID string, q IssueQuery) (IssuePage, error) {
	var out IssuePage
	if strings.TrimSpace(projectID) == "" {
		projectID = c.projectID
	}
	if err := c.get(ctx, projectPath(projectID, "/issues"), issueQueryValues(q), &out); err != nil {
		return out, err
	}
	if out.Items == nil {
		out.Items = []Issue{}
	}
	if out.Limit <= 0 {
		out.Limit = ClampLimit(q.Limit)
	}
	if out.Offset < 0 {
		out.Offset = 0
	}
	return out, nil
}

// GetIssue returns one issue.
func (c *Client) GetIssue(ctx context.Context, projectID, issueID string) (Issue, error) {
	var out Issue
	if strings.TrimSpace(projectID) == "" {
		projectID = c.projectID
	}
	if err := c.get(ctx, projectPath(projectID, "/issues/"+url.PathEscape(strings.TrimSpace(issueID))), nil, &out); err != nil {
		return out, err
	}
	return out, nil
}

func eventQueryValues(q EventQuery) url.Values {
	v := url.Values{}
	v.Set("limit", strconv.Itoa(ClampLimit(q.Limit)))
	v.Set("offset", strconv.Itoa(ClampOffset(q.Offset)))
	add := func(key, val string) {
		if s := strings.TrimSpace(val); s != "" {
			if len(s) > 200 {
				s = s[:200]
			}
			v.Set(key, s)
		}
	}
	add("event_type", q.EventType)
	add("environment", q.Environment)
	add("release", q.Release)
	add("since", q.Since)
	add("until", q.Until)
	return v
}

// ListEvents returns one page of project events (without payloads).
func (c *Client) ListEvents(ctx context.Context, projectID string, q EventQuery) (EventPage, error) {
	var out EventPage
	if strings.TrimSpace(projectID) == "" {
		projectID = c.projectID
	}
	if err := c.get(ctx, projectPath(projectID, "/events"), eventQueryValues(q), &out); err != nil {
		return out, err
	}
	if out.Items == nil {
		out.Items = []Event{}
	}
	return out, nil
}

// ListIssueEvents returns one page of events belonging to an issue.
func (c *Client) ListIssueEvents(ctx context.Context, projectID, issueID string, limit, offset int) (EventPage, error) {
	var out EventPage
	if strings.TrimSpace(projectID) == "" {
		projectID = c.projectID
	}
	path := projectPath(projectID, "/issues/"+url.PathEscape(strings.TrimSpace(issueID))+"/events")
	if err := c.get(ctx, path, eventQueryValues(EventQuery{Limit: limit, Offset: offset}), &out); err != nil {
		return out, err
	}
	if out.Items == nil {
		out.Items = []Event{}
	}
	return out, nil
}

// GetEvent returns one event with a truncated payload preview. FortenLog event
// payloads can contain the full crash body, so only a bounded preview is
// returned and the raw payload is never exposed.
func (c *Client) GetEvent(ctx context.Context, projectID, issueID, eventID string) (EventDetail, error) {
	var out EventDetail
	if strings.TrimSpace(projectID) == "" {
		projectID = c.projectID
	}
	path := projectPath(projectID, "/issues/"+url.PathEscape(strings.TrimSpace(issueID))+"/events/"+url.PathEscape(strings.TrimSpace(eventID)))
	var raw struct {
		Event
		Payload               []json.RawMessage `json:"payload"`
		PayloadSizeOriginal   int64             `json:"payload_size_original"`
		PayloadSizeCompressed int64             `json:"payload_size_compressed"`
	}
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return out, err
	}
	out.Event = raw.Event
	out.PayloadSizeOriginal = raw.PayloadSizeOriginal
	out.PayloadSizeCompressed = raw.PayloadSizeCompressed
	out.Payload, out.PayloadTruncated = previewPayload(raw.Payload)
	return out, nil
}

// previewPayload renders at most maxPreviewLines payload lines, truncating each
// line and the overall preview.
func previewPayload(lines []json.RawMessage) ([]string, bool) {
	out := make([]string, 0, len(lines))
	total := 0
	truncated := false
	for i, l := range lines {
		if i >= maxPreviewLines {
			truncated = true
			break
		}
		s := string(l)
		if len(s) > maxPreviewLine {
			s = s[:maxPreviewLine] + "…"
			truncated = true
		}
		if total+len(s) > maxPreviewTotal {
			remain := maxPreviewTotal - total
			if remain > 0 {
				out = append(out, s[:remain]+"…")
			}
			truncated = true
			break
		}
		out = append(out, s)
		total += len(s)
	}
	return out, truncated
}
