package switchboard

import (
	"encoding/json"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// wireMessage is the wire payload produced by the business side, corresponding to the Switchboard push scenario
// inner data structure:
//
//	{ "action": <action>, "data": <inner> }
//
// The outer envelope ({ "category": "channel-chat", "data": <wireMessage> }) is wrapped automatically by the SDK's
// SendForward (category = cfg.Category, configured as
// "channel-chat" in prod) -- the business side does not wrap it again, to avoid a double envelope in the downstream structure.
type wireMessage struct {
	Action string `json:"action"`
	Data   any    `json:"data"`
}

// createChannelInner is the data.data structure of the createChannel event (API-001).
type createChannelInner struct {
	Metadata   res.ChannelMetadata `json:"metadata"`
	MemberList []res.ChannelMember `json:"memberList"`
}

// updateChannelMetadataInner is the data.data structure of the channel-edit updateMetadata event (API-002)
// (metadata only, without memberList; same shape as the member domain's updateMetadata, but
// defined independently for C-domain readability).
type updateChannelMetadataInner struct {
	Metadata res.ChannelMetadata `json:"metadata"`
}

// channelNotifier is the Switchboard path implementation of the ChannelNotifier interface.
//
// It holds repo.ChannelRepository so that NotifyChannelUpdated can fetch the all-members audience
// (ListActiveMemberPubkeys); called after the transaction commits, and the repo uses the non-transactional read path.
type channelNotifier struct {
	sb          SwitchboardClient
	channelRepo repo.ChannelRepository
}

// NewChannelNotifier constructs the channel domain's Switchboard path Notifier.
//
// In production, fx injects *internal/pkg/switchboard.Pusher as the SwitchboardClient
// + repo.ChannelRepository; during ita tests fx.Decorate injects a spy implementation that records the wire
// payload for assertions.
func NewChannelNotifier(sb SwitchboardClient, channelRepo repo.ChannelRepository) ChannelNotifier {
	return &channelNotifier{sb: sb, channelRepo: channelRepo}
}

func (n *channelNotifier) NotifyChannelCreated(apiCtx *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	msg := wireMessage{
		Action: "createChannel",
		Data: createChannelInner{
			Metadata:   channel.Metadata,
			MemberList: channel.MemberList,
		},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.channelNotifier: marshal wire payload: %w", err)
	}

	if err := n.sb.Push(apiCtx, []string{callerPubkey}, payload, ""); err != nil {
		logger.Debugf("%s NotifyChannelCreated - Switchboard Push failed: %v", constants.LogPrefixService, err)
		return err
	}
	return nil
}

// NotifyChannelUpdated builds the single channel-edit updateMetadata event and pushes it.
//
// event -- updateMetadata:
//
//	audience=ListActiveMemberPubkeys (all channel members, including the caller; the caller's multiple devices are routed
//	naturally by pubkey)
//	data={metadata} (the updated channel metadata; the client refreshes the channel card locally by channelId;
//	any change to memberCount / name / description / avatar / announcement etc. is synced through the same wire)
//
// No branching on flags: the channel-edit contract only defines a single updateMetadata
// with audience=all channel members; any field change sends the same wire (same convention as the join updateMetadata / mute-all:
// same event shape, same audience). The flags parameter is currently not consumed; it is kept to align the signature with the
// Relay path and to ease future per-field differentiated wire formats.
//
// Failure semantics: if the audience query fails, only log and skip; if Push fails, only log; the committed transaction is not blocked.
func (n *channelNotifier) NotifyChannelUpdated(apiCtx *apicontext.ApiContext, callerPubkey string, channel *res.Channel, _ ChannelUpdateFlags) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if channel == nil {
		logger.Warnf("%s NotifyChannelUpdated - channel is nil, skipping push (caller=%s)",
			constants.LogPrefixService, logmask.Pubkey(callerPubkey))
		return nil
	}

	audience, err := n.channelRepo.ListActiveMemberPubkeys(apiCtx, channel.Metadata.ChannelId)
	if err != nil {
		// Audience query failed: give up the push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyChannelUpdated - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a successful edit the channel has at least the owner (who cannot be removed); zero means a DB anomaly.
		logger.Warnf("%s NotifyChannelUpdated - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channel.Metadata.ChannelId)
		return nil
	}

	msg := wireMessage{
		Action: "updateMetadata",
		Data:   updateChannelMetadataInner{Metadata: channel.Metadata},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.channelNotifier: marshal updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, payload, ""); err != nil {
		logger.Debugf("%s NotifyChannelUpdated - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// The updateMember wire data structure reuses updateMemberInner already defined in member_impl.go (shared within the package).

// NotifyOwnerTransferred is the Switchboard push implementation shared by the three API-006 states.
//
// accept: event 1 transferOwner(accepted), audience=receiver+sender;
//
//	event 2 updateMember, audience=all channel members (activeMemberPubkeys), data.memberList=the parameter.
//
// reject/cancel: only event 1 transferOwner(rejected|canceled), audience=receiver+sender.
// If either event fails, only log it, without affecting the other.
func (n *channelNotifier) NotifyOwnerTransferred(
	apiCtx *apicontext.ApiContext,
	transfer *res.ApplyChangeOwnerResponseData,
	fromPubkey string,
	memberList []res.ChannelMember,
	activeMemberPubkeys []string,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// ===== event 1: transferOwner wire shared by the three states (audience = receiver + sender's multiple devices) =====
	// The outer { category="channel-chat", data: <wireMessage> } is wrapped automatically by the SDK's SendForward
	// (removed the leftover business-side envelope).
	msg1 := wireMessage{
		Action: "transferOwner",
		Data:   transfer,
	}
	payload1, err := json.Marshal(msg1)
	if err != nil {
		return fmt.Errorf("switchboard.channelNotifier: marshal transferOwner wire: %w", err)
	}
	if err := n.sb.Push(apiCtx, []string{transfer.TargetPubkey, fromPubkey}, payload1, ""); err != nil {
		logger.Debugf("%s NotifyOwnerTransferred - event 1 transferOwner Push failed (channel=%s, status=%s): %v",
			constants.LogPrefixService, transfer.ChannelId, transfer.Status, err)
	}

	// ===== event 2: updateMember triggered only by accept (audience = all channel members) =====
	if transfer.Status == "accepted" && len(activeMemberPubkeys) > 0 {
		msg2 := wireMessage{
			Action: "updateMember",
			Data:   updateMemberInner{MemberList: memberList},
		}
		payload2, err := json.Marshal(msg2)
		if err != nil {
			return fmt.Errorf("switchboard.channelNotifier: marshal updateMember wire: %w", err)
		}
		if err := n.sb.Push(apiCtx, activeMemberPubkeys, payload2, ""); err != nil {
			logger.Debugf("%s NotifyOwnerTransferred - event 2 updateMember Push failed (channel=%s, audience %d people): %v",
				constants.LogPrefixService, transfer.ChannelId, len(activeMemberPubkeys), err)
		}
	}
	return nil
}

// ResendPendingTransfer resends a single transferOwner(pending) when presence comes online (EVENT-001).
//
// The wire has the same shape as event 1 of NotifyOwnerTransferred (action=transferOwner, data=transfer),
// the only difference being the audience -- this method pushes only to targetPubkey (the user coming online), excluding fromPubkey.
func (n *channelNotifier) ResendPendingTransfer(apiCtx *apicontext.ApiContext, transfer *res.ApplyChangeOwnerResponseData, targetPubkey string) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	msg := wireMessage{
		Action: "transferOwner",
		Data:   transfer,
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		// Marshaling a fixed structure does not actually fail; aligned with the interface convention "failure only logs, no return", to avoid callers silently swallowing the error.
		logger.Warnf("%s ResendPendingTransfer - marshal transferOwner(resend) wire failed (channel=%s applyId=%s): %v",
			constants.LogPrefixService, transfer.ChannelId, transfer.ApplyId, err)
		return nil
	}
	if err := n.sb.Push(apiCtx, []string{targetPubkey}, payload, ""); err != nil {
		logger.Debugf("%s ResendPendingTransfer - transferOwner(pending) resend Push failed (channel=%s applyId=%s pubkey=%s): %v",
			constants.LogPrefixService, transfer.ChannelId, transfer.ApplyId, logmask.Pubkey(targetPubkey), err)
	}
	return nil
}

// NotifyChannelDisbanded builds the single disband updateMetadata event and pushes it.
//
// audience=ListActiveMemberPubkeys (all original channel members, including the owner; disbanding does not touch channel_members,
// so the set is stable); data={metadata} (post-disband snapshot, disbanded=true). Same wire shape as NotifyChannelUpdated
// (action=updateMetadata); the client refreshes it locally by channelId into a disbanded card.
//
// Failure semantics: if metadata is nil / the audience query fails, only log and skip; if Push fails, only log; the committed transaction is not blocked.
func (n *channelNotifier) NotifyChannelDisbanded(apiCtx *apicontext.ApiContext, callerPubkey, channelID string, metadata *res.ChannelMetadata) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if metadata == nil {
		logger.Warnf("%s NotifyChannelDisbanded - metadata is nil, skipping push (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}

	audience, err := n.channelRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyChannelDisbanded - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: disbanding does not touch channel_members, so the all-members set includes at least the owner; zero means a DB anomaly.
		logger.Warnf("%s NotifyChannelDisbanded - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}

	msg := wireMessage{
		Action: "updateMetadata",
		Data:   updateChannelMetadataInner{Metadata: *metadata},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.channelNotifier: marshal disbanded updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, payload, ""); err != nil {
		logger.Debugf("%s NotifyChannelDisbanded - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	_ = callerPubkey // the operator is already included in the all-members audience (multi-device SDK routing); the wire does not list the operator separately
	return nil
}
