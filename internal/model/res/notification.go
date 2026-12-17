package res

// ListChannelNoticesResponseData is the API-021 channelNoticeList response data.
//
// Corresponds to the API schema ListChannelNoticesResponseData: only unreadCount + notices,
// with no pagination fields (no pagination; the writer-side cap of 100 per pubkey is the safeguard).
// unreadCount is fixed at 0 after the watermark advances; notices serializes as [] when empty.
type ListChannelNoticesResponseData struct {
	UnreadCount int             `json:"unreadCount"`
	Notices     []ChannelNotice `json:"notices"`
}

// ChannelNotice is a single notification (API schema ChannelNotice).
//
// content is polymorphic: in phase one the noticeType enum has only owner_transfer, corresponding to
// ChannelOwnerTransferNoticeContent; when announcement / report are added later, different content
// is derived by noticeType.
type ChannelNotice struct {
	NoticeId   string `json:"noticeId"`
	NoticeType string `json:"noticeType"` // fixed to owner_transfer in phase one
	Content    any    `json:"content"`
}

// ChannelOwnerTransferNoticeContent is the owner_transfer notification content
// (API schema ChannelOwnerTransferNoticeContent).
//
// The service layer obtains it by deserializing the channel_notifications.content snapshot, and overrides the status field with
// status_info.status (content + status_info split protocol,
// see ChannelNotification). createdAt / expiredAt are 13-digit millisecond timestamps.
type ChannelOwnerTransferNoticeContent struct {
	ChannelId       string `json:"channelId"`
	ApplyId         string `json:"applyId"`
	FromOwnerPubkey string `json:"fromOwnerPubkey"`
	// FromName / ToName are display names: filled in on the API-021 read side, not persisted in the content snapshot
	// (the write side uses a separate 7-field persisted structure). Fallback chain: alias if present -> user_profile.name -> empty string;
	// the contract requires 9 fields, outputting an empty string even when missing, so omitempty is not attached.
	FromName      string `json:"fromName"`
	ToOwnerPubkey string `json:"toOwnerPubkey"`
	ToName        string `json:"toName"`
	Status        string `json:"status"`    // pending / accepted / rejected / canceled / expired
	CreatedAt     int64  `json:"createdAt"` // 13-digit millisecond timestamp
	ExpiredAt     int64  `json:"expiredAt"` // 13-digit millisecond timestamp
}

// DeleteChannelNoticesData is the delete channel notifications response data (API-022 - DeleteChannelNoticesResponseData).
//
// Contains only deletedCount (the number actually soft-deleted = UPDATE rowsAffected, minimum 0).
//   - Mode A (delete specified): deletedCount <= len(noticeIds); misses (others' / already deleted / non-existent) are not counted.
//   - Mode B (clear all): deletedCount = the total number of the caller's currently undeleted notifications (may be 0).
//   - deletedCount=0 is not treated as an error (deletion is idempotent, the frontend prompts by the count).
type DeleteChannelNoticesData struct {
	DeletedCount int64 `json:"deletedCount"`
}
