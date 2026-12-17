package constants

// ========== Domain B / top-level HTTP Routes (mounted under the internal group /internal/v1, relative paths) ==========
//
// API-004 previewByLinkCode is carried across services (shared by channels / groups); the gateway splits by linkCode prefix
// ch_ / gr_ to the channel / group service (see the cross-service architecture
// section of API-004).
const (
	// RouteInternalLinkPreview API-004 migration: Mosavi-Api-Service front /v1/links/preview
	// calls this service to fetch channel data. GET /internal/v1/links/preview?linkCode=ch_xxx (private network only, unencrypted).
	RouteInternalLinkPreview = "/links/preview"
)
