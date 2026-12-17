package service

import (
	"fmt"
	"time"

	"github.com/google/uuid"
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
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
)

// defaultTransferExpireDuration is the fallback default validity of a transfer request (72h = 4320 min).
// The validity is read from system_config.transfer_expire_minutes; this constant is only a fallback when the DB read fails /
// the config value is invalid (<=0), to avoid a single-point config fault blocking transfer initiation.
const defaultTransferExpireDuration = 72 * time.Hour

// resolveTransferExpireDuration reads the transfer validity inside the transaction: takes system_config.transfer_expire_minutes
// and converts it to a Duration; on read failure or an invalid value (<=0) it falls back to defaultTransferExpireDuration and logs.
func (s *ChannelTransfer) resolveTransferExpireDuration(tx *gorm.DB, logger *log.ContextLogger) time.Duration {
	cfg, e := s.memberRepo.GetSystemConfigTx(tx)
	if e != nil || cfg == nil || cfg.TransferExpireMinutes <= 0 {
		logger.Warnf("%s ApplyChangeOwner - failed to read transfer_expire_minutes / invalid, falling back to default %v (err=%v)",
			constants.LogPrefixService, defaultTransferExpireDuration, e)
		return defaultTransferExpireDuration
	}
	return time.Duration(cfg.TransferExpireMinutes) * time.Minute
}

// ChannelTransfer is the channel transfer business use case (API-005 apply / API-006 three-in-one).
//
// Layered responsibilities: parameter parsing and validation are handled by the controller; this service carries the whole flow inside the transaction
// (locked liveness / role check + locked lookup of the transfer record + state machine judgment + permission branches + accept transferee liveness +
// state machine advance + accept cascading actions + audit), and after the transaction commits triggers pushes on three channels: Switchboard / Relay / mobile
// Push (transfer pending / accepted / rejected / expired, sent via the push server).
type ChannelTransfer struct {
	channelRepo   repo.ChannelRepository
	memberRepo    repo.MemberRepository
	transferRepo  repo.ChannelTransferRepository
	notifRepo     repo.NotificationRepository
	db            *infra.ChannelClient
	sbNotifier    sbnotifier.ChannelNotifier
	notifNotifier sbnotifier.NotificationNotifier // notification red-dot snapshot push
	relayNotifier relaynotifier.ChannelNotifier
	nameResolver  relaynotifier.NameResolver        // gray-text username pre-resolved outside the transaction
	pushNotifier  pushnotifier.TransferPushNotifier // mobile Push (transfer pending / accepted / rejected / expired)
	Config        model.Env
}

// NewChannelTransferService constructs the ChannelTransfer service (driven by fx; dependencies are all interfaces to ease test mocking).
func NewChannelTransferService(
	channelRepo repo.ChannelRepository,
	memberRepo repo.MemberRepository,
	transferRepo repo.ChannelTransferRepository,
	notifRepo repo.NotificationRepository,
	db *infra.ChannelClient,
	sbNotifier sbnotifier.ChannelNotifier,
	notifNotifier sbnotifier.NotificationNotifier,
	relayNotifier relaynotifier.ChannelNotifier,
	nameResolver relaynotifier.NameResolver,
	pushNotifier pushnotifier.TransferPushNotifier,
	cfg model.Env,
) *ChannelTransfer {
	return &ChannelTransfer{
		channelRepo:   channelRepo,
		memberRepo:    memberRepo,
		transferRepo:  transferRepo,
		notifRepo:     notifRepo,
		db:            db,
		sbNotifier:    sbNotifier,
		notifNotifier: notifNotifier,
		relayNotifier: relayNotifier,
		nameResolver:  nameResolver,
		pushNotifier:  pushNotifier,
		Config:        cfg,
	}
}

// ActionChangeOwner handles the channel transfer three-in-one action (API-006, operationId actionChannelChangeOwner).
//
// Flow (API-006, all inside the business transaction, steps 1-based):
//   - 1  call LoadActiveChannelAndRequireRole(memberTraitLevel). Liveness check + role validation
//     (a legitimate caller must be a currently active member of the channel; the fine-grained to/from_pubkey judgment is in step 3)
//   - 2  locate channel_transfers by transfer_id with a lock (miss / channel_id mismatch -> 7607)
//     not pending -> 7608; expires_at < now -> MarkExpired + 7608
//   - 3  permission branches: accept/reject must be = to_pubkey; cancel must be = from_pubkey
//   - 4  accept only: the transferee is still active (already left -> MarkExpired + 7608)
//   - 5  UPDATE channel_transfers SET status=<accepted/rejected/canceled>, resolved_at=now
//     WHERE id=? AND status='pending' (rows=0 -> 7608)
//   - 6  accept only: UPDATE channels SET owner_pubkey=to_pubkey, updated_at=now
//   - 7  accept only: UPDATE x 2 role traits (original owner -> member,2; transferee -> owner,0)
//   - 8  accept only and conditional: transferee is_hidden=true -> false
//   - 9  INSERT channel_audit_logs (written in all three states; the lazy-expiry path also writes)
func (s *ChannelTransfer) ActionChangeOwner(
	apiCtx *apicontext.ApiContext,
	channelID, applyIDStr string,
	params req.ChangeOwnerActionParams,
	callerPubkey string,
) (*res.ApplyChangeOwnerResponseData, error) {
	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	// applyId is the external transfer_id (UUID); located by transfer_id, a miss is merged into
	// the "request does not exist" branch, with no numeric parsing needed.
	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("ActionChangeOwner - failed to serialize audit payload: %w", err))
	}

	var transfer *modelgorm.ChannelTransfer
	var redDots []noticeRedDot
	// Transfer-expired push: set only on the "transferee deactivated, forced expiry" path (distinct from time-based lazy expiry, which the cron sweep pushes).
	var push004Owner, push004Receiver string
	// channelName is for the mobile Push title display (channelName field of the owner transfer push); captured inside the transaction.
	var channelName string
	auditChannelID := channelID
	// Pre-resolve the gray-text username before the transaction. On accept, caller==tr.ToPubkey (validated in step 3),
	// so resolving the caller covers the new channel owner's name; other actions do not send Relay gray text.
	names := s.nameResolver.ResolveNames(apiCtx, []string{callerPubkey})

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// ===== Step 1: locked liveness / role check (helper) =====
		// A legitimate caller must be an active channel member (on accept/reject to_pubkey is a member; on cancel
		// from_pubkey must be the owner during the pending phase). memberTraitLevel=2 is the widest threshold,
		// and the fine-grained to/from_pubkey judgment is pushed to the step 3 permission branches.
		ch, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, memberTraitLevel, s.memberRepo)
		if e != nil {
			// Channel transfer: 7604 -> generic no-permission entry; 7603 has no flow-specific message, so it stays a bare instance.
			return RemapChannelRoleErr(e, xerror.ChannelNotFound, xerror.PermissionDeniedGeneric)
		}
		channelName = ch.Name

		// ===== Step 2: locate the transfer record with a lock =====
		tr, e := s.transferRepo.GetByTransferIDForUpdateTx(tx, applyIDStr, channelID)
		if e != nil {
			return stepErr(e, "ActionChangeOwner - locked lookup of transfer record failed")
		}
		if tr == nil {
			return xerror.ChannelTransferApplyNotFound
		}

		// State machine judgment: status != pending -> always rejected (including already accepted/rejected/canceled/expired).
		if tr.Status != modelgorm.TransferStatusPending {
			return xerror.ChannelTransferStateInvalid
		}

		// Lazy expiry detection (the action-handling path of the three lazy-expiry points): expires_at < now, in the same transaction
		// set to expired + write audit then commit; the API returns 7608 outside the transaction based on transfer.Status==Expired.
		// Note: returning an error would make DoTx roll back entirely, discarding the lazy UPDATE / audit too - so return nil inside the transaction.
		didExpire, e := MaybeExpireTransfer(tx, tr, time.Now(), s.transferRepo)
		if e != nil {
			return stepErr(e, "ActionChangeOwner - lazy expiry marking failed")
		}
		if didExpire {
			if e := s.writeAuditLog(tx, callerPubkey, auditChannelID, payload); e != nil {
				return e
			}
			// Lazy expiry: advance the notifications on both sides to expired in sync.
			if e := updateOwnerTransferNoticeStatusTx(tx, s.notifRepo, applyIDStr,
				[]string{tr.ToPubkey, tr.FromPubkey}, modelgorm.TransferStatusExpired, time.Now().UnixMilli()); e != nil {
				return e
			}
			transfer = tr
			return nil
		}

		// ===== Step 3: permission branches =====
		switch params.Action {
		case "accept", "reject":
			if callerPubkey != tr.ToPubkey {
				return xerror.PermissionDeniedGeneric // channel transfer: generic no-permission error
			}
		case "cancel":
			// Anchored on from_pubkey, not falling back to channels.owner_pubkey: protects the semantics that "after accept completes, the original sender has become a member".
			if callerPubkey != tr.FromPubkey {
				return xerror.PermissionDeniedGeneric // channel transfer: generic no-permission error
			}
		}

		// ===== Step 4: accept only, check that the transferee is still active (otherwise treated as automatic expiry) =====
		if params.Action == "accept" {
			recv, e := s.memberRepo.GetMemberTx(tx, channelID, tr.ToPubkey)
			if e != nil {
				return stepErr(e, "ActionChangeOwner - transferee member query failed")
			}
			if recv == nil || recv.LeftAt != nil {
				// A transferee who has left / been blocked is treated as automatic expiry (forced expiry, not time-based, so it does not go through the MaybeExpireTransfer
				// time check but uses a direct conditional update): UPDATE + audit in the same transaction then commit, and the API returns 7608
				// outside the transaction based on transfer.Status==Expired (same definition as step 2).
				if _, e := s.transferRepo.ExpireIfPendingTx(tx, tr.ID); e != nil {
					return stepErr(e, "ActionChangeOwner - transferee-deactivated lazy expiry failed")
				}
				if e := s.writeAuditLog(tx, callerPubkey, auditChannelID, payload); e != nil {
					return e
				}
				// Transferee deactivated, forced expiry: advance the notifications on both sides to expired in sync.
				if e := updateOwnerTransferNoticeStatusTx(tx, s.notifRepo, applyIDStr,
					[]string{tr.ToPubkey, tr.FromPubkey}, modelgorm.TransferStatusExpired, time.Now().UnixMilli()); e != nil {
					return e
				}
				// Red-dot collection (transferee + original owner), merged and deduplicated after the transaction and pushed once (same definition as the three departure paths).
				dots, e := collectNoticeRedDotTx(tx, s.notifRepo, []string{tr.ToPubkey, tr.FromPubkey})
				if e != nil {
					return e
				}
				redDots = dots
				// Transfer-expired push target capture: original owner (recipient) + transferee (sender), pushed after the transaction.
				push004Owner = tr.FromPubkey
				push004Receiver = tr.ToPubkey
				tr.Status = modelgorm.TransferStatusExpired
				transfer = tr
				return nil
			}
		}

		// ===== Step 5: state machine advance (with WHERE status='pending' to prevent concurrent overwrites) =====
		newStatus := actionToTransferStatus(params.Action)
		rows, e := s.transferRepo.UpdateStatusFromPendingTx(tx, tr.ID, newStatus)
		if e != nil {
			return stepErr(e, "ActionChangeOwner - state machine advance failed")
		}
		if rows == 0 {
			// Advanced first by another concurrent transaction: return 7608 (the client distinguishes by the status text).
			return xerror.ChannelTransferStateInvalid
		}

		// ===== Steps 6 / 7 / 8: cascading actions of the accept branch only =====
		if params.Action == "accept" {
			// Step 6: denormalized cache (the authoritative source is still channel_member_traits).
			fields := map[string]any{
				"owner_pubkey": tr.ToPubkey,
				"updated_at":   time.Now(),
			}
			if e := s.channelRepo.UpdateChannelFieldsTx(tx, channelID, fields); e != nil {
				return stepErr(e, "ActionChangeOwner - failed to update owner_pubkey cache")
			}
			// Step 7: role swap (original owner -> member,2; transferee -> owner,0; does not touch permission_deny).
			if e := s.memberRepo.UpdateRoleTraitTypeLevelTx(tx, channelID, tr.FromPubkey, "member", memberTraitLevel); e != nil {
				return stepErr(e, "ActionChangeOwner - failed to demote the original owner")
			}
			if e := s.memberRepo.UpdateRoleTraitTypeLevelTx(tx, channelID, tr.ToPubkey, "owner", ownerTraitLevel); e != nil {
				return stepErr(e, "ActionChangeOwner - failed to promote the transferee to owner")
			}
			// Step 8: if the transferee was hidden -> automatically unhide (only that one row; the is_hidden=true condition provides idempotency protection).
			if e := s.memberRepo.UpdateIsHiddenFalseTx(tx, channelID, tr.ToPubkey); e != nil {
				return stepErr(e, "ActionChangeOwner - failed to unhide the transferee")
			}
			// Step 8.5: the role swap only changes channel_member_traits and does not touch channel_members;
			// the updated_at of both from/to active rows must be bumped explicitly, otherwise the API-032 delta sync
			// (updated_at>since) misses this owner change -> the "my channel list" of the transferee / original owner
			// would not show it. Step 8 only incidentally bumps the transferee's row when the transferee was hidden, which cannot be relied on.
			if e := s.memberRepo.TouchActiveMembersUpdatedAtTx(tx, channelID, []string{tr.FromPubkey, tr.ToPubkey}); e != nil {
				return stepErr(e, "ActionChangeOwner - bump from/to updated_at failed")
			}

			// ===== Relay gray text (synchronous delivery inside the transaction, rollback on failure; channelOwnerTransferred) =====
			// channelOwnerTransferred is a single event p=channelID; after the frontend receives the Switchboard notification it pulls the
			// gray text from the relay, so it must be atomically consistent with the owner change. activeMembers is no longer used for fan-out; pass nil.
			if e := s.relayNotifier.NotifyOwnerTransferred(apiCtx, channelID, tr.FromPubkey, tr.ToPubkey, nil, names); e != nil {
				return e
			}
		}

		// ===== Step 9: audit (written once for each of the three success states; the lazy-expiry path already wrote it before returning earlier) =====
		if e := s.writeAuditLog(tx, callerPubkey, auditChannelID, payload); e != nil {
			return e
		}

		// ===== Step 10: transfer notification status advance =====
		// accept/reject/cancel update the status_info of the notifications on both sides to the new status in one go by applyId.
		if e := updateOwnerTransferNoticeStatusTx(tx, s.notifRepo, applyIDStr,
			[]string{tr.ToPubkey, tr.FromPubkey}, newStatus, time.Now().UnixMilli()); e != nil {
			return e
		}
		// Compute the red-dot snapshots of both sides inside the transaction (transferee + original owner), for pushing after the transaction.
		dots, e := collectNoticeRedDotTx(tx, s.notifRepo, []string{tr.ToPubkey, tr.FromPubkey})
		if e != nil {
			return e
		}
		redDots = dots

		// In memory, tr.Status is synced to the new status, for building the response after the transaction.
		tr.Status = newStatus
		transfer = tr
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	// The lazy expiry paths (step 2 / step 4) committed status='expired' + audit inside the transaction,
	// and the API still needs to return 7608. Only the "transferee deactivated, forced expiry" (step 4) actively notifies the original owner;
	// time-based lazy expiry (step 2) is pushed by the cron timeout sweep and is not sent by this path.
	if transfer != nil && transfer.Status == modelgorm.TransferStatusExpired {
		if push004Owner != "" {
			// Transferee deactivated, forced expiry: shares dispatchTransferExpired with the three departure paths and cron,
			// with a unified definition - adds the transferOwner(expired) WS + red dot that was previously the only one missing.
			data := &res.ApplyChangeOwnerResponseData{
				ChannelId:    channelID,
				ApplyId:      applyIDStr,
				TargetPubkey: push004Receiver,
				ExpiredAt:    transfer.ExpiresAt.UnixMilli(),
				Status:       modelgorm.TransferStatusExpired,
			}
			dispatchTransferExpired(apiCtx, s.sbNotifier, s.pushNotifier, channelName, data, push004Owner)
			pushNoticeRedDots(apiCtx, s.notifNotifier, time.Now().UnixMilli(), redDots)
		}
		return nil, xerror.ChannelTransferStateInvalid
	}

	// ===== Assemble the response (same schema as API-005: ApplyChangeOwnerResponseData) =====
	data := &res.ApplyChangeOwnerResponseData{
		ChannelId:    channelID,
		ApplyId:      applyIDStr,
		TargetPubkey: transfer.ToPubkey,
		ExpiredAt:    transfer.ExpiresAt.UnixMilli(),
		Status:       transfer.Status,
	}

	// ===== Push after the transaction commits (triggered separately per channel; failure is log.Warn and does not block) =====
	s.dispatchPush(apiCtx, transfer, channelName, data)
	// Notification red-dot snapshot push: transferee + original owner, multiple devices.
	pushNoticeRedDots(apiCtx, s.notifNotifier, time.Now().UnixMilli(), redDots)

	return data, nil
}

// dispatchPush triggers pushes on separate channels by status after the transaction commits.
//   - accept: SB (event 1 transferOwner + event 2 updateMember) + Relay (gray text channelOwnerTransferred) + accepted push (mobile)
//   - reject: SB (event 1 transferOwner) + rejected push (mobile)
//   - cancel: SB (event 1 transferOwner) (no mobile push)
func (s *ChannelTransfer) dispatchPush(
	apiCtx *apicontext.ApiContext,
	tr *modelgorm.ChannelTransfer,
	channelName string,
	data *res.ApplyChangeOwnerResponseData,
) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// The accept branch needs the event 2 audience + memberList data.
	var (
		activeMembers []string
		memberList    []res.ChannelMember
	)
	if data.Status == "accepted" {
		pubkeys, err := s.memberRepo.ListActiveMemberPubkeys(apiCtx, tr.ChannelID)
		if err != nil {
			logger.Warnf("%s dispatchPush - ListActiveMemberPubkeys failed (channel=%s): %v",
				constants.LogPrefixService, tr.ChannelID, err)
		} else {
			activeMembers = pubkeys
		}
		members, err := s.memberRepo.ListMembersByPubkeysAsMemberWithRole(apiCtx, tr.ChannelID, []string{tr.FromPubkey, tr.ToPubkey})
		if err != nil {
			logger.Warnf("%s dispatchPush - ListMembersByPubkeysAsMemberWithRole failed (channel=%s): %v",
				constants.LogPrefixService, tr.ChannelID, err)
		} else {
			memberList = memberWithRolesToChannelMembers(tr.ChannelID, members)
			fillMemberProfiles(apiCtx, s.db, memberList)
		}
	}

	// the Relay channelOwnerTransferred gray text was already delivered synchronously inside the transaction (rollback on failure);
	// here only Switchboard is sent after the transaction commits (best-effort, failure does not roll back the committed transaction).
	// Switchboard channel (all three states accept/reject/cancel send event 1, and accept additionally sends event 2).
	if err := s.sbNotifier.NotifyOwnerTransferred(apiCtx, data, tr.FromPubkey, memberList, activeMembers); err != nil {
		logger.Warnf("%s dispatchPush - Switchboard NotifyOwnerTransferred failed (channel=%s, status=%s): %v",
			constants.LogPrefixService, tr.ChannelID, data.Status, err)
	}

	// Push channel (mobile push; pushed to the original owner, sender = the transferee to_pubkey. cancel does not send).
	switch data.Status {
	case "accepted":
		s.pushNotifier.NotifyTransferAccepted(apiCtx, tr.ChannelID, channelName, tr.FromPubkey, tr.ToPubkey)
	case "rejected":
		s.pushNotifier.NotifyTransferRejected(apiCtx, tr.ChannelID, channelName, tr.FromPubkey, tr.ToPubkey)
	}
}

// memberWithRolesToChannelMembers converts the repo view into a res.ChannelMember slice.
//
// Name / Avatar are not filled here: callers backfill them in batch as needed via fillMemberProfiles (mosavi_user.user_profile).
func memberWithRolesToChannelMembers(channelID string, rows []repo.MemberWithRole) []res.ChannelMember {
	out := make([]res.ChannelMember, 0, len(rows))
	for _, m := range rows {
		out = append(out, res.ChannelMember{
			ChannelId: channelID,
			Pubkey:    m.Pubkey,
			Role:      m.Role,
			IsHidden:  m.IsHidden,
			JoinedAt:  m.JoinedAt,
			Alias:     m.Alias,
			UpdatedAt: m.UpdatedAt,
		})
	}
	return out
}

// writeAuditLog writes a channel_audit_logs row (same definition as API-014 / API-015).
func (s *ChannelTransfer) writeAuditLog(tx *gorm.DB, callerPubkey, channelID string, payload datatypes.JSON) error {
	auditChannelID := channelID
	auditRow := &modelgorm.ChannelAuditLog{
		OperatorPubkey: callerPubkey,
		ChannelID:      &auditChannelID,
		APIPath:        constants.AuditPathActionChangeOwner,
		Payload:        payload,
	}
	return s.channelRepo.CreateAuditLogTx(tx, auditRow)
}

// actionToTransferStatus maps the action input -> the channel_transfers.status literal (cancel -> "canceled", as in the API definition).
func actionToTransferStatus(action string) string {
	switch action {
	case "accept":
		return modelgorm.TransferStatusAccepted
	case "reject":
		return modelgorm.TransferStatusRejected
	case "cancel":
		return modelgorm.TransferStatusCanceled
	default:
		return ""
	}
}

// ApplyChangeOwner initiates a channel transfer request (API-005).
//
// Flow (all inside the business transaction):
//   - 1  call LoadActiveChannelAndRequireRole(ownerTraitLevel). Liveness check + owner validation
//     (failure -> 7603 / 7604)
//   - 2  transferee validation: targetPubkey == caller / not in the channel / left_at non-empty -> 7609
//   - 3  concurrent pending check (FOR UPDATE + expires_at>now): hit -> 7611
//   - 4  INSERT channel_transfers (status=pending, expires_at=now+72h)
//   - 5  INSERT channel_audit_logs (one row)
//
// Push after the transaction commits: Switchboard transferOwner(pending) (transferee banner +
// initiator multi-device sync) + transfer-invitation push (transferee mobile push); the notification red-dot snapshot is carried separately.
func (s *ChannelTransfer) ApplyChangeOwner(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.ApplyChangeOwnerParams,
	callerPubkey string,
) (*res.ApplyChangeOwnerResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("ApplyChangeOwner - failed to serialize audit payload: %w", err))
	}

	auditChannelID := channelID
	var inserted *modelgorm.ChannelTransfer
	var redDots []noticeRedDot
	// channelName is for the transfer-invitation push title (the push template's channelName field); captured inside the transaction.
	var channelName string

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// ===== Step 1: locked liveness / role check (owner-only) =====
		ch, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, ownerTraitLevel, s.memberRepo)
		if e != nil {
			// Channel transfer: 7604 -> generic no-permission entry; 7603 has no flow-specific message, so it stays a bare instance.
			return RemapChannelRoleErr(e, xerror.ChannelNotFound, xerror.PermissionDeniedGeneric)
		}
		channelName = ch.Name

		// ===== Step 2: transferee validation =====
		// The caller must be the owner (already validated in step 1); target == caller means the owner transferring to themselves, which is judged invalid directly.
		if params.TargetPubkey == callerPubkey {
			return xerror.ChannelTransferInvalidTarget
		}
		recv, e := s.memberRepo.GetMemberTx(tx, channelID, params.TargetPubkey)
		if e != nil {
			return stepErr(e, "ApplyChangeOwner - transferee member query failed")
		}
		if recv == nil || recv.LeftAt != nil {
			return xerror.ChannelTransferInvalidTarget
		}

		// ===== Step 3: concurrent pending check (FOR UPDATE) =====
		// The initiate path of the three lazy-expiry points: take all pendings of this channel (with a lock) and lazily expire them one by one;
		// only an active, unexpired pending that still exists blocks a new initiation (7611). Expired pendings are set to expired in the same transaction
		// and do not count toward the concurrency constraint (consistent with API-006 lazy expiry and Mosavi-Group-Service; filtering is not left to cron).
		pendings, e := s.transferRepo.ListPendingByChannelForUpdateTx(tx, channelID)
		if e != nil {
			return stepErr(e, "ApplyChangeOwner - concurrent pending check failed")
		}
		now := time.Now()
		for _, p := range pendings {
			didExpire, e := MaybeExpireTransfer(tx, p, now, s.transferRepo)
			if e != nil {
				return stepErr(e, "ApplyChangeOwner - lazy fallback expiry of expired pending failed")
			}
			if !didExpire {
				// An active, unexpired pending -> block (the expired push is sent uniformly by cron, and this path does not re-send).
				return xerror.ChannelTransferPendingExists
			}
			// Old pending lazily expired: advance the notifications on both sides to expired in sync.
			if e := updateOwnerTransferNoticeStatusTx(tx, s.notifRepo, p.TransferID,
				[]string{p.ToPubkey, p.FromPubkey}, modelgorm.TransferStatusExpired, now.UnixMilli()); e != nil {
				return e
			}
		}

		// ===== Step 4: INSERT channel_transfers =====
		// transfer_id is the external applyId: the service layer generates the UUID (consistent with Mosavi-Group-Service).
		// The validity is read from system_config.transfer_expire_minutes; on read failure / invalid value it falls back to the default 72h.
		expireDuration := s.resolveTransferExpireDuration(tx, logger)
		row := &modelgorm.ChannelTransfer{
			TransferID: uuid.NewString(),
			ChannelID:  channelID,
			FromPubkey: callerPubkey,
			ToPubkey:   params.TargetPubkey,
			Status:     modelgorm.TransferStatusPending,
			ExpiresAt:  time.Now().Add(expireDuration),
		}
		if e := s.transferRepo.CreateTx(tx, row); e != nil {
			return stepErr(e, "ApplyChangeOwner - INSERT channel_transfers failed")
		}

		// ===== Step 5: INSERT channel_audit_logs =====
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathApplyChangeOwner,
			Payload:        payload,
		}
		if e := s.channelRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return stepErr(e, "ApplyChangeOwner - audit write failed")
		}

		// ===== Step 6: transfer notification write (both sides) =====
		// One pending notification row each for the transferee + the original owner (same content.applyId), each cleaned up to the cap of 100.
		if e := writeOwnerTransferNoticesTx(tx, s.notifRepo,
			channelID, row.TransferID, callerPubkey, params.TargetPubkey,
			time.Now().UnixMilli(), row.ExpiresAt.UnixMilli()); e != nil {
			return stepErr(e, "ApplyChangeOwner - notification write failed")
		}
		// Compute the red-dot snapshots of both sides inside the transaction (transferee + original owner), for pushing after the transaction.
		dots, e := collectNoticeRedDotTx(tx, s.notifRepo, []string{params.TargetPubkey, callerPubkey})
		if e != nil {
			return e
		}
		redDots = dots

		inserted = row
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	// applyId: externally uses transfer_id (UUID), without exposing the internal BIGSERIAL id.
	data := &res.ApplyChangeOwnerResponseData{
		ChannelId:    channelID,
		ApplyId:      inserted.TransferID,
		TargetPubkey: inserted.ToPubkey,
		ExpiredAt:    inserted.ExpiresAt.UnixMilli(),
		Status:       inserted.Status,
	}

	// Notification red-dot snapshot push: transferee + original owner, multiple devices (failure is only Warn, does not block).
	pushNoticeRedDots(apiCtx, s.notifNotifier, time.Now().UnixMilli(), redDots)

	// ===== Switchboard transferOwner (initiation state: transferee banner + initiator multi-device sync of pending) =====
	// Reuses the same entry as API-006: event 1 transferOwner does not branch on status (pending likewise pushes to
	// [transferee, initiator] multiple devices), and event 2 updateMember is triggered only on accept, so pending naturally does not send it.
	if err := s.sbNotifier.NotifyOwnerTransferred(apiCtx, data, callerPubkey, nil, nil); err != nil {
		logger.Warnf("%s ApplyChangeOwner - Switchboard transferOwner(pending) push failed (channel=%s): %v",
			constants.LogPrefixService, channelID, err)
	}
	// Transfer-invitation push: the transferee "received a channel transfer invitation" (mobile push; sender = the initiating owner).
	s.pushNotifier.NotifyTransferPending(apiCtx, channelID, channelName, data.TargetPubkey, callerPubkey)

	return data, nil
}
