package req

// MyChannelListQuery is the my channel list query parameter (API-032).
//
// Corresponds to since / page / pageSize of GET /v1/me/channels in the API spec.
// since: 13-digit millisecond timestamp, optional, min=0; omitted or 0 -> the first sync returns everything.
// page / pageSize: use *int pointers to distinguish "omitted nil" from "passed zero value &0".
// For int fields, gin form binding treats a passed 0 under "omitempty + zero value" as "not provided" and skips
// the min=1 validation, so `?page=0` raises no error; using *int + omitempty correctly triggers
// "omitted nil -> skip validation, the service uses the default" and "passed 0 -> min=1 validation fails -> 7400".
type MyChannelListQuery struct {
	Since    int64 `form:"since" json:"since" binding:"omitempty,min=0" validate:"omitempty,min=0"`
	Page     *int  `form:"page" json:"page" binding:"omitempty,min=1" validate:"omitempty,min=1"`
	PageSize *int  `form:"pageSize" json:"pageSize" binding:"omitempty,min=1,max=1000" validate:"omitempty,min=1,max=1000"`
}
