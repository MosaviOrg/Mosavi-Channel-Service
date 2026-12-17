package req

// SearchChannelsRequest is the API-025 searchChannels query parameter (GET /v1/search).
//
// keyword required; the service layer trims first and then validates 1-50 by rune (empty / all whitespace / too long -> 7400).
// page is fixed at 1, pageSize 1-100 (default 20 when omitted; out of range -> 7400, later pages go through API-038).
// When continuing to load, the caller must keep pageSize consistent with the first screen, otherwise OFFSET is misaligned (lifted the fixed 20).
type SearchChannelsRequest struct {
	Keyword string `form:"keyword" binding:"required"`
	Page    int    `form:"page" binding:"omitempty,oneof=1"`
	// PageSize uses *int to distinguish "omitted (nil -> default 20)" from "explicitly passed 0 (< 1 -> 7400)":
	// a plain int 0 would be treated by omitempty as omitted and slip past the min=1 validation (the same trap as Page in API-038).
	PageSize *int `form:"pageSize" binding:"omitempty,min=1,max=100"`
}

// SearchUnjoinedChannelsRequest is the API-038 searchUnjoinedChannels query (GET /v1/search/channels).
//
// "Load more" of "unjoined channels" on the API-025 first screen: keyword same as 025 (1-50 runes after trim); scope enum only
// unjoined (defaults to unjoined, reserved for extension); page >= 1 (actual continuation starts from page=2, the first screen page=1 goes through 025);
// pageSize 1-100 (default 20 when omitted; must match the first screen, otherwise OFFSET is misaligned, lifted the fixed 20).
type SearchUnjoinedChannelsRequest struct {
	Keyword string `form:"keyword" binding:"required"`
	Scope   string `form:"scope" binding:"omitempty,oneof=unjoined"`
	// Page uses *int to distinguish "omitted (nil -> default 1)" from "explicitly passed 0 (< 1 -> 7400)":
	// a plain int 0 would be treated by omitempty as omitted and slip past the min=1 validation (page<1 must be rejected).
	Page *int `form:"page" binding:"omitempty,min=1"`
	// PageSize likewise uses *int: nil -> default 20, explicit 0 -> rejected by min=1.
	PageSize *int `form:"pageSize" binding:"omitempty,min=1,max=100"`
}
