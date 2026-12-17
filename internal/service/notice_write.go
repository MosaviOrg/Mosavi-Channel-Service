package service

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
)

// notice_write.go - channel notification writing, service-layer common helpers.
//
// owner_transfer is the only type in phase one: the channel transfer state machine drives the lifecycle of the notification with the same applyId.
// Both ends get a row: when pending, one row each is written for the transferee + the original owner (notice_id differs,
// content.applyId is the same); later status advances update both rows' status_info at once by applyId.
//
// These helpers take the business transaction tx and are called inside their own DoTx by the host endpoints (API-005 ApplyChangeOwner /
// API-006 ActionChangeOwner / API-009 DisbandChannel / cron timeout),
// committed in the same transaction as the write of the transfer record.

// ownerTransferContentSnapshot is the persisted content structure (7 fields, immutable after creation).
// Deliberately separate from res.ChannelOwnerTransferNoticeContent: fromName/toName
// are display names filled in dynamically on the API-021 read side and are not part of the persisted snapshot - the persisted bytes are exactly the same as before the extra fields.
type ownerTransferContentSnapshot struct {
	ChannelId       string `json:"channelId"`
	ApplyId         string `json:"applyId"`
	FromOwnerPubkey string `json:"fromOwnerPubkey"`
	ToOwnerPubkey   string `json:"toOwnerPubkey"`
	Status          string `json:"status"`
	CreatedAt       int64  `json:"createdAt"`
	ExpiredAt       int64  `json:"expiredAt"`
}

// buildOwnerTransferNoticeContent builds the content snapshot of an owner_transfer notification
// (immutable after creation; later status advances only change status_info, and the read side merges to override content.status).
func buildOwnerTransferNoticeContent(
	channelID, applyID, fromPubkey, toPubkey, status string,
	createdAtMs, expiredAtMs int64,
) (datatypes.JSON, error) {
	content := ownerTransferContentSnapshot{
		ChannelId:       channelID,
		ApplyId:         applyID,
		FromOwnerPubkey: fromPubkey,
		ToOwnerPubkey:   toPubkey,
		Status:          status,
		CreatedAt:       createdAtMs,
		ExpiredAt:       expiredAtMs,
	}
	b, err := json.Marshal(content)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(b), nil
}

// buildNoticeStatusInfo builds the status_info JSONB ({status, resolvedAt}).
// resolvedAtMs is the time of the status advance (pass 0 in the pending phase).
func buildNoticeStatusInfo(status string, resolvedAtMs int64) (datatypes.JSON, error) {
	b, err := json.Marshal(notificationStatusInfo{Status: status, ResolvedAt: resolvedAtMs})
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(b), nil
}

// writeOwnerTransferNoticesTx writes the owner_transfer pending notifications for both ends inside the business transaction
// (one row each for the transferee + the original owner) and triggers the physical cleanup at the limit of 100 for each.
// createdAtMs is the write time, expiredAtMs is the 72h deadline of the transfer; status is fixed to pending.
func writeOwnerTransferNoticesTx(
	tx *gorm.DB,
	notifRepo repo.NotificationRepository,
	channelID, applyID, fromPubkey, toPubkey string,
	createdAtMs, expiredAtMs int64,
) error {
	content, err := buildOwnerTransferNoticeContent(
		channelID, applyID, fromPubkey, toPubkey, modelgorm.TransferStatusPending, createdAtMs, expiredAtMs)
	if err != nil {
		return err
	}
	statusInfo, err := buildNoticeStatusInfo(modelgorm.TransferStatusPending, 0)
	if err != nil {
		return err
	}
	expired := expiredAtMs
	// Both ends: transferee first, original owner second (same content, only the owning pubkey differs).
	for _, pubkey := range []string{toPubkey, fromPubkey} {
		row := &modelgorm.ChannelNotification{
			NoticeID:   uuid.NewString(),
			ChannelID:  channelID,
			Pubkey:     pubkey,
			NoticeType: modelgorm.NoticeTypeOwnerTransfer,
			Content:    content,
			StatusInfo: statusInfo,
			CreatedAt:  createdAtMs,
			ExpiredAt:  &expired,
		}
		if e := notifRepo.CreateNotificationTx(tx, row); e != nil {
			return e
		}
		if e := notifRepo.TrimOver100Tx(tx, pubkey); e != nil {
			return e
		}
	}
	return nil
}

// updateOwnerTransferNoticeStatusTx advances both ends' notification status_info by applyId inside the business transaction
// to the new status (accepted/rejected/canceled/expired). rows=0 (the notification was already deleted by both ends) is not an error.
func updateOwnerTransferNoticeStatusTx(
	tx *gorm.DB,
	notifRepo repo.NotificationRepository,
	applyID string,
	pubkeys []string,
	status string,
	resolvedAtMs int64,
) error {
	statusInfo, err := buildNoticeStatusInfo(status, resolvedAtMs)
	if err != nil {
		return err
	}
	_, err = notifRepo.UpdateStatusByApplyIDTx(tx, applyID, pubkeys, statusInfo)
	return err
}

// noticeRedDot is the red-dot snapshot of a single pubkey (computed inside the transaction, for the push after the transaction).
type noticeRedDot struct {
	pubkey         string
	unreadCount    int64
	latestNoticeAt int64
}

// collectNoticeRedDotTx computes the red-dot snapshot (unreadCount +
// latestNoticeAt) for the given pubkeys inside the business transaction, for the push after the transaction commits (same contract as the API-021 read side: unread = not deleted + not expired +
// created_at > last_read_at; latestNoticeAt = created_at of the newest one).
func collectNoticeRedDotTx(tx *gorm.DB, notifRepo repo.NotificationRepository, pubkeys []string) ([]noticeRedDot, error) {
	out := make([]noticeRedDot, 0, len(pubkeys))
	for _, pk := range pubkeys {
		var lastReadAt int64
		rs, e := notifRepo.GetReadStatusByPubkeyTx(tx, pk)
		if e != nil {
			return nil, e
		}
		if rs != nil {
			lastReadAt = rs.LastReadAt
		}
		cnt, e := notifRepo.CountUnreadByPubkeyTx(tx, pk, lastReadAt)
		if e != nil {
			return nil, e
		}
		var latest int64
		rows, e := notifRepo.ListByPubkeyTx(tx, pk)
		if e != nil {
			return nil, e
		}
		if len(rows) > 0 {
			latest = rows[0].CreatedAt
		}
		out = append(out, noticeRedDot{pubkey: pk, unreadCount: cnt, latestNoticeAt: latest})
	}
	return out, nil
}

// pushNoticeRedDots pushes the red-dot snapshot per pubkey after the transaction commits (failures are logged by the notifier internally with log.Warn,
// not blocking and not rolling back the committed transaction). syncAt is the 13-digit millisecond of the push moment.
func pushNoticeRedDots(apiCtx *apicontext.ApiContext, notifier sbnotifier.NotificationNotifier, syncAt int64, dots []noticeRedDot) {
	for _, d := range dots {
		_ = notifier.NotifyNoticeArrived(apiCtx, d.pubkey, int(d.unreadCount), syncAt, d.latestNoticeAt)
	}
}

// transferExpiredPushTarget is the snapshot needed for per-item dispatch after the transaction when a pending transfer expires because the transferee left:
// the original owner (fromPubkey, = expired push recipient / WS sender), the transferee (toPubkey,
// = expired push sender / WS targetPubkey), and the applyID / channelID / expiresAtMs
// needed to build the transferOwner(expired) WS payload.
type transferExpiredPushTarget struct {
	channelID   string
	applyID     string // = ChannelTransfer.TransferID (external applyId)
	toPubkey    string // the transferee
	fromPubkey  string // the original owner
	expiresAtMs int64  // = ChannelTransfer.ExpiresAt.UnixMilli()
}

// toResponseData assembles the payload reused by the transferOwner(expired) WS / mobile Push
// (same schema as API-005/006 res.ApplyChangeOwnerResponseData, Status is always expired).
func (t transferExpiredPushTarget) toResponseData() *res.ApplyChangeOwnerResponseData {
	return &res.ApplyChangeOwnerResponseData{
		ChannelId:    t.channelID,
		ApplyId:      t.applyID,
		TargetPubkey: t.toPubkey,
		ExpiredAt:    t.expiresAtMs,
		Status:       modelgorm.TransferStatusExpired,
	}
}

// expireTransfersForLeavingMembersTx: when a member leaves (quits / is kicked / is blacklisted), sets their pending transfers as
// transferee (to_pubkey) to expired in the same transaction, and advances both ends' notifications by applyId
// (expired); returns the red-dot snapshot + expired push targets for the caller to push after the transaction commits.
//
// Different from the "channel-level full expiry" of API-009 DisbandChannel (channel.go ExpireAllPendingByChannelIDTx):
// this helper is "member-level expiry by transferee", calling ExpireIfPendingTx one by one (conditional status='pending',
// if concurrency / cron wins first then rows=0, skipped, no duplicate push). Under the same-channel concurrency constraint there is at most 1 pending, so querying by
// channel and then filtering by to_pubkey is equivalent to querying by to_pubkey.
//
// leftPubkeys is all the leaving / operation targets passed by the caller (including those who had already left, which incidentally cleans up leftover dirty
// pending); the helper filters only by to_pubkey match and does not distinguish this detach from already left.
func expireTransfersForLeavingMembersTx(
	tx *gorm.DB,
	transferRepo repo.ChannelTransferRepository,
	notifRepo repo.NotificationRepository,
	channelID string,
	leftPubkeys []string,
	now time.Time,
) (redDots []noticeRedDot, push004 []transferExpiredPushTarget, err error) {
	if len(leftPubkeys) == 0 {
		return nil, nil, nil
	}
	// Fetch all pending of this channel with a lock (to get applyId for the notification advance).
	pendings, err := transferRepo.ListPendingByChannelForUpdateTx(tx, channelID)
	if err != nil {
		return nil, nil, err
	}
	if len(pendings) == 0 {
		return nil, nil, nil
	}
	leftSet := make(map[string]struct{}, len(leftPubkeys))
	for _, pk := range leftPubkeys {
		leftSet[pk] = struct{}{}
	}
	nowMs := now.UnixMilli()
	seen := make(map[string]struct{}, len(pendings)*2)
	var noticePubkeys []string
	for _, p := range pendings {
		if _, hit := leftSet[p.ToPubkey]; !hit {
			continue // only expire those matching the transferee
		}
		rows, e := transferRepo.ExpireIfPendingTx(tx, p.ID)
		if e != nil {
			return nil, nil, e
		}
		if rows == 0 {
			continue // concurrency / cron already expired it first, skip (no duplicate notification advance / push)
		}
		// Both ends' notifications (transferee + original owner) are advanced to expired synchronously by applyId.
		if e := updateOwnerTransferNoticeStatusTx(tx, notifRepo, p.TransferID,
			[]string{p.ToPubkey, p.FromPubkey}, modelgorm.TransferStatusExpired, nowMs); e != nil {
			return nil, nil, e
		}
		for _, pk := range []string{p.ToPubkey, p.FromPubkey} {
			if _, ok := seen[pk]; !ok {
				seen[pk] = struct{}{}
				noticePubkeys = append(noticePubkeys, pk)
			}
		}
		push004 = append(push004, transferExpiredPushTarget{
			channelID:   channelID,
			applyID:     p.TransferID,
			toPubkey:    p.ToPubkey,
			fromPubkey:  p.FromPubkey,
			expiresAtMs: p.ExpiresAt.UnixMilli(),
		})
	}
	if len(noticePubkeys) > 0 {
		redDots, err = collectNoticeRedDotTx(tx, notifRepo, noticePubkeys)
		if err != nil {
			return nil, nil, err
		}
	}
	return redDots, push004, nil
}

// dispatchTransferExpired: after a transfer is set to expired inside the transaction and the transaction commits, dispatches two pushes per "single transfer":
// the Switchboard transferOwner(expired) status sync WS + the mobile expired push; the two each
// only Warn on failure and do not block each other. Applies to every trigger source that has "already set expired inside the transaction" (cron timeout, transferee leaving:
// quit / kicked / blacklisted, API-006 transferee deactivated), unifying the contract and eliminating the earlier gap where only cron sent the WS
//
// Red dots are not in this function: a red dot is an unread snapshot aggregated by pubkey, and the callers merge, dedupe and push it once with
// pushNoticeRedDots after all transfers are handled. WS audience = transferee + original owner, both parties' multiple devices
// (memberList / activeMembers are nil, event 2 is not sent for non-accepted); same contract as the transferOwner
// event of a channel transfer.
func dispatchTransferExpired(
	apiCtx *apicontext.ApiContext,
	sb sbnotifier.ChannelNotifier,
	pn pushnotifier.TransferPushNotifier,
	channelName string,
	data *res.ApplyChangeOwnerResponseData,
	fromPubkey string,
) {
	if err := sb.NotifyOwnerTransferred(apiCtx, data, fromPubkey, nil, nil); err != nil {
		log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId()).
			Warnf("%s dispatchTransferExpired - transferOwner(expired) failed (channel=%s applyId=%s): %v",
				constants.LogPrefixService, data.ChannelId, data.ApplyId, err)
	}
	pn.NotifyTransferExpired(apiCtx, data.ChannelId, channelName, fromPubkey, data.TargetPubkey)
}
