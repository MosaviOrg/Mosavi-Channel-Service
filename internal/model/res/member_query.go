package res

// Response DTOs for domain F. The response envelope reuses res.Result (see common.go); only the data body is defined here.

// ChannelMemberListData is the API-024 channelMemberList response data.
//
// Corresponds to the API schema ListChannelMembersResponseData:
// memberList / limit / hasMore / nextCursor (tentatively cursor-based).
// For an empty result MemberList returns an empty array (not null), HasMore=false, NextCursor=nil.
type ChannelMemberListData struct {
	MemberList []ChannelMember `json:"memberList"`
	Limit      int             `json:"limit"`
	HasMore    bool            `json:"hasMore"`
	NextCursor *string         `json:"nextCursor"` // null means the end has been reached
}

// ChannelBlacklistEntry is a single blacklisted member of API-018 listChannelBlacklist.
//
// Corresponds to the API schema ChannelBlacklistEntry, required:[pubkey,name,avatar].
// name/avatar come from Nostr kind:0 metadata (name / picture); when the relay fails or they are missing they
// degrade to the empty string "". operator_pubkey / created_at are not exposed.
type ChannelBlacklistEntry struct {
	Pubkey string `json:"pubkey"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

// ChannelBlacklistListData is the API-018 listChannelBlacklist response data.
//
// Corresponds to the API schema ListChannelBlacklistResponseData:
// list / limit / hasMore / nextCursor (cursor-based, anchored on pubkey).
// For an empty result List returns an empty array (not null), HasMore=false, NextCursor=nil.
type ChannelBlacklistListData struct {
	List       []ChannelBlacklistEntry `json:"list"`
	Limit      int                     `json:"limit"`
	HasMore    bool                    `json:"hasMore"`
	NextCursor *string                 `json:"nextCursor"` // null means the end has been reached
}

// SearchHighlightRange is the hit character range of API-036/037 (rune offsets; start inclusive, end exclusive).
//
// Corresponds to the API schema SearchHighlightRange.
type SearchHighlightRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// SearchHighlight is the single-field red-text hit of API-036/037 (field + ranges).
//
// Corresponds to the API schema SearchHighlight. field is one of {alias, name} (blacklist search only name).
type SearchHighlight struct {
	Field  string                 `json:"field"`
	Ranges []SearchHighlightRange `json:"ranges"`
}

// ChannelMemberSearchItem is a single search result of API-036 searchChannelMembers.
//
// Corresponds to the API schema ChannelMemberSearchItem, required:[pubkey,role,isHidden,alias,name,avatar,matchedHighlights].
// name/avatar are taken from mosavi_user.user_profile (the Mosavi-Api-Service user profile table, degrading to the empty string when missing).
// matchedHighlights: the alias/name substring hit ranges; an empty array on an exact pubkey hit.
type ChannelMemberSearchItem struct {
	Pubkey            string            `json:"pubkey"`
	Role              string            `json:"role"`
	IsHidden          bool              `json:"isHidden"`
	Alias             string            `json:"alias"`
	Name              string            `json:"name"`
	Avatar            string            `json:"avatar"`
	MatchedHighlights []SearchHighlight `json:"matchedHighlights"`
}

// SearchChannelMembersData is the API-036 searchChannelMembers response data (page-based).
//
// Corresponds to the API schema SearchChannelMembersResponseData: page / pageSize / hasMore / list.
// For an empty result List returns an empty array (not null), HasMore=false.
type SearchChannelMembersData struct {
	Page     int                       `json:"page"`
	PageSize int                       `json:"pageSize"`
	HasMore  bool                      `json:"hasMore"`
	List     []ChannelMemberSearchItem `json:"list"`
}

// ChannelBlacklistSearchItem is a single search result of API-037 searchChannelBlacklist.
//
// Corresponds to the API schema ChannelBlacklistSearchItem, required:[pubkey,name,avatar,blockedAt,matchedHighlights].
// name/avatar are taken from mosavi_user.user_profile (degrading to the empty string when missing); blockedAt=channel_blacklist.created_at (13-digit milliseconds).
// matchedHighlights: only name hits (field fixed to name); an empty array on an exact pubkey hit. operator_pubkey is not exposed.
type ChannelBlacklistSearchItem struct {
	Pubkey            string            `json:"pubkey"`
	Name              string            `json:"name"`
	Avatar            string            `json:"avatar"`
	BlockedAt         int64             `json:"blockedAt"`
	MatchedHighlights []SearchHighlight `json:"matchedHighlights"`
}

// SearchChannelBlacklistData is the API-037 searchChannelBlacklist response data (page-based).
//
// Corresponds to the API schema SearchChannelBlacklistResponseData: page / pageSize / hasMore / list.
// For an empty result List returns an empty array (not null), HasMore=false.
type SearchChannelBlacklistData struct {
	Page     int                          `json:"page"`
	PageSize int                          `json:"pageSize"`
	HasMore  bool                         `json:"hasMore"`
	List     []ChannelBlacklistSearchItem `json:"list"`
}

// ContactEntry is the channel-level traits of a single contact in API-029 myContactList.
//
// Corresponds to the API schema ContactEntry. Only entries where at least one of the input pubkeys has a non-default state are returned.
// Defaults: RequireApproval=false / IsBlocked=false / AlreadyMember=false.
type ContactEntry struct {
	Pubkey          string `json:"pubkey"`
	RequireApproval bool   `json:"requireApproval"`
	IsBlocked       bool   `json:"isBlocked"`
	AlreadyMember   bool   `json:"alreadyMember"`
}

// MyContactListData is the API-029 myContactList response data.
//
// Contains only non-default entries; when all are default, List is an empty array (not null).
type MyContactListData struct {
	List []ContactEntry `json:"list"`
}

// InternalChannelMembersData is the response data of the internal service-to-service interface "list of active channel members".
//
// Used by the push server to backfill offline channel members; the field name channelMembers is aligned with the groupMembers of Mosavi-Group-Service
// /internal/v1/groups. An empty array (not null) when there are no members.
type InternalChannelMembersData struct {
	ChannelMembers []string `json:"channelMembers"`
}
