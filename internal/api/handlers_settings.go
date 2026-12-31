package api

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"

	"private-gateway/internal/auth"
	"private-gateway/internal/core"
)

func (s *Server) handleGetEmergency(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.Emergency())
}

func (s *Server) handleSetEmergency(w http.ResponseWriter, r *http.Request, sess session) {
	var em core.EmergencyState
	if err := s.decode(w, r, &em); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.SetEmergency(r.Context(), em); err != nil {
		s.fail(w, r, "emergency", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.configuration", "ok", "emergency updated")
	s.writeJSON(w, http.StatusOK, s.svc.Emergency())
}

// handleGetSettings returns non-secret effective configuration plus UI prefs.
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, _ session) {
	red := s.svc.Cfg.Redacted()
	keys := map[string]string{}
	rows, err := s.svc.Store.DB.QueryContext(r.Context(), `SELECT key, value FROM settings WHERE key IN ('ui.language')`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				keys[k] = v
			}
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"config":    red,
		"settings":  keys,
		"emergency": s.svc.Emergency(),
	})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Language string `json:"language,omitempty"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Language != "" {
		lang := strings.ToLower(strings.TrimSpace(req.Language))
		if lang != "en" && lang != "ru" {
			s.writeError(w, http.StatusBadRequest, "unsupported language")
			return
		}
		if err := s.svc.SetSetting("ui.language", lang); err != nil {
			s.fail(w, r, "settings", err)
			return
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) totpState(r *http.Request) (enabled int, secretEnc string, err error) {
	err = s.svc.Store.DB.QueryRowContext(r.Context(), `SELECT totp_enabled, totp_secret_enc FROM admin WHERE id=1`).Scan(&enabled, &secretEnc)
	return
}

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request, _ session) {
	enabled, _, err := s.totpState(r)
	if err != nil {
		s.fail(w, r, "totp.status", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled == 1, "require_mfa": s.cfg.Security.RequireMFA})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request, sess session) {
	enabled, _, err := s.totpState(r)
	if err != nil {
		s.fail(w, r, "totp.setup", err)
		return
	}
	if enabled == 1 {
		s.writeError(w, http.StatusConflict, "totp already enabled")
		return
	}
	secret := auth.GenerateTOTPSecret()
	enc, err := s.svc.Store.Encrypt(secret)
	if err != nil {
		s.fail(w, r, "totp.setup", err)
		return
	}
	if _, err := s.svc.Store.DB.ExecContext(r.Context(), `UPDATE admin SET totp_secret_enc=? WHERE id=1`, enc); err != nil {
		s.fail(w, r, "totp.setup", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.mfa", "pending", "")
	otpauth := auth.OTPAuthURL("OmniGate", url.QueryEscape(sess.Username), secret)
	out := map[string]any{
		"secret":      secret,
		"otpauth_url": otpauth,
	}
	if png, err := qrcode.Encode(otpauth, qrcode.Medium, 220); err == nil && len(png) > 0 {
		out["qr_png"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Code string `json:"code"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	enabled, secretEnc, err := s.totpState(r)
	if err != nil || enabled == 1 {
		s.writeError(w, http.StatusConflict, "cannot enable totp in current state")
		return
	}
	secret, err := s.svc.Store.Decrypt(secretEnc)
	if err != nil || secret == "" {
		s.writeError(w, http.StatusBadRequest, "run totp setup first")
		return
	}
	if !auth.VerifyTOTP(secret, req.Code, s.now()) {
		s.writeError(w, http.StatusUnauthorized, "invalid totp code")
		return
	}
	codes := auth.GenerateRecoveryCodes(8)
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		hashes = append(hashes, auth.HashToken(c))
	}
	raw, _ := json.Marshal(hashes)
	if _, err := s.svc.Store.DB.ExecContext(r.Context(), `UPDATE admin SET totp_enabled=1, recovery_codes_json=? WHERE id=1`, string(raw)); err != nil {
		s.fail(w, r, "totp.enable", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.mfa", "enabled", "")
	s.writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "recovery_codes": codes})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request, _ session) {
	if s.cfg.Security.RequireMFA {
		s.writeError(w, http.StatusConflict, "mfa is required by configuration")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	_, secretEnc, err := s.totpState(r)
	if err != nil {
		s.fail(w, r, "totp.disable", err)
		return
	}
	if !s.verifySecondFactor(r, secretEnc, req.Code) {
		s.writeError(w, http.StatusUnauthorized, "invalid totp or recovery code")
		return
	}
	if _, err := s.svc.Store.DB.ExecContext(r.Context(), `UPDATE admin SET totp_enabled=0, totp_secret_enc='', recovery_codes_json='[]' WHERE id=1`); err != nil {
		s.fail(w, r, "totp.disable", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.mfa", "disabled", "")
	s.writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

// verifySecondFactor accepts a valid TOTP code or a single-use recovery code.
func (s *Server) verifySecondFactor(r *http.Request, secretEnc, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	secret, err := s.svc.Store.Decrypt(secretEnc)
	if err == nil && secret != "" && auth.VerifyTOTP(secret, code, s.now()) {
		return true
	}
	// Recovery code fallback.
	var raw string
	if err := s.svc.Store.DB.QueryRowContext(r.Context(), `SELECT recovery_codes_json FROM admin WHERE id=1`).Scan(&raw); err != nil {
		return false
	}
	var hashes []string
	if err := json.Unmarshal([]byte(raw), &hashes); err != nil {
		return false
	}
	h := auth.HashToken(strings.ToUpper(code))
	found := -1
	for i, x := range hashes {
		if subtle.ConstantTimeCompare([]byte(x), []byte(h)) == 1 {
			found = i
			break
		}
	}
	if found < 0 {
		return false
	}
	hashes = append(hashes[:found], hashes[found+1:]...)
	out, _ := json.Marshal(hashes)
	_, _ = s.svc.Store.DB.ExecContext(r.Context(), `UPDATE admin SET recovery_codes_json=? WHERE id=1`, string(out))
	return true
}
