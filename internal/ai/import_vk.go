package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"private-gateway/internal/adapters"
)

// VK community chat exports are HTML pages (windows-1251) where every message
// is a div.message[data-id] with a message__header containing the sender and a
// Russian date. They carry no outgoing flag; the owner's own messages are
// labelled "Вы".
var (
	vkItemRe       = regexp.MustCompile(`(?s)<div class="item">(.*?)</div>\s*</div>\s*</div>`)
	vkMessageIDRe  = regexp.MustCompile(`<div class="message" data-id="(\d+)"`)
	vkHeaderRe     = regexp.MustCompile(`(?s)<div class="message__header">(.*?)</div>`)
	vkCrumbRe      = regexp.MustCompile(`(?s)class="ui_crumb"[^>]*>(.*?)</div>`)
	vkLinkRe       = regexp.MustCompile(`(?s)<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	vkTagRe        = regexp.MustCompile(`(?s)<[^>]+>`)
	vkBrRe         = regexp.MustCompile(`(?i)<br\s*/?>`)
	vkDateRe       = regexp.MustCompile(`^(.*?),\s*(\d{1,2})\s+([а-яё]+)\s+(\d{4})\s+(?:г\.\s+)?в\s+(\d{1,2}):(\d{2}):(\d{2})`)
	vkSenderIDRe   = regexp.MustCompile(`vk\.(?:com|ru)/id(\d+)`)
	vkAttachCount  = regexp.MustCompile(`class="attachment"`)
	vkAttachDescRe = regexp.MustCompile(`class="attachment__description"[^>]*>(.*?)</div>`)
)

var vkMonths = map[string]time.Month{
	"янв": time.January, "фев": time.February, "мар": time.March,
	"апр": time.April, "май": time.May, "мая": time.May,
	"июн": time.June, "июл": time.July, "авг": time.August,
	"сен": time.September, "окт": time.October, "ноя": time.November, "дек": time.December,
}

// DecodeVKHTML converts a windows-1251 VK export page to UTF-8. ASCII markup
// is preserved; if the input is already valid UTF-8 it is returned unchanged.
func DecodeVKHTML(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	// cp1251 table for 0x80..0xFF; bytes below 0x80 are ASCII.
	var out strings.Builder
	out.Grow(len(b) * 2)
	for _, c := range b {
		if c < 0x80 {
			out.WriteByte(c)
			continue
		}
		out.WriteRune(cp1251Rune(c))
	}
	return out.String()
}

func cp1251Rune(c byte) rune {
	if r, ok := cp1251Table[c]; ok {
		return r
	}
	return rune(c)
}

var cp1251Table = map[byte]rune{
	0x80: 'Ђ', 0x81: 'Ѓ', 0x82: '‚', 0x83: 'ѓ', 0x84: '„', 0x85: '…', 0x86: '†', 0x87: '‡',
	0x88: '€', 0x89: '‰', 0x8A: 'Љ', 0x8B: '‹', 0x8C: 'Њ', 0x8D: 'Ќ', 0x8E: 'Ћ', 0x8F: 'Џ',
	0x90: 'ђ', 0x91: '‘', 0x92: '’', 0x93: '“', 0x94: '”', 0x95: '•', 0x96: '–', 0x97: '—',
	0x98: '™', 0x99: 'њ', 0x9A: 'љ', 0x9B: '›', 0x9C: 'њ', 0x9D: 'ќ', 0x9E: 'ћ', 0x9F: 'џ',
	0xA0: ' ', 0xA1: 'Ў', 0xA2: 'ў', 0xA3: 'Ј', 0xA4: '¤', 0xA5: 'Ґ', 0xA6: '¦', 0xA7: '§',
	0xA8: 'Ё', 0xA9: '©', 0xAA: 'Є', 0xAB: '«', 0xAC: '¬', 0xAD: ' ', 0xAE: '®', 0xAF: 'Ї',
	0xB0: '°', 0xB1: '±', 0xB2: 'І', 0xB3: 'і', 0xB4: 'ґ', 0xB5: 'µ', 0xB6: '¶', 0xB7: '·',
	0xB8: 'ё', 0xB9: '№', 0xBA: 'є', 0xBB: '»', 0xBC: 'ј', 0xBD: 'Ѕ', 0xBE: 'ѕ', 0xBF: 'ї',
	0xC0: 'А', 0xC1: 'Б', 0xC2: 'В', 0xC3: 'Г', 0xC4: 'Д', 0xC5: 'Е', 0xC6: 'Ж', 0xC7: 'З',
	0xC8: 'И', 0xC9: 'Й', 0xCA: 'К', 0xCB: 'Л', 0xCC: 'М', 0xCD: 'Н', 0xCE: 'О', 0xCF: 'П',
	0xD0: 'Р', 0xD1: 'С', 0xD2: 'Т', 0xD3: 'У', 0xD4: 'Ф', 0xD5: 'Х', 0xD6: 'Ц', 0xD7: 'Ч',
	0xD8: 'Ш', 0xD9: 'Щ', 0xDA: 'Ъ', 0xDB: 'Ы', 0xDC: 'Ь', 0xDD: 'Э', 0xDE: 'Ю', 0xDF: 'Я',
	0xE0: 'а', 0xE1: 'б', 0xE2: 'в', 0xE3: 'г', 0xE4: 'д', 0xE5: 'е', 0xE6: 'ж', 0xE7: 'з',
	0xE8: 'и', 0xE9: 'й', 0xEA: 'к', 0xEB: 'л', 0xEC: 'м', 0xED: 'н', 0xEE: 'о', 0xEF: 'п',
	0xF0: 'р', 0xF1: 'с', 0xF2: 'т', 0xF3: 'у', 0xF4: 'ф', 0xF5: 'х', 0xF6: 'ц', 0xF7: 'ч',
	0xF8: 'ш', 0xF9: 'щ', 0xFA: 'ъ', 0xFB: 'ы', 0xFC: 'ь', 0xFD: 'э', 0xFE: 'ю', 0xFF: 'я',
}

// ErrEmptyVKMessages marks a VK export page that contains only service events
// (joins, leaves, chat creation). Multi-page exports may legitimately end with
// such a page, so callers merging pages can skip it.
var ErrEmptyVKMessages = errors.New("no VK messages found in export")

// IsVKExportHTML reports whether the document looks like a VK message export.
func IsVKExportHTML(data []byte) bool {
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	s := string(head)
	return strings.Contains(s, `class="message__header"`) || strings.Contains(s, `class="message" data-id=`)
}

func parseVKHTML(data []byte) (*Export, error) {
	src := DecodeVKHTML(data)
	title := ""
	crumbs := vkCrumbRe.FindAllStringSubmatch(src, -1)
	for i := len(crumbs) - 1; i >= 0; i-- {
		t := strings.TrimSpace(cleanVKText(crumbs[i][1]))
		if t == "" || t == "Профиль" || t == "Сообщения" {
			continue
		}
		title = t
		break
	}
	if title == "" {
		title = "VK chat"
	}
	ch := ExportChat{Title: title, Type: "group"}
	sum := sha256.Sum256([]byte("vk:" + title))
	ch.ID = "vk-" + hex.EncodeToString(sum[:4])

	items := vkItemRe.FindAllString(src, -1)
	if len(items) == 0 {
		// Fallback: split on message markers when the item wrapper differs.
		parts := strings.Split(src, `<div class="message" data-id="`)
		for _, p := range parts[1:] {
			items = append(items, `<div class="message" data-id="`+p)
		}
	}
	seen := map[string]bool{}
	for _, item := range items {
		mid := vkMessageIDRe.FindStringSubmatch(item)
		if len(mid) < 2 {
			continue
		}
		id := mid[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		header := vkHeaderRe.FindStringSubmatch(item)
		if len(header) < 2 {
			continue
		}
		headerText := strings.TrimSpace(cleanVKHeader(header[1]))
		sender, when := parseVKHeader(headerText)
		rest := item[strings.Index(item, "</div>")+len("</div>"):]
		// Cut service events and attachments out of the message text.
		body := rest
		if idx := strings.Index(body, `<div class="kludges"`); idx >= 0 {
			body = body[:idx]
		} else if idx := strings.Index(body, `</div></div>`); idx >= 0 {
			body = body[:idx]
		}
		text := strings.TrimSpace(cleanVKText(body))
		if text == "Message not supported by your application." {
			continue
		}
		var attachments []adapters.Attachment
		if n := len(vkAttachCount.FindAllString(item, -1)); n > 0 {
			desc := vkAttachDescRe.FindStringSubmatch(item)
			name := "attachment"
			if len(desc) > 1 {
				if d := strings.TrimSpace(cleanVKText(desc[1])); d != "" {
					name = d
				}
			}
			for i := 0; i < n; i++ {
				attachments = append(attachments, adapters.Attachment{Type: "file", FileName: name})
			}
		}
		if text == "" && len(attachments) == 0 {
			continue
		}
		senderID := ""
		if m := vkSenderIDRe.FindStringSubmatch(header[1]); len(m) > 1 {
			senderID = "vk-user-" + m[1]
		}
		outgoing := sender == "Вы"
		msg := ExportMessage{
			ID: id, SenderID: senderID, SenderName: sender, Date: when, Text: text,
			Attachments: attachments, IsOutgoing: outgoing,
		}
		if when > 0 {
			if ch.FirstDate == 0 || when < ch.FirstDate {
				ch.FirstDate = when
			}
			if when > ch.LastDate {
				ch.LastDate = when
			}
		}
		ch.Messages = append(ch.Messages, msg)
	}
	if len(ch.Messages) == 0 {
		return nil, ErrEmptyVKMessages
	}
	sort.SliceStable(ch.Messages, func(i, j int) bool {
		if ch.Messages[i].Date != ch.Messages[j].Date {
			return ch.Messages[i].Date < ch.Messages[j].Date
		}
		a, _ := strconv.Atoi(ch.Messages[i].ID)
		b, _ := strconv.Atoi(ch.Messages[j].ID)
		return a < b
	})
	return &Export{Chats: []ExportChat{ch}}, nil
}

func parseVKHeader(text string) (string, int64) {
	m := vkDateRe.FindStringSubmatch(text)
	if len(m) < 8 {
		return strings.TrimSpace(text), 0
	}
	sender := strings.TrimSpace(m[1])
	day, _ := strconv.Atoi(m[2])
	month, ok := vkMonths[strings.ToLower(m[3])]
	if !ok {
		return sender, 0
	}
	year, _ := strconv.Atoi(m[4])
	hour, _ := strconv.Atoi(m[5])
	min, _ := strconv.Atoi(m[6])
	sec, _ := strconv.Atoi(m[7])
	t := time.Date(year, month, day, hour, min, sec, 0, time.UTC)
	return sender, t.Unix()
}

func cleanVKHeader(s string) string {
	s = vkLinkRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := vkLinkRe.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		return strings.TrimSpace(cleanVKText(sub[2]))
	})
	return cleanVKText(s)
}

func cleanVKText(s string) string {
	s = vkLinkRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := vkLinkRe.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		label := strings.TrimSpace(cleanVKText(sub[2]))
		href := strings.TrimSpace(sub[1])
		if href == "" || strings.HasPrefix(href, "javascript:") {
			return label
		}
		if label == "" {
			return href
		}
		if strings.Contains(label, href) {
			return label
		}
		return label + " (" + href + ")"
	})
	s = vkBrRe.ReplaceAllString(s, "\n")
	s = vkTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.Join(strings.Fields(lines[i]), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// ParseVKExport parses one VK chat export page. Multiple pages can be merged
// by concatenating their messages (IDs are global and deduplicated on import).
func ParseVKExport(data []byte) (*Export, error) {
	return parseVKHTML(data)
}
