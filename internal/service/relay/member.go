package relay

import (
	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// RemovedMember is the removed-user input of NotifyMembersRemoved: it carries pubkey + is_hidden,
// for the relay layer to aggregate allAnonymous / username of the channelMemberRemoved gray text.
type RemovedMember struct {
	Pubkey   string
	IsHidden bool
}

// MemberNotifier is the Relay path push interface for M-domain member management.
//
// It only handles Relay gray-text events (member joined / removed / invited etc.); Switchboard
// list sync and Push notifications are handled by the respective interfaces of internal/service/switchboard / internal/service/
// notification. See member_impl.go for the implementation.
//
// Failure semantics: methods of this interface are **called inside the business transaction**; PublishSync and similar wait for >=1 relay
// ACK; on delivery failure they return xerror.RelayPublishFailed, and the service layer's `return err` triggers a rollback of the whole
// business transaction (consistent with the cascading-cleanup atomic semantics). username is pre-resolved by the service layer
// outside the transaction via NameResolver and passed in as a pubkey->name names map (only
// one piece of external IO, PublishSync, remains inside the lock).
type MemberNotifier interface {
	// NotifyMemberJoined pushes the Relay gray text after API-011 join
	// (channelPreviewJoined / channelPreviewJoinedAnon).
	//
	// kind=4001 Nostr event, tags=[["p", channelID],["msg_type","10"]],
	// content.type branches on isHidden:
	//   - isHidden=false -> "channelPreviewJoined" (info.username taken from names[callerPubkey])
	//   - isHidden=true  -> "channelPreviewJoinedAnon" (info is an empty object {})
	// Sent as a single event with p=channelID (gray text is per channel; clients subscribe via #p:[channelID]).
	NotifyMemberJoined(apiCtx *apicontext.ApiContext, callerPubkey string, isHidden bool, channelID string, names map[string]string) error

	// NotifyMembersRemoved pushes the Relay gray text after API-014 removal
	// (channelMemberRemoved). Clearing the channel state on all of the removed user's devices goes through the Switchboard removeMember
	// fallback; this interface no longer sends a targeted channel.member.removed.
	//
	// Gray-text event "channelMemberRemoved" (kind=4001, content.type=
	// channelMemberRemoved): sent as a single event with p=channelID,
	// content.info = {username, number, allAnonymous}.
	//
	// callerPubkey = the operator who removed them (owner/admin).
	// removed = the users actually removed (including each one's is_hidden): info.number = len(removed);
	// info.allAnonymous = whether all of them are hidden; info.username = the nickname of the first non-hidden user
	// (empty string if all are hidden), taken from names.
	NotifyMembersRemoved(
		apiCtx *apicontext.ApiContext,
		callerPubkey string,
		channelID string,
		removed []RemovedMember,
		names map[string]string,
	) error

	// NotifyMembersInvited pushes the Relay gray text + eventList passthrough after API-012 invitation
	// (channelInviteesJoined gray text and the client-signed eventList).
	//
	// Two kinds of publish belong to this interface; both are synchronous (PublishSync) and inside the transaction:
	//   1. The **server-generated** gray-text event "channelInviteesJoined" (kind=4001):
	//      sent as a single event with p=channelID; content.info = {username, operatorUsername,
	//      number, hasPending, pubkeys}; signed by the service pubkey.
	//   2. The whole **client pre-signed** eventList passed through (invitation DM event:
	//      channel card, targeted by event tags): each event is already signed by the client (pubkey/id/sig
	//      non-empty), so the publisher skips the Sign step and delivers directly. Since this uses PublishSync
	//      and is part of the transaction (failure rolls back; a targeted DM failure rolls back the whole invitation).
	//
	// callerPubkey = the invitation initiator. succeeded = the list of pubkeys of permission-free invitees
	// actually written successfully (used for the number field and to decide whether to trigger the gray text; with an empty array no gray text is sent). hasPending = whether this batch
	// contains invitees that "require permission". names must contain the pre-resolved nicknames of succeeded[0] + callerPubkey.
	//
	// Failure semantics: if PublishSync of the gray text or of any eventList passthrough fails, it returns
	// xerror.RelayPublishFailed to trigger a rollback.
	NotifyMembersInvited(
		apiCtx *apicontext.ApiContext,
		callerPubkey string,
		channelID string,
		succeeded []string,
		hasPending bool,
		eventList []modelreq.NostrEvent,
		names map[string]string,
	) error

	// NotifyAdminsAdded pushes the Relay gray text after API-015 appointment
	// (gray-text event channelAdminAdded).
	//
	// A single kind=4001 nostr.Event: tags=[["p", channelID],["msg_type","10"]];
	// content={"type":"channelAdminAdded","info":{"ownerPubkey":callerPubkey,
	// "admins":[{"username":names[pk],"pubkey":pk},...]}} (admins carries all appointed users,
	// in appointed order).
	//
	// callerPubkey = the appointing operator (owner). If appointed is empty, return nil directly (defensive).
	// names must contain the pre-resolved nicknames of all appointed.
	NotifyAdminsAdded(
		apiCtx *apicontext.ApiContext,
		callerPubkey string,
		channelID string,
		appointed []string,
		names map[string]string,
	) error

	// NotifyAdminsRemoved pushes the Relay gray text after API-016 revocation
	// (gray-text event channelAdminRemoved).
	//
	// A single kind=4001 nostr.Event: tags=[["p", channelID],["msg_type","10"]];
	// content={"type":"channelAdminRemoved","info":{"username":names[demoted[0]],
	// "ownerPubkey":callerPubkey,"removedAdminPubkey":demoted[0]}}.
	//
	// callerPubkey = the revoking operator (owner). If demoted is empty, return nil directly (defensive).
	// names must contain the pre-resolved nickname of demoted[0].
	NotifyAdminsRemoved(
		apiCtx *apicontext.ApiContext,
		callerPubkey string,
		channelID string,
		demoted []string,
		names map[string]string,
	) error

	// NotifyMessagesDeleted: API-017 block "clear messages along with it":
	// queries the event ids of the blocked user's channel messages (kind=4001) from the last 24h,
	// and sends kind5 deletion events so that channel subscribers delete the locally cached messages.
	//
	// This method is **strongly consistent**: returns nil if all kind5 events are sent successfully; on failure returns xerror.RelayPublishFailed.
	// It is called inside the block transaction (failure -> transaction rollback).
	//
	// blacklistedPubkeys = the effective block targets of this call; when empty it returns nil immediately.
	NotifyMessagesDeleted(
		apiCtx *apicontext.ApiContext,
		channelID string,
		blacklistedPubkeys []string,
	) error
}
