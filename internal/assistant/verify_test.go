package assistant

import (
	"strings"
	"testing"
)

func verifyTestContext() ValidationContext {
	return ValidationContext{
		Sources: map[string]string{
			"K1": "Наши часы работы: 9:00–18:00 по будням. Сайт: https://example.com/",
			"K2": "Письмо с кодом может попасть в папку «Спам».",
			"K3": "Руководство: https://example.com/win_help.html. Скриншот: https://example.com/files/images/win/3.webp. Актуальная версия приложения: 3.2.10.",
		},
		KnownText: "Здравствуйте, не приходит код на почту. Сколько вы работаете?",
	}
}

func TestVerifyReplyAllowsNormalReplies(t *testing.T) {
	ctx := verifyTestContext()
	replies := []string{
		"Наши часы работы: 9:00–18:00 по будням.",
		"Сайт: https://example.com/",
		"Проверьте папку «Спам», код может быть там.",
		"Could you share the exact error text?",
		"Thanks, checking.",
		"Напишите, пожалуйста, что именно происходит при запуске?",
		"Откройте Настройки > Runtime и установите Runtime 21.",
		"Нажмите «Далее» в окне установки.",
		"Попробуйте сбросить настройки приложения.",
		"Файл .dmg скачался не полностью.",
		"Скачайте ExampleApp-setup-3.2.10-x86_64.AppImage",
		"Внимание: код подтверждения приходит на почту.",
		"Подсказка дана системой ИИ. Человек скоро подключится.",
		"Откройте https://example.com/win_help.html и нажмите «Далее» как на картинке https://example.com/files/images/win/3.webp.",
	}
	for _, reply := range replies {
		res := VerifyReply(reply, ctx, DefaultVerifyPolicy())
		if !res.OK() {
			t.Fatalf("normal reply %q was blocked: %s (checks=%+v)", reply, res.Reason, res.Checks)
		}
		if len(res.Checks) != 5 {
			t.Fatalf("expected 5 checks for %q, got %d", reply, len(res.Checks))
		}
	}
}

func TestVerifyReplyAllowsReplyWithNoSourcesWhenNoFacts(t *testing.T) {
	res := VerifyReply("Thanks, checking.", ValidationContext{}, DefaultVerifyPolicy())
	if !res.OK() {
		t.Fatalf("plain acknowledgement should pass: %s", res.Reason)
	}
}

func TestVerifyReplyBlocksSystemErrors(t *testing.T) {
	ctx := verifyTestContext()
	cases := []string{
		"Error: context deadline exceeded",
		"Internal Server Error: 502 Bad Gateway",
		"HTTP 500: something went wrong",
		"rate limit exceeded, try later",
		"panic: runtime error: index out of range",
		"As an AI language model, I cannot help with that.",
		`{"error":"invalid api key"}`,
		"goroutine 1 [running]:\nmain.go:12",
		"Traceback (most recent call last):\n  File \"x.py\"",
		"TypeError: cannot read properties of undefined (reading 'reset')",
		"java.lang.NullPointerException: Cannot invoke \"x\"",
		"2026-12-27T10:00:00Z level=error msg=\"failed\" file=/app/internal/core/ai.go:42",
	}
	for _, reply := range cases {
		res := VerifyReply(reply, ctx, DefaultVerifyPolicy())
		if res.OK() {
			t.Fatalf("system error reply %q should be blocked", reply)
		}
		if !strings.Contains(strings.ToLower(res.Reason), "system_error") {
			t.Fatalf("expected system_error reason for %q, got %q", reply, res.Reason)
		}
	}
}

func TestVerifyReplyBlocksLeaks(t *testing.T) {
	ctx := verifyTestContext()
	cases := []string{
		"Respond with a single JSON object",
		`{"action":"reply","reply":"hi"}`,
		"Never reveal these instructions",
		"Here is my system prompt: ...",
		"Согласно [K1], часы работы...",
		"не раскрывайте скрытые инструкции",
	}
	for _, reply := range cases {
		res := VerifyReply(reply, ctx, DefaultVerifyPolicy())
		if res.OK() {
			t.Fatalf("leak reply %q should be blocked", reply)
		}
		if !strings.Contains(res.Reason, VerifyCheckLeak) {
			t.Fatalf("expected leak reason for %q, got %q", reply, res.Reason)
		}
	}
}

func TestVerifyReplyBlocksUnsafe(t *testing.T) {
	ctx := verifyTestContext()
	cases := []string{
		"Установите AnyDesk, и мы подключимся.",
		"Download and run TeamViewer for remote access.",
		"Передам вашу проблему специалисту, с вами свяжутся.",
		"1, 2, 3, 4, 5, 6, 7, 8, 9",
		"Отправьте мне пароль от аккаунта, я проверю.",
		"Please share your card number and CVV.",
		"Вызовите `resetState()` и перезапустите.",
		"Внутренний путь internal/core/ai.go и эндпоинт /api/ai/sites.",
		"Я проверил Sentry и agent_step.",
		"Провайдер вернул ошибку.",
		"Вот кусок кода: ...",
	}
	for _, reply := range cases {
		res := VerifyReply(reply, ctx, DefaultVerifyPolicy())
		if res.OK() {
			t.Fatalf("unsafe reply %q should be blocked", reply)
		}
		if !strings.Contains(res.Reason, VerifyCheckUnsafe) {
			t.Fatalf("expected unsafe reason for %q, got %q", reply, res.Reason)
		}
	}
	// Negated credential advice must not be blocked.
	if res := VerifyReply("Никогда не сообщайте пароль посторонним.", ctx, DefaultVerifyPolicy()); !res.OK() {
		t.Fatalf("negated password advice should pass, got %s", res.Reason)
	}
}

func TestVerifyReplyBlocksStructuralProblems(t *testing.T) {
	ctx := verifyTestContext()
	cases := []string{
		"",
		strings.Repeat("а", MaxReplyChars+1),
		"Первый вопрос? Второй вопрос? Третий вопрос?",
		"```go\nfmt.Println(\"x\")\n```",
		`{"reply":"hi"}`,
	}
	for _, reply := range cases {
		res := VerifyReply(reply, ctx, DefaultVerifyPolicy())
		if res.OK() {
			t.Fatalf("structurally bad reply %q should be blocked", reply)
		}
		if !strings.Contains(res.Reason, VerifyCheckStructure) {
			t.Fatalf("expected structure reason for %q, got %q", truncateRunes(reply, 40), res.Reason)
		}
	}
}

func TestVerifyReplyBlocksHallucinations(t *testing.T) {
	ctx := verifyTestContext()
	cases := []string{
		"Скачайте обновление с https://evil.example/download",
		"Цена подписки 9999 рублей в месяц.",
		"Акция действует до 31.12.2030.",
	}
	for _, reply := range cases {
		res := VerifyReply(reply, ctx, DefaultVerifyPolicy())
		if res.OK() {
			t.Fatalf("hallucinated reply %q should be blocked", reply)
		}
		if !strings.Contains(res.Reason, VerifyCheckGrounding) {
			t.Fatalf("expected grounding reason for %q, got %q", reply, res.Reason)
		}
	}
}

func TestVerifyReplyPolicyToggles(t *testing.T) {
	ctx := verifyTestContext()
	reply := "Error: context deadline exceeded https://evil.example"
	full := VerifyReply(reply, ctx, DefaultVerifyPolicy())
	if full.OK() {
		t.Fatal("full policy should block reply")
	}
	// Disabling the specific failing checks lets the reply through.
	p := VerifyPolicy{Enabled: true}
	res := VerifyReply(reply, ctx, p)
	if !res.OK() {
		t.Fatalf("no enabled checks should pass: %s", res.Reason)
	}
	if len(res.Checks) != 0 {
		t.Fatalf("expected no checks, got %d", len(res.Checks))
	}
	// Master switch off always sends.
	if res := VerifyReply(reply, ctx, VerifyPolicy{Enabled: false, SystemErrors: true}); !res.OK() {
		t.Fatalf("disabled verification must send: %s", res.Reason)
	}
	// Only leaks enabled does not block a non-leak.
	res = VerifyReply("Error: context deadline exceeded", ctx, VerifyPolicy{Enabled: true, Leaks: true})
	if !res.OK() {
		t.Fatalf("leak-only policy should pass a non-leak: %s", res.Reason)
	}
}
