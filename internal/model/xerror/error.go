package xerror

import "fmt"

type Error struct {
	Code int    `json:"code" example:"7501"`
	Msg  string `json:"msg" example:"internal server error"`
	// key is the go-common i18n entry key: the response choke point renders it by the ctx language;
	// an empty string = not localized (fall back to the static Msg). Attached to the instance - different instances of the same code
	// (such as 7604 PermissionDenied / PermissionDeniedGeneric) can each attach their own key.
	// Unexported: does not take part in JSON serialization, so the response structure is unchanged.
	key string
	// args are the entry placeholder parameters (in the order of %s); static values are written in the instance literal, runtime values are brought in
	// via WithArgs at the return point. Entries without placeholders are nil (rendered as plain text).
	args []any
}

func (err *Error) Error() string {
	return fmt.Sprintf("code: %d, message: %s", err.Code, err.Msg)
}

// I18nKey implements go-common i18n.Keyed.
func (err *Error) I18nKey() string { return err.key }

// I18nArgs implements go-common i18n.Keyed; returns the entry placeholder parameters (nil for entries without placeholders).
func (err *Error) I18nArgs() []any { return err.args }

// WithArgs returns an instance copy carrying placeholder parameters (Code/Msg/key unchanged), for entries with runtime parameters
// to be constructed at the return point (such as 7622 limit/remaining). errors.As matching is unaffected; nothing in the repo relies on
// pointer comparison (verified), so the copy is safe.
func (err *Error) WithArgs(args ...any) *Error {
	e := *err
	e.args = args
	return &e
}

// ErrorCodeInfo is the error code info (for enumeration by ops / integration tools)
type ErrorCodeInfo struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Name string `json:"name"`
}

// GetAllErrorCodes returns all defined error codes; after adding an error code, just append it to the map below.
func GetAllErrorCodes() []ErrorCodeInfo {
	errorVars := map[string]*Error{
		"Success":                               Success,
		"RequestParamsFormatError":              RequestParamsFormatError,
		"RequestParamsValidateError":            RequestParamsValidateError,
		"InvalidPubKey":                         InvalidPubKey,
		"InternalServerError":                   InternalServerError,
		"DatabaseExecutionError":                DatabaseExecutionError,
		"InternalServerErrorBlacklistSearch":    InternalServerErrorBlacklistSearch,
		"DatabaseExecutionErrorBlacklistSearch": DatabaseExecutionErrorBlacklistSearch,
		"RelayPublishFailed":                    RelayPublishFailed,
		"ChannelSeedDeriveConflict":             ChannelSeedDeriveConflict,
		"ChannelNotFound":                       ChannelNotFound,
		"ChannelNotFoundLink":                   ChannelNotFoundLink,
		"ChannelNotFoundMemberOp":               ChannelNotFoundMemberOp,
		"PermissionDenied":                      PermissionDenied,
		"PermissionDeniedGeneric":               PermissionDeniedGeneric,
		"PermissionDeniedNoLongerAdmin":         PermissionDeniedNoLongerAdmin,
		"AlreadyBlacklisted":                    AlreadyBlacklisted,
		"MemberCapacityFull":                    MemberCapacityFull,
		"AlreadyJoined":                         AlreadyJoined,
		"InviteCapacityInsufficient":            InviteCapacityInsufficient,
		"AllInviteesInvalid":                    AllInviteesInvalid,
		"OwnerCannotQuit":                       OwnerCannotQuit,
		"EmptyTargetList":                       EmptyTargetList,
		"AllRemoveTargetsInvalid":               AllRemoveTargetsInvalid,
		"ContainsHiddenMember":                  ContainsHiddenMember,
		"ExceedAdminLimit":                      ExceedAdminLimit,
		"ContainsOwner":                         ContainsOwner,
		"NotChannelMember":                      NotChannelMember,
		"TooManyRequests":                       TooManyRequests,
		"ChannelTransferApplyNotFound":          ChannelTransferApplyNotFound,
		"ChannelTransferStateInvalid":           ChannelTransferStateInvalid,
		"ChannelTransferInvalidTarget":          ChannelTransferInvalidTarget,
		"ChannelTransferPendingExists":          ChannelTransferPendingExists,
		"InviteLinkRevoked":                     InviteLinkRevoked,
		"DecryptRequestFailed":                  DecryptRequestFailed,
	}

	result := make([]ErrorCodeInfo, 0, len(errorVars))
	for name, err := range errorVars {
		if err == nil {
			continue
		}
		result = append(result, ErrorCodeInfo{Code: err.Code, Msg: err.Msg, Name: name})
	}
	return result
}

// Error code ranges:
//   - 7400-7499 VE parameter error range
//   - 7500-7599 SE system error range
//   - 7600-7699 BE business error range
//
// Only the error codes actually referenced by the code are defined; new codes are appended following the code allocation
// of the corresponding business flow. The Msg text is a short description of the error scenario.

// Generic error codes (VE / SE ranges)
//
// Note: 7400 is "generic parameter validation failed"; the two kinds of parameter errors, Format / Validate,
// share the same code (multiple derived errors of the same business scenario share one code number).
// i18n entry key: each instance carries the client i18n key of its business flow (flow x code -> key).
// Instances whose flow keys are consistent across flows share an entry; for the rest -
// 7404/7609 get dedicated entries, 7603/7604 use one entry across all scenarios,
// other rare scenarios keep the generic entry; 7501/7502, which are keyed separately across flows, are split into instances by scenario.
// Only Success (no key needed) and 6409 (cross-service range) keep the static Msg fallback.
//

var (
	Success                    = &Error{Code: 0, Msg: "Success"}                                                                          // no i18n key (on the success path the client does not read msg)
	RequestParamsFormatError   = &Error{Code: 7400, Msg: "Parameter validation failed", key: "universal_service_error_retry_later_toast"} // generic parameter validation failure; generic key
	RequestParamsValidateError = &Error{Code: 7400, Msg: "Parameter validation failed", key: "universal_service_error_retry_later_toast"} // same as above
	InvalidPubKey              = &Error{Code: 7404, Msg: "Missing pubkey", key: "universal_login_expired_toast"}                          // missing pubkey; dedicated "login expired" key
	// 7501/7502 are keyed per scenario: default = universal_service_error_retry_later_toast,
	// blacklist search = universal_please_try_again_later_toast. The shared instances carry the default key,
	// and blacklist search uses the BlacklistSearch scenario instances below (replaced at the API-037 controller exit).
	InternalServerError                   = &Error{Code: 7501, Msg: "Internal server error", key: "universal_service_error_retry_later_toast"} // generic system error; default key
	DatabaseExecutionError                = &Error{Code: 7502, Msg: "Database error", key: "universal_service_error_retry_later_toast"}        // database error; default key
	InternalServerErrorBlacklistSearch    = &Error{Code: 7501, Msg: "Internal server error", key: "universal_please_try_again_later_toast"}    // blacklist search scenario instance
	DatabaseExecutionErrorBlacklistSearch = &Error{Code: 7502, Msg: "Database error", key: "universal_please_try_again_later_toast"}           // blacklist search scenario instance (same as above)
	// RelayPublishFailed originated from the API-017 ban-triggered message cleanup (kind5 deletion event delivery failure),
	// and its return points have since spread to relay events such as channel creation/invitation (service/relay). The 7503 placeholder was formalized with
	// the "event delivery failed" entry (7503) was registered in sync; the static Msg was also
	// broadened (the old "deletion event delivery failed" is a wrong description for the spread scenarios, ita has zero literal assertions).
	RelayPublishFailed = &Error{Code: 7503, Msg: "Event delivery failed", key: "universal_service_error_retry_later_toast"} // relay event delivery failure; generic key
)

// Channel business error codes (BE range, derived from the main business flows).
//
// Note: multiple errors of the same business scenario share one code number - e.g. the "insufficient permission" of multiple flows
// all map to 7604, and the "not a channel member" of multiple flows all map to 7640. Variables are named by semantics and the code is reused.
var (
	ChannelSeedDeriveConflict = &Error{Code: 7601, Msg: "Seed derivation conflict", key: "toast_network_error"} // createChannel seed derivation conflict
	// 7603 / 7604 scenario instances (multiple instances of the same code are named by semantics). Both codes now use one entry
	// across all scenarios; the instances are not merged and the call sites are untouched (flow ownership is kept, so that a future contract re-keying needs no rework);
	// for the flow ownership of each instance see the "scenario instance split".
	ChannelNotFound         = &Error{Code: 7603, Msg: "Channel does not exist / disbanded", key: "channel_error_channel_not_found_toast"} // API-034/009/012/013/018/037 and transfer scenarios (same key as the add/remove admins scenarios)
	ChannelNotFoundLink     = &Error{Code: 7603, Msg: "Channel does not exist / disbanded", key: "channel_error_channel_not_found_toast"} // link scenarios: preview / join by link (7603 uses one entry across all scenarios)
	ChannelNotFoundMemberOp = &Error{Code: 7603, Msg: "Channel does not exist / disbanded", key: "channel_error_channel_not_found_toast"} // member operation scenarios: add/remove admins
	PermissionDenied        = &Error{Code: 7604, Msg: "Insufficient permission", key: "group_error_no_permission_toast"}                  // remove members / add/remove admins scenarios; 7604 uses the group no-permission entry across all scenarios
	PermissionDeniedGeneric = &Error{Code: 7604, Msg: "Insufficient permission", key: "group_error_no_permission_toast"}                  // transfer / disband / mute-all / blacklist / member list scenarios (generic "you do not have permission to perform this operation")
	// PermissionDeniedNoLongerAdmin: update channel info (the submitter is no longer an admin); mute-all
	// is merged into API-002, and the same permission check picks the instance by whether req.AllMuted is set to distinguish the flow.
	PermissionDeniedNoLongerAdmin = &Error{Code: 7604, Msg: "Insufficient permission", key: "group_error_no_permission_toast"}       // update channel info flow (7604 uses one entry across all scenarios)
	AlreadyBlacklisted            = &Error{Code: 7620, Msg: "Banned", key: "channel_ban_join_blocked_error_text"}                    // join: the caller is banned from the channel
	MemberCapacityFull            = &Error{Code: 7621, Msg: "Member limit reached", key: "channel_member_count_limit_reached_toast"} // join: the channel member limit is reached
	// AlreadyJoined: joining again as an already active member is rejected (when the same account rejoins from multiple devices, is_hidden is not overwritten and an error is reported instead).
	// 7625 is the next free number among the join error codes, a temporary placeholder; the i18n key is registered.
	AlreadyJoined              = &Error{Code: 7625, Msg: "Already joined the channel", key: "channel_error_user_already_in_channel_toast"}                                 // join: already an active member (temporary placeholder code); i18n key registered
	InviteCapacityInsufficient = &Error{Code: 7622, Msg: "Not enough remaining capacity to add members", key: "channel_invite_check_member_limit_remaining_popup_content"} // invite: not enough remaining capacity; %s x2 (limit/addable) supplied by WithArgs at the return point
	AllInviteesInvalid         = &Error{Code: 7623, Msg: "All invitees are banned", key: "universal_service_error_retry_later_toast"}                                      // invite: all invitees are banned; generic key
	OwnerCannotQuit            = &Error{Code: 7624, Msg: "The operator is the channel owner", key: "universal_service_error_retry_later_toast"}                            // quit: the owner cannot quit; generic key
	EmptyTargetList            = &Error{Code: 7606, Msg: "List is empty", key: "group_member_not_in_group_or_channel_toast"}                                               // shared by add/remove admins (no placeholders = plain text rendering)
	AllRemoveTargetsInvalid    = &Error{Code: 7606, Msg: "All targets are invalid", key: "group_member_not_in_group_or_channel_toast"}                                     // remove members (reuses the 7606 code); same as above
	ContainsHiddenMember       = &Error{Code: 7630, Msg: "Contains stealth members", key: "universal_service_error_retry_later_toast"}                                     // add admins: targets include stealth members; generic key
	ExceedAdminLimit           = &Error{Code: 7631, Msg: "Exceeds the limit", key: "channel_profile_manage_admin_count_limit_exceeded_toast"}                              // add admins: exceeds the admin limit; %s (admin limit) supplied by WithArgs at the return point
	ContainsOwner              = &Error{Code: 7632, Msg: "Contains the owner itself (client bug defense)", key: "universal_service_error_retry_later_toast"}               // add admins: targets include the owner; generic key
	NotChannelMember           = &Error{Code: 7640, Msg: "Not a channel member", key: "channel_action_unavailable_after_exit_toast"}                                       // shared by member list / contacts / alias / disable stealth (all return points are in member_query.go)
	TooManyRequests            = &Error{Code: 7605, Msg: "Too many requests", key: "universal_service_error_retry_later_toast"}                                            // search rate limit (common search convention); generic key
	// Derived from API-006 actionChannelChangeOwner.
	// 7607 / 7608 are provisional codes and may be renumbered later.
	ChannelTransferApplyNotFound = &Error{Code: 7607, Msg: "Transfer request does not exist or is no longer valid", key: "channel_transfer_recipient_invitation_no_longer_valid_toast"} // transfer request not found (provisional code)
	ChannelTransferStateInvalid  = &Error{Code: 7608, Msg: "Transfer status is not pending confirmation", key: "channel_transfer_recipient_invitation_no_longer_valid_toast"}           // transfer is not pending (provisional code)
	// Derived from API-005 applyChannelChangeOwner.
	// 7609 is a provisional code (consecutive numbering within the transfer error codes).
	// The original 7610 placeholder collided with "invite link is no longer valid" (clients misrouted to the "link is no longer valid" page on 7610),
	// so the next free transfer error code 7611 is used.
	ChannelTransferInvalidTarget = &Error{Code: 7609, Msg: "Invalid transferee", key: "channel_transfer_recipient_invalid_toast"}                                             // invalid transferee (provisional code); dedicated "Invalid transferee" key
	ChannelTransferPendingExists = &Error{Code: 7611, Msg: "An active pending transfer already exists", key: "channel_transfer_ownership_invitation_duplicate_request_toast"} // an active pending transfer already exists (moved from 7610, which collided with the invite link code)
	// Derived from API-004 previewByLinkCode.
	InviteLinkRevoked = &Error{Code: 7610, Msg: "Invite link is no longer valid", key: "channel_share_link_landing_page_invite_link_invalid_title"} // invite link no longer valid = 7610 (moved off the old placeholder 7604, which also means "insufficient permission")
	// ChannelNotJoinable: join: the channel does not allow joining by oneself (channels.is_joinable = false); people get in
	// only through members/invite. The entry text is "Unable to join this channel".
	ChannelNotJoinable = &Error{Code: 7626, Msg: "Channel is not open for joining", key: "channel_ban_join_blocked_error_text"}
)

// Encrypted transport error codes (cross-service unified range, aligned with Group / the gateway).
//
// 6409 is the request decryption failure code; the text follows the cross-service unified English and clients handle it by the same code;
// it does not belong to the channel VE/SE/BE ranges and is returned by EncryptMiddleware when decryption fails.
var (
	DecryptRequestFailed = &Error{Code: 6409, Msg: "request decryption failed"} // no i18n key (cross-service unified range)
)
