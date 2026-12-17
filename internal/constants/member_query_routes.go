package constants

// Member query (member list / contacts / alias) route and audit api_path constants.
//
// Route relative paths are mounted under the api-v1 group (/v1), the same group as RouteChannels.
// gin path parameters use the :channelId placeholder; the audit api_path uses the API spec curly-brace template
// (with the {channelId} placeholder, the actual id is not substituted, consistent with docs/design/table-definitions.md).

const (
	// RouteChannelMembers channelMemberList: GET /v1/channels/:channelId/members
	RouteChannelMembers = "/channels/:channelId/members"
	// RouteChannelMembersSearch searchChannelMembers: GET /v1/channels/:channelId/members/search
	RouteChannelMembersSearch = "/channels/:channelId/members/search"
	// RouteChannelContacts myContactList: POST /v1/channels/:channelId/contacts
	RouteChannelContacts = "/channels/:channelId/contacts"
	// RouteChannelMemberAlias updateMyAlias: PUT /v1/channels/:channelId/member/alias
	RouteChannelMemberAlias = "/channels/:channelId/member/alias"
	// RouteChannelMemberHidden disableMyHiddenInChannel: PUT /v1/channels/:channelId/member/hidden
	RouteChannelMemberHidden = "/channels/:channelId/member/hidden"
	// RouteChannelBlacklist listChannelBlacklist: GET /v1/channels/:channelId/blacklist
	RouteChannelBlacklist = "/channels/:channelId/blacklist"
	// RouteChannelBlacklistSearch searchChannelBlacklist: GET /v1/channels/:channelId/blacklist/search
	RouteChannelBlacklistSearch = "/channels/:channelId/blacklist/search"
)

// ========== Domain F audit api_path (consistent with the API spec path template, with curly-brace placeholders) ==========
const (
	// AuditPathUpdateMyAlias is the updateMyAlias write-operation audit api_path (only API-033 writes channel_audit_logs).
	AuditPathUpdateMyAlias = "PUT /v1/channels/{channelId}/member/alias"
	// AuditPathDisableMyHidden is the disableMyHiddenInChannel write-operation audit api_path (API-035 writes channel_audit_logs).
	AuditPathDisableMyHidden = "PUT /v1/channels/{channelId}/member/hidden"
)
