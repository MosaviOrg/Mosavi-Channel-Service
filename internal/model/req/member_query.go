package req

// Request DTOs for member queries (channelMemberList / myContactList / updateMyAlias).
//
// Field naming / binding strictly aligned with the API-024|029|033 API spec.

// ChannelMemberListQuery is the API-024 channelMemberList query parameter (GET query).
//
// Pagination is tentatively cursor-based (cursor is an opaque base64,
// sort key channel_seq); if upstream rules page-based instead, revise vertically.
type ChannelMemberListQuery struct {
	// Role is the role filter; mutually exclusive with Keyword.
	Role string `form:"role" binding:"omitempty,oneof=owner admin member all"`
	// Mode is the isHidden dimension filter; omitted = default by caller identity.
	Mode string `form:"mode" binding:"omitempty,oneof=hidden_only non_hidden"`
	// Keyword is the keyword search (fuzzy match by nickname); highest priority, Role/Mode are ignored when passed.
	Keyword string `form:"keyword" binding:"omitempty"`
	// Cursor is an opaque base64 cursor; omit on the first request (tentatively cursor-based).
	Cursor string `form:"cursor" binding:"omitempty"`
	// Limit is the maximum number of items per response, default 20, range [1,1000].
	Limit int `form:"limit" binding:"omitempty,min=1,max=1000"`
	// Lang is the caller UI locale (such as ja/zh/en; used by the AlphabeticIndex pinning layer; omitted/unrecognized -> no pinning).
	Lang string `form:"lang" binding:"omitempty"`
}

// ChannelMemberListPath is the API-024 path parameter (channelId, 64-char HEX).
type ChannelMemberListPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// BlacklistListQuery is the API-018 listChannelBlacklist query parameter (GET query).
//
// Pagination is cursor-based (cursor is an opaque base64,
// anchor key is the pubkey string); when limit is omitted the service falls back to the default 20.
type BlacklistListQuery struct {
	// Cursor is an opaque base64 cursor; omit on the first request (anchored on pubkey).
	Cursor string `form:"cursor" binding:"omitempty"`
	// Limit is the maximum number of items per response, default 20, range [1,1000];
	// limit=0 goes to the service default 20 because of omitempty.
	Limit int `form:"limit" binding:"omitempty,min=1,max=1000"`
	// Lang is the caller UI locale (such as ja/zh/en; used by the AlphabeticIndex pinning layer; omitted/unrecognized -> no pinning).
	Lang string `form:"lang" binding:"omitempty"`
}

// BlacklistListPath is the API-018 path parameter (channelId, 64-char HEX).
type BlacklistListPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// MyContactListPath is the API-029 path parameter (channelId, 64-char HEX).
type MyContactListPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// MyContactListParams is the API-029 myContactList request body (POST body - ListMyContactsRequest).
//
// pubkeys uses *[]string to distinguish "omitted (nil -> 7400, because required)" from "passed an empty array (valid)"
// (consistent with the API-002 announcement pointer convention). Elements are 64-char HEX, count [0,6000];
// binding does not carry min=0 (Go validator's required on a slice only checks non-nil, which conflicts with min=0).
type MyContactListParams struct {
	Pubkeys *[]string `json:"pubkeys" binding:"required,max=6000,dive,len=64,hexadecimal"`
}

// SearchChannelMembersPath is the API-036 path parameter (channelId, 64-char HEX).
type SearchChannelMembersPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// SearchChannelMembersQuery is the API-036 searchChannelMembers query parameter (GET query - page-based).
//
// Field naming / binding aligned with the API-036-searchChannelMembers API spec:
// keyword required (non-empty after trim is judged by the service, all whitespace -> 7400), rune <= 80 (compatible with full npub input);
// page defaults to 1; pageSize defaults to 20, max 100 (defaults backed by the service);
// mode is the isHidden dimension filter switch; omitted = default by caller identity.
type SearchChannelMembersQuery struct {
	// Keyword is the keyword (pubkey exact / alias / name substring); empty after trim -> the service returns 7400.
	Keyword string `form:"keyword" binding:"required,min=1,max=80"`
	// Page is the page number (starts from 1, default 1).
	Page int `form:"page" binding:"omitempty,min=1"`
	// PageSize is the items per page, default 20, range [1,100].
	PageSize int `form:"pageSize" binding:"omitempty,min=1,max=100"`
	// Mode is the isHidden dimension filter; omitted = default by caller identity; hidden_only is for owner/admin only (stealth tab),
	// non_hidden is non-stealth only (required for @ mention list search, hits no stealth members). Combined with keyword.
	Mode string `form:"mode" binding:"omitempty,oneof=hidden_only non_hidden"`
}

// SearchChannelBlacklistPath is the API-037 path parameter (channelId, 64-char HEX).
type SearchChannelBlacklistPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// SearchChannelBlacklistQuery is the API-037 searchChannelBlacklist query parameter (GET query - page-based).
//
// Field naming / binding aligned with the API-037-searchChannelBlacklist API spec,
// same convention as API-036: keyword required (non-empty after trim is judged by the service), rune <= 80; page defaults to 1;
// pageSize defaults to 20, max 100.
type SearchChannelBlacklistQuery struct {
	// Keyword is the keyword (pubkey exact / name substring; alias is not searched); empty after trim -> the service returns 7400.
	Keyword string `form:"keyword" binding:"required,min=1,max=80"`
	// Page is the page number (starts from 1, default 1).
	Page int `form:"page" binding:"omitempty,min=1"`
	// PageSize is the items per page, default 20, range [1,100].
	PageSize int `form:"pageSize" binding:"omitempty,min=1,max=100"`
}

// UpdateMyAliasPath is the API-033 path parameter (channelId, 64-char HEX).
type UpdateMyAliasPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// DisableMyHiddenPath is the API-035 disableMyHiddenInChannel path parameter.
type DisableMyHiddenPath struct {
	ChannelID string `uri:"channelId" binding:"required,len=64,hexadecimal"`
}

// UpdateMyAliasParams is the API-033 updateMyAlias request body (PUT body - UpdateMyAliasRequest).
//
// Alias uses *string to distinguish "omitted (nil -> 7400, because required)" from "passed an empty string (clear)"
// (consistent with the API-002 announcement pointer convention). The binding tag
// cannot express "empty string allowed but <= 50", so the length check is done in the service layer by rune count.
type UpdateMyAliasParams struct {
	Alias *string `json:"alias"`
}

// DisableMyHiddenParams is the API-035 disableMyHiddenInChannel request body (PUT body - DisableMyHiddenRequest).
//
// IsHidden uses *bool to distinguish "omitted (nil -> 7400, because required)" from "value passed"; the API enum is fixed to
// false, so the service layer validates nil -> 7400, and non-false (i.e. true) -> 7400.
type DisableMyHiddenParams struct {
	IsHidden *bool `json:"isHidden"`
}
