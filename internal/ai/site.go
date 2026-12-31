package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SiteImage is one image referenced by a site page together with the nearest
// preceding text (for example a launcher step title) and its alt attribute.
type SiteImage struct {
	Src     string `json:"src"`
	Alt     string `json:"alt,omitempty"`
	Context string `json:"context,omitempty"`
}

// SiteLink is one same-site hyperlink extracted from a page.
type SiteLink struct {
	URL  string `json:"url"`
	Text string `json:"text,omitempty"`
}

// SitePage is one crawled HTML page of a website knowledge source.
type SitePage struct {
	URL     string      `json:"url"`
	Path    string      `json:"path"`
	Title   string      `json:"title"`
	Content string      `json:"content"`
	Images  []SiteImage `json:"images,omitempty"`
	Links   []SiteLink  `json:"links,omitempty"`
}

// CrawlOptions bounds a site crawl. Zero values use conservative defaults.
type CrawlOptions struct {
	MaxPages     int
	MaxPageBytes int64
	TotalBytes   int64
	Timeout      time.Duration
	Concurrency  int
	MaxDepth     int
	// AllowPrivate disables the public-IP filter. It exists for tests against
	// httptest servers and is never used by the live configuration/API.
	AllowPrivate bool
}

const (
	siteDefaultMaxPages     = 120
	siteDefaultMaxPageBytes = int64(1 << 20)
	siteDefaultTotalBytes   = int64(16 << 20)
	siteDefaultTimeout      = 20 * time.Second
	siteDefaultConcurrency  = 3
	siteDefaultMaxDepth     = 3
	siteMaxContentRunes     = 12000
	siteMaxImagesPerPage    = 40
	siteMaxLinksPerPage     = 200
	siteMaxRedirects        = 5
	siteMaxScriptsPerPage   = 16
	siteMaxScriptsTotal     = 32
	siteMaxScriptBytes      = int64(512 << 10)
	siteMaxNavLinks         = 300
)

var siteSkipExts = map[string]bool{
	".css": true, ".js": true, ".mjs": true, ".map": true, ".json": true, ".xml": true, ".txt": true,
	".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".svg": true, ".ico": true,
	".bmp": true, ".tif": true, ".tiff": true, ".avif": true, ".mp4": true, ".webm": true, ".mov": true,
	".mp3": true, ".wav": true, ".ogg": true, ".flac": true, ".woff": true, ".woff2": true, ".ttf": true,
	".eot": true, ".otf": true, ".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true,
	".bz2": true, ".xz": true, ".exe": true, ".msi": true, ".dmg": true, ".appimage": true, ".apk": true,
	".deb": true, ".rpm": true, ".iso": true, ".bin": true, ".jar": true, ".class": true, ".pdf": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true, ".csv": true,
	".svgz": true, ".wasm": true, ".php": true, ".asp": true, ".aspx": true,
}

var (
	siteCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	siteHiddenRes = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>`),
		regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>`),
		regexp.MustCompile(`(?is)<noscript\b[^>]*>.*?</noscript\s*>`),
		regexp.MustCompile(`(?is)<template\b[^>]*>.*?</template\s*>`),
		regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg\s*>`),
	}
	siteTitleRe           = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title\s*>`)
	siteH1Re              = regexp.MustCompile(`(?is)<h1\b[^>]*>(.*?)</h1\s*>`)
	siteBrRe              = regexp.MustCompile(`(?i)<br\s*/?>`)
	siteBlockRe           = regexp.MustCompile(`(?i)<(?:/?(?:p|div|li|tr|td|th|h[1-6]|section|article|header|footer|main|nav|ul|ol|table|blockquote|dl|dt|dd|figure|figcaption|form|hr))\b[^>]*>`)
	siteTagRe             = regexp.MustCompile(`(?s)<[^>]*>`)
	siteImgRe             = regexp.MustCompile(`(?is)<img\b([^>]*)>`)
	siteLinkRe            = regexp.MustCompile(`(?is)<a\b([^>]*)>(.*?)</a\s*>`)
	siteAttrRe            = regexp.MustCompile(`(?i)([a-zA-Z_:][-a-zA-Z0-9_:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	siteScriptTagRe       = regexp.MustCompile(`(?is)<script\b([^>]*)>`)
	siteArticleRe         = regexp.MustCompile(`(?is)<article\b[^>]*>(.*?)</article\s*>`)
	siteMainRe            = regexp.MustCompile(`(?is)<main\b[^>]*>(.*?)</main\s*>`)
	siteJSONParseSingleRe = regexp.MustCompile(`(?s)JSON\.parse\(\s*'((\\.|[^'\\])*)'\s*\)`)
	siteJSONParseDoubleRe = regexp.MustCompile(`(?s)JSON\.parse\(\s*"((\\.|[^"\\])*)"\s*\)`)
)

// NormalizeSiteURL validates and canonicalizes a website URL entered by the
// owner. Only public http(s) origins are accepted; credentials, localhost,
// internal host names and private/link-local IP literals are rejected. Query
// strings and fragments are dropped so the same site is stored only once.
func NormalizeSiteURL(raw string) (string, error) {
	return normalizeSiteURL(raw, false)
}

func normalizeSiteURL(raw string, allowPrivate bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("site URL is required")
	}
	if len(raw) > 500 {
		return "", errors.New("site URL is too long")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("invalid site URL")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", errors.New("site URL must use http or https")
	}
	if u.User != nil {
		return "", errors.New("site URL must not contain credentials")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", errors.New("site URL must include a host")
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return "", errors.New("invalid site host")
	}
	if !allowPrivate {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
			strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return "", errors.New("local and internal hosts are not allowed")
		}
		if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
			return "", errors.New("private and local IP addresses are not allowed")
		}
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	out := url.URL{Scheme: scheme, Host: hostPort, Path: path}
	return out.String(), nil
}

// isPrivateIP reports whether ip is loopback, private, link-local, multicast,
// unspecified or another non-public range that a crawler must not reach.
func isPrivateIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 0 {
			return true
		}
		// 100.64.0.0/10 carrier-grade NAT.
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
		// 192.0.0.0/24 protocol assignments and 192.0.2.0/24 docs, 198.18.0.0/15 benchmark.
		if ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 0 {
			return true
		}
		if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
			return true
		}
		// 240.0.0.0/4 reserved and broadcast.
		if ip4[0] >= 240 {
			return true
		}
	}
	return false
}

// siteClient builds a bounded HTTP client whose dialer only connects to public
// IPs (unless AllowPrivate is set), so DNS rebinding and redirects cannot reach
// internal services.
func siteClient(opts CrawlOptions, startAuthority string, timeout time.Duration) (*http.Client, *http.Transport) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           sitePublicDialer(dialer, opts.AllowPrivate),
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          16,
		ForceAttemptHTTP2:     false,
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= siteMaxRedirects {
				return errors.New("too many redirects")
			}
			if s := strings.ToLower(req.URL.Scheme); s != "http" && s != "https" {
				return errors.New("unsupported redirect scheme")
			}
			if !strings.EqualFold(req.URL.Host, startAuthority) {
				return errors.New("redirect to another host is not allowed")
			}
			return nil
		},
	}
	return client, tr
}

func sitePublicDialer(dialer *net.Dialer, allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no addresses for %s", host)
		}
		var lastErr error
		for _, ipa := range ips {
			if !allowPrivate && isPrivateIP(ipa.IP) {
				continue
			}
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("address for %s is private and blocked", host)
	}
}

type siteRobots struct {
	allow    []string
	disallow []string
}

func (r siteRobots) allowed(path string) bool {
	if path == "" {
		path = "/"
	}
	bestLen := -1
	allowed := true
	for _, p := range r.disallow {
		if p != "" && strings.HasPrefix(path, p) && len(p) > bestLen {
			bestLen = len(p)
			allowed = false
		}
	}
	for _, p := range r.allow {
		if p != "" && strings.HasPrefix(path, p) && len(p) >= bestLen {
			bestLen = len(p)
			allowed = true
		}
	}
	return allowed
}

func siteParseRobots(body string) siteRobots {
	var out siteRobots
	active := false
	for _, raw := range strings.Split(body, "\n") {
		line := raw
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.Index(line, ":")
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		switch key {
		case "user-agent":
			active = val == "*" || strings.Contains(strings.ToLower(val), "private-gateway")
		case "disallow":
			if active && val != "" {
				out.disallow = append(out.disallow, val)
			}
		case "allow":
			if active && val != "" {
				out.allow = append(out.allow, val)
			}
		}
	}
	return out
}

type siteTask struct {
	url   string
	depth int
}

type siteFetched struct {
	page SitePage
	// links are absolute same-host candidate URLs to crawl next.
	links []string
	// scripts are same-origin JS chunk URLs referenced by the page;
	// client-rendered menus often keep route metadata there.
	scripts []string
	bytes   int64
	err     error
	url     string
}

// CrawlSite fetches a bounded same-host set of HTML pages starting from rawURL.
// It extracts visible text, local images with their preceding step text and
// same-host links, discovers same-origin JS navigation routes referenced by the
// page, and honors robots.txt. It never follows redirects to another host and
// never connects to private IP addresses unless AllowPrivate is set.
func CrawlSite(ctx context.Context, rawURL string, opts CrawlOptions) ([]SitePage, error) {
	start, err := normalizeSiteURL(rawURL, opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	if opts.MaxPages <= 0 {
		opts.MaxPages = siteDefaultMaxPages
	}
	if opts.MaxPageBytes <= 0 {
		opts.MaxPageBytes = siteDefaultMaxPageBytes
	}
	if opts.TotalBytes <= 0 {
		opts.TotalBytes = siteDefaultTotalBytes
	}
	if opts.Timeout <= 0 {
		opts.Timeout = siteDefaultTimeout
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = siteDefaultConcurrency
	}
	if opts.Concurrency > 8 {
		opts.Concurrency = 8
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = siteDefaultMaxDepth
	}
	startU, err := url.Parse(start)
	if err != nil {
		return nil, err
	}
	startHost := strings.ToLower(startU.Hostname())
	timeout := opts.Timeout
	client, tr := siteClient(opts, strings.ToLower(startU.Host), timeout)
	defer tr.CloseIdleConnections()

	// robots.txt for the start origin (bounded, best effort).
	robots := siteRobots{}
	{
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		robotsURL := startU.Scheme + "://" + startU.Host + "/robots.txt"
		if req, rerr := http.NewRequestWithContext(rctx, http.MethodGet, robotsURL, nil); rerr == nil {
			req.Header.Set("User-Agent", "private-gateway-ai-assistant/1.0")
			if resp, derr := client.Do(req); derr == nil {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					robots = siteParseRobots(string(body))
				}
			}
		}
		cancel()
	}
	if !robots.allowed(startU.Path) {
		return nil, errors.New("site robots.txt disallows crawling this URL")
	}

	var totalRead atomic.Int64
	visited := map[string]bool{start: true}
	queue := []siteTask{{url: start, depth: 0}}
	var pages []SitePage
	var startErr error
	// scriptsCache maps JS chunk URL to its fetched body (empty on failure).
	// Caching lets every page derive routes relative to its own base path.
	scriptsCache := map[string]string{}
	scriptsFetched := 0

	fetch := func(parent context.Context, task siteTask) siteFetched {
		res := siteFetched{url: task.url}
		if !optAllow(ctx) {
			res.err = ctx.Err()
			return res
		}
		if totalRead.Load() >= opts.TotalBytes {
			res.err = errors.New("download byte budget exhausted")
			return res
		}
		fctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		req, rerr := http.NewRequestWithContext(fctx, http.MethodGet, task.url, nil)
		if rerr != nil {
			res.err = rerr
			return res
		}
		req.Header.Set("User-Agent", "private-gateway-ai-assistant/1.0")
		req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
		resp, derr := client.Do(req)
		if derr != nil {
			res.err = derr
			return res
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			res.err = fmt.Errorf("HTTP %d", resp.StatusCode)
			return res
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml+xml") {
			res.err = fmt.Errorf("unsupported content type %q", ct)
			return res
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, opts.MaxPageBytes+1))
		if rerr != nil {
			res.err = rerr
			return res
		}
		if int64(len(data)) > opts.MaxPageBytes {
			data = data[:opts.MaxPageBytes]
		}
		n := int64(len(data))
		totalRead.Add(n)
		res.bytes = n
		pu, perr := url.Parse(task.url)
		if perr != nil {
			res.err = perr
			return res
		}
		res.scripts = siteExtractScriptURLs(pu, string(data))
		page, links := siteExtractPage(pu, string(data))
		res.page = page
		res.links = links
		if page.URL == "" {
			res.page.URL = task.url
		}
		return res
	}

	for len(queue) > 0 && len(pages) < opts.MaxPages {
		if ctx.Err() != nil {
			startErr = ctx.Err()
			break
		}
		if totalRead.Load() >= opts.TotalBytes {
			break
		}
		remaining := opts.MaxPages - len(pages)
		batchSize := opts.Concurrency
		if batchSize > remaining {
			batchSize = remaining
		}
		if batchSize > len(queue) {
			batchSize = len(queue)
		}
		batch := queue[:batchSize]
		queue = queue[batchSize:]
		results := make([]siteFetched, len(batch))
		var wg sync.WaitGroup
		for i := range batch {
			wg.Add(1)
			go func(idx int, task siteTask) {
				defer wg.Done()
				results[idx] = fetch(ctx, task)
			}(i, batch[i])
		}
		wg.Wait()
		for i, r := range results {
			task := batch[i]
			if r.err != nil {
				if task.url == start && startErr == nil {
					startErr = r.err
				}
				continue
			}
			pages = append(pages, r.page)
			if task.depth >= opts.MaxDepth {
				continue
			}
			links := r.links
			if navLinks := siteDiscoverNavLinks(ctx, client, robots, r.scripts, scriptsCache, &scriptsFetched, &totalRead, opts.TotalBytes, timeout, r.page.URL); len(navLinks) > 0 {
				links = append(append([]string{}, r.links...), navLinks...)
			}
			for _, link := range links {
				if visited[link] {
					continue
				}
				lu, lerr := url.Parse(link)
				if lerr != nil || (lu.Scheme != "http" && lu.Scheme != "https") {
					continue
				}
				if !strings.EqualFold(lu.Hostname(), startHost) {
					continue
				}
				if siteSkipExts[strings.ToLower(fileExt(lu.Path))] {
					continue
				}
				if !robots.allowed(lu.Path) {
					continue
				}
				if len(visited) >= opts.MaxPages*6 || len(visited)+len(pages)+len(queue) > opts.MaxPages*4 {
					break
				}
				visited[link] = true
				queue = append(queue, siteTask{url: link, depth: task.depth + 1})
			}
		}
	}
	if len(pages) == 0 {
		if startErr != nil {
			return nil, startErr
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("no HTML pages could be fetched from the site")
	}
	return pages, nil
}
