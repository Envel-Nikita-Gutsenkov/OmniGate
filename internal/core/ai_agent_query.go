package core

import (
	"sort"
	"strings"
)

var aiAgentSynonymGroups = [][]string{
	{"java", "javaw", "jvm", "джава", "java21", "java17", "java8"},
	{"озу", "ram", "память", "памяти", "memory", "оператив", "памят"},
	{"вылет", "вылета", "вылетает", "краш", "краша", "крашится", "ошиб", "ошибка", "ошибки", "error", "crash", "лог", "логи", "logs", "log"},
	{"обнов", "обновить", "обновление", "верси", "версия", "update", "version", "релиз"},
	{"сброс", "сбросить", "reset", "настрои", "настрой", "настройки", "settings", "кэш", "cache", "factory"},
	{"аккаунт", "аккаунта", "account", "вход", "login", "токен"},
	{"скач", "скачать", "загруз", "загрузить", "download", "зеркал", "mirror"},
	{"mac", "macos", "dmg", "мак", "osx"},
	{"запуск", "запустить", "launch", "старт", "стартовать"},
	{"сеть", "сети", "network", "сервер", "сервера", "server", "интернет", "подключ"},
	{"devtools", "консол", "console"},
	{"поддерж", "support", "сайт", "site", "приложение", "app"},
	{"где", "кнопк", "кнопка", "вкладк", "вкладка", "меню", "menu", "tab"},
	{"разрешен", "resolution", "ширин", "высот", "экран", "screen"},
}

// aiAgentQueryTerms returns the base query words plus domain synonyms of any
// matched group, bounded to 120 terms.
func aiAgentQueryTerms(text string) string {
	base := aiQueryWords(text)
	words := make([]string, 0, 64)
	for _, w := range aiWordSet(aiNormalizeForMatch(text)) {
		if len([]rune(w)) >= 3 {
			words = append(words, w)
		}
	}
	seen := map[string]bool{}
	out := make([]string, 0, 120)
	add := func(w string) {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] || len(out) >= 120 {
			return
		}
		seen[w] = true
		out = append(out, w)
	}
	for _, w := range base {
		add(w)
	}
	for _, group := range aiAgentSynonymGroups {
		hit := false
		for _, kw := range group {
			if aiWordHit(kw, words) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		for _, kw := range group {
			add(kw)
		}
	}
	return strings.Join(out, " ")
}

// aiExtractMemoryExcerpt selects matching lines (plus neighbours) from a
// memory file such as the launcher UI map, bounded by maxChars runes.
func aiExtractMemoryExcerpt(content string, qwords []string, maxChars int) string {
	if len(qwords) == 0 || maxChars <= 0 || strings.TrimSpace(content) == "" {
		return ""
	}
	rawLines := strings.Split(content, "\n")
	type cand struct {
		pos   int
		score int
	}
	var cands []cand
	for i, raw := range rawLines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		words := aiWordSet(aiNormalizeForMatch(t))
		score := 0
		for _, qw := range qwords {
			if aiWordHit(qw, words) {
				score++
			}
		}
		if score > 0 {
			cands = append(cands, cand{pos: i, score: score})
		}
	}
	if len(cands) == 0 {
		return ""
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].pos < cands[j].pos
	})
	chosen := map[int]bool{}
	total := 0
	for _, c := range cands {
		for _, p := range []int{c.pos - 1, c.pos, c.pos + 1} {
			if p < 0 || p >= len(rawLines) || chosen[p] {
				continue
			}
			t := strings.TrimSpace(rawLines[p])
			if t == "" {
				continue
			}
			cost := len([]rune(t)) + 1
			if len(chosen) > 0 && total+cost > maxChars {
				continue
			}
			chosen[p] = true
			total += cost
		}
	}
	outLines := make([]string, 0, len(chosen))
	for i, raw := range rawLines {
		if chosen[i] {
			outLines = append(outLines, strings.TrimSpace(raw))
		}
	}
	if len(outLines) == 0 {
		return ""
	}
	return aiTruncateRunes(strings.Join(outLines, "\n"), maxChars)
}

func aiMessengerLabel(m string) string {
	m = strings.TrimSpace(m)
	if m == "" {
		return ""
	}
	switch strings.ToLower(m) {
	case "vk":
		return "VK"
	case "telegram", "tg":
		return "Telegram"
	}
	r := []rune(m)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// aiLoadRelatedHistory searches messages of linked support chats for lines
// relevant to the query. It never returns remote-access tool chatter and
// deduplicates by normalized text.
