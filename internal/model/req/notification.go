package req

// DeleteChannelNoticesParams is the delete channel notifications request body (API-022 - DeleteChannelNoticesRequest).
//
// noticeIds is a "required field that allows an empty array": the API spec has required, maxItems=100, and minItems not declared,
// `[]` is a valid clear semantic (clear all of the caller's undeleted notifications). Hence *[]string + binding:"required"
// is used to distinguish "field omitted" from "passed an empty array":
//   - field missing -> pointer nil -> required fails -> 7400 (CASE-009)
//   - passing []    -> pointer non-nil pointing to an empty slice -> passes required -> the service takes clear mode (mode B)
//
// A value-type []string + required must not be used: the validator treats an empty slice as the zero value and would reject `[]`, which
// conflicts with the "empty array = clear" semantic.
// Element length <= 64 (notice_id is VARCHAR(64)); the server-generated notice_id format is decided by the notification writer
// and is not necessarily 64-char HEX, so no hexadecimal validation is added.
type DeleteChannelNoticesParams struct {
	NoticeIds *[]string `json:"noticeIds" binding:"required,max=100,dive,max=64"`
}
