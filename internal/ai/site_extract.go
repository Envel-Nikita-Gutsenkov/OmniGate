package ai

import (
	"context"
	"encoding/json"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func optAllow(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	default:
		return true
	}
}

// siteExtractScriptURLs collects same-origin JS chunk URLs from <script src>.
// Layout/app chunks come first so bounded fetches see route metadata early.
func siteExtractScriptURLs(base *url.URL, raw string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range siteScriptTagRe.FindAllStringSubmatch(raw, -1) {
		if len(m) < 2 {
			continue
		}
		am := siteAttrs(m[1])
		src := strings.TrimSpace(stdhtml.UnescapeString(am["src"]))
		if src == "" || strings.HasPrefix(strings.ToLower(src), "data:") {
			continue
		}
		abs := siteResolve(base, src)
		if abs == "" {
			continue
		}
		lu, err := url.Parse(abs)
		if err != nil || !strings.EqualFold(lu.Hostname(), base.Hostname()) {
			continue
		}
		ext := strings.ToLower(fileExt(lu.Path))
		if ext != ".js" && ext != ".mjs" {
			continue
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		out = append(out, abs)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return siteScriptPriority(out[i]) < siteScriptPriority(out[j])
	})
	if len(out) > siteMaxScriptsPerPage {
		out = out[:siteMaxScriptsPerPage]
	}
	return out
}

func siteScriptPriority(raw string) int {
	p := strings.ToLower(raw)
	if u, err := url.Parse(raw); err == nil {
		p = strings.ToLower(u.Path)
	}
	switch {
	case strings.Contains(p, "layout"):
		return 0
	case strings.Contains(p, "/app/"):
		return 1
	case strings.Contains(p, "page"):
		return 2
	default:
		return 3
	}
}

// siteDiscoverNavLinks fetches same-origin JS chunks (once per site, cached)
// and extracts same-site route links from embedded JSON navigation metadata.
// This lets the crawler see client-rendered menus (for example Next.js layouts)
// whose links never appear as HTML <a> tags. Scripts remain excluded from page
// text/images; only validated routes become crawl candidates.
func siteDiscoverNavLinks(ctx context.Context, client *http.Client, robots siteRobots, scripts []string, cache map[string]string, fetched *int, totalRead *atomic.Int64, budget int64, timeout time.Duration, pageURL string) []string {
	if len(scripts) == 0 {
		return nil
	}
	var urls []string
	var fetchURLs []string
	for _, raw := range scripts {
		if raw == "" {
			continue
		}
		if _, ok := cache[raw]; ok {
			if len(urls) < siteMaxScriptsPerPage {
				urls = append(urls, raw)
			}
			continue
		}
		if len(urls) >= siteMaxScriptsPerPage || *fetched >= siteMaxScriptsTotal {
			break
		}
		lu, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if !robots.allowed(lu.Path) {
			continue
		}
		if budget > 0 && totalRead.Load() >= budget {
			break
		}
		cache[raw] = ""
		*fetched++
		urls = append(urls, raw)
		fetchURLs = append(fetchURLs, raw)
	}
	if len(urls) == 0 {
		return nil
	}
	bodies := make([]string, len(fetchURLs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, siteDefaultConcurrency)
	for i, raw := range fetchURLs {
		wg.Add(1)
		go func(idx int, scriptURL string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if !optAllow(ctx) {
				return
			}
			if budget > 0 && totalRead.Load() >= budget {
				return
			}
			body, ok := siteFetchScript(ctx, client, scriptURL, timeout, siteMaxScriptBytes, totalRead)
			if ok {
				bodies[idx] = body
			}
		}(i, raw)
	}
	wg.Wait()
	for i, raw := range fetchURLs {
		cache[raw] = bodies[i]
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	var links []string
	seenLink := map[string]bool{}
	for _, raw := range urls {
		body := cache[raw]
		if strings.TrimSpace(body) == "" {
			continue
		}
		for _, link := range siteClientNavLinks(base, body) {
			if seenLink[link] {
				continue
			}
			seenLink[link] = true
			links = append(links, link)
			if len(links) >= siteMaxNavLinks {
				return links
			}
		}
	}
	return links
}

func siteFetchScript(ctx context.Context, client *http.Client, rawURL string, timeout time.Duration, maxBytes int64, totalRead *atomic.Int64) (string, bool) {
	fctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "private-gateway-ai-assistant/1.0")
	req.Header.Set("Accept", "application/javascript,text/javascript,*/*;q=0.1")
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/html") {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", false
	}
	if int64(len(data)) > maxBytes {
		totalRead.Add(maxBytes)
		return "", false
	}
	totalRead.Add(int64(len(data)))
	return string(data), true
}

func siteClientNavLinks(base *url.URL, script string) []string {
	var out []string
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{siteJSONParseSingleRe, siteJSONParseDoubleRe} {
		for _, m := range re.FindAllStringSubmatch(script, -1) {
			if len(m) < 2 {
				continue
			}
			payload := siteUnescapeJSString(m[1])
			var parsed any
			if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
				continue
			}
			for _, link := range siteNavLinksFromJSON(base, parsed) {
				if seen[link] {
					continue
				}
				seen[link] = true
				out = append(out, link)
				if len(out) >= siteMaxNavLinks {
					return out
				}
			}
		}
	}
	return out
}

// siteNavLinksFromJSON recognizes course/menu maps shaped like
// {"course-id":[{"slug":"page","title":"..."}]} and builds same-host
// routes using the route prefix of the page that referenced the script.
func siteNavLinksFromJSON(base *url.URL, v any) []string {
	root, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	keys := make(map[string]bool, len(root))
	for k := range root {
		if siteRouteSegment(k) {
			keys[k] = true
		}
	}
	prefix := siteNavPrefix(base.Path, keys)
	var out []string
	seen := map[string]bool{}
	for key, val := range root {
		if !siteRouteSegment(key) {
			continue
		}
		arr, ok := val.([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			slug, _ := obj["slug"].(string)
			slug = strings.TrimSpace(slug)
			if !siteRouteSegment(slug) {
				continue
			}
			link := siteNavURL(base, prefix, key, slug)
			if link == "" || seen[link] {
				continue
			}
			seen[link] = true
			out = append(out, link)
			if len(out) >= siteMaxNavLinks {
				return out
			}
		}
	}
	return out
}

func siteNavPrefix(basePath string, keys map[string]bool) []string {
	var segs []string
	for _, s := range strings.Split(strings.Trim(basePath, "/"), "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	for i, s := range segs {
		if keys[s] {
			return append([]string{}, segs[:i]...)
		}
	}
	if n := len(segs); n >= 2 && keys[segs[n-2]] {
		return append([]string{}, segs[:n-2]...)
	}
	if n := len(segs); n >= 1 && keys[segs[n-1]] {
		return append([]string{}, segs[:n-1]...)
	}
	return append([]string{}, segs...)
}

func siteNavURL(base *url.URL, prefix []string, key, slug string) string {
	parts := make([]string, 0, len(prefix)+2)
	parts = append(parts, prefix...)
	parts = append(parts, key, slug)
	cp := *base
	cp.Path = "/" + strings.Join(parts, "/")
	cp.RawPath = ""
	cp.RawQuery = ""
	cp.ForceQuery = false
	cp.Fragment = ""
	return siteCanonicalURL(&cp, "")
}

func siteRouteSegment(s string) bool {
	if s == "" || len(s) > 160 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '~' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func siteUnescapeJSString(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch e := s[i]; e {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case '\\', '\'', '"', '/':
			b.WriteByte(e)
		case 'u':
			if i+4 < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+5], 16, 32); err == nil {
					b.WriteRune(rune(v))
					i += 4
					continue
				}
			}
			b.WriteByte('u')
		default:
			b.WriteByte(e)
		}
	}
	return b.String()
}

// siteExtractPage parses HTML into a SitePage plus the same-host crawl links.
func siteExtractPage(base *url.URL, raw string) (SitePage, []string) {
	page := SitePage{
		URL:  siteCanonicalURL(base, base.String()),
		Path: base.Path,
	}
	if page.Path == "" {
		page.Path = "/"
	}
	noHidden := siteStripHidden(siteCommentRe.ReplaceAllString(raw, " "))
	if base.Path == "" || base.Path == "/" {
		// Keep the canonical path on the page.
	}
	title := siteFirstText(siteTitleRe, noHidden)
	if title == "" {
		title = siteFirstText(siteH1Re, noHidden)
	}
	if title == "" {
		if base.Path == "" || base.Path == "/" {
			title = base.Hostname()
		} else {
			title = strings.TrimPrefix(base.Path, "/")
		}
	}
	page.Title = title

	// Images: resolve absolute URLs and capture the nearest preceding step text.
	imgMatches := siteImgRe.FindAllStringSubmatchIndex(noHidden, -1)
	seenImg := map[string]bool{}
	for _, m := range imgMatches {
		if len(page.Images) >= siteMaxImagesPerPage {
			break
		}
		attrs := ""
		if len(m) >= 4 && m[2] >= 0 && m[3] >= 0 {
			attrs = noHidden[m[2]:m[3]]
		}
		am := siteAttrs(attrs)
		ref := strings.TrimSpace(am["src"])
		if ref == "" {
			ref = strings.TrimSpace(am["data-src"])
		}
		if ref == "" || strings.HasPrefix(strings.ToLower(ref), "data:") {
			continue
		}
		abs := siteResolve(base, ref)
		if abs == "" || seenImg[abs] {
			continue
		}
		seenImg[abs] = true
		alt := strings.TrimSpace(stdhtml.UnescapeString(am["alt"]))
		ctxText := ""
		if m[0] > 0 {
			preStart := m[0] - 12000
			if preStart < 0 {
				preStart = 0
			}
			if ctxText = siteHTMLToText(noHidden[preStart:m[0]]); ctxText != "" {
				lines := strings.Split(ctxText, "\n")
				ctxText = ""
				for i := len(lines) - 1; i >= 0; i-- {
					if t := strings.TrimSpace(lines[i]); t != "" {
						ctxText = t
						break
					}
				}
			}
		}
		img := SiteImage{Src: abs, Alt: siteTruncateRunes(alt, 160), Context: siteTruncateRunes(ctxText, 160)}
		if img.Alt == "" && img.Context == "" {
			img.Context = ""
		}
		page.Images = append(page.Images, img)
	}

	// Same-host links.
	var crawlLinks []string
	seenLink := map[string]bool{}
	for _, m := range siteLinkRe.FindAllStringSubmatch(noHidden, -1) {
		if len(page.Links) >= siteMaxLinksPerPage {
			break
		}
		am := siteAttrs(m[1])
		href := strings.TrimSpace(stdhtml.UnescapeString(am["href"]))
		if href == "" {
			continue
		}
		lowerHref := strings.ToLower(href)
		if strings.HasPrefix(lowerHref, "mailto:") || strings.HasPrefix(lowerHref, "javascript:") ||
			strings.HasPrefix(lowerHref, "data:") || strings.HasPrefix(lowerHref, "tel:") {
			continue
		}
		abs := siteResolve(base, href)
		if abs == "" {
			continue
		}
		lu, err := url.Parse(abs)
		if err != nil || !strings.EqualFold(lu.Hostname(), base.Hostname()) {
			continue
		}
		if siteSkipExts[strings.ToLower(fileExt(lu.Path))] {
			continue
		}
		if seenLink[abs] {
			continue
		}
		seenLink[abs] = true
		text := siteCleanInline(siteStripTags(m[2]))
		page.Links = append(page.Links, SiteLink{URL: abs, Text: siteTruncateRunes(text, 120)})
		if !visitedCrawlLink(abs) {
			crawlLinks = append(crawlLinks, abs)
		}
	}

	page.Content = siteTruncateRunes(siteHTMLToText(siteContentHTML(noHidden)), siteMaxContentRunes)
	return page, crawlLinks
}

// siteContentHTML prefers the primary article/main region so repeated site
// chrome (header, side navigation, footer) does not crowd out the actual text
// in bounded prompt excerpts. Links and images are still parsed from the full
// visible HTML.
func siteContentHTML(raw string) string {
	if ms := siteArticleRe.FindAllStringSubmatch(raw, -1); len(ms) > 0 {
		var b strings.Builder
		for _, m := range ms {
			if len(m) >= 2 {
				b.WriteString(m[1])
				b.WriteByte('\n')
			}
		}
		if strings.TrimSpace(b.String()) != "" {
			return b.String()
		}
	}
	if m := siteMainRe.FindStringSubmatch(raw); len(m) >= 2 && strings.TrimSpace(m[1]) != "" {
		return m[1]
	}
	return raw
}

func visitedCrawlLink(u string) bool {
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "tel:") {
		return true
	}
	lu, err := url.Parse(u)
	if err != nil {
		return true
	}
	return siteSkipExts[strings.ToLower(fileExt(lu.Path))]
}

func siteStripHidden(s string) string {
	for _, re := range siteHiddenRes {
		s = re.ReplaceAllString(s, " ")
	}
	return s
}

func siteFirstText(re *regexp.Regexp, raw string) string {
	m := re.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return siteCleanInline(siteStripTags(m[1]))
}

func siteStripTags(s string) string {
	s = siteTagRe.ReplaceAllString(s, " ")
	return stdhtml.UnescapeString(s)
}

func siteCleanInline(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// siteHTMLToText converts HTML markup into collapsed visible text, preserving
// block boundaries as newlines so step titles stay on their own lines.
func siteHTMLToText(s string) string {
	s = siteBrRe.ReplaceAllString(s, "\n")
	s = siteBlockRe.ReplaceAllString(s, "\n")
	s = siteTagRe.ReplaceAllString(s, " ")
	s = stdhtml.UnescapeString(s)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		out = append(out, strings.Join(fields, " "))
	}
	return strings.Join(out, "\n")
}

func siteAttrs(attrs string) map[string]string {
	out := map[string]string{}
	for _, m := range siteAttrRe.FindAllStringSubmatch(attrs, -1) {
		if len(m) < 5 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(m[1]))
		val := m[2]
		if val == "" {
			val = m[3]
		}
		if val == "" {
			val = m[4]
		}
		if _, exists := out[key]; !exists {
			out[key] = stdhtml.UnescapeString(val)
		}
	}
	return out
}

// siteResolve resolves ref against base and returns an absolute http(s) URL
// without fragment, or "" when the reference is not an http(s) URL.
func siteResolve(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "#") {
		return ""
	}
	u, err := base.Parse(ref)
	if err != nil {
		return ""
	}
	return siteCanonicalURL(u, u.String())
}

func siteCanonicalURL(u *url.URL, fallback string) string {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	cp := *u
	cp.Fragment = ""
	cp.RawFragment = ""
	cp.Scheme = strings.ToLower(cp.Scheme)
	cp.Host = strings.ToLower(cp.Host)
	if cp.Path == "" {
		cp.Path = "/"
	}
	cp.User = nil
	return cp.String()
}

// SitePageHaystack joins all searchable text of a page for keyword matching.
