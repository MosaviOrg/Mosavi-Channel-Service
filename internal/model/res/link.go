package res

// Response DTO of the cross-service interface (previewByLinkCode).
//
// Field naming / types strictly aligned with the API schema PreviewLinkResponseData.

// PreviewLinkResponseData is the API-004 previewByLinkCode response.
//
// type distinguishes the entity ownership (channel / group); the frontend uses this field to decide the metadata parsing
// schema. This service (the channel service) always returns type="channel" + metadata=ChannelMetadata.
//
// Note: this service implements only the channel side; the group side is implemented in the group-service repo,
// and the gateway splits by the linkCode prefix (ch_ / gr_).
type PreviewLinkResponseData struct {
	// Type is the entity ownership type. enum: channel / group. This service always returns "channel".
	Type string `json:"type"`
	// Metadata is the entity metadata (the channel service returns ChannelMetadata; the group service returns GroupMetadata,
	// and across schemas channel-service does not introduce the group type).
	Metadata ChannelMetadata `json:"metadata"`
}
