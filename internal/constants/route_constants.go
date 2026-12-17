package constants

// ========== HTTP Routes ==========
const (
	// Health Check
	HealthCheckPath = "/health"
	HealthCheckOK   = "ok"

	// Channel (createChannel): mounted under the api-v1 group (/v1), relative path /channels
	RouteChannels = "/channels"
	// Channel (updateChannel): PUT /v1/channels/:channelId (:channelId corresponds to the API spec {channelId})
	RouteChannelByID = "/channels/:channelId"
	// Channel (applyChannelChangeOwner): POST /v1/channels/:channelId/owner/change
	// Corresponds to operationId applyChannelChangeOwner; the owner initiates a transfer request.
	RouteApplyChangeOwner = "/channels/:channelId/owner/change"
	// Channel (actionChannelChangeOwner, three-in-one): POST /v1/channels/:channelId/owner/change/:applyId
	// Corresponds to operationId actionChannelChangeOwner; routes accept / reject / cancel by body.action.
	RouteActionChangeOwner = "/channels/:channelId/owner/change/:applyId"
	// Fallback route when applyId is empty (the gin :applyId placeholder requires >=1 char; an empty path returns 404 by default);
	// the handler checks applyId == "" itself and returns 7400, so the client gets a uniform error code format.
	RouteActionChangeOwnerEmptyApplyID = "/channels/:channelId/owner/change/"

	// PathParamApplyID gin path parameter name (one-to-one with the API ApplyId parameter; read the value with ctx.Param).
	PathParamApplyID = "applyId"

	// Notifications (channelNoticeList): GET /v1/channels/notices (no path / query parameters).
	// Notifications are held per caller pubkey (user inbox), not per channel, so the path has no :channelId
	// (consistent with the listChannelNotices operationId path template).
	RouteChannelNotices = "/channels/notices"
)

// ========== Audit api_path (consistent with the API spec path template, with curly-brace placeholders, the actual id is not substituted) ==========
const (
	AuditPathCreateChannel     = "POST /v1/channels"
	AuditPathUpdateChannel     = "PUT /v1/channels/{channelId}"
	AuditPathApplyChangeOwner  = "POST /v1/channels/{channelId}/owner/change"
	AuditPathActionChangeOwner = "POST /v1/channels/{channelId}/owner/change/{applyId}"
	// Disband channel (disbandChannel): DELETE /v1/channels/:channelId (reuses RouteChannelByID).
	AuditPathDisbandChannel = "DELETE /v1/channels/{channelId}"
)

// ========== Cron trigger routes (mounted under the internal-api-v1 group /internal/v1) ==========
// Called by an external scheduler on a schedule; for the corresponding route registration see internal/cron/routes.go.
const (
	RouteCronRoot = "/channels/cron"
	RouteCronPing = "/ping"
)

// ========== Internal service-to-service routes (mounted under the internal-api-v1 group /internal/v1, private network only, unencrypted) ==========
const (
	// RouteInternalChannelMembers lets the push server backfill active channel members:
	// GET /internal/v1/channels/:channelId/members → {code:0,data:{channelMembers:[...]}}
	// aligned with Group-Service /internal/v1/groups/:groupId/members.
	RouteInternalChannelMembers = "/channels/:channelId/members"

	// RouteInternalSystemConfig CMS channel configuration management (S2S-006/007):
	// GET reads all system_config fields; PUT updates the whole row (all fields optional).
	RouteInternalSystemConfig = "/system-config"

	// RouteInternalTriggerJob CMS manually triggers a background job (S2S-008):
	// POST /internal/v1/tasks/:jobName, dispatched by an allow-list (currently only sweep-transfer-expiry).
	RouteInternalTriggerJob = "/tasks/:jobName"
)
