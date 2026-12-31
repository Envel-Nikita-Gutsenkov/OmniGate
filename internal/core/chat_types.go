package core

import (
	"errors"
	"private-gateway/internal/adapters"
	"time"
)

var (
	ErrInvalidInput     = errors.New("invalid input")
	ErrRefreshThrottled = errors.New("manual refresh throttled")
	ErrCacheOnly        = errors.New("operation not permitted in cache-only mode")
)

type ChatPage struct {
	Chats     []adapters.Chat `json:"chats"`
	Freshness string          `json:"freshness"`
	Source    string          `json:"source"`
	CachedAt  int64           `json:"cached_at,omitempty"`
	Limit     int             `json:"limit"`
	Offset    int             `json:"offset"`
	Total     int             `json:"total,omitempty"`
	HasMore   bool            `json:"has_more"`
}

// ChatFilter narrows a cached chat listing before pagination. All filters are
// applied after policy checks so denied chats never leak through counts.
type ChatFilter struct {
	Kind            string // normalized or raw chat kind: private, group, channel, saved, secret
	Query           string // case-insensitive title/username match
	UnreadOnly      bool
	PinnedOnly      bool
	ExcludeArchived bool
}

type MessagePage struct {
	Messages     []adapters.Message `json:"messages"`
	Freshness    string             `json:"freshness"`
	Source       string             `json:"source"`
	CachedAt     int64              `json:"cached_at,omitempty"`
	Limit        int                `json:"limit"`
	HasMore      bool               `json:"has_more"`
	Incomplete   bool               `json:"incomplete,omitempty"`
	ChatsScanned int                `json:"chats_scanned,omitempty"`
	Truncated    bool               `json:"truncated,omitempty"`
	RangeFrom    string             `json:"range_from,omitempty"`
	RangeTo      string             `json:"range_to,omitempty"`
}

// MessageQuery filters message retrieval. All filters are applied to cached
// rows; refresh requests upstream only when policy and mode permit it.
type MessageQuery struct {
	ChatID   string    `json:"chat_id"`
	Limit    int       `json:"limit"`
	BeforeID string    `json:"before_id,omitempty"`
	DateFrom time.Time `json:"date_from,omitempty"`
	DateTo   time.Time `json:"date_to,omitempty"`
	Query    string    `json:"query,omitempty"`
	Pinned   bool      `json:"pinned,omitempty"`
	Refresh  bool      `json:"refresh,omitempty"`
}
