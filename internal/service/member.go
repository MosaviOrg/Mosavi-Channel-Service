package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/alphabetic"
)

// Member is the M-domain member management use cases (API-011/012/014/015/016).
//
// Layering responsibility: business rules, pre-transaction checks (liveness / permission / count / blacklist / classification),
// cross-table transaction orchestration (writes inside DoTx + channel_audit_logs in the same transaction), pushes after the transaction commits
// (split by channel: the Switchboard channel is handled by sbNotifier, the Relay channel by relayNotifier,
// and a future Push channel will be handled by its own field).
type Member struct {
	subscriptions   *subscription.Manager
	memberRepo      repo.MemberRepository
	memberQueryRepo repo.MemberQueryRepository // F-domain query: InviteMembers requireApproval routing
	db              *infra.ChannelClient
	sbNotifier      sbnotifier.MemberNotifier    // Switchboard channel Notifier
	relayNotifier   relaynotifier.MemberNotifier // Relay channel Notifier
	nameResolver    relaynotifier.NameResolver   // pre-resolves the gray-text username outside the transaction
	// dependencies needed to expire a pending transfer when the transferee leaves (leaves / is kicked / is blacklisted) (aligned with ChannelTransfer).
	transferRepo  repo.ChannelTransferRepository    // fetch / expire pending transfers
	notifRepo     repo.NotificationRepository       // transfer notice status advance + red-dot collection
	notifNotifier sbnotifier.NotificationNotifier   // red-dot snapshot push (after the transaction)
	pushNotifier  pushnotifier.TransferPushNotifier // transfer-expired mobile push (after the transaction)
	// after the transferee leaving causes the transfer to expire, send a transferOwner(expired) status sync WS after the transaction.
	// Member's original sbNotifier is a MemberNotifier (member change channel) and cannot send transferOwner, so a separate ChannelNotifier is kept.
	transferSbNotifier sbnotifier.ChannelNotifier
	// when the invitee has "requires own approval" enabled, after sending the channel card DM event on their behalf, a private-chat Push is also sent.
	inviteCardPushNotifier pushnotifier.InviteCardPushNotifier
	Config                 model.Env
}

// NewMemberService constructs the Member service (fx driven; dependencies are all interfaces to ease test mocking).
func NewMemberService(
	memberRepo repo.MemberRepository,
	memberQueryRepo repo.MemberQueryRepository,
	db *infra.ChannelClient,
	sbNotifier sbnotifier.MemberNotifier,
	relayNotifier relaynotifier.MemberNotifier,
	nameResolver relaynotifier.NameResolver,
	transferRepo repo.ChannelTransferRepository,
	notifRepo repo.NotificationRepository,
	notifNotifier sbnotifier.NotificationNotifier,
	pushNotifier pushnotifier.TransferPushNotifier,
	transferSbNotifier sbnotifier.ChannelNotifier,
	inviteCardPushNotifier pushnotifier.InviteCardPushNotifier,
	cfg model.Env,
) *Member {
	return &Member{
		memberRepo:             memberRepo,
		memberQueryRepo:        memberQueryRepo,
		db:                     db,
		sbNotifier:             sbNotifier,
		relayNotifier:          relayNotifier,
		nameResolver:           nameResolver,
		transferRepo:           transferRepo,
		notifRepo:              notifRepo,
		notifNotifier:          notifNotifier,
		pushNotifier:           pushNotifier,
		transferSbNotifier:     transferSbNotifier,
		inviteCardPushNotifier: inviteCardPushNotifier,
		Config:                 cfg,
	}
}

// classifyDBError returns business errors (xerror) as is, and classifies other DB errors as 7502 (coding 005 template).
func classifyDBError(err error) error {
	if xerror.IsBusiness(err) {
		return err
	}
	return xerror.WithCause(xerror.DatabaseExecutionError, err)
}

// marshalPayload is the audit payload: the request body JSON re-serialized in structured form (not the raw bytes).
func marshalPayload(v any) (datatypes.JSON, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(b), nil
}

// =============================================================================
// API-011 joinChannel
// =============================================================================

// JoinChannel joins a channel (API-011).
//
// Flow (same pattern as the common locked liveness / role check, all inside the business transaction): (1) parameters were already parsed and validated by the controller ->
// (2) business transaction (locked liveness check 0a + blacklist 0b + count / existing / MaxSeq 0c + UPSERT member + UPSERT role trait + audit) ->
// (3) read back and assemble Channel (owner + admin) -> (4) push after the transaction commits (Switchboard is implemented in this phase).
//
// Business validation failures (7603 / 7620 / 7621 / 7625 / 7626) return *xerror.Error to trigger a DoTx rollback (no writes),
// returned as is by classifyDBError; same contract as the AddAdmins / RemoveAdmins template.
func (s *Member) JoinChannel(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.JoinChannelParams,
	callerPubkey string,
) (*res.Channel, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("JoinChannel - audit payload serialization failed: %w", err))
	}

	memberLevel := memberTraitLevel
	auditChannelID := channelID
	var ch *modelgorm.Channel
	var finalHiddenOut bool // the caller's final hidden state computed inside the transaction, used by Relay gray text to pick the content.type branch
	// Pre-resolve the gray-text username before the transaction (only the PublishSync external IO remains inside the lock).
	names := s.nameResolver.ResolveNames(apiCtx, []string{callerPubkey})

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// ===== 0a locked liveness check: not found / disbanded -> 7603 ChannelNotFound =====
		c, e := s.memberRepo.GetActiveChannelByIDWithLockTx(tx, channelID)
		if e != nil {
			return stepErr(e, "JoinChannel - locked liveness check failed")
		}
		if c == nil {
			return xerror.ChannelNotFoundLink
		}
		ch = c

		// ===== 0b blacklist: hit -> 7620 =====
		blacklisted, e := s.memberRepo.IsBlacklistedTx(tx, channelID, callerPubkey)
		if e != nil {
			return stepErr(e, "JoinChannel - blacklist query failed")
		}
		if blacklisted {
			return xerror.AlreadyBlacklisted
		}

		// ===== 0c count + existing row: (active+1) > member_limit -> 7621 (strictly `>`) =====
		sysCfg, e := s.memberRepo.GetSystemConfigTx(tx)
		if e != nil {
			return stepErr(e, "JoinChannel - system_config query failed")
		}
		if sysCfg == nil || sysCfg.MemberLimit < 1 {
			return xerror.WithCause(xerror.InternalServerError, errors.New("JoinChannel - system_config invalid or missing"))
		}
		activeCount, e := s.memberRepo.CountActiveMembersTx(tx, channelID)
		if e != nil {
			return stepErr(e, "JoinChannel - active member count query failed")
		}
		existing, e := s.memberRepo.GetMemberTx(tx, channelID, callerPubkey)
		if e != nil {
			return stepErr(e, "JoinChannel - member status query failed")
		}
		// an already active member (left_at IS NULL) joining again is always rejected - when the same account joins again
		// from multiple devices, this avoids silently overwriting the hidden identity already established by another device with this call's is_hidden. It returns after 0c and
		// before writing, so the transaction rolls back, nothing is persisted and no push is sent. Reactivation (left_at non-null) is not included;
		// it recomputes and overwrites is_hidden as usual (CASE-004/013 state machine loop stays closed).
		alreadyActive := existing != nil && existing.LeftAt == nil
		if alreadyActive {
			return xerror.AlreadyJoined
		}
		// ===== 0d joinable: a channel with is_joinable = false cannot be joined by oneself (7626); people get in only
		// through members/invite. Checked before the capacity so that the answer does not depend on the member count. =====
		if !ch.IsJoinable {
			return xerror.ChannelNotJoinable
		}
		if activeCount+1 > sysCfg.MemberLimit {
			return xerror.MemberCapacityFull
		}

		// ===== hidden state computation (after 0a/0b/0c pass, before writing, inside the same transaction) =====
		finalHidden := ch.DefaultAnonymous || (params.IsHidden != nil && *params.IsHidden)
		finalHiddenOut = finalHidden

		// ===== channel_seq: first INSERT takes MaxChannelSeqTx+1 (same transaction, eliminates TOCTOU);
		// reactivation keeps the original value (UPSERT does not include it in the update columns) =====
		var nextSeq int
		if existing == nil {
			maxSeq, e := s.memberRepo.MaxChannelSeqTx(tx, channelID)
			if e != nil {
				return stepErr(e, "JoinChannel - max sequence query failed")
			}
			nextSeq = maxSeq + 1
		} else {
			nextSeq = existing.ChannelSeq
		}

		// ===== step 1 UPSERT member + step 2 UPSERT role trait + step 3 audit =====
		memberRow := &modelgorm.ChannelMember{
			ChannelID:  channelID,
			Pubkey:     callerPubkey,
			ChannelSeq: nextSeq,
			IsHidden:   finalHidden,
			Alias:      "", // empty on first INSERT; reactivation is not in the UPSERT update columns (alias is not overwritten)
		}
		// Already-active members were rejected above by AlreadyJoined; reaching here can only mean a first join
		// (existing == nil) or a reactivation after leaving (left_at non-null); both go through UpsertMemberTx
		// to refresh joined_at (reactivation: "UPDATE left_at=NULL + recompute is_hidden").
		if e := s.memberRepo.UpsertMemberTx(tx, memberRow); e != nil {
			return e
		}
		traitRow := &modelgorm.ChannelMemberTrait{
			ChannelID:      channelID,
			Pubkey:         callerPubkey,
			TraitCategory:  "role",
			TraitType:      "member",
			TraitLevel:     &memberLevel,
			OperatorPubkey: callerPubkey, // join: operator = the joiner themselves
		}
		if e := s.memberRepo.UpsertRoleTraitTx(tx, traitRow); e != nil {
			return e
		}
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathJoinChannel,
			Payload:        payload,
		}
		if e := s.memberRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}

		// ===== Relay gray text (delivered synchronously inside the transaction, rolled back on failure) =====
		// channelPreviewJoined / channelPreviewJoinedAnon branch by finalHiddenOut; after the frontend receives
		// the Switchboard notification it pulls the gray text from relay, so it must be atomically consistent with the join write.
		if e := s.relayNotifier.NotifyMemberJoined(apiCtx, callerPubkey, finalHiddenOut, channelID, names); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	membershipChanged(s.subscriptions, []string{callerPubkey}, "")

	// ===== read back and assemble Channel (memberCount derived by COUNT; memberList = owner+admin+caller self fill-in) =====
	result, err := s.assembleChannel(apiCtx, ch, callerPubkey)
	if err != nil {
		return nil, err
	}

	// ===== Switchboard push after the transaction commits (Relay gray text was already delivered synchronously inside the transaction) =====
	// Switchboard channel: multi-device list sync for the joiner + metadata update for all channel members.
	if pErr := s.sbNotifier.NotifyMemberJoined(apiCtx, callerPubkey, result); pErr != nil {
		logger.Debugf("%s JoinChannel - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
	}
	return result, nil
}

// assembleChannel reads back and assembles the Channel response: metadata + memberList (owner+admin+caller self fill-in).
// if the caller is an ordinary member (not in the owner+admin subset), merge the caller in - guarantees the caller is always in
// the response memberList.
// memberList subset ordering follows API-024 - keeps the role section order owner->admin->member, and within a section orders by
// AlphabeticIndex (effective-name group + romaji + pubkey fallback); this path has no caller UI lang input, so there is no pinned layer.
func (s *Member) assembleChannel(apiCtx *apicontext.ApiContext, ch *modelgorm.Channel, callerPubkey string) (*res.Channel, error) {
	memberCount, err := s.memberRepo.CountActiveMembers(apiCtx, ch.ID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannel - memberCount derivation failed: %w", err))
	}
	linkCode, err := s.memberRepo.GetLinkCodeByChannelID(apiCtx, ch.ID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannel - linkCode read-back failed: %w", err))
	}
	rows, err := s.memberRepo.ListAdminAndOwnerMembers(apiCtx, ch.ID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannel - owner/admin read-back failed: %w", err))
	}
	buf := make([]sortableMember, 0, len(rows)+1)
	callerInList := false
	for _, m := range rows {
		if m.Pubkey == callerPubkey {
			callerInList = true
		}
		buf = append(buf, sortableMember{
			member: res.ChannelMember{
				ChannelId: ch.ID,
				Pubkey:    m.Pubkey,
				Role:      m.Role,
				IsHidden:  m.IsHidden,
				JoinedAt:  m.JoinedAt,
				Alias:     m.Alias,
				UpdatedAt: m.UpdatedAt,
			},
			aliasRomaji: m.AliasRomaji,
			aliasGroup:  m.AliasGroup,
		})
	}
	// memberList self guarantee: when the caller is not in the owner+admin
	// subset (i.e. an ordinary member), merge the caller in. The caller must be an active member (guaranteed by the join flow).
	if !callerInList {
		callerMember, err := s.memberRepo.GetMember(apiCtx, ch.ID, callerPubkey)
		if err != nil {
			return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannel - caller self row read-back failed: %w", err))
		}
		if callerMember != nil && callerMember.LeftAt == nil {
			buf = append(buf, sortableMember{
				member: res.ChannelMember{
					ChannelId: ch.ID,
					Pubkey:    callerPubkey,
					Role:      "member",
					IsHidden:  callerMember.IsHidden,
					JoinedAt:  callerMember.JoinedAt.UnixMilli(),
					Alias:     callerMember.Alias,
					UpdatedAt: callerMember.UpdatedAt.UnixMilli(),
				},
				aliasRomaji: callerMember.AliasRomaji,
				aliasGroup:  callerMember.AliasGroup,
			})
		}
	}
	// backfill name/avatar + fetch the username precomputed key (fall back when there is no alias), then sort by AlphabeticIndex
	// (keeps the role section order + group/romaji/pubkey within a section, same contract as API-024; the read path takes the precomputed columns directly, no on-the-fly computation).
	memberList := finalizeMemberList(apiCtx, s.db, buf)
	return &res.Channel{
		Metadata: res.ChannelMetadata{
			ChannelId:           ch.ID,
			Name:                ch.Name,
			Description:         ch.Description,
			Avatar:              ch.AvatarURL,
			Announcement:        ch.Announcement,
			MemberCount:         memberCount,
			PublicSearchEnabled: ch.IsSearchable,
			AllMuted:            ch.IsMuted,
			Disbanded:           ch.DeletedAt != nil,
			CreatedAt:           ch.CreatedAt.UnixMilli(),
			UpdatedAt:           ch.UpdatedAt.UnixMilli(),
			LinkCode:            linkCode,
		},
		MemberList: memberList,
	}, nil
}

// sortableMember is the carrier for subset sorting: res member + its alias precomputed key (without an alias, sorting falls back to the username key).
type sortableMember struct {
	member      res.ChannelMember
	aliasRomaji string
	aliasGroup  string
}

// finalizeMemberList backfills name/avatar, fetches the username precomputed key, then sorts by AlphabeticIndex and outputs the final memberList
// (shared by assembleChannel / assembleChannelWithRoleMembers). The ordering matches API-024: role section
// owner->admin->member -> within a section effective name (alias_* first, otherwise mv username name_*) group/romaji -> pubkey fallback.
// The read path takes the precomputed columns directly and does not call alphabetic.Convert.
func finalizeMemberList(apiCtx *apicontext.ApiContext, db *infra.ChannelClient, buf []sortableMember) []res.ChannelMember {
	ptrs := make([]*res.ChannelMember, len(buf))
	pubkeys := make([]string, len(buf))
	for i := range buf {
		ptrs[i] = &buf[i].member
		pubkeys[i] = buf[i].member.Pubkey
	}
	fillMemberProfilePtrs(apiCtx, db, ptrs...)

	// Members without an alias fall back to the mv username key for sorting; best-effort: on failure leave empty -> degrades to the '?' group + pubkey (does not block the response).
	nameKeys, err := repo.GetUserNameSortKeysByPubkeys(apiCtx, db, pubkeys)
	if err != nil {
		log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId()).
			Warnf("%s finalizeMemberList - username sort key query failed (members without alias degrade in sorting): %v", constants.LogPrefixService, err)
		nameKeys = map[string]repo.UserNameSortKey{}
	}

	slices.SortStableFunc(buf, func(a, b sortableMember) int {
		return strings.Compare(memberSortKey(a, nameKeys), memberSortKey(b, nameKeys))
	})

	memberList := make([]res.ChannelMember, len(buf))
	for i := range buf {
		memberList[i] = buf[i].member
	}
	return memberList
}

// memberSortKey is the AlphabeticIndex sort key of a single member: effective name group/romaji/original = COALESCE(alias_*, user name_*),
// same contract as the API-024 SQL groupExpr/romajiExpr/originalExpr (the original-name section implements a code point tie-break).
func memberSortKey(sm sortableMember, nameKeys map[string]repo.UserNameSortKey) string {
	nk := nameKeys[sm.member.Pubkey]
	group := sm.aliasGroup
	if group == "" {
		group = nk.NameGroup
	}
	if group == "" {
		group = alphabetic.GroupOther
	}
	romaji := sm.aliasRomaji
	if romaji == "" {
		romaji = nk.NameRomaji
	}
	// The code point tie-break uses the effective original name: alias first, otherwise the username (member.Name, already backfilled by finalizeMemberList).
	original := sm.member.Alias
	if original == "" {
		original = sm.member.Name
	}
	return alphabetic.SortKey(memberRoleRank(sm.member.Role), group, romaji, original, sm.member.Pubkey)
}

// memberRoleRank is the role section order: owner(0) -> admin(1) -> member(2), consistent with API-024 roleSection.
func memberRoleRank(role string) int {
	switch role {
	case "owner":
		return 0
	case "admin":
		return 1
	default:
		return 2
	}
}

// =============================================================================
// API-012 inviteMembers
// =============================================================================

// requireActiveNonBlockedMemberTx confirms inside the transaction that the caller is an active member
// (channel_members.left_at IS NULL) and not on the channel blacklist. Leaving, removal and blacklisting also delete the
// role trait, so the common role check usually rejects these callers already; this second check reads the member row
// and the blacklist so that it does not depend on the tables staying consistent.
// Not satisfied -> xerror.NotChannelMember (7640); query errors are returned as is.
func (s *Member) requireActiveNonBlockedMemberTx(tx *gorm.DB, channelID, callerPubkey string) error {
	m, err := s.memberRepo.GetMemberTx(tx, channelID, callerPubkey)
	if err != nil {
		return err
	}
	if m == nil || m.LeftAt != nil {
		return xerror.NotChannelMember
	}
	blocked, err := s.memberRepo.IsBlacklistedTx(tx, channelID, callerPubkey)
	if err != nil {
		return err
	}
	if blocked {
		return xerror.NotChannelMember
	}
	return nil
}

// InviteMembers invites members (API-012).
//
// Flow (same pattern as the common locked liveness / role check, all inside the business transaction): (1) parameters were already parsed and validated by the controller ->
// (2) business transaction (locked liveness check 0a + quota 0b + blacklist/membership classification 0c + requireApproval routing +
// batch UPSERT member + UPSERT role trait + audit + Relay gray text/eventList delivered inside the transaction) ->
// (3) after the transaction commits, Switchboard pushes the succeeded[] invitees.
//
// Routing contract: the server does not parse the eventList content; requireApproval is checked by the server itself from
// mosavi_user.user_profile (on query failure it degrades to all-exempt); the whole eventList
// is passed through Relay and sent on their behalf inside the transaction.
// Business validation failures return *xerror.Error to trigger a DoTx rollback (no writes), returned as is by classifyDBError.
func (s *Member) InviteMembers(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.InviteMembersParams,
	callerPubkey string,
) (*res.BatchMemberResult, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	// eventList may only hold channel-card DMs signed by the inviter (the design: signed with the inviter's private key).
	// Every pubkey must equal the caller; the relay verifies the signatures when they are published (an invalid one makes
	// PublishSync fail and the whole invitation is rolled back).
	if params.EventList != nil {
		for i, ev := range *params.EventList {
			if ev.Pubkey != callerPubkey {
				suspiciousRequests.Warnf(logger, "%s InviteMembers - eventList[%d] is not signed by the caller, rejected (channel=%s)",
					constants.LogPrefixService, i, channelID)
				return nil, xerror.RequestParamsValidateError
			}
		}
	}

	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("InviteMembers - audit payload serialization failed: %w", err))
	}

	uniq := dedupPreserveOrder(params.Pubkeys)
	// Pre-resolve the gray-text username before the transaction (only one external IO, PublishSync, remains under the lock). The candidate invitee
	// superset + caller are resolved once, and NotifyMembersInvited inside the transaction takes what it needs according to the actually invited.
	names := s.nameResolver.ResolveNames(apiCtx, append(append([]string{}, uniq...), callerPubkey))
	result := &res.BatchMemberResult{Succeeded: []string{}, Failed: []res.FailedItem{}}
	memberLevel := memberTraitLevel
	auditChannelID := channelID
	var invited []string
	var hasPending bool                  // this batch contains an invitee who "requires approval" (defect 2), passed to the gray text hasPending
	var metaSnapshot res.ChannelMetadata // metadata after the operation computed inside the transaction, assigned to result.Metadata after the transaction succeeds
	var approvedSet map[string]bool      // set of those who enabled approval (queried inside the transaction, used after it to trigger the private-chat push)

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// ===== 0a locked liveness check + caller membership =====
		// Not found / disbanded -> 7603 ChannelNotFound.
		// The caller is not an active member of this channel (no role trait / left / removed / blacklisted) -> 7640
		// NotChannelMember, nothing is written. Inviting does not depend on the role: a channel has no "only admins may
		// invite" setting, and the invite entry (channel members "+") and its prerequisite contacts API (API-029) are open
		// to every member.
		ch, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, memberTraitLevel, s.memberRepo)
		if e != nil {
			if e != xerror.ChannelNotFound && e != xerror.PermissionDenied {
				logger.Debugf("%s InviteMembers - locked liveness check / caller role query failed: %v", constants.LogPrefixService, e)
			}
			return RemapChannelRoleErr(e, xerror.ChannelNotFound, xerror.NotChannelMember)
		}
		if e := s.requireActiveNonBlockedMemberTx(tx, channelID, callerPubkey); e != nil {
			if e != xerror.NotChannelMember {
				logger.Debugf("%s InviteMembers - caller membership / blacklist query failed: %v", constants.LogPrefixService, e)
			}
			return e
		}

		// ===== 0b quota: remaining joinable = member_limit - active count =====
		sysCfg, e := s.memberRepo.GetSystemConfigTx(tx)
		if e != nil {
			return stepErr(e, "InviteMembers - system_config query failed")
		}
		if sysCfg == nil || sysCfg.MemberLimit < 1 {
			return xerror.WithCause(xerror.InternalServerError, errors.New("InviteMembers - system_config invalid or missing"))
		}
		activeCount, e := s.memberRepo.CountActiveMembersTx(tx, channelID)
		if e != nil {
			return stepErr(e, "InviteMembers - active member count query failed")
		}

		// ===== 0c classification: dedupe -> blacklisted (isBlocked) / already a member (already_member) -> failed =====
		blacklisted, e := s.memberRepo.ListBlacklistedTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "InviteMembers - blacklist query failed")
		}
		activeSet, e := s.memberRepo.ListActivePubkeysTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "InviteMembers - membership query failed")
		}

		result.Failed = result.Failed[:0]
		valid := make([]string, 0, len(uniq))
		for _, pk := range uniq {
			if _, ok := blacklisted[pk]; ok {
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonIsBlocked})
				continue
			}
			if _, ok := activeSet[pk]; ok {
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonAlreadyMember})
				continue
			}
			valid = append(valid, pk)
		}

		// Error classification order (step 0c, "specific first, then general"):
		// first valid==0 -> 7623 (all invalid), then valid>0 && remaining<len(valid) -> 7622 (not enough quota).
		if len(valid) == 0 {
			return xerror.AllInviteesInvalid
		}

		// ===== requireApproval routing (defect 2): the server checks mosavi_user.user_profile itself
		// (default false), does not parse eventList =====
		//   - approval exempt (false) -> the member is written this time, goes into succeeded, takes quota;
		//   - approval required (true) -> the member is not written (the DM card is passed through via eventList, waiting for them to join via API-011),
		//     goes into neither succeeded nor failed; hasPending is set to true accordingly, and the gray text tells the other invitees that approval is pending.
		// requireApproval is a best-effort preference query (same source and contract as the name/avatar
		// backfill from mosavi_user.user_profile): on query failure it degrades to everyone approval-exempt (falls back to direct write, same as the old behaviour),
		// and does not block the invitation.
		approvals, e := s.memberQueryRepo.GetRequireApprovals(apiCtx, valid)
		if e != nil {
			logger.Warnf("%s InviteMembers - requireApproval query failed, degrading to all approval-exempt: %v", constants.LogPrefixService, e)
			approvals = nil
		}
		noApproval := make([]string, 0, len(valid))
		for _, pk := range valid {
			if approvals[pk] {
				hasPending = true
				continue
			}
			noApproval = append(noApproval, pk)
		}
		approvedSet = approvals // after the transaction, used to check whether the DM event p tag belongs to someone who enabled approval

		// Quota is only checked for approval-exempt members actually written (those requiring approval do not join this time and take no quota).
		remaining := sysCfg.MemberLimit - activeCount
		if remaining < len(noApproval) {
			// The two %s of the entry (limit / addable) are supplied by the runtime values here
			return xerror.InviteCapacityInsufficient.WithArgs(sysCfg.MemberLimit, remaining)
		}

		// ===== write: batch UPSERT member + role trait + audit (approval-exempt members only) =====
		maxSeq, e := s.memberRepo.MaxChannelSeqTx(tx, channelID)
		if e != nil {
			return stepErr(e, "InviteMembers - max sequence query failed")
		}
		seq := maxSeq
		for _, pk := range noApproval {
			seq++
			memberRow := &modelgorm.ChannelMember{
				ChannelID:  channelID,
				Pubkey:     pk,
				ChannelSeq: seq,                 // first INSERT takes the next sequence; reactivation UPSERT does not update this column
				IsHidden:   ch.DefaultAnonymous, // the invitee has no isHidden entry of their own, follow the channel default
				Alias:      "",
			}
			if e := s.memberRepo.UpsertMemberTx(tx, memberRow); e != nil {
				return e
			}
			traitRow := &modelgorm.ChannelMemberTrait{
				ChannelID:      channelID,
				Pubkey:         pk,
				TraitCategory:  "role",
				TraitType:      "member",
				TraitLevel:     &memberLevel,
				OperatorPubkey: callerPubkey, // invite: operator = the inviter
			}
			if e := s.memberRepo.UpsertRoleTraitTx(tx, traitRow); e != nil {
				return e
			}
		}
		// The eventList pass-through sent on behalf inside the transaction is in NotifyMembersInvited below.
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathInviteMembers,
			Payload:        payload,
		}
		if e := s.memberRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}

		// ===== 4 compute the response metadata inside the transaction (after-operation state; read linkCode in the same transaction) =====
		// Count after the UPSERT completes to get the active count after the invitation (+len(noApproval)).
		activeAfter, e := s.memberRepo.CountActiveMembersTx(tx, channelID)
		if e != nil {
			return stepErr(e, "InviteMembers - metadata active member count query failed")
		}
		linkCode, e := s.memberRepo.GetLinkCodeByChannelIDTx(tx, channelID)
		if e != nil {
			return stepErr(e, "InviteMembers - metadata linkCode query failed")
		}
		metaSnapshot = buildChannelMetadata(ch, activeAfter, linkCode)

		invited = noApproval

		// ===== Relay gray text + eventList pass-through (delivered synchronously inside the transaction, rolled back on failure) =====
		// Server-side gray text channelInviteesJoined (audience = all channel members) + the whole client pre-signed eventList
		// (both are delivered inside the transaction); if any delivery fails the whole invitation is rolled back.
		if e := s.relayNotifier.NotifyMembersInvited(apiCtx, callerPubkey, channelID, invited, hasPending, *params.EventList, names); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	membershipChanged(s.subscriptions, invited, "")

	result.Succeeded = invited
	result.Metadata = &metaSnapshot

	// ===== push after the transaction commits (triggered per channel; failures do not roll back the committed transaction) =====
	// Switchboard channel: addMember for the invitees' multiple devices + updateMetadata for all channel members
	// as separate events. The invitation event contract requires the memberList of addMember
	// to satisfy the self guarantee: by default the owner+admin subset; an invitee (an ordinary member, not in that
	// subset) needs their own ChannelMember entry appended at the end of their own payload. The audience differs per person, so
	// memberListByRecipient is assembled per invitee (same origin as the single-audience self fill-in in assembleChannel,
	// here filled in per person for multiple audiences):
	//   - subset: ListAdminAndOwnerMembers (same contract as API-001 / API-011)
	//   - own row: ListMembersByPubkeysAsMemberWithRole (the invitee's role=member view)
	// Subset read-back failure -> give up the Switchboard push (log only, Relay unaffected); own-row read-back failure
	// -> degrades to each invitee getting only the subset (self guarantee temporarily missing, log only, not blocking).
	var sbMemberListByRecipient map[string][]res.ChannelMember
	if len(invited) > 0 {
		subsetRows, lerr := s.memberRepo.ListAdminAndOwnerMembers(apiCtx, channelID)
		if lerr != nil {
			logger.Warnf("%s InviteMembers - owner/admin read-back failed (Switchboard skipped): %v", constants.LogPrefixService, lerr)
		} else {
			subset := memberWithRolesToChannelMembers(channelID, subsetRows)
			fillMemberProfiles(apiCtx, s.db, subset)
			inSubset := make(map[string]struct{}, len(subset))
			for _, m := range subset {
				inSubset[m.Pubkey] = struct{}{}
			}
			selfByPubkey := make(map[string]res.ChannelMember)
			if selfRows, serr := s.memberRepo.ListMembersByPubkeysAsMemberWithRole(apiCtx, channelID, invited); serr != nil {
				logger.Warnf("%s InviteMembers - invitee own-row read-back failed (self guarantee degrades to subset only): %v", constants.LogPrefixService, serr)
			} else {
				selfList := memberWithRolesToChannelMembers(channelID, selfRows)
				fillMemberProfiles(apiCtx, s.db, selfList)
				for _, m := range selfList {
					selfByPubkey[m.Pubkey] = m
				}
			}
			sbMemberListByRecipient = make(map[string][]res.ChannelMember, len(invited))
			for _, pk := range invited {
				// Default subset; if the invitee is not in the subset and their own row was read back -> append their own entry at the end (self guarantee).
				// Build a new slice to avoid rewriting the shared subset underlying array.
				list := subset
				if _, in := inSubset[pk]; !in {
					if self, ok := selfByPubkey[pk]; ok {
						list = append(append(make([]res.ChannelMember, 0, len(subset)+1), subset...), self)
					}
				}
				sbMemberListByRecipient[pk] = list
			}
		}
	}

	// Relay gray text + eventList pass-through were already delivered synchronously inside the transaction (rolled back on failure); here only after the transaction
	// commits is Switchboard sent (best-effort, failures do not roll back the committed transaction).
	// Switchboard channel: multi-device list sync for the invitees + metadata update for all channel members.
	if sbMemberListByRecipient != nil {
		if pErr := s.sbNotifier.NotifyMembersInvited(apiCtx, callerPubkey, channelID, invited, *params.EventList, &metaSnapshot, sbMemberListByRecipient); pErr != nil {
			logger.Debugf("%s InviteMembers - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}

	// after an invitee who enabled approval receives the channel card DM event sent on their behalf, a private-chat Push is also sent.
	// Iterate the eventList uploaded by the client (containing only DM events of those who enabled approval), parse the single invitee p tag of each as the Push target;
	// the p tag must be someone in this batch who enabled approval (approvedSet) - if no valid p tag can be read / it is not someone who enabled approval, skip
	// that entry best-effort (does not block the invitation). The push implementation is internally asynchronous fire-and-forget, failures are only logged and not rolled back.
	inviterName := names[callerPubkey]
	for _, ev := range *params.EventList {
		target, ok := relaynotifier.ExtractUniqueInviteePTag(ev)
		if !ok || !approvedSet[target] {
			logger.Debugf("%s InviteMembers - DM event p tag is invalid or not someone who enabled approval, skipping the channel-card push (eventId=%s, channel=%s)",
				constants.LogPrefixService, ev.ID, channelID)
			continue
		}
		eventJSON, mErr := json.Marshal(ev)
		if mErr != nil {
			logger.Warnf("%s InviteMembers - DM event serialization failed, skipping the channel-card push (eventId=%s): %v",
				constants.LogPrefixService, ev.ID, mErr)
			continue
		}
		s.inviteCardPushNotifier.NotifyInviteCard(apiCtx, target, callerPubkey, inviterName, ev.ID, string(eventJSON))
	}
	return result, nil
}

// =============================================================================
// API-014 removeMembers
// =============================================================================

// RemoveMembers removes members (API-014).
//
// Flow (same pattern as the common locked liveness / role check, all inside the business transaction): (1) parameters were already parsed and validated by the controller ->
// (2) business transaction (locked liveness check 0a + role check 0b + target classification 0c + all-failed 7606 + compute left_info snapshot
// + UPDATE detach + DELETE role + audit + Relay gray text delivered inside the transaction) -> (3) after the transaction commits,
// Switchboard push (memberRemoved + updateMetadata, best-effort).
//
// The caller must have role>=admin (7604); classify per target (not_in_channel / self / insufficient_permission go into failed);
// all invalid -> 7606 AllRemoveTargetsInvalid;
// valid targets get a left_info snapshot written when detached; DELETE only the role trait, permission_deny is kept.
func (s *Member) RemoveMembers(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.RemoveMembersParams,
	callerPubkey string,
) (*res.BatchMemberResult, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("RemoveMembers - audit payload serialization failed: %w", err))
	}

	// Query linkCode before the transaction for the left_info snapshot;
	// combined with the ch fetched under the 0a lock inside DoTx to compute the full ChannelMetadata snapshot.
	// The linkCode taken before the transaction and the ch from 0a inside the transaction differ by a small time window (<1s),
	// left_info is a snapshot of the leaving moment for the removed person to view later, so the small difference has no business impact.
	// the snapshot memberCount is always 0, so CountActiveMembers is no longer called before the transaction.
	preLinkCode, err := s.memberRepo.GetLinkCodeByChannelID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("RemoveMembers - linkCode query failed: %w", err))
	}

	uniq := dedupPreserveOrder(params.Pubkeys)
	// Pre-resolve the gray-text username before the transaction: superset of the removed people, NotifyMembersRemoved inside the transaction
	// takes it from the first non-hidden one.
	names := s.nameResolver.ResolveNames(apiCtx, uniq)
	result := &res.BatchMemberResult{Succeeded: []string{}, Failed: []res.FailedItem{}}
	auditChannelID := channelID
	var removed []string
	var removedMembers []relaynotifier.RemovedMember // carries is_hidden for Relay gray text aggregation (defect 4)
	var sbRemovedMembers []res.ChannelMember         // snapshot of the removed person's own object, for the Switchboard removeMember event member field
	var metaSnapshot res.ChannelMetadata             // metadata after the operation computed inside the transaction, assigned to result.Metadata after the transaction succeeds
	// if a removed person is the transferee of a pending transfer, expire it inside the transaction; red dots / the expired push are sent after the transaction.
	var leaveRedDots []noticeRedDot
	var leavePush004 []transferExpiredPushTarget
	var channelName string
	var leaveSyncAt int64

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Common in-transaction validation (locked liveness check + role >= admin)
		ch, callerRole, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, adminTraitLevel, s.memberRepo)
		if e != nil {
			return stepErr(e, "RemoveMembers - channel liveness / permission check failed")
		}
		callerIsAdmin := callerRole.TraitType == "admin"

		// ===== 0c target classification (consistent read) =====
		members, e := s.memberRepo.ListMembersTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "RemoveMembers - target member query failed")
		}
		roles, e := s.memberRepo.ListRoleTraitsTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "RemoveMembers - target role query failed")
		}

		result.Failed = result.Failed[:0]
		valid := make([]string, 0, len(uniq))
		for _, pk := range uniq {
			m := members[pk]
			if m == nil || m.LeftAt != nil { // no longer in the channel
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonNotInChannel})
				continue
			}
			if pk == callerPubkey { // cannot remove oneself
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonSelf})
				continue
			}
			// admin can only remove member; owner can remove admin/member
			if callerIsAdmin {
				if tr := roles[pk]; tr != nil && (tr.TraitType == "owner" || tr.TraitType == "admin") {
					result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonInsufficientPermission})
					continue
				}
			}
			valid = append(valid, pk)
		}

		// ===== all invalid -> 7606 AllRemoveTargetsInvalid =====
		if len(valid) == 0 {
			return xerror.AllRemoveTargetsInvalid
		}

		// ===== compute the left_info snapshot: full ChannelMetadata at the leaving moment =====
		// ch.* comes from 0a inside the transaction; linkCode uses the preLinkCode taken before the transaction (small difference acceptable).
		// the snapshot memberCount is always 0 (buildLeftInfo also zeroes it at its exit, written as 0 explicitly here).
		leftInfoMeta := res.ChannelMetadata{
			ChannelId:           ch.ID,
			Name:                ch.Name,
			Description:         ch.Description,
			Avatar:              ch.AvatarURL,
			Announcement:        ch.Announcement,
			MemberCount:         0,
			PublicSearchEnabled: ch.IsSearchable,
			AllMuted:            ch.IsMuted,
			Disbanded:           ch.DeletedAt != nil,
			CreatedAt:           ch.CreatedAt.UnixMilli(),
			UpdatedAt:           ch.UpdatedAt.UnixMilli(),
			LinkCode:            preLinkCode,
		}
		// ===== step 1 UPDATE detach + left_info; step 2 DELETE role trait; step 3 audit =====
		for _, pk := range valid {
			// The trait_type of this target before detaching (owner/admin/member): used both to delete the role row and written into
			// left_info.role for the API-032 delivery decision when others leave the group.
			tt := "member"
			if tr := roles[pk]; tr != nil {
				tt = tr.TraitType
			}
			// left_info: ChannelMetadata is shared, role is written per pk (hence moved into the loop).
			leftInfo, e := buildLeftInfo(leftInfoMeta, res.LeftReasonRemoved, tt)
			if e != nil {
				return xerror.WithCause(xerror.InternalServerError, fmt.Errorf("RemoveMembers - left_info serialization failed: %w", e))
			}
			if er := s.memberRepo.DeactivateMemberTx(tx, channelID, pk, leftInfo); er != nil {
				return er
			}
			// Delete this target's role row (role type only, deleted by the target's current trait_type; permission_deny is kept)
			if er := s.memberRepo.DeleteRoleTraitTypeTx(tx, channelID, pk, tt); er != nil {
				return er
			}
		}
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathRemoveMembers,
			Payload:        payload,
		}
		if er := s.memberRepo.CreateAuditLogTx(tx, auditRow); er != nil {
			return er
		}

		// ===== 4 compute the response metadata inside the transaction (after-operation state; read linkCode in the same transaction) =====
		// Count after the UPDATE detach completes to get the active count after removal (-len(valid)).
		// Deliberately not reusing left_info's pre-transaction preLinkCode:
		//   - left_info -> historical snapshot of the leaving moment, for the removed person to view later (memberCount always 0)
		//   - metadata  -> after-operation response snapshot, for the caller to refresh the member list
		activeAfter, e := s.memberRepo.CountActiveMembersTx(tx, channelID)
		if e != nil {
			return stepErr(e, "RemoveMembers - metadata active member count query failed")
		}
		linkCode, e := s.memberRepo.GetLinkCodeByChannelIDTx(tx, channelID)
		if e != nil {
			return stepErr(e, "RemoveMembers - metadata linkCode query failed")
		}
		metaSnapshot = buildChannelMetadata(ch, activeAfter, linkCode)

		removed = valid
		// Carries each person's is_hidden for Relay gray text allAnonymous / username aggregation (defect 4).
		// Also builds the removed person's own object from the pre-detach snapshot, for the Switchboard removeMember member field
		// (members[pk]/roles[pk] are read before detaching in 0c inside the transaction, the true values before the role is deleted).
		removedMembers = make([]relaynotifier.RemovedMember, 0, len(valid))
		sbRemovedMembers = make([]res.ChannelMember, 0, len(valid))
		for _, pk := range valid {
			removedMembers = append(removedMembers, relaynotifier.RemovedMember{Pubkey: pk, IsHidden: members[pk].IsHidden})
			sbRemovedMembers = append(sbRemovedMembers, buildLeftMemberSnapshot(channelID, pk, members[pk], roles[pk]))
		}

		// The metadata / removed person's snapshot take the ch / members[pk] rows from before the bump; use this transaction's
		// NOW() (= the same moment used by the detach bump) to overwrite updatedAt of both, so the pushed values match channels.updated_at /
		// channel_members.updated_at. A non-empty valid guarantees at least one active detach. Multiple members in one transaction share the same NOW().
		txNow, e := s.memberRepo.NowTx(tx)
		if e != nil {
			return stepErr(e, "RemoveMembers - failed to get the transaction time")
		}
		metaSnapshot.UpdatedAt = txNow.UnixMilli()
		for i := range sbRemovedMembers {
			sbRemovedMembers[i].UpdatedAt = txNow.UnixMilli()
		}

		// ===== when a removed person is a transferee, expire their pending transfer inside the transaction =====
		// leftPubkeys takes all valid removal targets; the helper filters by to_pubkey match.
		// The expiry time uses the Go time (the transfer is force-expired, millisecond precision does not matter).
		leaveNow := time.Now()
		channelName = ch.Name
		rd, p4, e := expireTransfersForLeavingMembersTx(tx, s.transferRepo, s.notifRepo, channelID, valid, leaveNow)
		if e != nil {
			return stepErr(e, "RemoveMembers - failed to expire the transfer when the transferee left")
		}
		leaveRedDots, leavePush004, leaveSyncAt = rd, p4, leaveNow.UnixMilli()

		// ===== Relay gray text (delivered synchronously inside the transaction, rolled back on failure) =====
		// channelMemberRemoved is a single p=channelID; after the frontend receives the Switchboard notification it goes to relay
		// to pull the gray text, so it must be atomically consistent with the removal write.
		if e := s.relayNotifier.NotifyMembersRemoved(apiCtx, callerPubkey, channelID, removedMembers, names); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	membershipChanged(s.subscriptions, removed, "")

	result.Succeeded = removed
	result.Metadata = &metaSnapshot
	// the Relay channelMemberRemoved gray text was already delivered synchronously inside the transaction (rolled back on failure); here only after the transaction
	// commits is Switchboard sent (best-effort, failures do not roll back the committed transaction).
	// metaSnapshot is the "after-operation" snapshot computed inside the transaction, passed by pointer to sbNotifier for the event 2
	// updateMetadata broadcast; memberList is the latest owner+admin list after removal (
	// the removed person may be an admin).
	sbMemberList := s.buildOwnerAdminMemberList(apiCtx, channelID)
	// After commit, backfill name/avatar of the removed person's own object (mosavi_user.user_profile, best-effort,
	// unrelated to membership) and then pass it to the notifier.
	fillMemberProfiles(apiCtx, s.db, sbRemovedMembers)
	if pErr := s.sbNotifier.NotifyMembersRemoved(apiCtx, callerPubkey, channelID, sbRemovedMembers, &metaSnapshot, sbMemberList); pErr != nil {
		logger.Debugf("%s RemoveMembers - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
	}
	// when removing the transferee makes the transfer expire, after the transaction push the red-dot snapshot + expired push (original owner side).
	pushNoticeRedDots(apiCtx, s.notifNotifier, leaveSyncAt, leaveRedDots)
	for _, t := range leavePush004 {
		dispatchTransferExpired(apiCtx, s.transferSbNotifier, s.pushNotifier, channelName, t.toResponseData(), t.fromPubkey)
	}
	return result, nil
}

// =============================================================================
// API-013 quitChannel
// =============================================================================

// QuitChannel voluntarily leaves a channel (API-013).
//
// Flow (all inside the business transaction):
//   - 0a locked liveness check: channels FOR UPDATE -> not found / disbanded -> 7603 ChannelNotFound
//   - 0b owner may not quit: role=owner -> 7624 OwnerCannotQuit
//   - 0c membership branch decision (idempotent success):
//   - caller row missing / left_at IS NOT NULL -> idempotent path: skip 1/2/3, only compute metadata and
//     return SUCCESS (no audit write / no Switchboard push / DB untouched; avoids membership probing)
//   - left_at IS NULL -> actual detach path, runs 1/2/3
//   - 1 UPDATE channel_members detach (left_at=now + left_info snapshot; is_hidden untouched;
//     same contract as API-014)
//   - 2 DELETE channel_member_traits role rows only (permission_deny is kept, to prevent bypassing mute)
//   - 3 INSERT channel_audit_logs
//   - 4 compute the response metadata inside the transaction: CountActiveMembersTx + GetLinkCodeByChannelIDTx
//   - after the transaction commits: on the membership path push Switchboard memberQuit + updateMetadata (no Relay);
//     the idempotent path does not push.
//
// Business validation failures (7603 / 7624) return *xerror.Error to trigger a DoTx rollback (no writes),
// returned as is by classifyDBError.
func (s *Member) QuitChannel(
	apiCtx *apicontext.ApiContext,
	channelID string,
	callerPubkey string,
) (*res.QuitChannelResult, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	// Query linkCode before the transaction for the left_info snapshot (same contract as API-014);
	// combined with the ch fetched under the 0a lock inside the transaction to compute the left_info ChannelMetadata snapshot.
	// left_info is a snapshot of the leaving moment for the person who left to view later; a difference of <1s is acceptable.
	// the snapshot memberCount is always 0, so CountActiveMembers is no longer called before the transaction.
	preLinkCode, err := s.memberRepo.GetLinkCodeByChannelID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("QuitChannel - linkCode query failed: %w", err))
	}

	auditChannelID := channelID
	var metaSnapshot res.ChannelMetadata // response metadata computed inside the transaction, assigned to result.Metadata after the transaction
	var didDeactivate bool               // whether a detach actually happened (decides whether to push Switchboard)
	var quitterMember res.ChannelMember  // snapshot of the quitter's own object, for the Switchboard memberQuit member field
	// if the quitter is the transferee of a pending transfer, expire it inside the transaction; red dots / the expired push are sent after the transaction.
	var leaveRedDots []noticeRedDot
	var leavePush004 []transferExpiredPushTarget
	var channelName string
	var leaveSyncAt int64

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// ===== 0a locked liveness check: not found / disbanded -> 7603 ChannelNotFound =====
		ch, e := s.memberRepo.GetActiveChannelByIDWithLockTx(tx, channelID)
		if e != nil {
			return stepErr(e, "QuitChannel - locked liveness check failed")
		}
		if ch == nil {
			return xerror.ChannelNotFound
		}

		// ===== 0b owner may not quit: role=owner -> 7624 OwnerCannotQuit =====
		callerRole, e := s.memberRepo.GetRoleTraitTx(tx, channelID, callerPubkey)
		if e != nil {
			return stepErr(e, "QuitChannel - caller role query failed")
		}
		if callerRole != nil && callerRole.TraitType == "owner" {
			return xerror.OwnerCannotQuit
		}

		// ===== 0c membership branch decision (idempotent success) =====
		member, e := s.memberRepo.GetMemberTx(tx, channelID, callerPubkey)
		if e != nil {
			return stepErr(e, "QuitChannel - member status query failed")
		}
		inChannel := member != nil && member.LeftAt == nil

		if inChannel {
			// ===== actual detach path: 1 UPDATE + 2 DELETE role + 3 audit =====

			// The caller's trait_type before detaching (owner/admin/member): used both to delete the role row and written into
			// left_info.role for the API-032 delivery decision when others leave the group. owner was already rejected in 0b,
			// so here it is effectively only admin/member.
			tt := "member"
			if callerRole != nil {
				tt = callerRole.TraitType
			}
			// Compute the left_info snapshot (full ChannelMetadata snapshot;
			// ch.* comes from 0a inside the transaction, linkCode uses the preLinkCode taken before the transaction).
			// the snapshot memberCount is always 0 (buildChannelMetadata passes 0, buildLeftInfo also zeroes it at its exit).
			leftInfoMeta := buildChannelMetadata(ch, 0, preLinkCode)
			leftInfo, jerr := buildLeftInfo(leftInfoMeta, res.LeftReasonLeft, tt)
			if jerr != nil {
				return xerror.WithCause(xerror.InternalServerError, fmt.Errorf("QuitChannel - left_info serialization failed: %w", jerr))
			}

			if er := s.memberRepo.DeactivateMemberTx(tx, channelID, callerPubkey, leftInfo); er != nil {
				return er
			}
			// Delete only the role row (by the caller's current trait_type; permission_deny is kept, defensive)
			if er := s.memberRepo.DeleteRoleTraitTypeTx(tx, channelID, callerPubkey, tt); er != nil {
				return er
			}
			auditRow := &modelgorm.ChannelAuditLog{
				OperatorPubkey: callerPubkey,
				ChannelID:      &auditChannelID,
				APIPath:        constants.AuditPathQuitChannel,
				Payload:        datatypes.JSON([]byte("{}")), // this endpoint has no body
			}
			if er := s.memberRepo.CreateAuditLogTx(tx, auditRow); er != nil {
				return er
			}
			// Snapshot the quitter's own object before detaching, for the memberQuit event member field (
			// member/callerRole are read before detaching in 0c of this branch, after commit the role is deleted and cannot be read back).
			quitterMember = buildLeftMemberSnapshot(channelID, callerPubkey, member, callerRole)
			didDeactivate = true
		}

		// ===== 4 compute the response metadata inside the transaction (membership path takes the after-operation one; idempotent path takes the current snapshot) =====
		activeAfter, e := s.memberRepo.CountActiveMembersTx(tx, channelID)
		if e != nil {
			return stepErr(e, "QuitChannel - metadata active member count query failed")
		}
		linkCode, e := s.memberRepo.GetLinkCodeByChannelIDTx(tx, channelID)
		if e != nil {
			return stepErr(e, "QuitChannel - metadata linkCode query failed")
		}
		metaSnapshot = buildChannelMetadata(ch, activeAfter, linkCode)

		// On an actual detach, the metadata / member snapshots take the ch / member rows from before the bump;
		// use this transaction's NOW() (= the same moment used by the detach bump) to overwrite updatedAt of both, so the pushed values match
		// channels.updated_at / channel_members.updated_at. The left_info persisted snapshot (the pre-transaction
		// value, deliberately kept) is not included.
		if inChannel {
			txNow, e := s.memberRepo.NowTx(tx)
			if e != nil {
				return stepErr(e, "QuitChannel - failed to get the transaction time")
			}
			metaSnapshot.UpdatedAt = txNow.UnixMilli()
			quitterMember.UpdatedAt = txNow.UnixMilli()
		}

		// ===== when the quitter is a transferee, expire their pending transfer inside the transaction =====
		// The idempotent path (quitting again after already left) also calls this, which incidentally cleans up dirty pending rows left over by an earlier bug.
		// The expiry time uses the Go time (the transfer is force-expired, millisecond precision does not matter; it need not strictly match the DB NOW() of left_at).
		leaveNow := time.Now()
		channelName = ch.Name
		rd, p4, e := expireTransfersForLeavingMembersTx(tx, s.transferRepo, s.notifRepo, channelID, []string{callerPubkey}, leaveNow)
		if e != nil {
			return stepErr(e, "QuitChannel - failed to expire the transfer when the transferee left")
		}
		leaveRedDots, leavePush004, leaveSyncAt = rd, p4, leaveNow.UnixMilli()
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	if didDeactivate {
		membershipChanged(s.subscriptions, []string{callerPubkey}, "")
	}

	// Push after the transaction commits: only the actual detach path triggers the two Switchboard events; the idempotent path does not push (no state change).
	// memberList is the latest owner+admin list after quitting (the quitter may be an admin).
	// No Relay broadcast event is sent for a quit.
	if didDeactivate {
		sbMemberList := s.buildOwnerAdminMemberList(apiCtx, channelID)
		// After commit, backfill name/avatar of the quitter's own object (mosavi_user.user_profile, best-effort);
		// fillMemberProfiles modifies slice elements in place, so the filled value is read back through a single-element slice.
		quitterML := []res.ChannelMember{quitterMember}
		fillMemberProfiles(apiCtx, s.db, quitterML)
		if pErr := s.sbNotifier.NotifyMemberQuit(apiCtx, callerPubkey, channelID, quitterML[0], &metaSnapshot, sbMemberList); pErr != nil {
			logger.Debugf("%s QuitChannel - push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}
	// when the transferee quitting makes the transfer expire, after the transaction push the red-dot snapshot + expired push (original owner side).
	pushNoticeRedDots(apiCtx, s.notifNotifier, leaveSyncAt, leaveRedDots)
	for _, t := range leavePush004 {
		dispatchTransferExpired(apiCtx, s.transferSbNotifier, s.pushNotifier, channelName, t.toResponseData(), t.fromPubkey)
	}
	return &res.QuitChannelResult{Metadata: metaSnapshot}, nil
}

// =============================================================================
// API-015 addAdmins
// =============================================================================

// AddAdmins appoints admins (API-015).
//
// Only owner can call; check order (inside the transaction): locked liveness + permission check ->
// filter those who left -> list empty -> contains hidden (reject the whole batch) -> contains owner themselves (reject the
// whole batch) -> drop those who are already admin (silent, not in failed[]) -> over the limit (number of truly new
// strictly > admin_limit).
func (s *Member) AddAdmins(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.AddAdminsParams,
	callerPubkey string,
) (*res.BatchMemberResult, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	uniq := dedupPreserveOrder(params.Pubkeys)
	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("AddAdmins - audit payload serialization failed: %w", err))
	}

	result := &res.BatchMemberResult{Succeeded: []string{}, Failed: []res.FailedItem{}}
	adminLevel := adminTraitLevel
	auditChannelID := channelID
	var appointed []string
	// Pre-resolve the gray-text username before the transaction: candidate superset, NotifyAdminsAdded inside the transaction takes
	// the actually appointed ones.
	names := s.nameResolver.ResolveNames(apiCtx, uniq)

	// The whole flow is inside the business transaction (locked liveness check -> role check -> consistent read ->
	// business validation -> UPSERT/DELETE -> audit; the step 1 FOR UPDATE row lock eliminates TOCTOU).
	// Business validation failures return *xerror.Error, and after DoTx rolls back (no writes) classifyDBError returns it as is.
	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Common check (locked liveness check + only owner can call)
		if _, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, ownerTraitLevel, s.memberRepo); e != nil {
			logger.Debugf("%s AddAdmins - channel liveness / permission check failed: %v", constants.LogPrefixService, e)
			// Add admins: 7603 -> member operation scenario entry; 7604 has no flow-specific message, keep the bare instance.
			return RemapChannelRoleErr(e, xerror.ChannelNotFoundMemberOp, xerror.PermissionDenied)
		}

		// Consistent read: target members + target roles + admin count + admin_limit (same transaction snapshot)
		members, e := s.memberRepo.ListMembersTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "AddAdmins - target member query failed")
		}
		roles, e := s.memberRepo.ListRoleTraitsTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "AddAdmins - target role query failed")
		}
		sysCfg, e := s.memberRepo.GetSystemConfigTx(tx)
		if e != nil {
			return stepErr(e, "AddAdmins - system_config query failed")
		}
		if sysCfg == nil || sysCfg.AdminLimit < 1 {
			return xerror.InternalServerError
		}
		curAdmins, e := s.memberRepo.CountAdminsTx(tx, channelID)
		if e != nil {
			return stepErr(e, "AddAdmins - admin count query failed")
		}

		// Business validation: filter those who left -> list empty -> hidden -> contains owner -> drop those already admin -> over the limit
		result.Failed = result.Failed[:0]
		valid := make([]string, 0, len(uniq))
		for _, pk := range uniq {
			m := members[pk]
			if m == nil || m.LeftAt != nil { // no longer in the channel -> not_in_channel
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonNotInChannel})
				continue
			}
			valid = append(valid, pk)
		}
		if len(valid) == 0 { // list is empty after filtering -> 7606
			return xerror.EmptyTargetList
		}
		for _, pk := range valid { // containing a hidden member rejects the whole batch -> 7630
			if members[pk].IsHidden {
				return xerror.ContainsHiddenMember
			}
		}
		if slices.Contains(valid, callerPubkey) { // containing owner themselves rejects the whole batch -> 7632
			return xerror.ContainsOwner
		}
		newAdmins := make([]string, 0, len(valid)) // drop those already admin (silent); the remainder are truly new
		for _, pk := range valid {
			if tr := roles[pk]; tr != nil && tr.TraitType == "admin" {
				continue
			}
			newAdmins = append(newAdmins, pk)
		}
		valid = newAdmins
		if curAdmins+len(valid) > sysCfg.AdminLimit { // number of truly new strictly > limit -> 7631
			// The %s of the entry (admin limit) is supplied by the runtime value here
			return xerror.ExceedAdminLimit.WithArgs(sysCfg.AdminLimit)
		}

		// Write: UPSERT admin + delete the old member row (roles are mutually exclusive) + audit
		for _, pk := range valid {
			traitRow := &modelgorm.ChannelMemberTrait{
				ChannelID:      channelID,
				Pubkey:         pk,
				TraitCategory:  "role",
				TraitType:      "admin",
				TraitLevel:     &adminLevel,
				OperatorPubkey: callerPubkey,
			}
			if e := s.memberRepo.UpsertRoleTraitTx(tx, traitRow); e != nil {
				return e
			}
			if e := s.memberRepo.DeleteRoleTraitTypeTx(tx, channelID, pk, "member"); e != nil {
				return e
			}
		}
		// Bump the appointee's channel_members.updated_at so that API-032 incremental sync notices the role change
		// (L3: role is only written to channel_member_traits; without bumping the member row the delta would miss the admin change).
		if e := s.memberRepo.TouchActiveMembersUpdatedAtTx(tx, channelID, valid); e != nil {
			return e
		}
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathAddAdmins,
			Payload:        payload,
		}
		if e := s.memberRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}
		appointed = valid

		// ===== Relay gray text (delivered synchronously inside the transaction, rolled back on failure) =====
		// channelAdminAdded is a single p=channelID; after the frontend receives the Switchboard notification it goes to relay to pull the
		// gray text, so it must be atomically consistent with the appointment write.
		if e := s.relayNotifier.NotifyAdminsAdded(apiCtx, callerPubkey, channelID, appointed, names); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	result.Succeeded = appointed

	// ===== push after the transaction commits (triggered per channel; failures do not roll back the committed transaction) =====
	// Switchboard channel: updateMember for all channel members.
	// "Add admin" event: data={memberList: ChannelMember[]} usually 1 entry
	// = the latest member entry after the appointee's role becomes admin (multiple entries for batch appointment).
	// After the transaction, read back ListAdminAndOwnerMembers + filter by appointed; same contract as API-001 /
	// API-011 / API-012 (the owner/admin subset query takes the same path).
	var sbAppointedMembers []res.ChannelMember
	if len(appointed) > 0 {
		rows, lerr := s.memberRepo.ListAdminAndOwnerMembers(apiCtx, channelID)
		if lerr != nil {
			// Read-back failure: give up the Switchboard push (updateMember cannot be sent without memberList),
			// log only; the committed transaction and the Relay channel are not affected.
			logger.Warnf("%s AddAdmins - owner/admin read-back failed (Switchboard skipped): %v", constants.LogPrefixService, lerr)
		} else {
			// Use a pubkey -> row index to output memberList in the appointed input order
			// (the DB query has no ORDER BY, row order is undefined; outputting in appointed order eases ita assertions).
			byPubkey := make(map[string]repo.MemberWithRole, len(rows))
			for _, m := range rows {
				byPubkey[m.Pubkey] = m
			}
			sbAppointedMembers = make([]res.ChannelMember, 0, len(appointed))
			for _, pk := range appointed {
				m, ok := byPubkey[pk]
				if !ok {
					continue
				}
				sbAppointedMembers = append(sbAppointedMembers, res.ChannelMember{
					ChannelId: channelID,
					Pubkey:    m.Pubkey,
					Role:      m.Role, // after the transaction commits = "admin"
					IsHidden:  m.IsHidden,
					JoinedAt:  m.JoinedAt,
					Alias:     m.Alias,
					UpdatedAt: m.UpdatedAt,
				})
			}
			fillMemberProfiles(apiCtx, s.db, sbAppointedMembers)
		}
	}
	// the Relay channelAdminAdded gray text was already delivered synchronously inside the transaction (rolled back on failure); here only after the transaction
	// commits is Switchboard sent (best-effort, failures do not roll back the committed transaction).
	// Switchboard channel: multi-device list sync for the appointees.
	if sbAppointedMembers != nil {
		if pErr := s.sbNotifier.NotifyAdminsAdded(apiCtx, callerPubkey, channelID, appointed, sbAppointedMembers); pErr != nil {
			logger.Debugf("%s AddAdmins - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}
	return result, nil
}

// =============================================================================
// API-016 removeAdmins
// =============================================================================

// RemoveAdmins revokes admins (API-016).
//
// Only owner can call; the whole flow is inside the business transaction: locked liveness check
// (FOR UPDATE) -> role check -> consistent read -> filter those no longer in the channel / not admin (unified as
// not_in_channel) -> list empty -> UPSERT demote to member + DELETE the old admin row
// (roles are mutually exclusive) -> audit; the step 1 FOR UPDATE row lock eliminates TOCTOU.
func (s *Member) RemoveAdmins(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.RemoveAdminsParams,
	callerPubkey string,
) (*res.BatchMemberResult, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	uniq := dedupPreserveOrder(params.Pubkeys)
	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("RemoveAdmins - audit payload serialization failed: %w", err))
	}

	result := &res.BatchMemberResult{Succeeded: []string{}, Failed: []res.FailedItem{}}
	memberLevel := memberTraitLevel
	auditChannelID := channelID
	var demoted []string
	// Pre-resolve the gray-text username before the transaction: candidate superset, NotifyAdminsRemoved inside the transaction takes
	// demoted[0].
	names := s.nameResolver.ResolveNames(apiCtx, uniq)

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Common check (locked liveness check + only owner can call)
		if _, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, ownerTraitLevel, s.memberRepo); e != nil {
			logger.Debugf("%s RemoveAdmins - channel liveness / permission check failed: %v", constants.LogPrefixService, e)
			// Remove admins: same remapping as add admins.
			return RemapChannelRoleErr(e, xerror.ChannelNotFoundMemberOp, xerror.PermissionDenied)
		}

		// Consistent read: target members + target roles
		members, e := s.memberRepo.ListMembersTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "RemoveAdmins - target member query failed")
		}
		roles, e := s.memberRepo.ListRoleTraitsTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "RemoveAdmins - target role query failed")
		}

		// Filter: no longer in the channel / currently not admin -> unified not_in_channel
		result.Failed = result.Failed[:0]
		valid := make([]string, 0, len(uniq))
		for _, pk := range uniq {
			m := members[pk]
			tr := roles[pk]
			if m == nil || m.LeftAt != nil || tr == nil || tr.TraitType != "admin" {
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonNotInChannel})
				continue
			}
			valid = append(valid, pk)
		}
		if len(valid) == 0 { // list is empty after filtering -> 7606
			return xerror.EmptyTargetList
		}

		// Write: UPSERT demote to member + DELETE the old admin row (roles are mutually exclusive) + audit
		for _, pk := range valid {
			traitRow := &modelgorm.ChannelMemberTrait{
				ChannelID:      channelID,
				Pubkey:         pk,
				TraitCategory:  "role",
				TraitType:      "member",
				TraitLevel:     &memberLevel,
				OperatorPubkey: callerPubkey,
			}
			if e := s.memberRepo.UpsertRoleTraitTx(tx, traitRow); e != nil {
				return e
			}
			if e := s.memberRepo.DeleteRoleTraitTypeTx(tx, channelID, pk, "admin"); e != nil {
				return e
			}
		}
		// Bump the revoked person's channel_members.updated_at so that API-032 incremental sync notices the role change (L3).
		if e := s.memberRepo.TouchActiveMembersUpdatedAtTx(tx, channelID, valid); e != nil {
			return e
		}
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathRemoveAdmins,
			Payload:        payload,
		}
		if e := s.memberRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}
		demoted = valid

		// ===== Relay gray text (delivered synchronously inside the transaction, rolled back on failure) =====
		// channelAdminRemoved is a single p=channelID; after the frontend receives the Switchboard notification it goes to relay to pull the
		// gray text, so it must be atomically consistent with the revocation write.
		if e := s.relayNotifier.NotifyAdminsRemoved(apiCtx, callerPubkey, channelID, demoted, names); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	result.Succeeded = demoted

	// ===== push after the transaction commits (triggered per channel; failures do not roll back the committed transaction) =====
	// Switchboard channel: updateMember for all channel members.
	// "Remove admin" event: data={memberList: ChannelMember[]} usually 1 entry
	// = the latest member entry after the revoked person's role becomes member (multiple entries for batch revocation).
	// After the transaction, use ListMembers to read back the channel_members rows corresponding to demoted, and build them in the
	// order of demoted (role literal = "member", the transaction is committed and the trait is now member).
	// Do not use ListAdminAndOwnerMembers: the revoked person's trait is now member and is not in its result.
	var sbDemotedMembers []res.ChannelMember
	if len(demoted) > 0 {
		rows, lerr := s.memberRepo.ListMembers(apiCtx, channelID, demoted)
		if lerr != nil {
			// Read-back failure: give up the Switchboard push (updateMember cannot be sent without memberList),
			// log only; the committed transaction and the Relay channel are not affected.
			logger.Warnf("%s RemoveAdmins - channel_members read-back failed (Switchboard skipped): %v", constants.LogPrefixService, lerr)
		} else {
			sbDemotedMembers = make([]res.ChannelMember, 0, len(demoted))
			for _, pk := range demoted {
				m, ok := rows[pk]
				if !ok || m == nil {
					continue
				}
				sbDemotedMembers = append(sbDemotedMembers, res.ChannelMember{
					ChannelId: channelID,
					Pubkey:    m.Pubkey,
					Role:      "member", // after the transaction commits the revoked person's role = member
					IsHidden:  m.IsHidden,
					JoinedAt:  m.JoinedAt.UnixMilli(),
					Alias:     m.Alias,
					UpdatedAt: m.UpdatedAt.UnixMilli(),
				})
			}
			fillMemberProfiles(apiCtx, s.db, sbDemotedMembers)
		}
	}
	// the Relay channelAdminRemoved gray text was already delivered synchronously inside the transaction (rolled back on failure); here only
	// commits is Switchboard sent (best-effort, failures do not roll back the committed transaction).
	// Switchboard channel: multi-device list sync for the revoked people.
	if sbDemotedMembers != nil {
		if pErr := s.sbNotifier.NotifyAdminsRemoved(apiCtx, callerPubkey, channelID, demoted, sbDemotedMembers); pErr != nil {
			logger.Debugf("%s RemoveAdmins - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}
	return result, nil
}

// =============================================================================
// API-017 addBlacklist
// =============================================================================

// AddBlacklist adds to the blacklist (block, API-017).
//
// owner / admin can call (LoadActiveChannelAndRequireRole with traitLevel=admin); classify per target (self /
// insufficient_permission / already_blocked go into failed):
//   - target = caller -> self;
//   - caller=admin and the target's "current" role in {owner,admin} -> insufficient_permission
//     (judged by the current role: with no role row / for those who left the current role is non-privileged, so admin may block them);
//   - already in the blacklist (beforehand) -> already_blocked.
//
// Valid targets (including preventive blocking of those with no channel_members row): INSERT channel_blacklist
// (ON CONFLICT DO NOTHING, idempotent); active targets are detached with left_at + left_info snapshot + role deleted
// (admin is demoted automatically); targets who already left only get updated_at bumped (left_at/left_info untouched).
// With no valid targets it still returns code=0 (no all-invalid error code). The response data does not contain metadata.
// Pushes Switchboard addBlock + updateMetadata, no Relay gray text.
// Also: the cascading message cleanup sends kind5 deletion events (strongly consistent; if not all are sent successfully it returns
// RelayPublishFailed); server-side DB deletion does not belong to this service (the message domain is in session-messages-api).
func (s *Member) AddBlacklist(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.AddBlacklistParams,
	callerPubkey string,
) (*res.BatchMemberResult, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("AddBlacklist - audit payload serialization failed: %w", err))
	}

	// Query linkCode before the transaction for the active targets' left_info snapshot (same contract as API-014).
	// the snapshot memberCount is always 0, so CountActiveMembers is no longer called before the transaction.
	preLinkCode, err := s.memberRepo.GetLinkCodeByChannelID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("AddBlacklist - linkCode query failed: %w", err))
	}

	uniq := dedupPreserveOrder(params.Pubkeys)
	result := &res.BatchMemberResult{Succeeded: []string{}, Failed: []res.FailedItem{}}
	auditChannelID := channelID
	var blacklisted []string
	var metaSnapshot res.ChannelMetadata // metadata after blocking, only for the updateMetadata push (not in the response)
	// if a blocked person is the transferee of a pending transfer, expire it inside the transaction; red dots / the expired push are sent after the transaction.
	var leaveRedDots []noticeRedDot
	var leavePush004 []transferExpiredPushTarget
	var channelName string
	var leaveSyncAt int64

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Common check (locked liveness check + role >= admin, both owner/admin pass)
		ch, callerRole, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, adminTraitLevel, s.memberRepo)
		if e != nil {
			logger.Debugf("%s AddBlacklist - channel liveness / permission check failed: %v", constants.LogPrefixService, e)
			// Block: 7604 -> generic no-permission entry; 7603 has no flow-specific message, keep the bare instance.
			return RemapChannelRoleErr(e, xerror.ChannelNotFound, xerror.PermissionDeniedGeneric)
		}
		callerIsAdmin := callerRole.TraitType == "admin"

		// ===== target classification (consistent read) =====
		members, e := s.memberRepo.ListMembersTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "AddBlacklist - target member query failed")
		}
		roles, e := s.memberRepo.ListRoleTraitsTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "AddBlacklist - target role query failed")
		}
		blSet, e := s.memberRepo.ListBlacklistedTx(tx, channelID, uniq)
		if e != nil {
			return stepErr(e, "AddBlacklist - blacklist query failed")
		}

		result.Failed = result.Failed[:0]
		valid := make([]string, 0, len(uniq))
		for _, pk := range uniq {
			if pk == callerPubkey { // cannot block oneself
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonSelf})
				continue
			}
			if _, ok := blSet[pk]; ok { // already in the blacklist beforehand -> already_blocked
				result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonAlreadyBlocked})
				continue
			}
			// admin can only block member; owner can block anyone other than themselves. Judged by the "current role":
			// with no role row / for those who left (the role row was deleted when they quit) the current role is non-privileged, so admin may block them.
			if callerIsAdmin {
				if tr := roles[pk]; tr != nil && (tr.TraitType == "owner" || tr.TraitType == "admin") {
					result.Failed = append(result.Failed, res.FailedItem{Pubkey: pk, Reason: res.ReasonInsufficientPermission})
					continue
				}
			}
			valid = append(valid, pk) // including preventive blocking of those with no channel_members row
		}

		// ===== write: INSERT blacklist + detach/bump by target state + audit =====
		// With no valid targets, skip writing (still code=0, no error).
		// activeDeactivated marks whether any active member was detached this time - only in that case is channels.updated_at bumped
		// deciding whether metadata.updatedAt is overwritten with this transaction's NOW.
		activeDeactivated := false
		if len(valid) > 0 {
			// The ChannelMetadata snapshot of the active targets' left_info is shared (full snapshot of the leaving moment);
			// role is written per pk, so leftInfo is built inside the active detach branch.
			// the snapshot memberCount is always 0 (buildChannelMetadata passes 0, buildLeftInfo also zeroes it at its exit).
			leftInfoMeta := buildChannelMetadata(ch, 0, preLinkCode)

			blRows := make([]*modelgorm.ChannelBlacklist, 0, len(valid))
			for _, pk := range valid {
				blRows = append(blRows, &modelgorm.ChannelBlacklist{
					ChannelID:      channelID,
					Pubkey:         pk,
					OperatorPubkey: callerPubkey,
				})
			}
			if e := s.memberRepo.CreateBlacklistTx(tx, blRows); e != nil {
				return e
			}
			for _, pk := range valid {
				m := members[pk]
				switch {
				case m == nil:
					// No channel_members row (never joined): only write the blacklist, the member table is untouched.
				case m.LeftAt == nil:
					// Active target: detach left_at + left_info; delete the role row (admin is demoted automatically).
					// The pre-detach trait_type is used both to delete the role and written into left_info.role.
					tt := "member"
					if tr := roles[pk]; tr != nil {
						tt = tr.TraitType
					}
					leftInfo, je := buildLeftInfo(leftInfoMeta, res.LeftReasonBlocked, tt)
					if je != nil {
						return xerror.WithCause(xerror.InternalServerError, fmt.Errorf("AddBlacklist - left_info serialization failed: %w", je))
					}
					if er := s.memberRepo.DeactivateMemberTx(tx, channelID, pk, leftInfo); er != nil {
						return er
					}
					activeDeactivated = true // this path bumps channels.updated_at
					if er := s.memberRepo.DeleteRoleTraitTypeTx(tx, channelID, pk, tt); er != nil {
						return er
					}
				default:
					// Target who already left (left_at non-null): only bump updated_at, left_at/left_info untouched;
					// the role row was already deleted on quitting, no DELETE needed.
					if er := s.memberRepo.BumpMemberUpdatedAtTx(tx, channelID, pk); er != nil {
						return er
					}
				}
			}
		}

		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathAddBlacklist,
			Payload:        payload,
		}
		if e := s.memberRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}

		// ===== metadata after blocking (only for the updateMetadata push; not in the HTTP response) =====
		activeAfter, e := s.memberRepo.CountActiveMembersTx(tx, channelID)
		if e != nil {
			return stepErr(e, "AddBlacklist - metadata active member count query failed")
		}
		linkCode, e := s.memberRepo.GetLinkCodeByChannelIDTx(tx, channelID)
		if e != nil {
			return stepErr(e, "AddBlacklist - metadata linkCode query failed")
		}
		metaSnapshot = buildChannelMetadata(ch, activeAfter, linkCode)

		// The metadata snapshot takes the ch row from before the bump. Only when an active member was indeed detached this time
		// (channels.updated_at was bumped) is metadata.updatedAt overwritten with this transaction's NOW(); purely
		// "already left / never joined" targets do not bump channels, so the old ch.UpdatedAt value must be kept and must not be overwritten by mistake.
		if activeDeactivated {
			txNow, e := s.memberRepo.NowTx(tx)
			if e != nil {
				return stepErr(e, "AddBlacklist - failed to get the transaction time")
			}
			metaSnapshot.UpdatedAt = txNow.UnixMilli()
		}

		// ===== when a blocked person is a transferee, expire their pending transfer inside the transaction =====
		// leftPubkeys takes all valid block targets (including those "already left, only bumped"); the helper filters by
		// to_pubkey match. Skipped when valid is empty. The expiry time uses the Go time (forced expiry, precision does not matter).
		if len(valid) > 0 {
			leaveNow := time.Now()
			channelName = ch.Name
			rd, p4, e := expireTransfersForLeavingMembersTx(tx, s.transferRepo, s.notifRepo, channelID, valid, leaveNow)
			if e != nil {
				return stepErr(e, "AddBlacklist - failed to expire the transfer when the transferee left")
			}
			leaveRedDots, leavePush004, leaveSyncAt = rd, p4, leaveNow.UnixMilli()
		}

		// ===== cascading message cleanup (inside the transaction, rolled back on failure) =====
		// Delegates to Mosavi-Api-Service POST /internal/v1/events/deletions to delete the blocked person's messages of the last 24h + send kind5; on failure it returns an error to trigger
		// a transaction rollback (blacklist write, detach, role deletion and audit are all undone), leaving no "blocked but messages not cleaned" window.
		// Trade-off: "blocking atomicity" is exchanged for "lock hold time" - this call is external HTTP and runs synchronously while the channel row lock is held
		// (client-side 10s timeout as a backstop). Skipped when valid is empty.
		// Residual window (very small): if this transaction's COMMIT fails after the deletion call succeeds, the messages are deleted but the block does not take effect.
		if len(valid) > 0 {
			if dErr := s.relayNotifier.NotifyMessagesDeleted(apiCtx, channelID, valid); dErr != nil {
				return stepErr(dErr, "AddBlacklist - cascading message cleanup failed, rolling back the block transaction")
			}
		}

		blacklisted = valid
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	membershipChanged(s.subscriptions, blacklisted, "")

	result.Succeeded = blacklisted
	// The response data only has succeeded/failed, without metadata (result.Metadata stays nil).

	// The cascading message cleanup (kind5 via Mosavi-Api-Service) was already completed inside the business transaction (its
	// failure rolls back the block transaction, see above). Only the Switchboard push after the transaction commits remains here (best-effort).

	// ===== push after the transaction commits (Switchboard; no Relay gray text) =====
	// addBlock (the blocked person's multiple devices) + updateMetadata (all channel members); when blacklisted is empty the
	// notifier skips internally. memberList is the latest owner+admin list after blocking (
	// the blocked person may be an admin); when blacklisted is empty (idempotent path) no useless read-back is done.
	// Failures are only logged and do not roll back the committed transaction.
	var sbMemberList []res.ChannelMember
	if len(blacklisted) > 0 {
		sbMemberList = s.buildOwnerAdminMemberList(apiCtx, channelID)
	}
	if pErr := s.sbNotifier.NotifyMemberBlacklisted(apiCtx, callerPubkey, channelID, blacklisted, &metaSnapshot, sbMemberList); pErr != nil {
		logger.Debugf("%s AddBlacklist - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
	}
	// when the transferee being blocked makes the transfer expire, after the transaction push the red-dot snapshot + expired push (original owner side).
	pushNoticeRedDots(apiCtx, s.notifNotifier, leaveSyncAt, leaveRedDots)
	for _, t := range leavePush004 {
		dispatchTransferExpired(apiCtx, s.transferSbNotifier, s.pushNotifier, channelName, t.toResponseData(), t.fromPubkey)
	}
	return result, nil
}

// =============================================================================
// Internal helpers
// =============================================================================

// snapshot (the metadata field of the API-012 / API-013 / API-014 responses, called after the UPSERT / UPDATE
// inside the transaction to get the after-operation contract; also used for the pre-transaction historical left_info snapshot of API-013 / API-014).
// Note: elsewhere in this service there is also inline construction (assembleChannel), which can be unified into this helper later.
func buildChannelMetadata(ch *modelgorm.Channel, memberCount int, linkCode string) res.ChannelMetadata {
	return res.ChannelMetadata{
		ChannelId:           ch.ID,
		Name:                ch.Name,
		Description:         ch.Description,
		Avatar:              ch.AvatarURL,
		Announcement:        ch.Announcement,
		MemberCount:         memberCount,
		PublicSearchEnabled: ch.IsSearchable,
		AllMuted:            ch.IsMuted,
		Disbanded:           ch.DeletedAt != nil,
		CreatedAt:           ch.CreatedAt.UnixMilli(),
		UpdatedAt:           ch.UpdatedAt.UnixMilli(),
		LinkCode:            linkCode,
	}
}

// buildLeftInfo assembles the left_info persisted on detach: ChannelMetadata snapshot of the leaving moment + detach reason
// + role before leaving the group. reason takes res.LeftReason*; role takes the member's pre-detach
// trait_type (owner/admin/member). Called uniformly by the three detach paths QuitChannel/RemoveMembers/AddBlacklist,
// replacing a direct json.Marshal(meta).
//
// the snapshot memberCount is always 0 - "member count at the leaving moment" has no value for someone who already left and becomes inaccurate over time,
// consistent with the "memberCount=0 after the channel is disbanded" semantics. Zeroing is enforced here at the exit, taking effect uniformly on the three detach paths
// (the read side preference.go also has a fallback covering existing rows with real counts).
func buildLeftInfo(meta res.ChannelMetadata, reason, role string) (datatypes.JSON, error) {
	meta.MemberCount = 0
	b, err := json.Marshal(res.LeftInfo{ChannelMetadata: meta, LeftReason: reason, Role: role})
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(b), nil
}

// buildLeftMemberSnapshot assembles the pre-detach member row + role trait into res.ChannelMember
// (without name/avatar, which the caller backfills after commit via fillMemberProfiles). Used for the member field of the
// targeted WS events (memberQuit / removeMember) of API-013/014.
//
// Must be built from the pre-detach snapshot: after commit the removed person / quitter has a non-null left_at and the role trait is deleted,
// so no valid row can be read back. A missing role defaults to member (owner cannot be removed / quit, so it is only member/admin).
func buildLeftMemberSnapshot(channelID, pubkey string, m *modelgorm.ChannelMember, role *modelgorm.ChannelMemberTrait) res.ChannelMember {
	tt := "member"
	if role != nil {
		tt = role.TraitType
	}
	return res.ChannelMember{
		ChannelId: channelID,
		Pubkey:    pubkey,
		Role:      tt,
		IsHidden:  m.IsHidden,
		Alias:     m.Alias,
		JoinedAt:  m.JoinedAt.UnixMilli(),
		UpdatedAt: m.UpdatedAt.UnixMilli(),
	}
}

// buildOwnerAdminMemberList assembles the channel's latest full owner+admin ChannelMember list
// (name/avatar backfilled via mosavi_user.user_profile), attached to the updateMetadata push to all channel members
// in leave-type scenarios (API-013/014/017) (the event contract says memberList must not be empty).
//
// Called after the transaction commits (same pattern as the subset read-back of the API-012 invite push). On read-back failure it returns nil
// (log.Error only); the notifier skips the updateMetadata event for an empty memberList,
// avoiding sending a metadata-only payload that violates the contract.
func (s *Member) buildOwnerAdminMemberList(apiCtx *apicontext.ApiContext, channelID string) []res.ChannelMember {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	rows, err := s.memberRepo.ListAdminAndOwnerMembers(apiCtx, channelID)
	if err != nil {
		logger.Warnf("%s buildOwnerAdminMemberList - owner/admin read-back failed (updateMetadata memberList missing): %v",
			constants.LogPrefixService, err)
		return nil
	}
	members := memberWithRolesToChannelMembers(channelID, rows)
	fillMemberProfiles(apiCtx, s.db, members)
	return members
}

// =============================================================================
// API-019 removeBlacklist
// =============================================================================

// RemoveBlacklist removes from the blacklist (API-019).
//
// Only owner / admin can call; the whole flow is inside the business transaction (liveness check, consistent with all member write endpoints in the repo):
// LoadActiveChannelAndRequireRole locked liveness check (FOR UPDATE) + role check - channel not found / disbanded -> 7603; not owner/admin
// -> 7604. Removal semantics blacklist -> non-member: only DELETE the channel_blacklist row and write audit, **do not touch**
// channel_members; removing a pubkey not in the blacklist succeeds idempotently (0 rows matched is not an error).
// The response is an empty object (no succeeded/failed). No push is triggered.
func (s *Member) RemoveBlacklist(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.RemoveBlacklistParams,
	callerPubkey string,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return xerror.InvalidPubKey
	}

	uniq := dedupPreserveOrder(params.Pubkeys)
	payload, err := marshalPayload(params)
	if err != nil {
		return xerror.WithCause(xerror.InternalServerError, fmt.Errorf("RemoveBlacklist - audit payload serialization failed: %w", err))
	}
	auditChannelID := channelID

	var changed []string
	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Locked liveness check + role check (owner/admin): not found / disbanded -> 7603; not owner/admin -> 7604.
		// A disbanded channel soft-deletes channels but keeps the role trait, so liveness must be checked explicitly (FOR UPDATE), not just the role.
		if _, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, adminTraitLevel, s.memberRepo); e != nil {
			logger.Debugf("%s RemoveBlacklist - channel liveness / permission check failed: %v", constants.LogPrefixService, e)
			// Unblock: same remapping as block.
			return RemapChannelRoleErr(e, xerror.ChannelNotFound, xerror.PermissionDeniedGeneric)
		}

		// Batch removal from the blacklist (idempotent: as many rows are deleted as match, 0 rows is not an error); channel_members is untouched.
		existing, e := s.memberRepo.ListBlacklistedTx(tx, channelID, uniq)
		if e != nil {
			return e
		}
		for _, pk := range uniq {
			if _, ok := existing[pk]; ok {
				changed = append(changed, pk)
			}
		}
		if _, e := s.memberRepo.DeleteBlacklistTx(tx, channelID, uniq); e != nil {
			return stepErr(e, "RemoveBlacklist - failed to delete blacklist entries")
		}

		// Audit (record one operation log on removal).
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathRemoveBlacklist,
			Payload:        payload,
		}
		if e := s.memberRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return classifyDBError(txErr)
	}
	membershipChanged(s.subscriptions, changed, "")
	return nil
}

// dedupPreserveOrder dedupes and keeps the order of first appearance (idempotent handling of batch targets).
func dedupPreserveOrder(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
