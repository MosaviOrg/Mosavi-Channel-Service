package switchboard

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// ChannelUpdateFlags are the change-flag bits for channel info edits (triggered per field).
//
// service.Channel.UpdateChannel compares the values before and after UPDATE inside the transaction to compute each flag field by field;
// the Switchboard path (for both channel info edits and the mute-all switch)
// always sends a single updateMetadata event without depending on flag branches (any change syncs the full metadata),
// the flags field is kept to stay aligned with the Relay path (which derives the channelNameChanged /
// channelDescChanged / channelMuteAllEnabled / channelMuteAllDisabled gray-text branches by flag)
// in signature.
//
// A same-named struct is defined independently in the internal/service/relay package (duck typing; the fields are identical in both packages,
// the relay package has no AnnouncementChanged -- announcements are sent via eventList on the author's behalf, not as gray text);
// the service caller builds an instance of each package and passes it in. The two packages deliberately do not share a root-package definition, to avoid
// switchboard / relay importing each other and forming a dependency cycle.
type ChannelUpdateFlags struct {
	// NameChanged is params.Name != nil && *params.Name != ch.Name (the value before UPDATE).
	NameChanged bool
	// DescriptionChanged is params.Description != nil && *params.Description != ch.Description.
	DescriptionChanged bool
	// AvatarChanged is params.Avatar != nil && *params.Avatar != ch.AvatarURL.
	AvatarChanged bool
	// AnnouncementChanged is params.Announcement != nil && *params.Announcement != ch.Announcement.
	AnnouncementChanged bool
	// AllMutedChanged is params.AllMuted != nil && *params.AllMuted != ch.IsMuted.
	AllMutedChanged bool
}

// ChannelNotifier is the channel domain's Switchboard path push interface.
//
// It only handles the Switchboard path (data sync / list changes); Relay gray text and Push notifications are handled by the respective interfaces of
// internal/service/relay / internal/service/notification.
// See channel_impl.go for the implementation.
//
// callerPubkey is passed in explicitly by the caller (service.Channel.CreateChannel / UpdateChannel);
// it is used as the Switchboard audience unit (the creator's / operator's multiple devices; per the
// "multi-device sync" push principle, the SDK routes naturally by pubkey).
//
// Failure semantics: called after the transaction commits; a failure does not roll back the committed transaction; the caller
// only does log.Warn and does not return the error to the user.
type ChannelNotifier interface {
	// NotifyChannelCreated pushes via Switchboard after a channel is created
	// (createChannel event).
	//
	// Audience: the creator's multiple devices (a single caller pubkey entry; the SDK routes and dispatches to the devices).
	// The business side produces the payload: { action="createChannel", data:{ metadata, memberList } }
	// (the outermost { category="channel-chat", data: <payload> } visible to the frontend is wrapped automatically by
	// the SDK's SendForward; the business side does not wrap it again).
	NotifyChannelCreated(apiCtx *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error

	// NotifyChannelUpdated pushes via Switchboard after channel info is edited
	// (updateMetadata event).
	//
	// Audience: all channel members (including the caller's multiple devices, fetched via ListActiveMemberPubkeys).
	// The business side produces the payload: { action="updateMetadata", data:{ metadata } }
	// (metadata only, without memberList; change sync is at metadata granularity; the outer
	// { category, data } envelope is added by the SDK).
	//
	// Each field of flags is obtained by the service comparing the values before and after UPDATE; the Switchboard path currently
	// does not branch on flags (any change sends the same updateMetadata); the parameter is kept to align the signature with the Relay
	// path and to ease future per-field differentiated wire formats.
	NotifyChannelUpdated(apiCtx *apicontext.ApiContext, callerPubkey string, channel *res.Channel, flags ChannelUpdateFlags) error

	// NotifyOwnerTransferred is the shared entry for the five channel transfer states (builds the wire polymorphically by transfer.Status).
	//
	// The audience of transferOwner event 1 is always
	// "transferee + original channel owner (both sides' multiple devices)", uniform across the five states -- initiated (pending) / canceled (canceled) /
	// expired (expired) / accepted (accepted) / rejected (rejected) all push to the same audience. Callers:
	//   - initiate: service.ApplyChangeOwner (status=pending)
	//   - accept/reject/cancel: service.dispatchPush (API-006)
	//   - expire: cron.dispatchExpiredPush (status=expired)
	//
	// event 1 transferOwner (all five states): audience = receiver + sender's multiple devices, data=transfer.
	// event 2 updateMember (accepted only): audience = all channel members (activeMemberPubkeys),
	//   data.memberList = [new owner, original owner] ordered by pubkey ASC.
	//
	// memberList / activeMemberPubkeys are non-empty only in the accepted branch; pass nil for the other four states.
	// Failure semantics: if either event fails, only log it, without affecting delivery of the other; no error is returned to the service.
	NotifyOwnerTransferred(
		apiCtx *apicontext.ApiContext,
		transfer *res.ApplyChangeOwnerResponseData,
		fromPubkey string,
		memberList []res.ChannelMember,
		activeMemberPubkeys []string,
	) error

	// ResendPendingTransfer resends a single transferOwner(pending) when presence comes online
	// (EVENT-001).
	//
	// Difference from NotifyOwnerTransferred: this method **pushes to a single pubkey only** (the user who just came online),
	// not both sides -- presence is triggered per connection, and only the user coming online needs the banner restored; the other side has not reconnected
	// and needs no resend. data.Status is always "pending" (expired rows are already filtered by the repo SQL and never flow into this method).
	//
	// Audience = the targetPubkey passed in (the SDK routes naturally by pubkey to the online user's multiple devices).
	// Failure semantics: a read-only resend outside the transaction; on failure only log, no error returned (self-heals on the next reconnect).
	ResendPendingTransfer(apiCtx *apicontext.ApiContext, transfer *res.ApplyChangeOwnerResponseData, targetPubkey string) error

	// NotifyChannelDisbanded pushes via Switchboard after API-009 disbands a channel
	// (updateMetadata event with disbanded=true).
	//
	// event: updateMetadata (metadata.disbanded=true); audience = all original channel members
	// (ListActiveMemberPubkeys, the members active at the moment of disbanding; this interface does not touch channel_members,
	// so the set is stable). metadata is the post-disband snapshot passed in by the service; callerPubkey=the operator (owner,
	// already included in the all-members audience; multiple devices are routed naturally by pubkey).
	NotifyChannelDisbanded(apiCtx *apicontext.ApiContext, callerPubkey, channelID string, metadata *res.ChannelMetadata) error
}
