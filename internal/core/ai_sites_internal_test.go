package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"private-gateway/internal/ai"
	"private-gateway/internal/storage"
)

func newSiteTestService(t *testing.T) (*Service, context.Context) {
	t.Helper()
	store, err := storage.Open(t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &Service{Store: store}, context.Background()
}

func countSiteEvents(t *testing.T, svc *Service, kind string) (ok, fail int) {
	t.Helper()
	rows, err := svc.Store.DB.QueryContext(context.Background(), `SELECT status FROM ai_events WHERE kind=?`, kind)
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		if rows.Scan(&status) != nil {
			continue
		}
		switch status {
		case "ok":
			ok++
		case "error":
			fail++
		}
	}
	return ok, fail
}

func TestSyncAISiteStoresPagesAndReplacesThem(t *testing.T) {
	svc, ctx := newSiteTestService(t)
	site, err := svc.AddAISite(ctx, "https://example.com/", true)
	if err != nil {
		t.Fatalf("AddAISite: %v", err)
	}

	oldCrawl := aiCrawlSite
	t.Cleanup(func() { aiCrawlSite = oldCrawl })

	calls := 0
	aiCrawlSite = func(_ context.Context, rawURL string, opts ai.CrawlOptions) ([]ai.SitePage, error) {
		calls++
		if rawURL != "https://example.com/" {
			t.Errorf("crawler URL = %q, want https://example.com/", rawURL)
		}
		return []ai.SitePage{
			{
				URL: "https://example.com/win_help.html", Path: "/win_help.html",
				Title: "Установка Windows", Content: "Нажмите Далее",
				Images: []ai.SiteImage{{Src: "https://example.com/files/images/win/3.webp", Alt: "Шаг", Context: "Нажмите Далее"}},
				Links:  []ai.SiteLink{{URL: "https://example.com/runtime.html", Text: "Runtime 21"}},
			},
			{URL: "https://example.com/mac_help.html", Path: "/mac_help.html", Title: "Установка macOS", Content: "Перетащите приложение"},
		}, nil
	}

	synced, err := svc.SyncAISite(ctx, site.ID)
	if err != nil {
		t.Fatalf("SyncAISite: %v", err)
	}
	if synced.PagesCount != 2 || synced.ImagesCount != 1 || synced.LastSyncAt == 0 || synced.LastError != "" {
		t.Fatalf("unexpected synced site: %+v", synced)
	}
	if ok, fail := countSiteEvents(t, svc, "site_sync"); ok != 1 || fail != 0 {
		t.Fatalf("site_sync events = ok %d fail %d, want 1/0", ok, fail)
	}
	var stored int
	if err := svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_site_pages WHERE site_id=?`, site.ID).Scan(&stored); err != nil {
		t.Fatalf("count pages: %v", err)
	}
	if stored != 2 {
		t.Fatalf("stored pages = %d, want 2", stored)
	}
	var imagesJSON string
	if err := svc.Store.DB.QueryRowContext(ctx,
		`SELECT images_json FROM ai_site_pages WHERE site_id=? AND path='/win_help.html'`, site.ID).Scan(&imagesJSON); err != nil {
		t.Fatalf("select images_json: %v", err)
	}
	if imagesJSON == "" || imagesJSON[0] != '[' {
		t.Fatalf("images_json = %q, want JSON array", imagesJSON)
	}
	loaded := svc.aiLoadSitePages(ctx)
	if len(loaded) != 2 || len(loaded[0].Images) != 1 || len(loaded[0].Links) != 1 {
		t.Fatalf("aiLoadSitePages = %+v", loaded)
	}

	// Resync replaces pages instead of appending.
	aiCrawlSite = func(context.Context, string, ai.CrawlOptions) ([]ai.SitePage, error) {
		return []ai.SitePage{{URL: "https://example.com/linux_help.html", Path: "/linux_help.html", Title: "Установка Linux", Content: "Запустите AppImage"}}, nil
	}
	synced, err = svc.SyncAISite(ctx, site.ID)
	if err != nil {
		t.Fatalf("second SyncAISite: %v", err)
	}
	if synced.PagesCount != 1 || synced.ImagesCount != 0 {
		t.Fatalf("resynced site = %+v", synced)
	}
	if err := svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_site_pages WHERE site_id=?`, site.ID).Scan(&stored); err != nil {
		t.Fatalf("count pages after resync: %v", err)
	}
	if stored != 1 {
		t.Fatalf("stored pages after resync = %d, want 1", stored)
	}
	if calls != 1 {
		t.Fatalf("first crawler calls = %d, want 1", calls)
	}
	if ok, fail := countSiteEvents(t, svc, "site_sync"); ok != 2 || fail != 0 {
		t.Fatalf("site_sync events = ok %d fail %d, want 2/0", ok, fail)
	}
}

func TestSyncAISiteFailureAndQuietMode(t *testing.T) {
	svc, ctx := newSiteTestService(t)
	site, err := svc.AddAISite(ctx, "https://example.com/", true)
	if err != nil {
		t.Fatalf("AddAISite: %v", err)
	}
	oldCrawl := aiCrawlSite
	t.Cleanup(func() { aiCrawlSite = oldCrawl })

	// Quiet mode (agent stage) must not emit events.
	aiCrawlSite = func(context.Context, string, ai.CrawlOptions) ([]ai.SitePage, error) {
		return []ai.SitePage{{URL: "https://example.com/", Path: "/", Title: "Главная", Content: "ExampleApp"}}, nil
	}
	if _, err := svc.syncAISite(ctx, site.ID, false); err != nil {
		t.Fatalf("quiet sync: %v", err)
	}
	if ok, fail := countSiteEvents(t, svc, "site_sync"); ok != 0 || fail != 0 {
		t.Fatalf("quiet sync emitted events: ok %d fail %d", ok, fail)
	}

	crawlErr := errors.New("crawl failed: dial tcp 10.0.0.1:443: connection refused")
	aiCrawlSite = func(context.Context, string, ai.CrawlOptions) ([]ai.SitePage, error) {
		return nil, crawlErr
	}
	failed, err := svc.SyncAISite(ctx, site.ID)
	if !errors.Is(err, crawlErr) {
		t.Fatalf("SyncAISite error = %v, want crawlErr", err)
	}
	if failed.LastError == "" || !strings.Contains(failed.LastError, "crawl failed") {
		t.Fatalf("last_error = %q, want sanitized crawl failure", failed.LastError)
	}
	if failed.PagesCount != 1 {
		t.Fatalf("failed sync must keep previous pages_count, got %d", failed.PagesCount)
	}
	if ok, fail := countSiteEvents(t, svc, "site_sync"); ok != 0 || fail != 1 {
		t.Fatalf("site_sync events = ok %d fail %d, want 0/1", ok, fail)
	}
	// Existing pages are preserved on failure.
	if loaded := svc.aiLoadSitePages(ctx); len(loaded) != 1 {
		t.Fatalf("pages lost after failed sync: %d", len(loaded))
	}
}
