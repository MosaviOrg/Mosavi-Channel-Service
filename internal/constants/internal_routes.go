package constants

// Internal API (/internal/v1) route constants.
//
// Mounted under the internal-api-v1 group (/internal/v1), private network only, unencrypted, for service-to-service calls only.
// gin path parameters use the :channelId placeholder.
const (
	// RouteInternalSendPermission channel message send check:
	// GET /internal/v1/channels/:channelId/send-permission?pubkey=<pubkey>
	// called by the ws-gateway L1 channel send check.
	RouteInternalSendPermission = "/channels/:channelId/send-permission"

	// RouteInternalChannelSubscriptionWatch channel subscription NDJSON stream:
	// POST /internal/v1/channel-subscriptions/watch; the full path is defined by go-common channelwatch.Path.
	RouteInternalChannelSubscriptionWatch = "/channel-subscriptions/watch"
)
