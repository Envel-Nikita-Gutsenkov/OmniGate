// Package config loads and validates gateway configuration from YAML and environment.
package config

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

func (c *Config) Validate() error {
	switch c.Server.Mode {
	case "local", "private_network", "relay":
	default:
		return fmt.Errorf("invalid server.mode %q", c.Server.Mode)
	}
	if c.Server.AdminPort < 1 || c.Server.AdminPort > 65535 {
		return fmt.Errorf("invalid server.admin_port")
	}
	if c.Server.MCPPort < 1 || c.Server.MCPPort > 65535 {
		return fmt.Errorf("invalid server.mcp_port")
	}
	if c.Server.PublicAdmin && len(c.Server.AllowedOrigins) == 0 {
		return fmt.Errorf("public_admin requires explicit allowed_origins")
	}
	switch c.Synchronization.Mode {
	case "cache_only", "cache_first", "manual_refresh", "live", "offline":
	default:
		return fmt.Errorf("invalid synchronization.mode %q", c.Synchronization.Mode)
	}
	if c.Synchronization.InitialChatLimit < 1 || c.Synchronization.InitialChatLimit > 100 {
		return fmt.Errorf("initial_chat_limit out of range")
	}
	if c.Synchronization.InitialMessageLimit < 1 || c.Synchronization.InitialMessageLimit > 100 {
		return fmt.Errorf("initial_message_limit out of range")
	}
	if c.Synchronization.MaxMessagesPerRequest < 1 || c.Synchronization.MaxMessagesPerRequest > 500 {
		return fmt.Errorf("max_messages_per_request out of range")
	}
	if c.Scheduler.HistoryConcurrency < 1 || c.Scheduler.HistoryConcurrency > 8 {
		return fmt.Errorf("scheduler.history_concurrency out of range")
	}
	if c.Storage.DataDir == "" {
		return fmt.Errorf("storage.data_dir required")
	}
	if c.Security.SessionTimeoutMinutes < 1 {
		c.Security.SessionTimeoutMinutes = 15
	}
	if c.Security.MaxBodyBytes <= 0 {
		c.Security.MaxBodyBytes = 4 << 20
	}
	if c.Server.ReadTimeoutSec <= 0 {
		c.Server.ReadTimeoutSec = 15
	}
	if c.Server.WriteTimeoutSec <= 0 {
		c.Server.WriteTimeoutSec = 60
	}
	if c.Security.ExternalProcessing {
		return fmt.Errorf("external processing is not implemented in this build and must remain disabled")
	}
	c.Public.URL = strings.TrimRight(strings.TrimSpace(c.Public.URL), "/")
	if c.Public.Enabled {
		if _, _, err := net.SplitHostPort(c.Public.ListenAddr); err != nil {
			return fmt.Errorf("invalid public.listen_addr %q", c.Public.ListenAddr)
		}
		if (c.Public.TLSCertFile == "") != (c.Public.TLSKeyFile == "") {
			return fmt.Errorf("public.tls_cert_file and public.tls_key_file must be set together")
		}
	}
	if err := validateTrustedProxies(c.Public.TrustedProxies); err != nil {
		return err
	}
	if c.Public.URL != "" {
		u, err := url.Parse(c.Public.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("public.url must be an https origin without path, e.g. https://mcp.example.com")
		}
	}
	if c.OAuth.Enabled && !c.Public.Enabled {
		return fmt.Errorf("oauth.enabled requires public.enabled")
	}
	if c.OAuth.Enabled && c.Public.URL == "" {
		return fmt.Errorf("oauth.enabled requires public.url")
	}
	if c.OAuth.AccessTokenMinutes <= 0 {
		c.OAuth.AccessTokenMinutes = 60
	}
	if c.OAuth.AccessTokenMinutes > 24*60 {
		return fmt.Errorf("oauth.access_token_minutes too large (max 1440)")
	}
	if c.OAuth.RefreshTokenDays <= 0 {
		c.OAuth.RefreshTokenDays = 30
	}
	if c.OAuth.RefreshTokenDays > 365 {
		return fmt.Errorf("oauth.refresh_token_days too large (max 365)")
	}
	if c.OAuth.CodeMinutes <= 0 {
		c.OAuth.CodeMinutes = 5
	}
	if c.OAuth.CodeMinutes > 15 {
		return fmt.Errorf("oauth.code_minutes too large (max 15)")
	}
	sec := &c.Integrations.Telegram.Secretary
	if sec.PollTimeoutSec <= 0 {
		sec.PollTimeoutSec = 30
	}
	if sec.PollTimeoutSec < 1 || sec.PollTimeoutSec > 60 {
		return fmt.Errorf("telegram.secretary.poll_timeout_seconds out of range (1-60)")
	}
	if sec.LogRetentionDays <= 0 {
		sec.LogRetentionDays = 30
	}
	if sec.LogRetentionDays < 1 || sec.LogRetentionDays > 365 {
		return fmt.Errorf("telegram.secretary.log_retention_days out of range (1-365)")
	}
	if sec.CacheLimitMB <= 0 {
		sec.CacheLimitMB = 100
	}
	if sec.CacheLimitMB < 1 || sec.CacheLimitMB > 4096 {
		return fmt.Errorf("telegram.secretary.cache_limit_mb out of range (1-4096)")
	}
	if len(sec.AllowedUserIDs) == 0 {
		sec.AllowedUserIDs = []int64{DefaultTelegramSecretaryUserID}
	}
	seen := map[int64]bool{}
	clean := make([]int64, 0, len(sec.AllowedUserIDs))
	for _, id := range sec.AllowedUserIDs {
		if id <= 0 {
			return fmt.Errorf("telegram.secretary.allowed_user_ids must contain positive ids")
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	seenNames := map[string]bool{}
	cleanNames := make([]string, 0, len(sec.AllowedUsernames))
	for _, raw := range sec.AllowedUsernames {
		name := normalizeTelegramUsername(raw)
		if !validTelegramUsername(name) {
			return fmt.Errorf("telegram.secretary.allowed_usernames contains invalid username")
		}
		if !seenNames[name] {
			seenNames[name] = true
			cleanNames = append(cleanNames, name)
		}
	}
	if len(clean)+len(cleanNames) > 100 {
		return fmt.Errorf("telegram.secretary allowed users too large (max 100)")
	}
	sec.AllowedUserIDs = clean
	sec.AllowedUsernames = cleanNames
	st := &c.Sentry
	st.Org = strings.TrimSpace(st.Org)
	st.OrgID = strings.TrimSpace(st.OrgID)
	st.Project = strings.TrimSpace(st.Project)
	st.ProjectID = strings.TrimSpace(st.ProjectID)
	st.Region = strings.ToLower(strings.TrimSpace(st.Region))
	st.AuthToken = strings.TrimSpace(st.AuthToken)
	st.DSN = strings.TrimSpace(st.DSN)
	if st.APIURL == "" {
		st.APIURL = "https://sentry.io/api/0/"
	}
	st.APIURL = strings.TrimRight(st.APIURL, "/") + "/"
	if st.APIURL != "" {
		u, err := url.Parse(st.APIURL)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("sentry.api_url must be an https URL")
		}
	}
	if st.Configured() || st.Enabled {
		if st.Org == "" || st.Project == "" {
			return fmt.Errorf("sentry.org and sentry.project are required")
		}
		if st.AuthToken == "" {
			return fmt.Errorf("sentry.auth_token is required")
		}
		for name, val := range map[string]string{"org": st.Org, "project": st.Project} {
			if !validSentrySlug(val) {
				return fmt.Errorf("sentry.%s contains invalid characters", name)
			}
		}
	}
	fl := &c.FortenLog
	fl.BaseURL = strings.TrimRight(strings.TrimSpace(fl.BaseURL), "/")
	fl.Token = strings.TrimSpace(fl.Token)
	fl.ProjectID = strings.TrimSpace(fl.ProjectID)
	fl.UIURL = strings.TrimRight(strings.TrimSpace(fl.UIURL), "/")
	fl.ProjectURLTemplate = strings.TrimSpace(fl.ProjectURLTemplate)
	fl.IssueURLTemplate = strings.TrimSpace(fl.IssueURLTemplate)
	fl.EventURLTemplate = strings.TrimSpace(fl.EventURLTemplate)
	if fl.TimeoutSec <= 0 {
		fl.TimeoutSec = 12
	}
	if fl.TimeoutSec < 1 || fl.TimeoutSec > 60 {
		return fmt.Errorf("fortenlog.timeout_seconds out of range (1-60)")
	}
	if fl.BaseURL != "" {
		u, err := url.Parse(fl.BaseURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("fortenlog.base_url must be an https URL")
		}
	}
	if fl.UIURL != "" {
		u, err := url.Parse(fl.UIURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("fortenlog.ui_url must be an https URL")
		}
	}
	if fl.ProjectID != "" && !validFortenlogID(fl.ProjectID) {
		return fmt.Errorf("fortenlog.project_id contains invalid characters")
	}
	for name, tmpl := range map[string]string{
		"project_url_template": fl.ProjectURLTemplate,
		"issue_url_template":   fl.IssueURLTemplate,
		"event_url_template":   fl.EventURLTemplate,
	} {
		if err := validateFortenlogTemplate(fl.UIURL, tmpl); err != nil {
			return fmt.Errorf("fortenlog.%s %v", name, err)
		}
	}
	if fl.Configured() || fl.Enabled {
		if fl.BaseURL == "" {
			return fmt.Errorf("fortenlog.base_url is required")
		}
		if fl.Token == "" {
			return fmt.Errorf("fortenlog.token is required")
		}
	}
	d := &c.Diagnostics
	d.LogPath = strings.TrimSpace(d.LogPath)
	if d.MaxBytes <= 0 {
		d.MaxBytes = 256 << 10
	}
	if d.MaxBytes < 4096 || d.MaxBytes > 64<<20 {
		return fmt.Errorf("diagnostics.max_bytes out of range (4096-67108864)")
	}
	if d.MaxFiles <= 0 {
		d.MaxFiles = 3
	}
	if d.MaxFiles < 1 || d.MaxFiles > 20 {
		return fmt.Errorf("diagnostics.max_files out of range (1-20)")
	}
	if d.WindowSeconds <= 0 {
		d.WindowSeconds = 600
	}
	if d.WindowSeconds < 10 || d.WindowSeconds > 86400 {
		return fmt.Errorf("diagnostics.window_seconds out of range (10-86400)")
	}
	if d.FlushSeconds <= 0 {
		d.FlushSeconds = 30
	}
	if d.FlushSeconds < 5 || d.FlushSeconds > d.WindowSeconds {
		return fmt.Errorf("diagnostics.flush_seconds out of range (5-window_seconds)")
	}
	return nil
}

func validSentrySlug(v string) bool {
	if v == "" || len(v) > 100 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func validFortenlogID(v string) bool {
	if v == "" || len(v) > 128 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}

// validateFortenlogTemplate accepts an empty template, a path relative to
// uiURL, or an absolute https URL. Only {project_id}, {issue_id} and {event_id}
// placeholders are allowed.
func validateFortenlogTemplate(uiURL, tmpl string) error {
	if tmpl == "" {
		return nil
	}
	s := strings.NewReplacer("{project_id}", "1", "{issue_id}", "2", "{event_id}", "3").Replace(tmpl)
	if strings.ContainsAny(s, "{}\n\r\t ") {
		return fmt.Errorf("contains invalid characters or unknown placeholders")
	}
	if strings.HasPrefix(s, "/") {
		if uiURL == "" {
			return fmt.Errorf("relative template requires fortenlog.ui_url")
		}
		s = uiURL + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("must be an https URL (or a path relative to ui_url)")
	}
	return nil
}
