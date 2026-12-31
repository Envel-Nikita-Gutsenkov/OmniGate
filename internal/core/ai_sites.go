package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"private-gateway/internal/ai"
)

// AISite is one website knowledge source. The assistant crawls the site's
// pages, stores text, screenshots with their step context and links locally, and
// cites exact page/image URLs in replies.
type AISite struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	GroupID     string `json:"group_id,omitempty"`
	Enabled     bool   `json:"enabled"`
	PagesCount  int64  `json:"pages_count"`
	ImagesCount int64  `json:"images_count"`
	LastSyncAt  int64  `json:"last_sync_at"`
	LastError   string `json:"last_error,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// aiCrawlSite is a package-level seam so tests can replace the crawler with a
// deterministic fake without touching the network.
var aiCrawlSite = ai.CrawlSite

// AddAISite registers or updates a website source. The URL is normalized first
// so the same site is stored only once; re-adding keeps the source ID and its
// crawled pages until the next sync.
func (s *Service) AddAISite(ctx context.Context, rawURL string, enabled bool) (AISite, error) {
	return s.AddAISiteForGroup(ctx, rawURL, enabled, "")
}

// AddAISiteForGroup registers a site and assigns it to a project (shared
// group). An empty groupID keeps the site legacy/global.
func (s *Service) AddAISiteForGroup(ctx context.Context, rawURL string, enabled bool, groupID string) (AISite, error) {
	groupID = strings.TrimSpace(groupID)
	norm, err := ai.NormalizeSiteURL(rawURL)
	if err != nil {
		return AISite{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	now := time.Now().Unix()
	var existingID string
	err = s.Store.DB.QueryRowContext(ctx, `SELECT id FROM ai_sites WHERE url=?`, norm).Scan(&existingID)
	if err != nil && err != sql.ErrNoRows {
		return AISite{}, err
	}
	en := 0
	if enabled {
		en = 1
	}
	id := existingID
	if err == sql.ErrNoRows || id == "" {
		id = "site-" + randomTokenHex(8)
		_, err = s.Store.DB.ExecContext(ctx,
			`INSERT INTO ai_sites(id, url, group_id, enabled, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
			id, norm, groupID, en, now, now)
	} else {
		_, err = s.Store.DB.ExecContext(ctx,
			`UPDATE ai_sites SET enabled=?, group_id=?, updated_at=? WHERE id=?`, en, groupID, now, id)
	}
	if err != nil {
		return AISite{}, err
	}
	return s.getAISite(ctx, id)
}

func (s *Service) getAISite(ctx context.Context, id string) (AISite, error) {
	var site AISite
	var enabled int
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, url, group_id, enabled, pages_count, images_count, last_sync_at, last_error, created_at, updated_at
		 FROM ai_sites WHERE id=?`, id).Scan(&site.ID, &site.URL, &site.GroupID, &enabled, &site.PagesCount, &site.ImagesCount,
		&site.LastSyncAt, &site.LastError, &site.CreatedAt, &site.UpdatedAt)
	if err == sql.ErrNoRows {
		return site, ErrNotFound
	}
	if err != nil {
		return site, err
	}
	site.Enabled = enabled == 1
	return site, nil
}

// ListAISites returns configured website sources.
func (s *Service) ListAISites(ctx context.Context) []AISite {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, url, group_id, enabled, pages_count, images_count, last_sync_at, last_error, created_at, updated_at
		 FROM ai_sites ORDER BY created_at ASC LIMIT 100`)
	if err != nil {
		return []AISite{}
	}
	defer rows.Close()
	out := []AISite{}
	for rows.Next() {
		var site AISite
		var enabled int
		if err := rows.Scan(&site.ID, &site.URL, &site.GroupID, &enabled, &site.PagesCount, &site.ImagesCount,
			&site.LastSyncAt, &site.LastError, &site.CreatedAt, &site.UpdatedAt); err != nil {
			continue
		}
		site.Enabled = enabled == 1
		out = append(out, site)
	}
	return out
}

// DeleteAISite removes a website source and all its crawled pages.
func (s *Service) DeleteAISite(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM ai_sites WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_site_pages WHERE site_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SyncAISite crawls the website and replaces its stored pages.
func (s *Service) SyncAISite(ctx context.Context, id string) (AISite, error) {
	return s.syncAISite(ctx, id, true)
}

// syncAISite crawls one website source. emitEvents is false when called from the
// agent stage so virtual/simulated runs stay free of event side effects.
func (s *Service) syncAISite(ctx context.Context, id string, emitEvents bool) (AISite, error) {
	site, err := s.getAISite(ctx, id)
	if err != nil {
		return site, err
	}
	sctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	pages, crawlErr := aiCrawlSite(sctx, site.URL, ai.CrawlOptions{})
	now := time.Now().Unix()
	if crawlErr != nil {
		msg := sanitizeAIText(crawlErr.Error(), "")
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE ai_sites SET last_error=?, updated_at=? WHERE id=?`, msg, now, id)
		if emitEvents {
			s.aiEvent(ctx, "", "", "site_sync", "error", site.URL+": "+msg)
		}
		out, _ := s.getAISite(ctx, id)
		return out, crawlErr
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return site, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_site_pages WHERE site_id=?`, id); err != nil {
		return site, err
	}
	var images int64
	for _, p := range pages {
		imgs := p.Images
		if imgs == nil {
			imgs = []ai.SiteImage{}
		}
		links := p.Links
		if links == nil {
			links = []ai.SiteLink{}
		}
		imgJSON, err := json.Marshal(imgs)
		if err != nil {
			return site, err
		}
		linkJSON, err := json.Marshal(links)
		if err != nil {
			return site, err
		}
		images += int64(len(imgs))
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ai_site_pages(site_id, url, path, title, content, images_json, links_json, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			id, p.URL, p.Path, p.Title, p.Content, string(imgJSON), string(linkJSON), now); err != nil {
			return site, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE ai_sites SET pages_count=?, images_count=?, last_sync_at=?, last_error='', updated_at=? WHERE id=?`,
		len(pages), images, now, now, id); err != nil {
		return site, err
	}
	if err := tx.Commit(); err != nil {
		return site, err
	}
	if emitEvents {
		s.aiEvent(ctx, "", "", "site_sync", "ok", fmt.Sprintf("%s: %d pages %d images", site.URL, len(pages), images))
	}
	out, _ := s.getAISite(ctx, id)
	return out, nil
}

// aiLoadSitePages loads crawled pages of all enabled sites for prompt/agent use.
func (s *Service) aiLoadSitePages(ctx context.Context) []ai.SitePage {
	return s.aiLoadSitePagesForGroup(ctx, "")
}

// aiLoadSitePagesForGroup loads crawled pages of enabled sites visible to a
// project: the project's own sites plus legacy (ungrouped) sites.
func (s *Service) aiLoadSitePagesForGroup(ctx context.Context, groupID string) []ai.SitePage {
	groupID = strings.TrimSpace(groupID)
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT p.url, p.path, p.title, p.content, p.images_json, p.links_json
		 FROM ai_site_pages p JOIN ai_sites s ON p.site_id=s.id
		 WHERE s.enabled=1 AND (s.group_id='' OR s.group_id=?) ORDER BY p.id LIMIT 400`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var pages []ai.SitePage
	for rows.Next() {
		var p ai.SitePage
		var imagesJSON, linksJSON string
		if err := rows.Scan(&p.URL, &p.Path, &p.Title, &p.Content, &imagesJSON, &linksJSON); err != nil {
			continue
		}
		p.Content = aiTruncateRunes(p.Content, 6000)
		_ = json.Unmarshal([]byte(imagesJSON), &p.Images)
		_ = json.Unmarshal([]byte(linksJSON), &p.Links)
		pages = append(pages, p)
	}
	return pages
}
