package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "argon2id$v=19$") {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	if strings.Contains(hash, "correct horse battery staple") {
		t.Fatalf("hash contains plaintext password")
	}
	if !VerifyPassword("correct horse battery staple", hash) {
		t.Fatalf("VerifyPassword rejected correct password")
	}
	if VerifyPassword("wrong password", hash) {
		t.Fatalf("VerifyPassword accepted wrong password")
	}

	// Salted: same password yields different encoded hashes.
	hash2, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword second: %v", err)
	}
	if hash == hash2 {
		t.Fatalf("expected unique salts")
	}

	// Malformed hashes fail closed.
	for _, bad := range []string{"", "not-a-hash", "bcrypt$v=19$m=1,t=1,p=1$aa$bb", "argon2id$v=19$bad$aa$bb"} {
		if VerifyPassword("anything", bad) {
			t.Fatalf("VerifyPassword accepted malformed hash %q", bad)
		}
	}
}

func TestWeakPasswordRejected(t *testing.T) {
	for _, weak := range []string{"", "short", "123456789"} {
		if _, err := HashPassword(weak); err == nil {
			t.Fatalf("HashPassword accepted weak password %q", weak)
		}
	}
	if _, err := HashPassword("1234567890"); err != nil {
		t.Fatalf("HashPassword rejected 10-char password: %v", err)
	}
}

func TestRandomTokenAndHashToken(t *testing.T) {
	a := RandomToken(32)
	b := RandomToken(32)
	if a == "" || b == "" {
		t.Fatalf("empty token")
	}
	if a == b {
		t.Fatalf("tokens are not random")
	}
	ha := HashToken(a)
	if ha != HashToken(a) {
		t.Fatalf("HashToken not deterministic")
	}
	if ha == a || strings.Contains(ha, a) {
		t.Fatalf("HashToken leaked token")
	}
	if len(ha) != 64 { // sha256 hex
		t.Fatalf("unexpected hash length %d", len(ha))
	}
	if ha == HashToken(b) {
		t.Fatalf("different tokens hashed equally")
	}
}

func TestRandomIDAndParseHexKey(t *testing.T) {
	a := RandomID()
	b := RandomID()
	if len(a) != 16 {
		t.Fatalf("RandomID length = %d, want 16 hex chars", len(a))
	}
	if a == b {
		t.Fatalf("RandomID produced duplicate")
	}
	if strings.ContainsAny(a, "XYZ-") {
		t.Fatalf("RandomID not hex: %q", a)
	}

	keyHex := strings.Repeat("ab", 32)
	key, err := ParseHexKey(keyHex)
	if err != nil || len(key) != 32 {
		t.Fatalf("ParseHexKey valid: len=%d err=%v", len(key), err)
	}
	if _, err := ParseHexKey("zz"); err == nil {
		t.Fatalf("ParseHexKey accepted non-hex")
	}
	if _, err := ParseHexKey("abcd"); err == nil {
		t.Fatalf("ParseHexKey accepted short key")
	}

	if !ConstantTimeEqual("abc", "abc") || ConstantTimeEqual("abc", "abd") {
		t.Fatalf("ConstantTimeEqual misbehaved")
	}
	if got := ParseIntSafe("5", 10, 1, 100); got != 5 {
		t.Fatalf("ParseIntSafe valid = %d", got)
	}
	if got := ParseIntSafe("500", 10, 1, 100); got != 10 {
		t.Fatalf("ParseIntSafe out of bounds = %d", got)
	}
	if got := ParseIntSafe("", 10, 1, 100); got != 10 {
		t.Fatalf("ParseIntSafe empty = %d", got)
	}
}

func TestTOTP(t *testing.T) {
	secret := GenerateTOTPSecret()
	if secret == "" {
		t.Fatalf("empty TOTP secret")
	}
	now := time.Unix(1_700_000_000, 0)
	counter := uint64(now.Unix() / 30)
	code := TOTPCode(secret, counter)
	if len(code) != 6 {
		t.Fatalf("code length: %q", code)
	}

	if !VerifyTOTP(secret, code, now) {
		t.Fatalf("VerifyTOTP rejected valid code")
	}
	// Skew: previous and next 30s step accepted.
	if !VerifyTOTP(secret, TOTPCode(secret, counter-1), now) {
		t.Fatalf("VerifyTOTP rejected previous-step code (skew -1)")
	}
	if !VerifyTOTP(secret, TOTPCode(secret, counter+1), now) {
		t.Fatalf("VerifyTOTP rejected next-step code (skew +1)")
	}
	// Two steps away rejected.
	if VerifyTOTP(secret, TOTPCode(secret, counter+2), now) {
		t.Fatalf("VerifyTOTP accepted out-of-window code")
	}
	// Wrong code rejected.
	if VerifyTOTP(secret, "000000", now) {
		t.Fatalf("VerifyTOTP accepted wrong code")
	}
	if VerifyTOTP(secret, "abc", now) {
		t.Fatalf("VerifyTOTP accepted malformed code")
	}

	// Different secret should not verify.
	other := GenerateTOTPSecret()
	if other != secret && VerifyTOTP(other, code, now) {
		t.Fatalf("VerifyTOTP accepted code for different secret")
	}

	if link := OTPAuthURL("OmniGate", "admin", secret); !strings.HasPrefix(link, "otpauth://totp/") || !strings.Contains(link, secret) {
		t.Fatalf("unexpected otpauth URL: %q", link)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := GenerateRecoveryCodes(8)
	if len(codes) != 8 {
		t.Fatalf("want 8 codes, got %d", len(codes))
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 10 {
			t.Fatalf("unexpected recovery code length: %q", c)
		}
		if c != strings.ToUpper(c) {
			t.Fatalf("recovery code not uppercase: %q", c)
		}
		if seen[c] {
			t.Fatalf("duplicate recovery code %q", c)
		}
		seen[c] = true
	}
}

func TestLoginLimiter(t *testing.T) {
	l := NewLoginLimiter(3, time.Minute)
	now := time.Unix(1_700_000_000, 0)

	if blocked, _ := l.Blocked("user", now); blocked {
		t.Fatalf("fresh key should not be blocked")
	}
	for i := 0; i < 2; i++ {
		l.Fail("user", now)
	}
	if blocked, _ := l.Blocked("user", now); blocked {
		t.Fatalf("should not be blocked after 2/3 failures")
	}
	l.Fail("user", now)
	blocked, remaining := l.Blocked("user", now)
	if !blocked {
		t.Fatalf("should be blocked after 3 failures")
	}
	_ = remaining

	// Other keys are unaffected.
	if blocked, _ := l.Blocked("other", now); blocked {
		t.Fatalf("other key should not be blocked")
	}

	// Reset clears attempts.
	l.Reset("user")
	if blocked, _ := l.Blocked("user", now); blocked {
		t.Fatalf("reset should clear block")
	}

	// Expired window clears block.
	for i := 0; i < 3; i++ {
		l.Fail("user", now)
	}
	if blocked, _ := l.Blocked("user", now.Add(2*time.Minute)); blocked {
		t.Fatalf("expired attempts should not block")
	}

	// Invalid constructor args fall back to defaults.
	d := NewLoginLimiter(0, 0)
	for i := 0; i < 4; i++ {
		d.Fail("k", now)
	}
	if blocked, _ := d.Blocked("k", now); blocked {
		t.Fatalf("default limiter should allow up to 5 attempts")
	}
	d.Fail("k", now)
	if blocked, _ := d.Blocked("k", now); !blocked {
		t.Fatalf("default limiter should block after 5 attempts")
	}
}
