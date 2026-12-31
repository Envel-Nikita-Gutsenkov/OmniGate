// Package adapters defines the common messenger adapter interface and registry.
package adapters

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrUnsupported      = errors.New("operation unsupported by adapter")
	ErrNotAuthenticated = errors.New("adapter not authenticated")
)

type CapabilityStatus string

const (
	CapSupported              CapabilityStatus = "supported"
	CapUnsupported            CapabilityStatus = "unsupported"
	CapRequiresAuthorization  CapabilityStatus = "requires_authorization"
	CapRequiresConfiguration  CapabilityStatus = "requires_configuration"
	CapTemporarilyUnavailable CapabilityStatus = "temporarily_unavailable"
	CapDisabledByPolicy       CapabilityStatus = "disabled_by_policy"
)

type Capabilities map[string]CapabilityStatus

type AuthState string

const (
	AuthUnauthenticated  AuthState = "unauthenticated"
	AuthAwaitingCode     AuthState = "awaiting_code"
	AuthAwaitingPassword AuthState = "awaiting_password"
	AuthAwaitingQR       AuthState = "awaiting_qr"
	AuthReady            AuthState = "ready"
	AuthError            AuthState = "error"
)

type AccountInfo struct {
	ID          string `json:"id"`
	Messenger   string `json:"messenger"`
	DisplayName string `json:"display_name"`
	Username    string `json:"username,omitempty"`
	Phone       string `json:"phone,omitempty"`
	IsBot       bool   `json:"is_bot"`
}

type Chat struct {
	ID                   string `json:"id"`
	AccountID            string `json:"account_id,omitempty"`
	Messenger            string `json:"messenger,omitempty"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	Username             string `json:"username,omitempty"`
	UnreadCount          int    `json:"unread_count"`
	LastMessageDate      int64  `json:"last_message_date"`
	Archived             bool   `json:"archived,omitempty"`
	Folder               string `json:"folder,omitempty"`
	Pinned               bool   `json:"pinned,omitempty"`
	TopicID              string `json:"topic_id,omitempty"`
	TopicTitle           string `json:"topic_title,omitempty"`
	AccessAllowed        bool   `json:"access_allowed"`
	BusinessConnectionID string `json:"business_connection_id,omitempty"`
	// Kind is a normalized cross-messenger chat kind derived from Type:
	// private, group, channel, saved, secret or chat.
	Kind    string `json:"kind,omitempty"`
	IsGroup bool   `json:"is_group,omitempty"`
}

// ChatKind normalizes messenger-specific chat types into a small portable set
// so callers can filter conversations consistently across adapters.
func ChatKind(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "private", "user", "direct", "dm", "personal", "bot", "bot_chat":
		return "private"
	case "group", "supergroup", "basic_group", "multichat", "multi_chat":
		return "group"
	case "channel":
		return "channel"
	case "saved", "saved_messages", "self":
		return "saved"
	case "secret":
		return "secret"
	default:
		if strings.TrimSpace(typ) == "" {
			return "chat"
		}
		return "chat"
	}
}

// IsGroupKind reports whether a normalized kind is a group conversation.
func IsGroupKind(kind string) bool { return kind == "group" }

// NormalizeChatKind accepts both raw adapter types and already-normalized
// kinds and returns a canonical kind. Empty input stays empty (no filter).
func NormalizeChatKind(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || v == "any" || v == "all" {
		return ""
	}
	if v == "groups" {
		return "group"
	}
	if v == "private" || v == "group" || v == "channel" || v == "saved" || v == "secret" {
		return v
	}
	return ChatKind(v)
}

// RefreshDerived populates normalized derived chat fields.
func (c *Chat) RefreshDerived() {
	c.Kind = ChatKind(c.Type)
	c.IsGroup = c.Kind == "group"
}

type Attachment struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	FileName  string `json:"file_name,omitempty"`
	MimeType  string `json:"mime_type,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	// LocalPath is never exposed to clients; only internal download metadata.
	LocalPath string `json:"-"`
	RemoteID  string `json:"remote_id,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Duration  int    `json:"duration,omitempty"`
}

type Reaction struct {
	Emoji  string `json:"emoji"`
	Sender string `json:"sender,omitempty"`
	Count  int    `json:"count,omitempty"`
}

type Message struct {
	ID            string       `json:"id"`
	ChatID        string       `json:"chat_id"`
	AccountID     string       `json:"account_id,omitempty"`
	Messenger     string       `json:"messenger,omitempty"`
	SenderID      string       `json:"sender_id,omitempty"`
	SenderName    string       `json:"sender_name,omitempty"`
	Date          int64        `json:"date"`
	EditDate      int64        `json:"edit_date,omitempty"`
	Text          string       `json:"text"`
	Format        string       `json:"format,omitempty"`
	ReplyToID     string       `json:"reply_to_id,omitempty"`
	ForwardedFrom string       `json:"forwarded_from,omitempty"`
	Attachments   []Attachment `json:"attachments,omitempty"`
	Reactions     []Reaction   `json:"reactions,omitempty"`
	Pinned        bool         `json:"pinned,omitempty"`
	TopicID       string       `json:"topic_id,omitempty"`
	IsOutgoing    bool         `json:"is_outgoing"`
	Scheduled     bool         `json:"scheduled,omitempty"`
	Poll          any          `json:"poll,omitempty"`
}

type HistoryRequest struct {
	ChatID   string
	Limit    int
	BeforeID string
	DateFrom time.Time
	DateTo   time.Time
	Query    string
	TopicID  string
}

type SendRequest struct {
	ChatID         string
	Text           string
	Format         string
	ReplyToID      string
	ForwardFromID  string
	AttachmentName string
	AttachmentMime string
	AttachmentData []byte
	AttachmentID   string
	ScheduledAt    int64
	IdempotencyKey string
	TopicID        string
}

type Contact struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Phone    string `json:"phone,omitempty"`
}

type Member struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role,omitempty"`
	Status string `json:"status,omitempty"`
}

// RateLimitError is returned when the messenger reports a flood wait.
type RateLimitError struct {
	RetryAfter time.Duration
	Operation  string
	Reason     string
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("rate limited on %s; retry after %s", e.Operation, e.RetryAfter)
}

// ObservedAdapter is implemented by adapters that receive push updates and
// buffer them for ingestion into the gateway cache.
type ObservedAdapter interface {
	DrainObserved() ([]Chat, []Message)
}

// SecretaryEvent is a normalized Telegram Business / channel update emitted by
// a secretary-mode adapter for ingestion into SQLite.
type SecretaryEvent struct {
	Kind             string   `json:"kind"`
	ConnectionID     string   `json:"connection_id,omitempty"`
	ConnectionKind   string   `json:"connection_kind,omitempty"`
	ConnectionStatus string   `json:"connection_status,omitempty"`
	OwnerUserID      int64    `json:"owner_user_id,omitempty"`
	UserChatID       int64    `json:"user_chat_id,omitempty"`
	Username         string   `json:"username,omitempty"`
	FirstName        string   `json:"first_name,omitempty"`
	LastName         string   `json:"last_name,omitempty"`
	CanReply         bool     `json:"can_reply,omitempty"`
	IsEnabled        bool     `json:"is_enabled,omitempty"`
	ConnectedAt      int64    `json:"connected_at,omitempty"`
	ChatID           string   `json:"chat_id,omitempty"`
	ChatTitle        string   `json:"chat_title,omitempty"`
	Chat             *Chat    `json:"chat,omitempty"`
	Message          *Message `json:"message,omitempty"`
	MessageIDs       []string `json:"message_ids,omitempty"`
	CallbackID       string   `json:"callback_id,omitempty"`
	CallbackData     string   `json:"callback_data,omitempty"`
	Dropped          bool     `json:"dropped,omitempty"`
	Ts               int64    `json:"ts"`
}

// OwnerButton is one inline keyboard button sent to the whitelisted owner in a
// direct message from the bot. Data is passed back in an owner_callback event.
type OwnerButton struct {
	Text string
	Data string
}

// SecretaryOwnerMessenger lets the service notify the whitelisted owner via a
// private bot chat (never bound to a business_connection_id) and acknowledge
// inline button callbacks.
type SecretaryOwnerMessenger interface {
	SendOwnerDM(ctx context.Context, ownerUserID int64, text string, buttons [][]OwnerButton) (Message, error)
	EditOwnerDM(ctx context.Context, ownerUserID int64, messageID, text string, buttons [][]OwnerButton) error
	AnswerCallback(ctx context.Context, callbackID, text string) error
}

// SecretaryState reports the long-polling cursor and health counters.
type SecretaryState struct {
	Offset     int64  `json:"offset"`
	LastPollAt int64  `json:"last_poll_at"`
	LastError  string `json:"last_error,omitempty"`
	PollErrors int64  `json:"poll_errors"`
	Dropped    int64  `json:"dropped"`
}

// SecretaryAdapter is implemented by adapters that receive Telegram Business
// updates and expose them as a drained event stream plus polling state.
type SecretaryAdapter interface {
	DrainSecretaryEvents() []SecretaryEvent
	SecretaryState() SecretaryState
	SetSecretaryOffset(offset int64)
}

// SecretaryApprovalSetter lets the service push manual approval decisions to a
// running secretary adapter so blocked connections cannot be used for sends.
type SecretaryApprovalSetter interface {
	SetSecretaryApproval(connectionID, status string)
}

// SecretarySeeder lets the service preload persisted connections (metadata and
// approval status) into a secretary adapter before new updates arrive.
type SecretarySeeder interface {
	SeedSecretaryConnection(ev SecretaryEvent)
}

type businessConnectionCtxKey struct{}

// WithBusinessConnectionID attaches the Telegram business_connection_id to a
// context for outgoing Bot API calls made on behalf of a business connection.
func WithBusinessConnectionID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, businessConnectionCtxKey{}, id)
}

// BusinessConnectionIDFromContext returns the business_connection_id stored in
// ctx, or "" when the call is not bound to a business connection.
func BusinessConnectionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(businessConnectionCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// Authenticator is implemented by adapters that require interactive login.
type Authenticator interface {
	SubmitCode(ctx context.Context, code string) error
	SubmitPassword(ctx context.Context, password string) error
	RequestQR(ctx context.Context) (string, error)
	SubmitQR(ctx context.Context, token string) error
}

type Adapter interface {
	Messenger() string
	Capabilities() Capabilities
	Start(ctx context.Context) error
	Stop()
	AuthState() AuthState
	GetAccountInfo(ctx context.Context) (AccountInfo, error)
	ListChats(ctx context.Context, limit int, offset int) ([]Chat, error)
	GetChat(ctx context.Context, chatID string) (Chat, error)
	GetHistory(ctx context.Context, req HistoryRequest) ([]Message, error)
	SearchMessages(ctx context.Context, req HistoryRequest) ([]Message, error)
	GetMessage(ctx context.Context, chatID, messageID string) (Message, error)
	SendMessage(ctx context.Context, req SendRequest) (Message, error)
	EditMessage(ctx context.Context, chatID, messageID, text string) (Message, error)
	DeleteMessage(ctx context.Context, chatID, messageID string) error
	ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (Message, error)
	AddReaction(ctx context.Context, chatID, messageID, emoji string) error
	RemoveReaction(ctx context.Context, chatID, messageID string) error
	MarkAsRead(ctx context.Context, chatID string) error
	GetChatMembers(ctx context.Context, chatID string, limit int) ([]Member, error)
	GetContacts(ctx context.Context, limit int) ([]Contact, error)
	DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, Attachment, error)
	Logout(ctx context.Context) error
	HealthCheck(ctx context.Context) error
}

// BaseAdapter provides explicit unsupported defaults for optional operations.
type BaseAdapter struct{}

func (BaseAdapter) GetAccountInfo(context.Context) (AccountInfo, error) {
	return AccountInfo{}, ErrUnsupported
}
func (BaseAdapter) ListChats(context.Context, int, int) ([]Chat, error) {
	return nil, ErrUnsupported
}
func (BaseAdapter) GetChat(context.Context, string) (Chat, error) {
	return Chat{}, ErrUnsupported
}
func (BaseAdapter) GetHistory(context.Context, HistoryRequest) ([]Message, error) {
	return nil, ErrUnsupported
}
func (BaseAdapter) SearchMessages(context.Context, HistoryRequest) ([]Message, error) {
	return nil, ErrUnsupported
}
func (BaseAdapter) GetMessage(context.Context, string, string) (Message, error) {
	return Message{}, ErrUnsupported
}
func (BaseAdapter) SendMessage(context.Context, SendRequest) (Message, error) {
	return Message{}, ErrUnsupported
}
func (BaseAdapter) EditMessage(context.Context, string, string, string) (Message, error) {
	return Message{}, ErrUnsupported
}
func (BaseAdapter) DeleteMessage(context.Context, string, string) error {
	return ErrUnsupported
}
func (BaseAdapter) ForwardMessage(context.Context, string, string, string) (Message, error) {
	return Message{}, ErrUnsupported
}
func (BaseAdapter) AddReaction(context.Context, string, string, string) error {
	return ErrUnsupported
}
func (BaseAdapter) RemoveReaction(context.Context, string, string) error {
	return ErrUnsupported
}
func (BaseAdapter) MarkAsRead(context.Context, string) error { return ErrUnsupported }
func (BaseAdapter) GetChatMembers(context.Context, string, int) ([]Member, error) {
	return nil, ErrUnsupported
}
func (BaseAdapter) GetContacts(context.Context, int) ([]Contact, error) {
	return nil, ErrUnsupported
}
func (BaseAdapter) DownloadAttachment(context.Context, string, string, string, int64) ([]byte, Attachment, error) {
	return nil, Attachment{}, ErrUnsupported
}
func (BaseAdapter) Logout(context.Context) error      { return ErrUnsupported }
func (BaseAdapter) HealthCheck(context.Context) error { return nil }

// Factory constructs an adapter for one account.
type Factory func(accountID string, config map[string]string) (Adapter, error)

type Registry struct {
	factories map[string]Factory
}

func NewRegistry() *Registry {
	return &Registry{factories: map[string]Factory{}}
}

func (r *Registry) Register(messenger string, f Factory) {
	r.factories[messenger] = f
}

func (r *Registry) Create(messenger, accountID string, cfg map[string]string) (Adapter, error) {
	f, ok := r.factories[messenger]
	if !ok {
		return nil, fmt.Errorf("unknown messenger %q", messenger)
	}
	return f(accountID, cfg)
}

func (r *Registry) Has(messenger string) bool {
	_, ok := r.factories[messenger]
	return ok
}

func (r *Registry) Messengers() []string {
	out := make([]string, 0, len(r.factories))
	for k := range r.factories {
		out = append(out, k)
	}
	return out
}
