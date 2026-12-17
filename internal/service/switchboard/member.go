package switchboard

import (
	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// MemberNotifier is the Switchboard path push interface for M-domain member management.
//
// It only handles the Switchboard path (member list / metadata sync / targeted messages); Relay gray text
// and Push notifications are handled by the respective interfaces of internal/service/relay / internal/service/notification.
// See member_impl.go for the implementation.
//
// The callerPubkey of all methods is passed in explicitly by the caller (service.Member.*) (consistent with the
// ChannelNotifier style, second position in the signature) and is used as the Switchboard audience unit (the operator's
// multiple devices; per the "multi-device sync" push principle, the SDK routes naturally by pubkey).
//
// Failure semantics: called after the transaction commits; a failure does not roll back the committed transaction; the caller only does log.Warn.
type MemberNotifier interface {
	// NotifyMemberJoined pushes via Switchboard after API-011 join
	// (memberJoin + updateMetadata events). callerPubkey = the joiner (multiple devices).
	NotifyMemberJoined(apiCtx *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error

	// NotifyMembersInvited pushes via Switchboard after API-012 invitation
	// (addMember + updateMetadata events). eventList is not consumed by this path alone; the Relay path
	// passes it through and publishes it as is (not this interface's responsibility). callerPubkey = the invitation initiator;
	// metadata is the "post-invitation" channel metadata snapshot computed inside the transaction (used for the updateMetadata
	// event with audience=all channel members).
	//
	// memberListByRecipient is the mapping "invitee pubkey -> the memberList of that invitee's addMember event",
	// assembled by the service: by default the owner+admin subset, and when the invitee is not in the subset,
	// their own ChannelMember entry is appended at the end (self guarantee: every invitee sees itself; the audience differs
	// per person, so the memberList differs per person). This interface takes the corresponding list for each succeeded entry for a personalized Push.
	NotifyMembersInvited(
		apiCtx *apicontext.ApiContext,
		callerPubkey string,
		channelID string,
		succeeded []string,
		eventList []modelreq.NostrEvent,
		metadata *res.ChannelMetadata,
		memberListByRecipient map[string][]res.ChannelMember,
	) error

	// NotifyMembersRemoved pushes via Switchboard after API-014 removal
	// (removeMember + updateMetadata events). callerPubkey = the removing operator (owner/admin);
	// removed = the list of ChannelMember objects of the users actually removed (pre-detach snapshot, name/avatar already backfilled).
	// Event 1 removeMember is a personalized Push per removed user: the audience is their own pubkey,
	// and the member in data={channelId, member} is their own object.
	// metadata is the "post-operation" channel metadata snapshot computed inside the transaction (used for the event 2 updateMetadata broadcast,
	// audience=all channel members; removed users are already detached and automatically not in the audience).
	//
	// memberList = all the latest owner+admin ChannelMember entries after the operation (
	// the leave-type updateMetadata contract: memberList must not be an empty array), assembled by the service
	// after the transaction (name/avatar already backfilled); when empty, event 2 is skipped (sending metadata-only violates the contract).
	NotifyMembersRemoved(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, removed []res.ChannelMember, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error

	// NotifyMemberQuit pushes via Switchboard after API-013 voluntary quit
	// (memberQuit + updateMetadata events). Triggered only on the path where the service actually detaches; the idempotent
	// success path (caller not in the channel) does not trigger it. callerPubkey = the quitter; member is the quitter's
	// own ChannelMember object (pre-detach snapshot, name/avatar already backfilled), used for
	// data={channelId, member} of event 1 memberQuit (audience=the quitter's multiple devices). metadata is the
	// "post-operation" channel metadata snapshot computed inside the transaction, used for the event 2 updateMetadata broadcast
	// (audience=all channel members; the caller is already detached and automatically not in the audience).
	//
	// The memberList convention is the same as NotifyMembersRemoved.
	NotifyMemberQuit(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, member res.ChannelMember, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error

	// NotifyAdminsAdded pushes via Switchboard after API-015 appointment
	// (updateMember event). callerPubkey = the appointing operator (owner);
	// added = the list of pubkeys actually appointed successfully; members is the full snapshot of ChannelMember[] corresponding to added
	// (constructed by the service after the transaction, role=admin), used for
	// the updateMember event data.memberList passed through to all channel members (add-admin
	// scenario table, data={memberList: ChannelMember[]}, usually 1 entry).
	NotifyAdminsAdded(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, added []string, members []res.ChannelMember) error

	// NotifyAdminsRemoved pushes via Switchboard after API-016 revocation
	// (updateMember event). callerPubkey = the revoking operator (owner);
	// removed = the list of pubkeys actually revoked successfully; members is the corresponding
	// full snapshot of ChannelMember[] (constructed by the service after the transaction, role=member), used for
	// the updateMember event data.memberList passed through to all channel members (remove-admin
	// scenario table, data={memberList: ChannelMember[]}, usually 1 entry).
	NotifyAdminsRemoved(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, removed []string, members []res.ChannelMember) error

	// NotifyMemberBlacklisted pushes via Switchboard after API-017 block
	// (addBlock + updateMetadata events). callerPubkey = the blocking operator (owner/admin);
	// blacklisted = the list of pubkeys actually blocked successfully (the audience of event 1 addBlock; the blocked users'
	// multiple devices locally remove the channel conversation by channelId and mark it blocked); metadata is the
	// "post-block" channel metadata snapshot computed inside the transaction (event 2 updateMetadata broadcast, audience=all channel members; the blocked
	// active members are already detached and automatically not in the audience). This interface has no Relay gray text.
	//
	// The memberList convention is the same as NotifyMembersRemoved.
	NotifyMemberBlacklisted(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, blacklisted []string, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error
}
