package core_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/core"
)

type siteSeedPage struct {
	URL     string
	Path    string
	Title   string
	Content string
	Images  []ai.SiteImage
	Links   []ai.SiteLink
}

func seedAISite(t *testing.T, env *aiEnv, id, rawURL string, enabled bool, pages []siteSeedPage) {
	t.Helper()
	now := time.Now().Unix()
	en := 0
	if enabled {
		en = 1
	}
	var images int64
	for _, p := range pages {
		images += int64(len(p.Images))
	}
	_, err := env.svc.Store.DB.ExecContext(env.ctx,
		`INSERT INTO ai_sites(id, url, enabled, pages_count, images_count, last_sync_at, last_error, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		id, rawURL, en, len(pages), images, now, "", now, now)
	if err != nil {
		t.Fatalf("seed site: %v", err)
	}
	for _, p := range pages {
		imgJSON, _ := json.Marshal(p.Images)
		if p.Images == nil {
			imgJSON = []byte("[]")
		}
		linkJSON, _ := json.Marshal(p.Links)
		if p.Links == nil {
			linkJSON = []byte("[]")
		}
		_, err := env.svc.Store.DB.ExecContext(env.ctx,
			`INSERT INTO ai_site_pages(site_id, url, path, title, content, images_json, links_json, updated_at)
			 VALUES(?,?,?,?,?,?,?,?)`,
			id, p.URL, p.Path, p.Title, p.Content, string(imgJSON), string(linkJSON), now)
		if err != nil {
			t.Fatalf("seed site page: %v", err)
		}
	}
}

func TestAISitesAddListDeleteAndStats(t *testing.T) {
	env := newAIEnv(t, "mock")

	if _, err := env.svc.AddAISite(env.ctx, "ftp://example.com/", true); !errors.Is(err, core.ErrInvalidInput) {
		t.Fatalf("invalid site URL error = %v, want ErrInvalidInput", err)
	}
	if _, err := env.svc.AddAISite(env.ctx, "http://127.0.0.1:8080/", true); !errors.Is(err, core.ErrInvalidInput) {
		t.Fatalf("private site URL error = %v, want ErrInvalidInput", err)
	}

	site, err := env.svc.AddAISite(env.ctx, "https://EXAMPLE.COM/#top", true)
	if err != nil {
		t.Fatalf("AddAISite: %v", err)
	}
	if site.URL != "https://example.com/" || !site.Enabled || site.ID == "" {
		t.Fatalf("unexpected site: %+v", site)
	}
	again, err := env.svc.AddAISite(env.ctx, "example.com", false)
	if err != nil {
		t.Fatalf("AddAISite existing: %v", err)
	}
	if again.ID != site.ID || again.Enabled {
		t.Fatalf("re-add must keep the ID and update enabled: %+v vs %+v", again, site)
	}
	list := env.svc.ListAISites(env.ctx)
	if len(list) != 1 || list[0].ID != site.ID || list[0].Enabled {
		t.Fatalf("ListAISites = %+v", list)
	}

	seedPage := []siteSeedPage{{
		URL:     "https://example.org/help.html",
		Path:    "/help.html",
		Title:   "Справка",
		Content: "Нажмите Далее",
		Images:  []ai.SiteImage{{Src: "https://example.org/help.webp", Alt: "Шаг", Context: "Нажмите Далее"}},
	}}
	seedAISite(t, env, "site-stats", "https://example.org/", true, seedPage)

	stats := env.svc.AIStats(env.ctx)
	if stats.Sites != 2 || stats.SitePages != 1 || stats.SiteImages != 1 {
		t.Fatalf("stats site fields = sites %d pages %d images %d, want 2/1/1", stats.Sites, stats.SitePages, stats.SiteImages)
	}
	if len(stats.SiteList) != 2 {
		t.Fatalf("SiteList = %+v", stats.SiteList)
	}
	if stats.Counts["sites"] != 2 || stats.Counts["site_pages"] != 1 || stats.Counts["site_images"] != 1 {
		t.Fatalf("stats counts = %v", stats.Counts)
	}

	if err := env.svc.DeleteAISite(env.ctx, "site-stats"); err != nil {
		t.Fatalf("DeleteAISite: %v", err)
	}
	var pages int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM ai_site_pages WHERE site_id=?`, "site-stats").Scan(&pages); err != nil {
		t.Fatalf("count pages: %v", err)
	}
	if pages != 0 {
		t.Fatalf("site pages left after delete: %d", pages)
	}
	if err := env.svc.DeleteAISite(env.ctx, "site-stats"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("DeleteAISite missing error = %v, want ErrNotFound", err)
	}
}

func sitePromptPages() []siteSeedPage {
	return []siteSeedPage{
		{
			URL:     "https://example.com/win_help.html",
			Path:    "/win_help.html",
			Title:   "Установка Windows",
			Content: "Пошаговая установка приложения. Нажмите Далее, чтобы продолжить установку.",
			Images: []ai.SiteImage{{
				Src:     "https://example.com/files/images/win/3.webp",
				Alt:     "Шаг установки",
				Context: `Нажмите "Далее"`,
			}},
			Links: []ai.SiteLink{{URL: "https://example.com/runtime.html", Text: "Runtime 21"}},
		},
		{
			URL:     "https://example.com/mac_help.html",
			Path:    "/mac_help.html",
			Title:   "Установка macOS",
			Content: "Для macOS перетащите приложение в папку Программы.",
		},
	}
}

func TestAISitesPromptKnowledgeAndScope(t *testing.T) {
	const winURL = "https://example.com/win_help.html"
	const imgURL = "https://example.com/files/images/win/3.webp"

	t.Run("site scope includes map, page excerpt and grounds URLs", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.KnowledgeScope = "chat,site"
		})
		seedAISite(t, env, "site-example", "https://example.com/", true, sitePromptPages())
		reply := `Откройте ` + winURL + ` и нажмите «Далее» как на картинке ` + imgURL + `.`
		env.provider.respond = func(int, []byte) (int, string) {
			return http.StatusOK, decisionJSON("reply", reply, "answered from the website guide", 0.95)
		}

		env.run(env.job("12345", "m-site-prompt", "как установить приложение на Windows, какую картинку нажать Далее"))

		drafts := env.drafts()
		if len(drafts) != 1 || drafts[0].Status != "pending" || drafts[0].Decision != "reply" {
			t.Fatalf("expected pending reply draft, got %+v", drafts)
		}
		if !strings.Contains(drafts[0].DraftText, winURL) {
			t.Fatalf("draft must keep the guide URL, got %q", drafts[0].DraftText)
		}
		raws := env.provider.rawBodies()
		if len(raws) == 0 {
			t.Fatalf("provider was not called")
		}
		body := string(raws[0])
		for _, want := range []string{"Site map", winURL, imgURL, "Установка Windows", "Нажмите"} {
			if !strings.Contains(body, want) {
				t.Fatalf("provider prompt missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("site scope excluded when only chat is allowed", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.KnowledgeScope = "chat"
		})
		seedAISite(t, env, "site-example", "https://example.com/", true, sitePromptPages())
		env.run(env.job("12345", "m-site-scope-off", "как установить приложение на Windows"))
		raws := env.provider.rawBodies()
		if len(raws) == 0 {
			t.Fatalf("provider was not called")
		}
		body := string(raws[0])
		if strings.Contains(body, "example.com") || strings.Contains(body, "Site map") {
			t.Fatalf("chat-only scope leaked site knowledge:\n%s", body)
		}
	})

	t.Run("github scope still allows sites for backward compatibility", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.KnowledgeScope = "github"
		})
		seedAISite(t, env, "site-example", "https://example.com/", true, sitePromptPages())
		env.provider.respond = func(int, []byte) (int, string) {
			return http.StatusOK, decisionJSON("escalate", "", "needs human", 0.2)
		}
		env.run(env.job("12345", "m-site-scope-github", "как установить приложение на Windows"))
		raws := env.provider.rawBodies()
		if len(raws) == 0 {
			t.Fatalf("provider was not called")
		}
		if !strings.Contains(string(raws[0]), winURL) {
			t.Fatalf("github scope must include crawled site pages (backward compatibility)")
		}
	})

	t.Run("disabled site is never injected", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.KnowledgeScope = "chat,site"
		})
		seedAISite(t, env, "site-example", "https://example.com/", false, sitePromptPages())
		env.run(env.job("12345", "m-site-disabled", "как установить приложение на Windows"))
		raws := env.provider.rawBodies()
		if len(raws) == 0 {
			t.Fatalf("provider was not called")
		}
		if strings.Contains(string(raws[0]), "example.com") {
			t.Fatalf("disabled site leaked into the prompt")
		}
	})
}

func TestAISitesAgentTool(t *testing.T) {
	t.Run("agent site tool finds extra pages and they reach the second call", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.KnowledgeScope = "chat,site"
		})
		seedAISite(t, env, "site-example", "https://example.com/", true, []siteSeedPage{
			{
				URL:     "https://example.com/win_err.html",
				Path:    "/win_err.html",
				Title:   "Ошибка запуска Windows",
				Content: "Раздел про Windows: приложение вылетает при запуске, отключите оптимизацию в окне сбоя.",
				Images:  []ai.SiteImage{{Src: "https://example.com/files/images/win/err.webp", Alt: "Окно сбоя", Context: "Отключите оптимизацию"}},
			},
			{
				URL:     "https://example.com/mac_err.html",
				Path:    "/mac_err.html",
				Title:   "Ошибка запуска macOS",
				Content: "Раздел про macOS: приложение вылетает при запуске, отключите оптимизацию на macOS.",
			},
			{
				URL:     "https://example.com/linux_err.html",
				Path:    "/linux_err.html",
				Title:   "Ошибка запуска Linux",
				Content: "Раздел про Linux: приложение вылетает при запуске, отключите оптимизацию на Linux.",
			},
			{
				URL:     "https://example.com/vir_err.html",
				Path:    "/vir_err.html",
				Title:   "Вирусная ошибка",
				Content: "Раздел про вирусы: приложение вылетает при запуске, проверьте файл антивирусом.",
			},
		})
		env.provider.respond = func(call int, _ []byte) (int, string) {
			if call == 1 {
				return http.StatusOK, decisionJSON("escalate", "", "need investigation", 0.2)
			}
			return http.StatusOK, decisionJSON("reply", "На Linux отключите оптимизацию: https://example.com/linux_err.html", "answered from the site page found by the agent", 0.95)
		}

		env.run(env.job("12345", "m-site-agent", "приложение вылетает при запуске"))

		if env.provider.callCount() != 2 {
			t.Fatalf("provider calls = %d, want 2 (initial + investigation round)", env.provider.callCount())
		}
		drafts := env.drafts()
		if len(drafts) != 1 || drafts[0].Status != "pending" || drafts[0].Decision != "reply" {
			t.Fatalf("unexpected draft: %+v", drafts)
		}
		if !strings.Contains(drafts[0].DraftText, "https://example.com/linux_err.html") {
			t.Fatalf("draft must cite the page URL, got %q", drafts[0].DraftText)
		}
		if !env.hasEvent("agent_step", "tool=site") {
			t.Fatalf("expected agent_step for the site tool, got %v", env.events("agent_step"))
		}
		if !env.hasEvent("agent_step", "tool=site hits=4 new=2") {
			t.Fatalf("expected site tool hits=4 new=2, got %v", env.events("agent_step"))
		}
		raws := env.provider.rawBodies()
		if len(raws) != 2 {
			t.Fatalf("provider bodies = %d, want 2", len(raws))
		}
		second := string(raws[1])
		if !strings.Contains(second, "https://example.com/linux_err.html") || !strings.Contains(second, "Раздел про Linux") {
			t.Fatalf("second provider call must include the page found by the site tool:\n%s", second)
		}
		if !env.hasEvent("agent", "answered") {
			t.Fatalf("expected agent stop=answered, got %v", env.events("agent"))
		}
	})

	t.Run("site tool is skipped when the scope excludes sites", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.KnowledgeScope = "chat"
		})
		seedAISite(t, env, "site-example", "https://example.com/", true, []siteSeedPage{{
			URL:     "https://example.com/win_err.html",
			Path:    "/win_err.html",
			Title:   "Ошибка запуска Windows",
			Content: "приложение вылетает при запуске",
		}})
		env.provider.respond = func(int, []byte) (int, string) {
			return http.StatusOK, decisionJSON("escalate", "", "no answer", 0.1)
		}

		env.run(env.job("12345", "m-site-agent-skip", "qwerty zxcvbn asdfgh"))

		if env.provider.callCount() != 1 {
			t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
		}
		if !env.hasEvent("agent_step", "tool=site") || !env.hasEvent("agent_step", "scope excludes sites") {
			t.Fatalf("expected skipped site tool step, got %v", env.events("agent_step"))
		}
		raws := env.provider.rawBodies()
		if len(raws) > 0 && strings.Contains(string(raws[0]), "example.com") {
			t.Fatalf("chat-only scope leaked site data to the provider")
		}
	})
}
