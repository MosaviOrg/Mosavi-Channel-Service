package service

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/alphabetic"
)

// sweepTransferBatchSize is the candidate limit of a single sweep: avoids long transactions / oversized result sets,
// timed-out pending rows not cleared are picked up by the next scheduling cycle (cron runs every 1-5 minutes).
const sweepTransferBatchSize = 500

// ErrJobNotAllowed jobName is not in the allow-list for manual triggering (S2S-008).
var ErrJobNotAllowed = errors.New("job not allowed for manual trigger")

// JobResult S2S-008 manual trigger result: job name + number of items processed this time (semantics depend on the job).
type JobResult struct {
	Job      string
	Affected int
}

// RunJob S2S-008 manually triggers a background job: dispatches to the matching job method according to the allow-list.
//
// Currently only sweep-transfer-expiry is open (bounded batch, suitable for synchronous triggering); other jobs return
// ErrJobNotAllowed. To add a triggerable job, extend the allow-list in this switch
// (see S2S-008-triggerCronJob).
func (s *Cron) RunJob(apiCtx *apicontext.ApiContext, jobName string) (*JobResult, error) {
	switch jobName {
	case constants.JobNameSweepTransferExpiry:
		n, err := s.SweepExpiredTransfers(apiCtx)
		if err != nil {
			return nil, err
		}
		return &JobResult{Job: jobName, Affected: n}, nil
	default:
		return nil, ErrJobNotAllowed
	}
}

// alphabeticBackfillBatchSize is the per-batch limit for the AlphabeticIndex backfill: keyset pagination by primary key,
// at most this many rows are loaded into memory per batch, avoiding loading the whole table with one Find / long scans.
const alphabeticBackfillBatchSize = 500

// transferTxRunner is the transaction execution entry point (*infra.ChannelClient satisfies it naturally).
//
// Extracted as a minimal interface instead of holding *infra.ChannelClient directly: the per-row expiry in sweep must complete inside a transaction
// (status flip + notice status_info advance + red-dot snapshot collection committed atomically in the same transaction),
// and it also lets SweepExpiredTransfers be covered by pure mock unit tests without connecting to a real DB.
type transferTxRunner interface {
	DoTx(apiCtx *apicontext.ApiContext, fn func(tx *gorm.DB) error) error
}

// channelNameReader is the minimal read interface needed by the cron expired push to get the channel name for the title (repo.ChannelRepository
// satisfies it naturally). The narrow interface is extracted for the same reason as transferTxRunner: it lets dispatchExpiredPush be covered by pure mock
// unit tests without connecting to a real DB.
type channelNameReader interface {
	GetChannelByID(ctx *apicontext.ApiContext, id string) (*modelgorm.Channel, error)
}

// Cron is the collection of background job use cases (corresponds to external scheduler entries).
//
// It currently contains Heartbeat (wiring liveness probe) and SweepExpiredTransfers (active scan of transfers
// timed out after 72h); more will be added once the corresponding models / services are ready, according to docs/design/overview.md
// (channel_member_traits expiry cleanup, daily rotation of hidden identities, etc.).
type Cron struct {
	transferRepo  repo.ChannelTransferRepository
	channelRepo   channelNameReader // the expired push gets the channel name for its title (channelName)
	notifRepo     repo.NotificationRepository
	db            transferTxRunner
	client        *infra.ChannelClient // raw DB handle (alphabetic-backfill batch scan / write-back)
	sbNotifier    sbnotifier.ChannelNotifier
	notifNotifier sbnotifier.NotificationNotifier   // notification red-dot snapshot push
	pushNotifier  pushnotifier.TransferPushNotifier // mobile Push (cron expiry reuses NotifyTransferExpired)
}

// NewCronService constructs the Cron service (fx driven).
//
// All dependencies are provided by service.Module: transferRepo / notifRepo / db carry the sweep's scan,
// per-row idempotent expiry and notice status advance; sbNotifier reuses the existing channel transfer transferOwner push
// (the expired variant passes Status="expired" directly); notifNotifier pushes the red-dot snapshot; pushNotifier sends
// the "expired" mobile push. The cron process does not wire the Relay / Switchboard Run loop, but the Pusher /
// Push transport is still constructed by infra and can push to the peer directly (see app.NewCron).
func NewCronService(
	transferRepo repo.ChannelTransferRepository,
	channelRepo repo.ChannelRepository,
	notifRepo repo.NotificationRepository,
	db *infra.ChannelClient,
	sbNotifier sbnotifier.ChannelNotifier,
	notifNotifier sbnotifier.NotificationNotifier,
	pushNotifier pushnotifier.TransferPushNotifier,
) *Cron {
	return &Cron{
		transferRepo:  transferRepo,
		channelRepo:   channelRepo,
		notifRepo:     notifRepo,
		db:            db,
		client:        db,
		sbNotifier:    sbNotifier,
		notifNotifier: notifNotifier,
		pushNotifier:  pushNotifier,
	}
}

// Heartbeat returns the millisecond timestamp of the call time; no side effects, only used as the cmd/cron wiring liveness probe.
// The apiCtx argument is constructed by the caller (cmd/cron uses apicontext.New() to start a trace) so that logs
// carry the traceId for troubleshooting.
func (s *Cron) Heartbeat(apiCtx *apicontext.ApiContext) int64 {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	now := time.Now().UnixMilli()
	logger.Infof("%s Cron.Heartbeat - alive nowMs=%d", constants.LogPrefixService, now)
	return now
}

// BackfillAlphabeticIndex backfills the precomputed AlphabeticIndex columns of channels.name / channel_members.alias
// (job alphabetic-backfill). Scans existing rows whose `*_romaji` is empty and converts and writes back each row in place.
//
// Compute-on-write (create channel / rename / updateMyAlias) already covers new rows and changes; this job covers **existing** rows (first release)
// and acts as a fallback (after a conversion rule / library upgrade, reset `*_romaji` to empty first and then run this job to recompute everything).
// Idempotent: only rows with empty `*_romaji` are processed; empty alias is skipped (sorting uses COALESCE to take the username key).
func (s *Cron) BackfillAlphabeticIndex(apiCtx *apicontext.ApiContext) (int, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	db := s.client.DB.WithContext(apiCtx.Context)
	total := 0

	// channels.name -> name_romaji / name_group (skips soft-deleted rows and empty names).
	// Scans in batches by primary key id keyset: id advances monotonically, and written-back rows have non-empty romaji and no longer match the filter, which naturally prevents re-entry.
	var lastChID string
	for {
		var chs []struct {
			ID   string
			Name string
		}
		q := db.Table("channels").Select("id, name").
			Where("name_romaji = '' AND name <> '' AND deleted_at IS NULL")
		if lastChID != "" {
			q = q.Where("id > ?", lastChID)
		}
		if err := q.Order("id").Limit(alphabeticBackfillBatchSize).Find(&chs).Error; err != nil {
			return total, fmt.Errorf("Cron.BackfillAlphabeticIndex - failed to read channels: %w", err)
		}
		if len(chs) == 0 {
			break
		}
		for _, c := range chs {
			romaji, group := alphabetic.Convert(c.Name)
			if err := db.Table("channels").Where("id = ?", c.ID).
				Updates(map[string]any{"name_romaji": romaji, "name_group": group}).Error; err != nil {
				return total, fmt.Errorf("Cron.BackfillAlphabeticIndex - failed to write back channel %s: %w", c.ID, err)
			}
			lastChID = c.ID
			total++
		}
		if len(chs) < alphabeticBackfillBatchSize {
			break
		}
	}

	// channel_members.alias -> alias_romaji / alias_group (only non-empty aliases not yet backfilled). Same keyset batching approach.
	var lastMemberID int64
	for {
		var ms []struct {
			ID    int64
			Alias string
		}
		q := db.Table("channel_members").Select("id, alias").
			Where("alias <> '' AND alias_romaji = ''")
		if lastMemberID > 0 {
			q = q.Where("id > ?", lastMemberID)
		}
		if err := q.Order("id").Limit(alphabeticBackfillBatchSize).Find(&ms).Error; err != nil {
			return total, fmt.Errorf("Cron.BackfillAlphabeticIndex - failed to read channel_members: %w", err)
		}
		if len(ms) == 0 {
			break
		}
		for _, m := range ms {
			romaji, group := alphabetic.Convert(m.Alias)
			if err := db.Table("channel_members").Where("id = ?", m.ID).
				Updates(map[string]any{"alias_romaji": romaji, "alias_group": group}).Error; err != nil {
				return total, fmt.Errorf("Cron.BackfillAlphabeticIndex - failed to write back member %d: %w", m.ID, err)
			}
			lastMemberID = m.ID
			total++
		}
		if len(ms) < alphabeticBackfillBatchSize {
			break
		}
	}

	logger.Infof("%s Cron.BackfillAlphabeticIndex - backfill complete, %d rows", constants.LogPrefixService, total)
	return total, nil
}

// SweepExpiredTransfers actively scans channel transfers timed out after 72h.
//
// Background: transfer expiry used to rely only on the lazy expiry fallback (API-005 initiate / API-006 action handling
// set expired along the way), so timed-out transfers that were never accessed were never marked expired and never received the expiry
// notification. This job fills that gap.
//
// Flow (independent transaction per row, exactly-once semantics):
//  1. ListExpiredPending reads, across channels, the candidates with status='pending' and expires_at already reached
//     (non-transactional read, single-call limit sweepTransferBatchSize)
//  2. Per row DoTx: ExpireIfPendingTx conditionally expires (guarded by `WHERE status='pending'`).
//     rows=1 this instance won -> in the same transaction advance both ends' notice status_info=expired + collect the red-dot
//     snapshot; rows=0 already flipped by the lazy path / another instance -> skip, no duplicate push
//  3. After the transaction commits, derive the expiry pushes for the rows won (dispatchExpiredPush): Switchboard
//     transferOwner(expired) + red-dot snapshot + "expired" mobile push
//
// Scope: cron only handles timeouts that were "never accessed"; rows lazily expired because a user accessed them
// (status already expired) are not among the status='pending' candidates and this job does not resend for them - the user already
// saw the 7608 / status when accessing.
//
// Concurrency safety: reuses the cron framework's single-instance lock (external scheduler, single instance) + the per-row
// `WHERE status='pending'` idempotent update as a double safeguard.
//
// Failure semantics: a single row's expiry / push failure is only logged and does not block other rows; only an overall read failure returns an error
// so that the job exits non-zero. Returns the number of rows actually expired (and pushes dispatched).
func (s *Cron) SweepExpiredTransfers(apiCtx *apicontext.ApiContext) (int, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	now := time.Now()

	candidates, err := s.transferRepo.ListExpiredPending(apiCtx, now, sweepTransferBatchSize)
	if err != nil {
		return 0, stepErr(err, "SweepExpiredTransfers - failed to read timed-out pending candidates")
	}
	if len(candidates) == 0 {
		logger.Infof("%s SweepExpiredTransfers - no timed-out pending transfers, sweep finished", constants.LogPrefixService)
		return 0, nil
	}

	expired := 0
	for _, tr := range candidates {
		nowMs := time.Now().UnixMilli()
		var (
			won     bool
			redDots []noticeRedDot
		)
		txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
			rows, e := s.transferRepo.ExpireIfPendingTx(tx, tr.ID)
			if e != nil {
				return e
			}
			if rows != 1 {
				// Already flipped by the lazy path / another instance, skip (no duplicate push).
				return nil
			}
			won = true
			// Notification status advance: both ends' notice status_info -> expired.
			if e := updateOwnerTransferNoticeStatusTx(tx, s.notifRepo, tr.TransferID,
				[]string{tr.ToPubkey, tr.FromPubkey}, modelgorm.TransferStatusExpired, nowMs); e != nil {
				return e
			}
			// Compute the red-dot snapshots of both sides inside the transaction (transferee + original owner), for pushing after the transaction.
			dots, e := collectNoticeRedDotTx(tx, s.notifRepo, []string{tr.ToPubkey, tr.FromPubkey})
			if e != nil {
				return e
			}
			redDots = dots
			return nil
		})
		if txErr != nil {
			logger.Errorf("%s SweepExpiredTransfers - expiry processing failed (id=%d channel=%s): %v",
				constants.LogPrefixService, tr.ID, tr.ChannelID, txErr)
			continue
		}
		if !won {
			continue
		}
		tr.Status = modelgorm.TransferStatusExpired
		expired++
		s.dispatchExpiredPush(apiCtx, tr, redDots, nowMs)
	}

	logger.Infof("%s SweepExpiredTransfers - sweep complete candidates=%d actually expired=%d",
		constants.LogPrefixService, len(candidates), expired)
	// Candidates hit the single-batch limit: there may still be timed-out pending rows not fetched, to be picked up by the next scheduling cycle; log explicitly
	// so that "silent truncation" is not mistaken for an empty queue (ops can use this to decide whether to raise the frequency / batch size).
	if len(candidates) == sweepTransferBatchSize {
		logger.Warnf("%s SweepExpiredTransfers - candidates hit the single-batch limit %d, timed-out pending rows may remain for the next cycle",
			constants.LogPrefixService, sweepTransferBatchSize)
	}
	return expired, nil
}

// dispatchExpiredPush derives the expiry pushes for a transfer that has just expired (called after the transaction commits, failures are only logged).
//
//   - Switchboard transferOwner(expired): reuses NotifyOwnerTransferred, passing
//     Status="expired", audience = transferee (TargetPubkey) + original owner (fromPubkey);
//     not accepted, so no event 2 updateMember is sent (memberList / activeMembers are nil)
//   - red-dot snapshot: pushNoticeRedDots pushes channelNotification to both ends (redDots were already collected in the transaction)
//   - "expired" mobile push: reuses NotifyTransferExpired (same expired text as the
//     forced expiry), audience = original owner (recipient), the transferee is the sender
func (s *Cron) dispatchExpiredPush(apiCtx *apicontext.ApiContext, tr *modelgorm.ChannelTransfer, redDots []noticeRedDot, nowMs int64) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Red-dot snapshot push (transferee + original owner, multiple devices). Red dots are aggregated by pubkey and do not go through dispatchTransferExpired.
	pushNoticeRedDots(apiCtx, s.notifNotifier, nowMs, redDots)

	// "Expired" push title channelName: best-effort read-back; if missing (query failed /
	// channel deleted) it degrades to an empty string and does not block the push, consistent with the function's overall "failures are only logged".
	channelName := ""
	if ch, err := s.channelRepo.GetChannelByID(apiCtx, tr.ChannelID); err != nil {
		logger.Warnf("%s dispatchExpiredPush - expired push failed to get channel name (channel=%s): %v",
			constants.LogPrefixService, tr.ChannelID, err)
	} else if ch != nil {
		channelName = ch.Name
	}

	// Switchboard transferOwner(expired) + "expired" mobile push (reuses NotifyTransferExpired and its text):
	// shares dispatchTransferExpired with the three leave paths and the API-006 forced expiry for a unified contract.
	data := &res.ApplyChangeOwnerResponseData{
		ChannelId:    tr.ChannelID,
		ApplyId:      tr.TransferID,
		TargetPubkey: tr.ToPubkey,
		ExpiredAt:    tr.ExpiresAt.UnixMilli(),
		Status:       modelgorm.TransferStatusExpired,
	}
	dispatchTransferExpired(apiCtx, s.sbNotifier, s.pushNotifier, channelName, data, tr.FromPubkey)
}
