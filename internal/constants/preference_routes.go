package constants

// ========== Domain B HTTP Routes (mounted under the internal group /internal/v1, relative paths) ==========
//
// myChannelList (API-032). The path has no placeholders.
const (
	// RouteInternalMyChannels API-032 migration: Mosavi-Api-Service front /v1/me/channels
	// calls this service to fetch channel data. GET /internal/v1/me/channels?pubkey=...&since=... (private network only, unencrypted).
	RouteInternalMyChannels = "/me/channels"
)
