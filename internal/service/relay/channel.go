package relay

import (
	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// ChannelUpdateFlags are the change-flag bits for channel info edits (triggered per field).
//
// Same shape as internal/service/switchboard.ChannelUpdateFlags (same fields; satisfied by duck
// typing); each package defines its own copy to avoid switchboard / relay importing each other
// and forming a dependency cycle. The service caller builds an instance of each package and passes it in.
//
// The Relay path derives 3 gray-text branches from the flags:
//   - NameChanged -> channelNameChanged gray text
//   - DescriptionChanged -> channelDescChanged gray text
//   - AllMutedChanged -> direction derived from the new allMuted value after the update:
//     channelMuteAllEnabled (true) / channelMuteAllDisabled
//     (false) gray text.
//   - AvatarChanged: no gray text is defined for it; nothing is sent.
//
// Announcement changes are **not in this struct** -- announcements go through NotifyAnnouncementPublished,
// which sends an event signed by the author on their behalf (not a server gray text); the former AnnouncementChanged gray-text branch was
// a temporary stub for the period before eventList was implemented, removed once eventList was implemented.
type ChannelUpdateFlags struct {
	// NameChanged is params.Name != nil && *params.Name != ch.Name (the value before UPDATE).
	NameChanged bool
	// DescriptionChanged is params.Description != nil && *params.Description != ch.Description.
	DescriptionChanged bool
	// AvatarChanged is params.Avatar != nil && *params.Avatar != ch.AvatarURL. An avatar change
	// does not derive a Relay number; this field is kept to align with the Switchboard signature and to ease future extension.
	AvatarChanged bool
	// AllMutedChanged params.AllMuted != nil && *params.AllMuted != ch.IsMuted
	// The Enabled / Disabled direction is determined by NotifyChannelUpdated from the incoming
	// new allMuted value, so no separate direction field is carried.
	AllMutedChanged bool
}

// ChannelNotifier is the channel domain's Relay path push interface.
//
// It only handles Relay gray-text events (channelCreated / channelNameChanged / channelDescChanged
// etc.); Switchboard list sync and Push notifications are handled by the respective interfaces of internal/service/switchboard /
// internal/service/notification. See channel_impl.go for the implementation.
//
// Failure semantics: methods of this interface are **called inside the business transaction**; PublishSync and similar wait for >=1 relay
// ACK; on delivery failure they return xerror.RelayPublishFailed, and the service layer's `return err` triggers a rollback of the whole
// business transaction (consistent with the cascading-cleanup atomic semantics). username is pre-resolved by the service layer
// outside the transaction via NameResolver and passed in as a pubkey->name names map (only
// one piece of external IO, PublishSync, remains inside the lock).
type ChannelNotifier interface {
	// NotifyChannelCreated pushes the Relay gray text after a channel is created (channelCreated).
	//
	// kind=4001 Nostr event, tags=[["p", channelID],["msg_type","10"]],
	// content={"type":"channelCreated","info":{"username":..., "channelName":channelName}}.
	// Sent as a single event with p=channelID (gray text is per channel; clients subscribe via #p:[channelID]).
	// names must contain the pre-resolved nickname of callerPubkey (empty if missing).
	NotifyChannelCreated(apiCtx *apicontext.ApiContext, callerPubkey, channelID, channelName string, names map[string]string) error

	// NotifyChannelUpdated pushes the Relay gray text after channel info is edited (name /
	// description / mute-all changes).
	//
	// Derives up to 3 gray-text event branches from flags (see the ChannelUpdateFlags comment):
	//   - flags.NameChanged -> channelNameChanged gray text, using the new channelName value
	//   - flags.DescriptionChanged -> channelDescChanged gray text
	//   - flags.AllMutedChanged → channelMuteAllEnabled / channelMuteAllDisabled
	//     gray text (direction chosen by the new allMuted value)
	//
	// Each branch is sent as a single event with p=channelID. Announcement changes go through NotifyAnnouncementPublished, not here.
	// channelName=the updated channel name (used by the NameChanged branch); allMuted=the updated all-muted state
	// (used to choose the direction in the AllMutedChanged branch); names must contain the pre-resolved nickname of callerPubkey.
	NotifyChannelUpdated(apiCtx *apicontext.ApiContext, callerPubkey, channelID, channelName string, allMuted bool, flags ChannelUpdateFlags, names map[string]string) error

	// NotifyAnnouncementPublished: when an announcement is published / edited (announcement set to non-empty),
	// it sends, inside the business transaction and on the author's behalf, the "announcement changed" event pre-built by the client and signed with the author's own (owner / admin) private key
	// to the Relay (the "eventList exception": the server relays a client-signed event).
	//
	// The event is already signed by the author (pubkey/id/sig non-empty); go-common publishOne skips Sign when Sig != ""
	// and delivers directly; the server does not parse kind/tags/content, verify the signature or re-sign (same convention as the API-012
	// inviteMembers eventList delegated sending). The audience is contained in the event's own tags and addressed by the Relay.
	//
	// Called only when "publishing / editing an announcement"; when deleting an announcement (passing "") / leaving it unchanged, the service does not call it (silently
	// sends no event). Failure semantics: PublishSync failure returns xerror.RelayPublishFailed
	// to trigger a rollback.
	NotifyAnnouncementPublished(apiCtx *apicontext.ApiContext, callerPubkey, channelID string, event modelreq.NostrEvent) error

	// NotifyOwnerTransferred is the API-006 accept-branch gray text (channelOwnerTransferred).
	//
	// kind=4001 gray-text event; content.type=channelOwnerTransferred; sent as a single event with p=channelID.
	// The text variants (original owner view / new owner view / other member view) are decided by the client based on
	// its own identity. activeMemberPubkeys is no longer used for fan-out; the parameter is kept for signature compatibility.
	// names must contain the pre-resolved nickname of toPubkey (the new channel owner's name).
	//
	// Called only in the accept branch; reject / cancel send no Relay gray text (by design).
	// Failure semantics: PublishSync failure returns xerror.RelayPublishFailed to trigger a rollback.
	NotifyOwnerTransferred(
		apiCtx *apicontext.ApiContext,
		channelID, fromPubkey, toPubkey string,
		activeMemberPubkeys []string,
		names map[string]string,
	) error

	// NotifyChannelDisbanded is the Relay gray text after API-009 disbands a channel (channelDissolved).
	//
	// kind=4001 gray-text event; content.type=channelDissolved; sent as a single event with p=channelID,
	// signed by the service pubkey. The text variants (operator view / other member view) are decided by the client based on its own
	// identity and its relation to the operator. names must contain the pre-resolved nickname of callerPubkey.
	//
	// Failure semantics: PublishSync failure returns xerror.RelayPublishFailed to trigger a rollback.
	NotifyChannelDisbanded(apiCtx *apicontext.ApiContext, callerPubkey, channelID string, names map[string]string) error
}
