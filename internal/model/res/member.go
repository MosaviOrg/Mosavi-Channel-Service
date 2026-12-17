package res

// FailedItem is a single-target failure item of the batch interfaces (shared by API-012/014/015/016).
//
// reason values follow the API enum of each interface:
//   - inviteMembers : isBlocked / already_member / capacity_exceeded
//   - removeMembers  : not_in_channel / self / insufficient_permission
//   - addAdmins      : not_in_channel
//   - removeAdmins   : not_in_channel
//   - addBlacklist   : already_blocked / self / insufficient_permission
type FailedItem struct {
	Pubkey string `json:"pubkey"`
	Reason string `json:"reason"`
}

// BatchMemberResult is the batch member operation response (API-012/014/015/016 - *ResponseData).
//
// succeeded = pubkeys actually processed successfully; failed = a list of {pubkey, reason}.
//
// metadata:
//   - API-012 inviteMembers / API-014 removeMembers: required in the API schema, the service
//     fills it at the end of the transaction (post-operation memberCount + current linkCode + pass-through of channels row fields),
//     a non-nil pointer serializes as `"metadata": {...}`.
//   - API-015 addAdmins / API-016 removeAdmins: the API schema has no metadata (they only change
//     role traits and do not affect membership). The service leaves it nil, and omitempty
//     does not output the `metadata` key when serializing, consistent with the API contract.
type BatchMemberResult struct {
	Succeeded []string         `json:"succeeded"`
	Failed    []FailedItem     `json:"failed"`
	Metadata  *ChannelMetadata `json:"metadata,omitempty"`
}

// QuitChannelResult is the API-013 quit channel response (`QuitChannelResponseData`).
//
// API schema required: [metadata]; the structure differs from BatchMemberResult (no succeeded / failed
// fields; a single target = the caller itself has no batch semantics).
//
// metadata is filled by the service within the transaction:
//   - active path: after the UPDATE unlinking in the transaction, `CountActiveMembersTx` (post-operation memberCount,
//     equal to the pre-operation value - 1) + the current linkCode;
//   - idempotent path (the caller is not in the channel / already unlinked): skip the UPDATE and directly take the current channel + memberCount
//   - linkCode (no state change).
type QuitChannelResult struct {
	Metadata ChannelMetadata `json:"metadata"`
}

// Constants for failed[].reason values (consistent with the API enum of each interface, avoiding scattered literals).
const (
	ReasonIsBlocked              = "isBlocked"
	ReasonAlreadyMember          = "already_member"
	ReasonCapacityExceeded       = "capacity_exceeded"
	ReasonNotInChannel           = "not_in_channel"
	ReasonSelf                   = "self"
	ReasonInsufficientPermission = "insufficient_permission"
	ReasonAlreadyBlocked         = "already_blocked"
)
