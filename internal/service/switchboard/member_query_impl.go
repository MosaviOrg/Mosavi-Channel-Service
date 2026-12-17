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

// memberQueryNotifier is the Switchboard path implementation of the MemberQueryNotifier interface.
//
// It holds repo.MemberQueryRepository to look up the pubkey list of all channel members (updateMember
// audience=all channel members, including the user's own multiple devices); called after the transaction commits, and the repo uses the non-transactional read path.
type memberQueryNotifier struct {
	sb              SwitchboardClient
	memberQueryRepo repo.MemberQueryRepository
}

// NewMemberQueryNotifier constructs the F-domain Switchboard path Notifier.
//
// In production, fx injects the SwitchboardClient transport + repo.MemberQueryRepository;
// during ita tests fx.Decorate replaces the injected MemberQueryNotifier with a spy (business object
// layer), so this impl is bypassed in tests.
func NewMemberQueryNotifier(sb SwitchboardClient, memberQueryRepo repo.MemberQueryRepository) MemberQueryNotifier {
	return &memberQueryNotifier{sb: sb, memberQueryRepo: memberQueryRepo}
}

// NotifyAliasUpdated builds the single alias-update event and pushes it.
//
// event -- updateMember:
//
//	audience=ListActiveMemberPubkeys (all channel members, including the user's own multiple devices; the SDK routes naturally by pubkey
//	to the user's other devices)
//	data={memberList: [*member]} (only 1 entry, the user's own updated ChannelMember entry;
//	alias modification = one updateMember unit)
//
// Same wire shape as add-admin / remove-admin (action=updateMember + memberList only, without
// metadata; an alias change does not affect memberCount).
//
// No Relay gray-text event is sent (by design an alias change goes
// only through the Switchboard path, following the Discord server nickname change silent semantics).
//
// Failure semantics: if the audience query / Push fails, only logged (a push failure by the Pusher, at ERROR) and the rest continues; the committed transaction is not blocked.
func (n *memberQueryNotifier) NotifyAliasUpdated(apiCtx *apicontext.ApiContext, callerPubkey string, member *res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if member == nil {
		// The service layer should guarantee it is non-nil; return directly after a defensive log.
		logger.Warnf("%s NotifyAliasUpdated - member is nil, skipping push (caller=%s)",
			constants.LogPrefixService, logmask.Pubkey(callerPubkey))
		return nil
	}

	audience, err := n.memberQueryRepo.ListActiveMemberPubkeys(apiCtx, member.ChannelId)
	if err != nil {
		// Audience query failed: give up the updateMember push and only log; the committed transaction is unaffected.
		logger.Warnf("%s NotifyAliasUpdated - failed to get all channel members (updateMember skipped): %v", constants.LogPrefixService, err)
		return nil
	}
	if len(audience) == 0 {
		// Abnormal state: after a successful alias modification the channel has at least the caller; zero means a DB anomaly.
		logger.Warnf("%s NotifyAliasUpdated - all-members list of the channel is empty (channel=%s)", constants.LogPrefixService, member.ChannelId)
		return nil
	}

	msg := wireMessage{
		Action: "updateMember",
		Data:   updateMemberInner{MemberList: []res.ChannelMember{*member}},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.memberQueryNotifier: marshal updateMember: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, payload, ""); err != nil {
		logger.Debugf("%s NotifyAliasUpdated - updateMember Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}

// NotifyHiddenDisabled builds the single disable-hidden event and pushes it (audience = only the caller's own multiple devices).
//
// event -- updateMember:
//
//	audience=[callerPubkey] (only the user; the SDK routes by pubkey to the user's devices. Unlike
//	NotifyAliasUpdated's all channel members -- from other members' view hidden members were never visible, so no broadcast is needed)
//	data={memberList: [*member]} (the user's own ChannelMember entry after disabling hidden mode)
//
// Without metadata (hidden state does not affect memberCount); no Relay gray text is sent.
// Failure semantics: a Push failure is only logged (by the Pusher, at ERROR); the committed transaction is not blocked.
func (n *memberQueryNotifier) NotifyHiddenDisabled(apiCtx *apicontext.ApiContext, callerPubkey string, member *res.ChannelMember) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if member == nil {
		logger.Warnf("%s NotifyHiddenDisabled - member is nil, skipping push (caller=%s)",
			constants.LogPrefixService, logmask.Pubkey(callerPubkey))
		return nil
	}

	// audience = only the caller's own multiple devices (all channel members are not fetched).
	audience := []string{callerPubkey}

	msg := wireMessage{
		Action: "updateMember",
		Data:   updateMemberInner{MemberList: []res.ChannelMember{*member}},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.memberQueryNotifier: marshal updateMember: %w", err)
	}
	if err := n.sb.Push(apiCtx, audience, payload, ""); err != nil {
		logger.Debugf("%s NotifyHiddenDisabled - updateMember Push failed: %v", constants.LogPrefixService, err)
	}
	return nil
}
