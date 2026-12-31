package api

import (
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"private-gateway/internal/core"
)

const maxAdminSendBody = 16 << 20

func (s *Server) handleViberLocalDiscover(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.DiscoverViberLocal(r.Context()))
}

func (s *Server) handleViberLocalStats(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.ViberLocalStats(r.Context()))
}

func (s *Server) handleTelegramPersonalStats(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.TelegramPersonalStats(r.Context()))
}

func (s *Server) handleSaveTelegramPersonal(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID   string `json:"account_id"`
		Name        string `json:"name"`
		APIID       string `json:"api_id"`
		APIHash     string `json:"api_hash"`
		PhoneNumber string `json:"phone_number"`
		DatabaseDir string `json:"database_dir"`
		UseQR       bool   `json:"use_qr"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	acc, err := s.svc.SaveTelegramPersonal(r.Context(), core.TelegramPersonalConfigInput{
		AccountID: req.AccountID, Name: req.Name, APIID: req.APIID, APIHash: req.APIHash,
		PhoneNumber: req.PhoneNumber, DatabaseDir: req.DatabaseDir, UseQR: req.UseQR,
	})
	if err != nil {
		s.fail(w, r, "telegram.config.save", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.telegram_config", "ok", "account="+acc.ID)
	s.writeJSON(w, http.StatusOK, map[string]any{"account": acc, "stats": s.svc.TelegramPersonalStats(r.Context())})
}

func (s *Server) handleViberLocalSend(w http.ResponseWriter, r *http.Request, sess session) {
	limit := int64(s.cfg.Security.MaxBodyBytes)
	if limit < maxAdminSendBody {
		limit = maxAdminSendBody
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	var req struct {
		Text                 string `json:"text"`
		AttachmentName       string `json:"attachment_name"`
		AttachmentMime       string `json:"attachment_mime"`
		AttachmentDataBase64 string `json:"attachment_data_base64"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	data, mime, err := decodeAttachment(req.AttachmentDataBase64, req.AttachmentMime)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid attachment data")
		return
	}
	msg, err := s.svc.SendAdminMessage(r.Context(), s.adminIdentity(sess), r.PathValue("id"), core.OutgoingRequest{
		AccountID:      r.PathValue("id"),
		ChatID:         r.PathValue("chatID"),
		Text:           req.Text,
		AttachmentName: req.AttachmentName,
		AttachmentMime: mime,
		AttachmentData: data,
	})
	if err != nil {
		s.fail(w, r, "viberlocal.send", err)
		return
	}
	s.writeJSON(w, http.StatusCreated, msg)
}

func decodeAttachment(raw, mime string) ([]byte, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, mime, nil
	}
	if strings.HasPrefix(raw, "data:") {
		if i := strings.Index(raw, ","); i > 0 {
			meta := raw[5:i]
			if j := strings.Index(meta, ";"); j >= 0 {
				meta = meta[:j]
			}
			if strings.TrimSpace(mime) == "" && strings.HasPrefix(meta, "image/") {
				mime = meta
			}
			raw = raw[i+1:]
		}
	}
	raw = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, raw)
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		if data2, err2 := base64.RawStdEncoding.DecodeString(strings.TrimRight(raw, "=")); err2 == nil {
			return data2, mime, nil
		}
		return nil, "", err
	}
	return data, mime, nil
}

func (s *Server) handleViberLocalAttachment(w http.ResponseWriter, r *http.Request, sess session) {
	accountID := r.PathValue("id")
	chatID := r.PathValue("chatID")
	messageID := r.PathValue("messageID")
	attachmentID := r.PathValue("attachmentID")
	data, att, err := s.svc.DownloadAttachment(r.Context(), s.adminIdentity(sess), accountID, chatID, messageID, attachmentID)
	if err != nil {
		s.fail(w, r, "viberlocal.attachment", err)
		return
	}
	name := sanitizeDownloadName(att.FileName)
	if name == "" {
		name = "attachment-" + sanitizeDownloadName(attachmentID)
	}
	if name == "" {
		name = "attachment"
	}
	ct := att.MimeType
	if ct == "" || strings.ContainsAny(ct, "\r\n;") {
		ct = "application/octet-stream"
	}
	disp := "attachment"
	if queryBool(r, "inline") && inlineSafeMime(ct) {
		disp = "inline"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", disp+`; filename="`+name+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// inlineSafeMime reports whether a stored attachment MIME type may be rendered
// inline in the admin origin. Active content (HTML, SVG, XML, RuntimeScript,
// PDF, etc.) must always be delivered as an attachment so a crafted file
// cannot execute script in the admin UI even if opened in a new tab.
func inlineSafeMime(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "text/plain":
		return true
	}
	return false
}

func sanitizeDownloadName(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "." || name == "/" || name == ".." {
		return ""
	}
	name = strings.Map(func(r rune) rune {
		switch r {
		case '"', '\r', '\n', 0:
			return -1
		}
		if r < 32 {
			return -1
		}
		return r
	}, name)
	return strings.TrimSpace(name)
}
