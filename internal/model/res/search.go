package res

// SearchChannelResult is a channel entry hit by the aggregated search (SearchChannelResult; API-025/038).
// matchedHighlights reuses the search-family common SearchHighlight (see member_query.go).
type SearchChannelResult struct {
	ChannelId         string            `json:"channelId"`
	Name              string            `json:"name"`
	Avatar            string            `json:"avatar"`
	MemberCount       int               `json:"memberCount"`
	MatchedHighlights []SearchHighlight `json:"matchedHighlights"`
}

// SearchChannelsData is the API-025 searchChannels response data (03: the array field name is unjoinedChannelList).
// SearchResponseData contains only unjoinedChannelList: 025 always serves the first screen, continuation is handled by API-038,
// and the top level carries no page/pageSize/hasMore pagination meta fields (per the API contract).
type SearchChannelsData struct {
	UnjoinedChannelList []SearchChannelResult `json:"unjoinedChannelList"`
}

// SearchUnjoinedChannelsData is the API-038 searchUnjoinedChannels response data.
// In the API schema the array field name of this operation is `list` (different from unjoinedChannelList of API-025), so it is defined separately.
type SearchUnjoinedChannelsData struct {
	Page     int                   `json:"page"`
	PageSize int                   `json:"pageSize"`
	HasMore  bool                  `json:"hasMore"`
	List     []SearchChannelResult `json:"list"`
}
