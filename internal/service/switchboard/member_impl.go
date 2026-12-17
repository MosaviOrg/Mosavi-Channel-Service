package switchboard

import (
	"encoding/json"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// memberJoinInner is the data.data structure of the memberJoin event (API-011 event 1).
// Same shape as createChannelInner ({metadata, memberList}) but with a different action; it is defined
// separately for readability.
type memberJoinInner struct {
	Metadata   res.ChannelMetadata `json:"metadata"`
	MemberList []res.ChannelMember `json:"memberList"`
}

// updateMetadataInner is the data.data structure of the join event 2 / generic
// updateMetadata action (metadata only, without memberList).
// Dedicated to join-type scenarios (join / invite); leave-type scenarios use updateMetadataMembersInner.
type updateMetadataInner struct {
	Metadata res.ChannelMetadata `json:"metadata"`
}

// updateMetadataMembersInner is the data.data structure of updateMetadata for the leave-type scenarios (quit / remove / block)
// Note: the leaver may be an
// admin, so the push carries the latest memberList of all owner+admin (must not be an empty array), to avoid the client's
// owner/admin view going stale. Same shape as memberJoinInner ({metadata, memberList}) but
// with different scenario semantics; defined separately for readability.
type updateMetadataMembersInner struct {
	Metadata   res.ChannelMetadata `json:"metadata"`
	MemberList []res.ChannelMember `json:"memberList"`
}

// memberQuitInner is the data.data structure of the memberQuit event (API-013 event 1).
// The leaver's multiple devices locally remove the channel conversation by channelId; member is the leaver's own ChannelMember
// object, for client display and local handling.
type memberQuitInner struct {
	ChannelId string            `json:"channelId"`
	Member    res.ChannelMember `json:"member"`
}

// memberRemoveInner is the data.data structure of the removeMember event (API-014 event 1).
// Same shape as memberQuitInner (channelId + member; the removed user's multiple devices locally
// remove the channel conversation by channelId, and member is the removed user's own object); defined separately for readability.
type memberRemoveInner struct {
	ChannelId string            `json:"channelId"`
	Member    res.ChannelMember `json:"member"`
}

// addBlockInner is the data.data structure of the addBlock event (API-017 event 1).
// It contains only the channelId literal (the blocked user's multiple devices locally remove the channel conversation by channelId and mark it blocked);
// same shape as memberQuitInner / memberRemoveInner; defined separately for readability.
type addBlockInner struct {
	ChannelId string `json:"channelId"`
}

// updateMemberInner is the data.data structure of `action=updateMember` in the add-admin / remove-admin scenarios
// (memberList only, without metadata; this scenario does not affect memberCount).
//
// Add admin: memberList is usually 1 entry = the latest member entry after the appointed user's role becomes admin (for a batch
// appointment, multiple entries, 1 per appointed user).
// Remove admin: memberList is usually 1 entry = the latest member entry after the revoked user's role becomes member (for a batch
// revocation, multiple entries, 1 per revoked user).
type updateMemberInner struct {
	MemberList []res.ChannelMember `json:"memberList"`
}

// memberNotifier is the Switchboard path implementation of the MemberNotifier interface.
//
// NotifyMemberJoined (join) is currently implemented; the other methods (Invited / Removed /
// Quit / AdminsAdded / AdminsRemoved) will be implemented in follow-up PRs.
//
// It holds repo.MemberRepository to look up the pubkey list of all channel members (the updateMetadata
// audience=all channel members); called after the transaction commits, and the repo uses the non-transactional read path.
type memberNotifier struct {
	sb         SwitchboardClient
	memberRepo repo.MemberRepository
}

// NewMemberNotifier constructs the M-domain Switchboard path Notifier.
//
// In production, fx injects the SwitchboardClient transport + repo.MemberRepository;
// during ita tests fx.Decorate replaces the injected MemberNotifier with a spy (cut at the business object
// layer), so this impl is bypassed in tests.
func NewMemberNotifier(sb SwitchboardClient, memberRepo repo.MemberRepository) MemberNotifier {
	return &memberNotifier{sb: sb, memberRepo: memberRepo}
}

// NotifyMemberJoined builds the two join events and pushes them.
//
// event 1 -- memberJoin:
//
//	audience=[callerPubkey] (the joiner's multiple devices, the SDK routes naturally by pubkey)
//	data={metadata, memberList} (completes the channel card on the joiner's side)
//
// event 2 -- updateMetadata:
//
//	audience=ListActiveMemberPubkeys (all channel members, including this joiner)
//	data={metadata} (syncs the memberCount change)
//
// Failure semantics: if any event fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked.
func (n *memberNotifier) NotifyMemberJoined(apiCtx *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// ===== event 1: memberJoin -> the joiner's multiple devices =====
	joinMsg := wireMessage{
		Action: "memberJoin",
		Data: memberJoinInner{
			Metadata:   channel.Metadata,
			MemberList: channel.MemberList,
		},
	}
	joinPayload, err := json.Marshal(joinMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal memberJoin: %w", err)
	}
	if err := n.sb.Push(apiCtx, []string{callerPubkey}, joinPayload, ""); err != nil {
		logger.Debugf("%s NotifyMemberJoined - memberJoin Push failed: %v", constants.LogPrefixService, err)
		// Continue to push event 2 (updateMetadata); the two events are handled independently.
	}

	// ===== event 2: updateMetadata -> all channel members =====
	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channel.Metadata.ChannelId)
	if err != nil {
		// Audience query failed: give up the updateMetadata push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyMemberJoined - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a successful join the channel has at least the caller; zero means a DB anomaly.
		logger.Warnf("%s NotifyMemberJoined - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channel.Metadata.ChannelId)
		return nil
	}
	metaMsg := wireMessage{
		Action: "updateMetadata",
		Data:   updateMetadataInner{Metadata: channel.Metadata},
	}
	metaPayload, err := json.Marshal(metaMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, metaPayload, ""); err != nil {
		logger.Debugf("%s NotifyMemberJoined - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyMembersInvited builds the two invitation events and pushes them.
//
// event 1 -- addMember:
//
//	audience=succeeded (the multiple devices of the invited "permission-free" invitees actually written successfully; the SDK routes
//	naturally by pubkey; each pubkey's own devices complete the channel card)
//	data={metadata, memberList}. memberList is taken from memberListByRecipient[pk] --
//	assembled by the service per the invitation self guarantee: the owner+admin subset + (when the invitee
//	is not in the subset) their own ChannelMember entry. The audience differs per person and the memberList differs per person, so
//	the corresponding list is taken per succeeded entry for a personalized Push (not a single broadcast).
//
// event 2 -- updateMetadata:
//
//	audience=ListActiveMemberPubkeys (all channel members, including the newly invited members)
//	data={metadata} (syncs the memberCount change)
//
// eventList is **not consumed** by this path: the Relay path passes the whole group through via relayNotifier.NotifyMembersInvited
// and publishes it; the signature of this method is kept in case this path derives a scenario in the future; currently a _ placeholder.
//
// Failure semantics: if any event fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked.
// When succeeded is empty the whole thing is skipped (the invitation validation stage already guarantees valid>0 before reaching the push path,
// but the check is kept defensively). If an invitee is missing from memberListByRecipient (a service assembly anomaly),
// skip that invitee's addMember and only log.
func (n *memberNotifier) NotifyMembersInvited(
	apiCtx *apicontext.ApiContext,
	callerPubkey string,
	channelID string,
	succeeded []string,
	_ []modelreq.NostrEvent,
	metadata *res.ChannelMetadata,
	memberListByRecipient map[string][]res.ChannelMember,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(succeeded) == 0 {
		// With no succeeded there is no need to send addMember (empty audience); also no metadata change to broadcast
		// (memberCount unchanged). Return directly after a defensive log.
		logger.Warnf("%s NotifyMembersInvited - succeeded is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}
	if metadata == nil {
		logger.Warnf("%s NotifyMembersInvited - metadata is nil, skipping push (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}

	// ===== event 1: addMember -> each invitee's multiple devices (per-recipient self guarantee) =====
	// memberList differs per person (the service has assembled the self guarantee), so each succeeded entry takes its own list
	// for a personalized Push; if a pk lacks a list (assembly anomaly), skip its addMember and only log.
	for _, pk := range succeeded {
		perList, ok := memberListByRecipient[pk]
		if !ok {
			logger.Warnf("%s NotifyMembersInvited - memberList of %s is missing, skipping its addMember (channel=%s)",
				constants.LogPrefixService, logmask.Pubkey(pk), channelID)
			continue
		}
		addMsg := wireMessage{
			Action: "addMember",
			Data: memberJoinInner{
				Metadata:   *metadata,
				MemberList: perList,
			},
		}
		addPayload, err := json.Marshal(addMsg)
		if err != nil {
			return fmt.Errorf("switchboard.memberNotifier: marshal addMember: %w", err)
		}
		if err := n.sb.Push(apiCtx, []string{pk}, addPayload, ""); err != nil {
			logger.Debugf("%s NotifyMembersInvited - addMember Push failed (recipient=%s): %v", constants.LogPrefixService, logmask.Pubkey(pk), err)
			// Continue pushing to the remaining invitees + event 2; each event is handled independently.
		}
	}

	// ===== event 2: updateMetadata -> all channel members (including this batch of new members) =====
	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the updateMetadata push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyMembersInvited - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a successful invitation the channel has at least caller + succeeded; zero means a DB anomaly.
		logger.Warnf("%s NotifyMembersInvited - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	metaMsg := wireMessage{
		Action: "updateMetadata",
		Data:   updateMetadataInner{Metadata: *metadata},
	}
	metaPayload, err := json.Marshal(metaMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, metaPayload, ""); err != nil {
		logger.Debugf("%s NotifyMembersInvited - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyMembersRemoved builds the two removal events and pushes them.
//
// event 1 -- removeMember:
//
//	audience=each removed user's own multiple devices (the SDK routes naturally by pubkey; the channel conversation is removed
//	locally by channelId). Personalized Push per removed user: data={channelId, member}, where member is
//	their own object; so it is not a single broadcast, but one is sent per removed entry.
//
// event 2 -- updateMetadata:
//
//	audience=ListActiveMemberPubkeys (all channel members; removed users are already detached and automatically not included)
//	data={metadata, memberList} (syncs the memberCount change + the latest owner/admin list,
//	a removed user may be an admin)
//
// Failure semantics: if any event fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked.
// When removed is empty the whole thing is skipped (the service layer's valid==0 -> 7606 already blocks it, but the check is kept defensively).
// When memberList is empty, event 2 is skipped (the contract forbids empty; sending metadata-only violates it), only log.
func (n *memberNotifier) NotifyMembersRemoved(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, removed []res.ChannelMember, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(removed) == 0 {
		// With no removed there is no need to send removeMember (empty audience), and no metadata change broadcast
		// (memberCount unchanged). Return directly after a defensive log.
		logger.Warnf("%s NotifyMembersRemoved - removed is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	// ===== event 1: removeMember -> each removed user's own multiple devices (per-recipient member) =====
	for _, m := range removed {
		removeMsg := wireMessage{
			Action: "removeMember",
			Data:   memberRemoveInner{ChannelId: channelID, Member: m},
		}
		removePayload, err := json.Marshal(removeMsg)
		if err != nil {
			return fmt.Errorf("switchboard.memberNotifier: marshal removeMember: %w", err)
		}
		if err := n.sb.Push(apiCtx, []string{m.Pubkey}, removePayload, ""); err != nil {
			logger.Debugf("%s NotifyMembersRemoved - removeMember Push failed (removed=%s): %v", constants.LogPrefixService, logmask.Pubkey(m.Pubkey), err)
			// Continue pushing to the remaining removed users + event 2; each event is handled independently.
		}
	}

	// ===== event 2: updateMetadata -> all channel members (removed users are already detached and naturally not included) =====
	if metadata == nil {
		logger.Warnf("%s NotifyMembersRemoved - metadata is nil, skipping updateMetadata (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	if len(memberList) == 0 {
		// Contract (leave-type updateMetadata): memberList must not be empty; if the owner/admin read-back
		// fails or the assembly is empty, this event is dropped, to avoid sending a metadata-only payload that violates the contract.
		logger.Warnf("%s NotifyMembersRemoved - memberList is empty, skipping updateMetadata (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the updateMetadata push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyMembersRemoved - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after removal the channel has at least the owner left (who cannot be removed); zero means a DB anomaly.
		logger.Warnf("%s NotifyMembersRemoved - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	metaMsg := wireMessage{
		Action: "updateMetadata",
		Data:   updateMetadataMembersInner{Metadata: *metadata, MemberList: memberList},
	}
	metaPayload, err := json.Marshal(metaMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, metaPayload, ""); err != nil {
		logger.Debugf("%s NotifyMembersRemoved - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyMemberQuit builds the two quit events and pushes them.
//
// event 1 -- memberQuit:
//
//	audience=[callerPubkey] (the leaver's multiple devices, the channel conversation is removed locally by channelId)
//	data={channelId, member} (member is the leaver's own object)
//
// event 2 -- updateMetadata:
//
//	audience=ListActiveMemberPubkeys (all channel members; the caller is already detached and automatically not included)
//	data={metadata, memberList} (syncs the memberCount change + the latest owner/admin list,
//	the leaver may be an admin)
//
// Failure semantics: if any event fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked.
// When memberList is empty, event 2 is skipped (the contract forbids empty; sending metadata-only violates it), only log.
//
// No Relay broadcast event is sent (by design the leave gray text is rendered only locally on the client).
func (n *memberNotifier) NotifyMemberQuit(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, member res.ChannelMember, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// ===== event 1: memberQuit -> the leaver's multiple devices =====
	quitMsg := wireMessage{
		Action: "memberQuit",
		Data:   memberQuitInner{ChannelId: channelID, Member: member},
	}
	quitPayload, err := json.Marshal(quitMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal memberQuit: %w", err)
	}
	if err := n.sb.Push(apiCtx, []string{callerPubkey}, quitPayload, ""); err != nil {
		logger.Debugf("%s NotifyMemberQuit - memberQuit Push failed: %v", constants.LogPrefixService, err)
		// Continue to push event 2 (updateMetadata); the two events are handled independently.
	}

	// ===== event 2: updateMetadata -> all channel members (the caller is already detached and naturally not included) =====
	if metadata == nil {
		logger.Warnf("%s NotifyMemberQuit - metadata is nil, skipping updateMetadata (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	if len(memberList) == 0 {
		// Contract (leave-type updateMetadata): memberList must not be empty; if the owner/admin read-back
		// fails or the assembly is empty, this event is dropped, to avoid sending a metadata-only payload that violates the contract.
		logger.Warnf("%s NotifyMemberQuit - memberList is empty, skipping updateMetadata (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the updateMetadata push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyMemberQuit - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// After leaving, the channel may have only the owner left (who cannot leave); the audience is then at least the owner;
		// zero is an abnormal state (a DB anomaly, or the channel has only the caller left but the owner-cannot-leave rule already blocks it), only log.
		logger.Warnf("%s NotifyMemberQuit - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	metaMsg := wireMessage{
		Action: "updateMetadata",
		Data:   updateMetadataMembersInner{Metadata: *metadata, MemberList: memberList},
	}
	metaPayload, err := json.Marshal(metaMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, metaPayload, ""); err != nil {
		logger.Debugf("%s NotifyMemberQuit - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyAdminsAdded builds the single add-admin event and pushes it.
//
// event -- updateMember:
//
//	audience=ListActiveMemberPubkeys (all channel members; appointing admins does not affect memberCount,
//	so this scenario has only 1 updateMember rather than the two events "targeted + all-members updateMetadata")
//	data={memberList: members} (members = the latest ChannelMember entries of the appointed users,
//	role=admin; a batch appointment yields multiple entries)
//
// Failure semantics: if any step fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked. When added is empty
// the whole thing is skipped (the service layer's validation stage already guarantees valid>0 before reaching the push path; the check is kept defensively).
//
// The text variants (3 perspectives: appointed user T / channel owner C / other members O) are distinguished by the client per the
// gray-text event contract (decided by the p tag + role relation); the server only sends
// 1 updateMember event with the same wire shape to all channel members (division of labour with the gray text channelAdminAdded:
// updateMember syncs the member list's dirty flag, while the gray text carries the text display).
func (n *memberNotifier) NotifyAdminsAdded(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, added []string, members []res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(added) == 0 {
		// With no added there is no need to send updateMember (memberList empty). Return directly after a defensive log.
		logger.Warnf("%s NotifyAdminsAdded - added is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}
	if len(members) == 0 {
		// The service layer should guarantee members has the same length as added; zero is a read-back failure fallback, only log and skip.
		logger.Warnf("%s NotifyAdminsAdded - members is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the updateMember push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyAdminsAdded - failed to get all channel members (updateMember skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a successful appointment the channel has at least caller(owner) + the appointed users; zero means a DB anomaly.
		logger.Warnf("%s NotifyAdminsAdded - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}

	msg := wireMessage{
		Action: "updateMember",
		Data:   updateMemberInner{MemberList: members},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMember: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, payload, ""); err != nil {
		logger.Debugf("%s NotifyAdminsAdded - updateMember Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyAdminsRemoved builds the single remove-admin event and pushes it.
//
// event -- updateMember:
//
//	audience=ListActiveMemberPubkeys (all channel members; revoking admins does not affect memberCount,
//	so this scenario has only 1 updateMember rather than the two events "targeted + all-members updateMetadata")
//	data={memberList: members} (members = the latest ChannelMember entries of the revoked users,
//	role=member; a batch revocation yields multiple entries)
//
// Failure semantics: if any step fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked. When removed is empty
// the whole thing is skipped (the service layer's validation stage already guarantees valid>0 before reaching the push path; the check is kept defensively).
//
// The text variants (3 perspectives: revoked user T / channel owner C / other members O) are distinguished by the client per the
// gray-text event contract (decided by the p tag + role relation); the server only sends
// 1 updateMember event with the same wire shape to all channel members (division of labour with the gray text channelAdminRemoved
// updateMember syncs the member list's dirty flag, while the gray text carries the text display).
func (n *memberNotifier) NotifyAdminsRemoved(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, removed []string, members []res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(removed) == 0 {
		// With no removed there is no need to send updateMember (memberList empty). Return directly after a defensive log.
		logger.Warnf("%s NotifyAdminsRemoved - removed is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}
	if len(members) == 0 {
		// The service layer should guarantee members has the same length as removed; zero is a read-back failure fallback, only log and skip.
		logger.Warnf("%s NotifyAdminsRemoved - members is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the updateMember push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyAdminsRemoved - failed to get all channel members (updateMember skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a successful revocation the channel has at least caller(owner) + the revoked users; zero means a DB anomaly.
		logger.Warnf("%s NotifyAdminsRemoved - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}

	msg := wireMessage{
		Action: "updateMember",
		Data:   updateMemberInner{MemberList: members},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMember: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, payload, ""); err != nil {
		logger.Debugf("%s NotifyAdminsRemoved - updateMember Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyMemberBlacklisted builds the two block events and pushes them.
//
// event 1 -- addBlock:
//
//	audience=blacklisted (the blocked users' multiple devices, the SDK routes naturally by pubkey; the channel conversation is
//	removed locally by channelId and marked blocked)
//	data={channelId} (the channel ID literal only, same shape as removeMember / memberQuit)
//
// event 2 -- updateMetadata:
//
//	audience=ListActiveMemberPubkeys (all channel members; blocked active members are already detached and automatically not included)
//	data={metadata, memberList} (syncs the memberCount change + the latest owner/admin list,
//	a blocked user may be an admin)
//
// Failure semantics: if any event fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked. When blacklisted
// is empty the whole thing is skipped (the service layer does not call this method when there is no valid target; the check is kept defensively).
// When memberList is empty, event 2 is skipped (the contract forbids empty; sending metadata-only violates it), only log.
// This interface has no Relay gray text (unlike removeMembers / addAdmins).
func (n *memberNotifier) NotifyMemberBlacklisted(apiCtx *apicontext.ApiContext, callerPubkey string, channelID string, blacklisted []string, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(blacklisted) == 0 {
		// With no blacklisted there is no need to send addBlock (empty audience), and no metadata change broadcast.
		logger.Warnf("%s NotifyMemberBlacklisted - blacklisted is empty, skipping push (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	// ===== event 1: addBlock -> the blocked users' multiple devices =====
	blockMsg := wireMessage{
		Action: "addBlock",
		Data:   addBlockInner{ChannelId: channelID},
	}
	blockPayload, err := json.Marshal(blockMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal addBlock: %w", err)
	}
	if err := n.sb.Push(apiCtx, blacklisted, blockPayload, ""); err != nil {
		logger.Debugf("%s NotifyMemberBlacklisted - addBlock Push failed: %v", constants.LogPrefixService, err)
		// Continue to push event 2 (updateMetadata); the two events are handled independently.
	}

	// ===== event 2: updateMetadata -> all channel members (blocked active members are already detached and naturally not included) =====
	if metadata == nil {
		logger.Warnf("%s NotifyMemberBlacklisted - metadata is nil, skipping updateMetadata (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	if len(memberList) == 0 {
		// Contract (leave-type updateMetadata): memberList must not be empty; if the owner/admin read-back
		// fails or the assembly is empty, this event is dropped, to avoid sending a metadata-only payload that violates the contract.
		logger.Warnf("%s NotifyMemberBlacklisted - memberList is empty, skipping updateMetadata (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	audience, err := n.memberRepo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		// Audience query failed: give up the updateMetadata push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyMemberBlacklisted - failed to get all channel members (updateMetadata skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a block the channel has at least the owner left (who cannot be blocked); zero means a DB anomaly.
		logger.Warnf("%s NotifyMemberBlacklisted - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, channelID)
		return nil
	}
	metaMsg := wireMessage{
		Action: "updateMetadata",
		Data:   updateMetadataMembersInner{Metadata: *metadata, MemberList: memberList},
	}
	metaPayload, err := json.Marshal(metaMsg)
	if err != nil {
		return fmt.Errorf("switchboard.memberNotifier: marshal updateMetadata: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, metaPayload, ""); err != nil {
		logger.Debugf("%s NotifyMemberBlacklisted - updateMetadata Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}
