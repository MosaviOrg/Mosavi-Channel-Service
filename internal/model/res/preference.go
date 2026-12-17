package res

// MyChannelList is the my channel list response data (API-032).
//
// Corresponds to the API schema ListMyChannelsResponseData (PageMeta + metadataList + memberList).
// The server merges metadata entries and member entries into the same updatedAt>since delta result set, paginates page-based
// in ascending updatedAt order, and then splits by type into metadataList / memberList.
// The maxUpdatedAt delta cursor is part of the API contract (an earlier design "do not return syncedAt,
// the client takes the max over entries" is abolished: the first sync excludes left/disbanded entries, so the max over entries would necessarily be too small).
//
// read-side refactor: metadataList elements become a plain ChannelMetadata (state wrapper removed, disbanded
// is expressed by metadata.disbanded); memberList elements become ChannelMemberWithState (including member-level
// state), and self is always in memberList.
type MyChannelList struct {
	Page     int  `json:"page"`
	PageSize int  `json:"pageSize"`
	HasMore  bool `json:"hasMore"`
	// MaxUpdatedAt is the maximum updatedAt of this user's full view (13-digit milliseconds): spanning
	// channels rows and channel_members rows, including records of channels the user is no longer in (left/disbanded),
	// and participating in the comparison even if the entries were not delivered this time; 0 when there are no records. The client uses the value returned on page 1
	// as the since of the next sync.
	MaxUpdatedAt int64                    `json:"maxUpdatedAt"`
	MetadataList []ChannelMetadata        `json:"metadataList"`
	MemberList   []ChannelMemberWithState `json:"memberList"`
}
