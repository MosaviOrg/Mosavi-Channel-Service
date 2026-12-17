package gorm

import "gorm.io/datatypes"

// ChannelNotification is a channel notification (docs/design/table-definitions.md channel_notifications).
//
// Capped at 100 per pubkey (physically deleting the oldest when exceeded is the responsibility of the notification writer).
// created_at / deleted_at / expired_at are all BIGINT 13-digit millisecond Unix timestamps
// (not TIMESTAMPTZ, unlike tables such as channels / channel_members).
//
// deleted_at is the soft-delete timestamp: non-null means soft-deleted (API-022 deleteChannelNotices sets now_ms).
// The field type is *int64 rather than gorm.DeletedAt, so GORM does not enable automatic soft-delete interception,
// and soft-delete / ownership / idempotency filtering is controlled entirely by explicit WHERE clauses in the repo layer.
//
// content / status_info are JSONB (content + status_info split protocol, API-021
// read side): content is an immutable snapshot at creation, and status_info is UPDATEd by the writer/advancer side when the status advances
// ({status, resolvedAt}); the API-021 read side merges status_info
// over content.status before output.
type ChannelNotification struct {
	ID         int64          `gorm:"column:id;primaryKey"`
	NoticeID   string         `gorm:"column:notice_id;uniqueIndex:uk_notifications_notice_id"`
	ChannelID  string         `gorm:"column:channel_id"`
	Pubkey     string         `gorm:"column:pubkey"`
	NoticeType string         `gorm:"column:notice_type"`
	Content    datatypes.JSON `gorm:"column:content"`
	StatusInfo datatypes.JSON `gorm:"column:status_info"`
	CreatedAt  int64          `gorm:"column:created_at"`
	DeletedAt  *int64         `gorm:"column:deleted_at"`
	ExpiredAt  *int64         `gorm:"column:expired_at"`
}

func (ChannelNotification) TableName() string { return "channel_notifications" }

// Notification type literals (noticeType enum; phase one narrows to owner_transfer,
// announcement / report will be added after the upstream enum is extended).
const (
	NoticeTypeOwnerTransfer = "owner_transfer"
)
