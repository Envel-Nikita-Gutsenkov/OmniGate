package ai

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodeVKHTML(t *testing.T) {
	// "Привет" in windows-1251.
	raw := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	if got := DecodeVKHTML(raw); got != "Привет" {
		t.Fatalf("DecodeVKHTML = %q, want Привет", got)
	}
	if got := DecodeVKHTML([]byte("Привет")); got != "Привет" {
		t.Fatalf("utf-8 input must stay unchanged, got %q", got)
	}
}

func TestParseVKExportHTML(t *testing.T) {
	page := `<html><head><meta charset="windows-1251"></head><body>` +
		`<div class="ui_crumb" >Example Support</div>` +
		`<div class="item">
  <div class='item__main'><div class="message" data-id="1">
  <div class="message__header"><a href="https://vk.ru/id1000001">Example User</a>, 2 дек 2026 в 21:10:11</div>
  <div>Приложение не запускается<div class="kludges"></div></div>
</div></div>
</div>` +
		`<div class="item">
  <div class='item__main'><div class="message" data-id="2">
  <div class="message__header">Вы, 26 дек 2026 в 23:14:51</div>
  <div>Попробуйте обновить Runtime<div class="kludges"></div></div>
</div></div>
</div>` +
		`<div class="item">
  <div class='item__main'><div class="message" data-id="3">
  <div class="message__header">Вы, 26 дек 2026 в 23:15:00</div>
  <div><div class="kludges"><div class="attachment"><div class="attachment__description">1 прикреплённое сообщение</div></div></div></div>
</div></div>
</div>` +
		`<div class="item">
  <div class='item__main'><div class="message" data-id="4">
  <div class="message__header">Вы, 26 дек 2026 в 23:16:00</div>
  <div>Message not supported by your application.<div class="kludges"></div></div>
</div></div>
</div>` +
		`</body></html>`
	enc := encodeTestCP1251(page)
	exp, err := ParseVKExport(enc)
	if err != nil {
		t.Fatalf("ParseVKExport: %v", err)
	}
	if len(exp.Chats) != 1 {
		t.Fatalf("chats = %d", len(exp.Chats))
	}
	ch := exp.Chats[0]
	if ch.Title != "Example Support" {
		t.Fatalf("title = %q", ch.Title)
	}
	if len(ch.Messages) != 3 {
		t.Fatalf("messages = %d, want 3: %+v", len(ch.Messages), ch.Messages)
	}
	if ch.Messages[0].IsOutgoing || ch.Messages[0].SenderName != "Example User" || ch.Messages[0].SenderID != "vk-user-1000001" {
		t.Fatalf("unexpected first message: %+v", ch.Messages[0])
	}
	if ch.Messages[0].Text != "Приложение не запускается" {
		t.Fatalf("first text = %q", ch.Messages[0].Text)
	}
	if !ch.Messages[1].IsOutgoing || ch.Messages[1].Text != "Попробуйте обновить Runtime" {
		t.Fatalf("unexpected second message: %+v", ch.Messages[1])
	}
	if len(ch.Messages[2].Attachments) != 1 || ch.Messages[2].Text != "" {
		t.Fatalf("unexpected attachment message: %+v", ch.Messages[2])
	}
	if ch.Messages[0].Date == 0 || ch.Messages[1].Date <= ch.Messages[0].Date {
		t.Fatalf("dates not parsed/ordered: %+v", ch.Messages)
	}
	if !IsVKExportHTML(enc) {
		t.Fatalf("IsVKExportHTML = false")
	}
	if !strings.HasPrefix(ch.ID, "vk-") {
		t.Fatalf("chat id = %q", ch.ID)
	}
}

func TestParseVKServiceOnlyPage(t *testing.T) {
	page := `<html><head><meta charset="windows-1251"></head><body>
<div class="ui_crumb">Example Support</div>
<div class="item"><div class='item__main'><div class="message" data-id="5">
<div class="message__header"><a href="https://vk.ru/id1">Иван</a>, 2 дек 2026 в 21:10:11</div>
<div><div class="kludges">Иван присоединился к чату</div></div>
</div></div></div></body></html>`
	_, err := ParseExport("messages250.html", encodeTestCP1251(page))
	if !errors.Is(err, ErrEmptyVKMessages) {
		t.Fatalf("expected ErrEmptyVKMessages, got %v", err)
	}
}

func encodeTestCP1251(s string) []byte {
	rev := map[rune]byte{}
	for b, r := range cp1251Table {
		rev[r] = b
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 0x80 {
			out = append(out, byte(r))
			continue
		}
		if b, ok := rev[r]; ok {
			out = append(out, b)
		} else {
			out = append(out, '?')
		}
	}
	return out
}
