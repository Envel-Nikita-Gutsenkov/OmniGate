package ai

import (
	"net/url"
	"sort"
	"strings"
)

func SitePageHaystack(p SitePage) string {
	var b strings.Builder
	b.WriteString(p.URL)
	b.WriteString(" ")
	b.WriteString(p.Path)
	b.WriteString(" ")
	b.WriteString(p.Title)
	b.WriteString(" ")
	b.WriteString(p.Content)
	for _, img := range p.Images {
		b.WriteString(" ")
		b.WriteString(img.Src)
		b.WriteString(" ")
		b.WriteString(img.Alt)
		b.WriteString(" ")
		b.WriteString(img.Context)
	}
	for _, ln := range p.Links {
		b.WriteString(" ")
		b.WriteString(ln.URL)
		b.WriteString(" ")
		b.WriteString(ln.Text)
	}
	return b.String()
}

// SelectSitePages picks the site pages most relevant to query using keyword
// overlap (title, path, body, image captions/context and links), bounded by
// maxPages and maxChars. When no page matches, the first page is returned as a
// fallback so the assistant still has the site map context.
func SelectSitePages(pages []SitePage, query string, maxDocs, maxChars int) []SitePage {
	if len(pages) == 0 || maxDocs <= 0 || maxChars <= 0 {
		return nil
	}
	words := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(query), -1) {
		tw := strings.TrimFunc(w, func(r rune) bool { return !isLetterOrDigit(r) })
		if tw != "" {
			words[tw] = true
		}
	}
	type scored struct {
		page  SitePage
		score int
	}
	lowerQ := strings.ToLower(query)
	list := make([]scored, 0, len(pages))
	for _, p := range pages {
		lowerPath := strings.ToLower(p.Path + " " + p.URL)
		lowerTitle := strings.ToLower(p.Title)
		lowerBody := strings.ToLower(p.Content)
		var imgHay, linkHay strings.Builder
		for _, img := range p.Images {
			imgHay.WriteString(img.Src)
			imgHay.WriteByte(' ')
			imgHay.WriteString(img.Alt)
			imgHay.WriteByte(' ')
			imgHay.WriteString(img.Context)
			imgHay.WriteByte(' ')
		}
		for _, ln := range p.Links {
			linkHay.WriteString(ln.URL)
			linkHay.WriteByte(' ')
			linkHay.WriteString(ln.Text)
			linkHay.WriteByte(' ')
		}
		imgLower := strings.ToLower(imgHay.String())
		linkLower := strings.ToLower(linkHay.String())
		score := 0
		for w := range words {
			score += strings.Count(lowerBody, w)
			score += 3 * strings.Count(imgLower, w)
			score += 2 * strings.Count(linkLower, w)
			if strings.Contains(lowerPath, w) {
				score += 4
			}
			if strings.Contains(lowerTitle, w) {
				score += 6
			}
		}
		base := lowerPath
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		if i := strings.Index(base, " "); i >= 0 {
			base = base[:i]
		}
		if strings.Contains(base, ".") && len([]rune(base)) >= 4 && strings.Contains(lowerQ, base) {
			score += 12
		}
		list = append(list, scored{page: p, score: score})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	out := make([]SitePage, 0, maxDocs)
	total := 0
	for _, s := range list {
		if s.score <= 0 && len(out) > 0 {
			continue
		}
		if len(out) >= maxDocs || total >= maxChars {
			break
		}
		remain := maxChars - total
		if remain <= 100 && len(out) > 0 {
			break
		}
		p := s.page
		p.Content = siteTruncateRunes(p.Content, remain)
		total += len([]rune(p.Content))
		out = append(out, p)
	}
	return out
}

// SitePageExcerpt renders a bounded prompt snippet for one page: title, URL,
// text and exact image/link URLs with their step context.
func SitePageExcerpt(p SitePage, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	add := func(line string) bool {
		line = strings.TrimRight(line, " \n")
		if line == "" {
			return true
		}
		cost := len([]rune(line))
		if used > 0 {
			cost++
		}
		if used+cost > maxChars {
			if used == 0 {
				b.WriteString(siteTruncateRunes(line, maxChars))
				used = len([]rune(b.String()))
			}
			return false
		}
		if used > 0 {
			b.WriteString("\n")
			used++
		}
		b.WriteString(line)
		used += len([]rune(line))
		return true
	}
	title := strings.TrimSpace(p.Title)
	if title == "" {
		title = p.Path
	}
	add("Title: " + title)
	add("URL: " + p.URL)
	contentCap := maxChars * 3 / 4
	if contentCap < 200 {
		contentCap = maxChars / 3
	}
	if c := strings.TrimSpace(p.Content); c != "" {
		add("Content:\n" + siteTruncateRunes(c, contentCap))
	}
	if len(p.Images) > 0 {
		add("Images (screenshots; use exact URLs when suggesting what to click):")
		for _, img := range p.Images {
			line := "- " + img.Src
			alt := strings.TrimSpace(img.Alt)
			ctxText := strings.TrimSpace(img.Context)
			if alt != "" {
				line += " — " + alt
				if ctxText != "" {
					line += " (" + ctxText + ")"
				}
			} else if ctxText != "" {
				line += " — " + ctxText
			}
			if !add(line) {
				break
			}
		}
	}
	if len(p.Links) > 0 {
		add("Links:")
		for _, ln := range p.Links {
			line := "- " + ln.URL
			if txt := strings.TrimSpace(ln.Text); txt != "" {
				line = "- " + txt + " — " + ln.URL
			}
			if !add(line) {
				break
			}
		}
	}
	return b.String()
}

// SiteMapText renders a compact local map of all crawled pages (titles, URLs
// and up to three screenshots per page) that fits maxChars runes. Every URL in
// the map becomes grounded context for the assistant.
func SiteMapText(pages []SitePage, maxChars int) string {
	if len(pages) == 0 || maxChars <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	add := func(line string) bool {
		line = strings.TrimRight(line, " \n")
		if line == "" {
			return true
		}
		cost := len([]rune(line))
		if used > 0 {
			cost++
		}
		if used+cost > maxChars {
			if used == 0 {
				b.WriteString(siteTruncateRunes(line, maxChars))
				used = len([]rune(b.String()))
			}
			return false
		}
		if used > 0 {
			b.WriteString("\n")
			used++
		}
		b.WriteString(line)
		used += len([]rune(line))
		return true
	}
	header := "Site map (pages and screenshots; use exact URLs when pointing the customer to a guide or a button image)"
	if len(pages) > 0 {
		if u, err := url.Parse(pages[0].URL); err == nil && u.Hostname() != "" {
			header += " — " + u.Hostname()
		}
	}
	add(header)
	for _, p := range pages {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = p.Path
		}
		if !add("- " + title + " — " + p.URL) {
			break
		}
		for i, img := range p.Images {
			if i >= 3 {
				break
			}
			line := "  - Image: " + img.Src
			desc := strings.TrimSpace(img.Alt)
			if ctxText := strings.TrimSpace(img.Context); ctxText != "" {
				if desc != "" {
					desc += " (" + ctxText + ")"
				} else {
					desc = ctxText
				}
			}
			if desc != "" {
				line += " — " + siteTruncateRunes(desc, 100)
			}
			if !add(line) {
				break
			}
		}
	}
	return b.String()
}

func siteTruncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max])) + "…"
}

func isLetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r >= 0x80
}
