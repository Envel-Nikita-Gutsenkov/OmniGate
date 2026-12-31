package ai

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeSiteURL(t *testing.T) {
	ok := map[string]string{
		"https://example.com/":                    "https://example.com/",
		"example.com":                             "https://example.com/",
		"EXAMPLE.COM/win_help.html?x=1#top":       "https://example.com/win_help.html",
		"http://example.com":                    "http://example.com/",
		"https://example.com:443/guide.html":    "https://example.com/guide.html",
		"http://example.com:80/a/b/":            "http://example.com/a/b/",
		"https://sub.example.org/docs/index":    "https://sub.example.org/docs/index",
		"https://example.com:8443/help.html":    "https://example.com:8443/help.html",
		"  https://example.com/terms.html  ":    "https://example.com/terms.html",
		"https://example.com/PathWithCaps.html": "https://example.com/PathWithCaps.html",
	}
	for in, want := range ok {
		got, err := NormalizeSiteURL(in)
		if err != nil {
			t.Errorf("NormalizeSiteURL(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeSiteURL(%q) = %q, want %q", in, got, want)
		}
	}
	bad := []string{
		"",
		"   ",
		"ftp://example.com/",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https://user:pass@example.com/",
		"https://localhost/",
		"http://127.0.0.1/",
		"http://10.0.0.5/",
		"http://192.168.1.10/",
		"http://169.254.169.254/",
		"http://[::1]/",
		"https://foo.local/",
		"https://foo.internal/",
		"https://",
		"https://" + strings.Repeat("a", 600) + ".com/",
	}
	for _, in := range bad {
		if got, err := NormalizeSiteURL(in); err == nil {
			t.Errorf("NormalizeSiteURL(%q) expected error, got %q", in, got)
		}
	}
}

func TestIsPrivateIP(t *testing.T) {
	private := []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fc00::1", "fe80::1", "224.0.0.1", "255.255.255.255"}
	for _, s := range private {
		if ip := net.ParseIP(s); ip == nil || !isPrivateIP(ip) {
			t.Errorf("isPrivateIP(%s) = false, want true", s)
		}
	}
	public := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"}
	for _, s := range public {
		if ip := net.ParseIP(s); ip == nil || isPrivateIP(ip) {
			t.Errorf("isPrivateIP(%s) = true, want false", s)
		}
	}
}

type siteTestServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests map[string]int
}

func newSiteTestServer(t *testing.T) *siteTestServer {
	t.Helper()
	ts := &siteTestServer{requests: map[string]int{}}
	mux := http.NewServeMux()
	handle := func(path, contentType, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			ts.count(r.URL.Path)
			if contentType != "" {
				w.Header().Set("Content-Type", contentType)
			}
			_, _ = w.Write([]byte(body))
		})
	}
	handle("/robots.txt", "text/plain", "User-agent: *\nDisallow: /private\n")
	handle("/", "text/html; charset=utf-8", `<!doctype html><html><head><title>Example Home</title>
	<script>var hidden = "script-secret";</script><style>.x{color:red}</style></head>
	<body><h1>Welcome</h1>
	<p>Latest version 3.2.10.</p>
	<a href="guide.html">Install guide</a>
	<a href="/win_help.html">Windows</a>
	<a href="https://external.example/other">External</a>
	<a href="mailto:support@example.com">Mail</a>
	<a href="files/app.css">CSS</a>
	<a href="private/hidden.html">Hidden</a>
	<a href="plain.txt">Text</a>
	<a href="guide.html#section">Duplicate</a>
	<img src="files/images/main.webp" alt="Example app">
	</body></html>`)
		handle("/guide.html", "text/html; charset=utf-8", `<html><head><title>Installation</title></head><body>
	<div class="step-title">Click "Next"</div>
	<div class="step-img-container"><img src="files/images/win/3.webp" class="step-img" alt="Step 3"></div>
	<p>Restart the app after installation.</p>
	<a href="/win_help.html">Windows help</a>
	<a href="deeper.html">Deeper</a>
	</body></html>`)
		handle("/win_help.html", "text/html; charset=utf-8", `<html><head><title>Windows | Help</title></head><body>
	<h1>Windows</h1><p>Check runtime permissions.</p>
	<a href="guide.html">Installation</a></body></html>`)
		handle("/deeper.html", "text/html; charset=utf-8", `<html><head><title>Deep</title></head><body><p>Deep page.</p></body></html>`)
	handle("/private/hidden.html", "text/html; charset=utf-8", `<html><body>secret</body></html>`)
	handle("/files/app.css", "text/css", "body{}")
	handle("/plain.txt", "text/plain", "plain text")
	handle("/files/images/main.webp", "image/webp", "img")
	handle("/files/images/win/3.webp", "image/webp", "img")
	ts.srv = httptest.NewServer(mux)
	t.Cleanup(ts.srv.Close)
	return ts
}

func (ts *siteTestServer) count(path string) {
	ts.mu.Lock()
	ts.requests[path]++
	ts.mu.Unlock()
}

func (ts *siteTestServer) reqCount(path string) int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.requests[path]
}

func TestCrawlSiteExtractsPagesImagesLinksAndHonorsRobots(t *testing.T) {
	ts := newSiteTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pages, err := CrawlSite(ctx, ts.srv.URL+"/", CrawlOptions{
		MaxPages:     10,
		MaxDepth:     2,
		Timeout:      5 * time.Second,
		Concurrency:  2,
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatalf("CrawlSite: %v", err)
	}
	byPath := map[string]SitePage{}
	for _, p := range pages {
		byPath[p.Path] = p
	}
	for _, want := range []string{"/", "/guide.html", "/win_help.html", "/deeper.html"} {
		if _, ok := byPath[want]; !ok {
			t.Errorf("missing crawled page %s; got pages %v", want, sitePagePaths(pages))
		}
	}
	// Start page: title, visible text, and hidden script/style stripped.
	home := byPath["/"]
	if !strings.Contains(home.Title, "Example Home") {
		t.Errorf("home title = %q", home.Title)
	}
	if !strings.Contains(home.Content, "Latest version") {
		t.Errorf("home content missing visible text: %q", home.Content)
	}
	if strings.Contains(home.Content, "script-secret") || strings.Contains(home.Content, "color:red") {
		t.Errorf("hidden script/style leaked into content: %q", home.Content)
	}
	// Home image resolved to absolute URL with alt.
	foundMainImg := false
	for _, img := range home.Images {
		if img.Src == ts.srv.URL+"/files/images/main.webp" && img.Alt == "Example app" {
			foundMainImg = true
		}
	}
	if !foundMainImg {
		t.Errorf("home images = %+v, want resolved main image", home.Images)
	}
	// Links: same-host only, external/mailto dropped, fragment duplicate deduped.
	for _, ln := range home.Links {
		if strings.Contains(ln.URL, "external.example") || strings.HasPrefix(ln.URL, "mailto:") {
			t.Errorf("unexpected out-of-scope link: %+v", ln)
		}
	}
	guide := byPath["/guide.html"]
	foundStepImg := false
	for _, img := range guide.Images {
		if img.Src == ts.srv.URL+"/files/images/win/3.webp" {
			foundStepImg = true
			if img.Alt != "Step 3" {
				t.Errorf("step image alt = %q", img.Alt)
			}
			if !strings.Contains(img.Context, "Click") || !strings.Contains(img.Context, "Next") {
				t.Errorf("step image context = %q, want preceding step title", img.Context)
			}
		}
	}
	if !foundStepImg {
		t.Errorf("guide images = %+v, want resolved step image", guide.Images)
	}
	if !strings.Contains(guide.Content, "Restart the app") {
		t.Errorf("guide content = %q", guide.Content)
	}
	// Privacy/asset guards: robots-disallowed, non-HTML and assets never fetched.
	for _, p := range []string{"/private/hidden.html", "/files/app.css", "/plain.txt"} {
		if ts.reqCount(p) != 0 {
			t.Errorf("path %s must not be fetched, requests=%d", p, ts.reqCount(p))
		}
	}
	// Depth bound: deeper.html (depth 2) links were not followed, and it has no links.
	if len(pages) != 4 {
		t.Errorf("pages = %d (%v), want 4 with MaxDepth=2/MaxPages=10", len(pages), sitePagePaths(pages))
	}
	// Concurrency safety: run again to exercise parallel batches (race detector friendly).
	if _, err := CrawlSite(ctx, ts.srv.URL+"/", CrawlOptions{MaxPages: 2, MaxDepth: 1, Timeout: 5 * time.Second, Concurrency: 3, AllowPrivate: true}); err != nil {
		t.Fatalf("second crawl: %v", err)
	}
}

func sitePagePaths(pages []SitePage) []string {
	out := make([]string, 0, len(pages))
	for _, p := range pages {
		out = append(out, p.Path)
	}
	return out
}

func TestCrawlSiteRobotsAndErrors(t *testing.T) {
	// Start URL disallowed by robots.txt.
	mux := http.NewServeMux()
	var robotsHits atomic.Int32
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		robotsHits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>hi</body></html>"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if _, err := CrawlSite(context.Background(), srv.URL+"/", CrawlOptions{AllowPrivate: true, Timeout: 3 * time.Second}); err == nil || !strings.Contains(err.Error(), "robots.txt") {
		t.Fatalf("expected robots disallow error, got %v", err)
	}
	if robotsHits.Load() == 0 {
		t.Fatalf("robots.txt was not requested")
	}

	// Non-200 start page error.
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux2.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	srv2 := httptest.NewServer(mux2)
	defer srv2.Close()
	if _, err := CrawlSite(context.Background(), srv2.URL+"/", CrawlOptions{AllowPrivate: true, Timeout: 3 * time.Second}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected HTTP 404 error, got %v", err)
	}

	// Non-HTML start page error.
	mux3 := http.NewServeMux()
	mux3.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("plain"))
	})
	mux3.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	srv3 := httptest.NewServer(mux3)
	defer srv3.Close()
	if _, err := CrawlSite(context.Background(), srv3.URL+"/", CrawlOptions{AllowPrivate: true, Timeout: 3 * time.Second}); err == nil || !strings.Contains(err.Error(), "content type") {
		t.Fatalf("expected content type error, got %v", err)
	}
}

func TestCrawlSiteBlocksPrivateByDefault(t *testing.T) {
	ts := newSiteTestServer(t)
	if _, err := NormalizeSiteURL(ts.srv.URL + "/"); err == nil {
		t.Fatalf("loopback URL must be rejected by NormalizeSiteURL")
	}
	if _, err := CrawlSite(context.Background(), ts.srv.URL+"/", CrawlOptions{Timeout: 3 * time.Second}); err == nil {
		t.Fatalf("CrawlSite must reject loopback without AllowPrivate")
	}
	// Redirect to another host must be rejected even when starting on a private test server.
	mux := http.NewServeMux()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>other</body></html>"))
	}))
	defer other.Close()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if _, err := CrawlSite(context.Background(), srv.URL+"/", CrawlOptions{AllowPrivate: true, Timeout: 3 * time.Second}); err == nil {
		t.Fatalf("cross-host redirect must fail")
	}
}

func TestCrawlSiteMaxPagesAndDepthBounds(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	for _, p := range []string{"/", "/a.html", "/b.html", "/c.html", "/d.html"} {
		path := p
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>` + path + `</title></head><body><a href="/a.html">a</a><a href="/b.html">b</a><a href="/c.html">c</a><a href="/d.html">d</a></body></html>`))
		})
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	pages, err := CrawlSite(context.Background(), srv.URL+"/", CrawlOptions{MaxPages: 2, MaxDepth: 1, Concurrency: 1, AllowPrivate: true, Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("CrawlSite: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("pages = %d, want 2 (MaxPages bound)", len(pages))
	}
}

func TestCrawlSiteDiscoversClientNavigationFromScripts(t *testing.T) {
	var layoutHits, settlementHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Главная</title>
<script src="/static/layout.js"></script></head><body><h1>Главная</h1><a href="/wiki">Вики</a></body></html>`))
	})
	mux.HandleFunc("/wiki", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Вики</title>
<script src="/static/layout.js"></script></head><body><h1>Вики</h1><p>Оглавление курсов.</p></body></html>`))
	})
	mux.HandleFunc("/static/layout.js", func(w http.ResponseWriter, r *http.Request) {
		layoutHits.Add(1)
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write([]byte(`self.__nav=[{"id":"demo-programming","name":"Программирование"}];
JSON.parse('{"demo-programming":[{"slug":"basics","title":"Старт"}],"demo-server":[{"slug":"intro","title":"Сервер"},{"slug":"settlements","title":"Поселения и приваты"}]}')`))
	})
	mux.HandleFunc("/wiki/demo-programming/basics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Старт</title></head><body><p>Основы.</p></body></html>`))
	})
	mux.HandleFunc("/wiki/demo-server/intro", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Сервер</title></head><body><p>О сервере.</p></body></html>`))
	})
	mux.HandleFunc("/wiki/demo-server/settlements", func(w http.ResponseWriter, r *http.Request) {
		settlementHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Поселения и приваты</title></head><body><header>Шапка сайта</header><aside>Меню курсов</aside><main><article><h2>Как создать первое поселение</h2><p>Команда /c claim и монумент.</p></article></main></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	pages, err := CrawlSite(context.Background(), srv.URL+"/", CrawlOptions{
		MaxPages: 10, MaxDepth: 2, Concurrency: 2, AllowPrivate: true, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("CrawlSite: %v", err)
	}
	byPath := map[string]SitePage{}
	for _, p := range pages {
		byPath[p.Path] = p
	}
	for _, want := range []string{"/", "/wiki", "/wiki/demo-programming/basics", "/wiki/demo-server/intro", "/wiki/demo-server/settlements"} {
		if _, ok := byPath[want]; !ok {
			t.Errorf("missing script-discovered page %s; got %v", want, sitePagePaths(pages))
		}
	}
	settlement := byPath["/wiki/demo-server/settlements"]
	if !strings.Contains(settlement.Content, "/c claim") || !strings.Contains(settlement.Content, "монумент") {
		t.Errorf("settlements content = %q, want server guide text", settlement.Content)
	}
	if strings.Contains(settlement.Content, "Меню курсов") || strings.Contains(settlement.Content, "Шапка сайта") {
		t.Errorf("site chrome leaked into article content: %q", settlement.Content)
	}
	if strings.Contains(byPath["/wiki"].Content, "demo-server") {
		t.Errorf("navigation JSON leaked into visible page content: %q", byPath["/wiki"].Content)
	}
	if layoutHits.Load() != 1 || settlementHits.Load() != 1 {
		t.Errorf("hits layout=%d settlement=%d, want 1/1", layoutHits.Load(), settlementHits.Load())
	}
}

func TestSelectSitePagesAndPromptRenderers(t *testing.T) {
	pages := []SitePage{
		{
			URL:     "https://example.com/win_help.html",
			Path:    "/win_help.html",
			Title:   "Windows | Помощь",
			Content: "Проверьте Runtime 21 и права администратора. Если приложение не запускается, удалите старую версию.",
			Images:  []SiteImage{{Src: "https://example.com/files/images/win/3.webp", Alt: "Шаг 3", Context: "Нажмите Далее"}},
			Links:   []SiteLink{{URL: "https://example.com/guide.html", Text: "Инструкция"}},
		},
		{
			URL:     "https://example.com/mac_help.html",
			Path:    "/mac_help.html",
			Title:   "macOS | Помощь",
			Content: "Нажмите Открыть, затем подтвердите установку в System Settings.",
			Images:  []SiteImage{{Src: "https://example.com/files/images/mac/1.webp", Alt: "Открыть"}},
		},
		{
			URL:     "https://example.com/terms.html",
			Path:    "/terms.html",
			Title:   "Условия",
			Content: "Правила использования сервиса.",
		},
	}

	// Title + image context keyword picks the Windows guide first.
	sel := SelectSitePages(pages, "какая картинка показывает кнопку Далее", 2, 2000)
	if len(sel) == 0 || sel[0].Path != "/win_help.html" {
		t.Fatalf("SelectSitePages = %v, want /win_help.html first", sitePagePaths(sel))
	}
	if len(sel) > 2 {
		t.Fatalf("SelectSitePages returned %d pages, want <= 2", len(sel))
	}
	// Image-only keyword can match through image alt/context.
	selImg := SelectSitePages(pages, "нажмите открыть system settings", 1, 2000)
	if len(selImg) != 1 || selImg[0].Path != "/mac_help.html" {
		t.Fatalf("image/settings match = %v, want /mac_help.html", sitePagePaths(selImg))
	}
	// Filename mention boosts the exact page.
	selFile := SelectSitePages(pages, "что делать на terms.html", 1, 2000)
	if len(selFile) != 1 || selFile[0].Path != "/terms.html" {
		t.Fatalf("filename match = %v, want /terms.html", sitePagePaths(selFile))
	}
	// Zero-score query falls back to the first page.
	selNone := SelectSitePages(pages, "zzzz qqqq", 3, 2000)
	if len(selNone) != 1 || selNone[0].Path != "/win_help.html" {
		t.Fatalf("fallback selection = %v, want first page only", sitePagePaths(selNone))
	}
	// maxChars bounds the returned content.
	selTiny := SelectSitePages(pages, "java", 3, 40)
	if len(selTiny) == 0 {
		t.Fatalf("expected fallback for tiny budget")
	}
	if got := len([]rune(selTiny[0].Content)); got > 41 {
		t.Fatalf("content runes = %d, want <= 41 (40 + ellipsis)", got)
	}
	if len(SelectSitePages(nil, "java", 2, 100)) != 0 {
		t.Fatalf("nil pages must return nil")
	}

	// Excerpt keeps exact URLs, image step context and links.
	ex := SitePageExcerpt(pages[0], 1200)
	for _, want := range []string{
		"https://example.com/win_help.html",
		"https://example.com/files/images/win/3.webp",
		"Нажмите Далее",
		"https://example.com/guide.html",
		"Runtime 21",
	} {
		if !strings.Contains(ex, want) {
			t.Errorf("excerpt missing %q:\n%s", want, ex)
		}
	}
	if got := SitePageExcerpt(pages[0], 60); len([]rune(got)) > 60 {
		t.Errorf("excerpt exceeds maxChars: %d runes", len([]rune(got)))
	}

	// Content gets most of the excerpt budget, so key facts past the halfway
	// point of a long page still reach the prompt.
	longPage := SitePage{
		URL:     "https://example.test/long",
		Path:    "/long",
		Title:   "Long guide",
		Content: strings.Repeat("а", 900) + "MARKER" + strings.Repeat("б", 500),
	}
	if exLong := SitePageExcerpt(longPage, 1500); !strings.Contains(exLong, "MARKER") {
		t.Errorf("excerpt should keep content past halfway point: %d runes", len([]rune(exLong)))
	}

	// Site map lists every page URL and screenshots, and respects the rune budget.
	m := SiteMapText(pages, 3000)
	for _, want := range []string{
		"example.com",
		"https://example.com/win_help.html",
		"https://example.com/mac_help.html",
		"https://example.com/terms.html",
		"https://example.com/files/images/win/3.webp",
		"https://example.com/files/images/mac/1.webp",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("site map missing %q:\n%s", want, m)
		}
	}
	if got := len([]rune(SiteMapText(pages, 120))); got > 120 {
		t.Errorf("site map exceeds maxChars: %d runes", got)
	}
	if SiteMapText(nil, 100) != "" {
		t.Errorf("nil pages must render empty site map")
	}

	// Haystack includes title, content, image context and links.
	hay := SitePageHaystack(pages[0])
	for _, want := range []string{"windows", "runtime 21", "win/3.webp", "нажмите далее", "guide.html"} {
		if !strings.Contains(strings.ToLower(hay), want) {
			t.Errorf("haystack missing %q", want)
		}
	}
}
