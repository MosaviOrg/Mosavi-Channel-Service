package req

// JoinChannelParams is the join channel request body (API-011 - JoinChannelRequest).
//
// isHidden is a required boolean; the DTO uses *bool to distinguish "omitted" from "passed false"
// (the API spec declares it required, missing means 7400; omitempty must not be used).
type JoinChannelParams struct {
	IsHidden *bool `json:"isHidden" binding:"required"`
}

// NostrEvent is a Nostr event constructed by the client (an API-012 eventList element).
//
// The server only performs structural parameter validation (field presence / length / HEX) and requires the pubkey to be
// the caller's (service layer); it does not parse kind/tags/content and does not verify signatures itself: the whole group
// is passed through to the Relay within the transaction, and the Relay rejects an invalid signature (which rolls the
// invitation back).
type NostrEvent struct {
	ID        string     `json:"id" binding:"required,len=64,hexadecimal"`
	Pubkey    string     `json:"pubkey" binding:"required,len=64,hexadecimal"`
	CreatedAt int64      `json:"created_at" binding:"required"`
	Kind      int        `json:"kind"`
	Tags      [][]string `json:"tags" binding:"required"`
	Content   string     `json:"content" binding:"required"`
	Sig       string     `json:"sig" binding:"required,len=128,hexadecimal"`
}

// InviteMembersParams is the invite members request body (API-012 - InviteMembersRequest).
//
// pubkeys 1~100; the eventList **field is required** (using *[]NostrEvent
// to distinguish "omitted" from "passed an empty array": omitted -> 7400; passing [] is treated as empty -> all take the "permission not enabled" path),
// elements <= 50.
type InviteMembersParams struct {
	Pubkeys   []string      `json:"pubkeys" binding:"required,min=1,max=100,dive,len=64,hexadecimal"`
	EventList *[]NostrEvent `json:"eventList" binding:"required,max=50,dive"`
}

// RemoveMembersParams is the remove members request body (API-014 - RemoveMembersRequest).
//
// pubkeys 1~1000 (max=1000: a business-side limit to avoid overly large single batches; exceeding it is 7400).
type RemoveMembersParams struct {
	Pubkeys []string `json:"pubkeys" binding:"required,min=1,max=1000,dive,len=64,hexadecimal"`
}

// AddAdminsParams is the appoint admins request body (API-015 - AppointAdminsRequest).
//
// pubkeys >= 1; the upper limit is constrained by the total admin count (admin_limit) rather than the array length.
type AddAdminsParams struct {
	Pubkeys []string `json:"pubkeys" binding:"required,min=1,dive,len=64,hexadecimal"`
}

// RemoveAdminsParams is the revoke admins request body (API-016 - RevokeAdminsRequest).
//
// pubkeys >= 1; the API spec only has minItems:1 with no upper limit.
type RemoveAdminsParams struct {
	Pubkeys []string `json:"pubkeys" binding:"required,min=1,dive,len=64,hexadecimal"`
}

// AddBlacklistParams is the add to blacklist (ban) request body (API-017 - AddBlacklistRequest).
//
// pubkeys 1~1000 (max=1000, aligned with removeMembers; exceeding it is 7400).
type AddBlacklistParams struct {
	Pubkeys []string `json:"pubkeys" binding:"required,min=1,max=1000,dive,len=64,hexadecimal"`
}

// RemoveBlacklistParams is the remove from blacklist request body (API-019 - RemoveBlacklistRequest).
//
// pubkeys >= 1; the API spec only has minItems:1 with no upper limit.
type RemoveBlacklistParams struct {
	Pubkeys []string `json:"pubkeys" binding:"required,min=1,dive,len=64,hexadecimal"`
}
