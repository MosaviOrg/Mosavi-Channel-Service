package constants

// ========== Domain N notification HTTP Routes (mounted under the api-v1 group /v1, relative paths) ==========
//
// API-022 deleteChannelNotices: POST /v1/channels/removeNotices.
// This API has no path parameters (ownership is addressed by the Pubkey header, without channelId, unlike domain M).
const (
	// RouteRemoveNotices POST (API-022) deletes notices (single / clear all).
	RouteRemoveNotices = "/channels/removeNotices"
)

// ========== Domain N audit api_path (consistent with the API spec path template) ==========
//
// API-022 is a cross-channel global operation; channel_audit_logs.channel_id is written as NULL
// (noticeIds may span multiple channels, a single channel_id cannot express this; same convention as API-030/033).
// This API has no path parameters, so the api_path has no curly-brace placeholders.
const (
	AuditPathRemoveNotices = "POST /v1/channels/removeNotices"
)
