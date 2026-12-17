package constants

// ========== Domain M member management HTTP Routes (mounted under the api-v1 group /v1, relative paths) ==========
//
// Paths contain the :channelId gin placeholder (gin-style `:param`), corresponding one-to-one with the API spec path template
// `{channelId}` (the audit api_path uses the curly-brace template, see AuditPath* below).
const (
	// API-011 joinChannel    POST /v1/channels/:channelId/join
	RouteJoinChannel = "/channels/:channelId/join"
	// API-012 inviteMembers  POST /v1/channels/:channelId/members/invite
	RouteInviteMembers = "/channels/:channelId/members/invite"
	// API-013 quitChannel    DELETE /v1/channels/:channelId/member/quit
	// The path uses singular `member` (as opposed to the plural `members` of 014); method DELETE (no body).
	RouteQuitChannel = "/channels/:channelId/member/quit"
	// API-014 removeMembers  POST /v1/channels/:channelId/members/remove
	RouteRemoveMembers = "/channels/:channelId/members/remove"
	// API-015 addAdmins      POST /v1/channels/:channelId/admins
	RouteAddAdmins = "/channels/:channelId/admins"
	// API-016 removeAdmins   POST /v1/channels/:channelId/admins/remove
	RouteRemoveAdmins = "/channels/:channelId/admins/remove"
	// API-017 addBlacklist   POST /v1/channels/:channelId/blacklist
	RouteAddBlacklist = "/channels/:channelId/blacklist"
	// API-019 removeBlacklist POST /v1/channels/:channelId/blacklist/remove
	RouteRemoveBlacklist = "/channels/:channelId/blacklist/remove"

	// PathParamChannelID is the gin path parameter name (read the value with ctx.Param).
	PathParamChannelID = "channelId"
)

// ========== Domain M audit api_path (consistent with the API spec path template, with curly-brace placeholders, the actual id is not substituted) ==========
const (
	AuditPathJoinChannel     = "POST /v1/channels/{channelId}/join"
	AuditPathInviteMembers   = "POST /v1/channels/{channelId}/members/invite"
	AuditPathQuitChannel     = "DELETE /v1/channels/{channelId}/member/quit"
	AuditPathRemoveMembers   = "POST /v1/channels/{channelId}/members/remove"
	AuditPathAddAdmins       = "POST /v1/channels/{channelId}/admins"
	AuditPathRemoveAdmins    = "POST /v1/channels/{channelId}/admins/remove"
	AuditPathAddBlacklist    = "POST /v1/channels/{channelId}/blacklist"
	AuditPathRemoveBlacklist = "POST /v1/channels/{channelId}/blacklist/remove"
)
