package gorm

// ChannelNotificationReadStatus is the notification read watermark (docs/design/table-definitions.md channel_notification_read_status).
//
// One row per user (uk_notification_read_pubkey); last_read_at is a BIGINT 13-digit millisecond
// Unix timestamp, NOT NULL DEFAULT 0.
//
// This service advances this watermark via [API-021 channelNoticeList] (upsert in the same transaction: last_read_at
// = the call instant in milliseconds, last_read_notice_id = the latest notification notice_id, NULL is written when there are no notifications);
// API-022 deleteChannelNotices neither reads nor writes this table (delete != read, the unread count decreases naturally via
// deleted_at filtering).
type ChannelNotificationReadStatus struct {
	ID               int64   `gorm:"column:id;primaryKey"`
	Pubkey           string  `gorm:"column:pubkey;uniqueIndex:uk_notification_read_pubkey"`
	LastReadNoticeID *string `gorm:"column:last_read_notice_id"`
	LastReadAt       int64   `gorm:"column:last_read_at;default:0"`
}

func (ChannelNotificationReadStatus) TableName() string {
	return "channel_notification_read_status"
}
