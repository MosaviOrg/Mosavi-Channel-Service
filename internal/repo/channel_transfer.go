package repo

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// ChannelTransferRepository is the data access interface of channel transfer records (API-005 / API-006).
//
// Only responsible for single-table CRUD of the channel_transfers table itself; the cascading actions of the accept branch (updating
// channels.owner_pubkey / swapping role traits / cancelling the transferee's invisible status / writing the audit / reading back the push
// audience) call existing repos of the channel / member domains and are orchestrated by the service layer.
type ChannelTransferRepository interface {
	// GetByTransferIDForUpdateTx locates the transfer record with a lock inside a transaction (design step 2):
	// SELECT * FROM channel_transfers WHERE transfer_id=? AND channel_id=? FOR UPDATE.
	// transferID is the external applyId (UUID). A miss (transfer_id does not exist /
	// channel_id mismatch, i.e. a cross-channel forgery) returns (nil, nil); the service maps it to 7607 (transfer request not found).
	GetByTransferIDForUpdateTx(tx *gorm.DB, transferID, channelID string) (*modelgorm.ChannelTransfer, error)

	// UpdateStatusFromPendingTx advances the state machine (design step 5):
	// UPDATE channel_transfers SET status=?, resolved_at=now WHERE id=? AND status='pending'.
	// Returns the number of affected rows; rows=0 means a concurrent race where another transaction advanced it first (the service returns 7608).
	UpdateStatusFromPendingTx(tx *gorm.DB, id int64, newStatus string) (int64, error)

	// ExpireIfPendingTx is the conditional lazy expiry (pending transfers past expires_at are expired inside the transaction):
	// UPDATE channel_transfers SET status='expired', resolved_at=NOW() WHERE id=? AND status='pending'.
	// Returns the number of affected rows; rows=0 means the row was already advanced first by a concurrent transaction / cron, and this call does not process it again
	// (the caller uses this to decide whether to re-send the expiry push, to avoid duplicate pushes).
	// All three fallback points (API-005 initiate / API-006 handle action / cron batch) share this conditional update semantics.
	ExpireIfPendingTx(tx *gorm.DB, id int64) (int64, error)

	// ListPendingByChannelForUpdateTx gets all pending transfers of the channel with a lock inside a transaction (API-005 design step 3):
	// SELECT * FROM channel_transfers WHERE channel_id=? AND status='pending' FOR UPDATE.
	// Does not filter by expires_at - expired pendings are lazily set to expired by the service and no longer count toward the concurrency constraint,
	// and unexpired pendings that still exist are mapped by the service to 7611 (pending transfer already exists).
	ListPendingByChannelForUpdateTx(tx *gorm.DB, channelID string) ([]*modelgorm.ChannelTransfer, error)

	// CreateTx inserts a pending transfer record inside a business transaction (API-005 design step 4).
	// id / created_at rely on DB defaults; resolved_at is NULL as the zero value.
	CreateTx(tx *gorm.DB, row *modelgorm.ChannelTransfer) error

	// ExpireAllPendingByChannelIDTx is the API-009 dissolve linkage:
	// UPDATE channel_transfers SET status='expired', resolved_at=? WHERE channel_id=? AND status='pending'.
	// Terminates all in-progress transfers of the channel; with no pending, 0 rows are affected without error, and the number of affected rows is returned.
	ExpireAllPendingByChannelIDTx(tx *gorm.DB, channelID string, now time.Time) (int64, error)

	// ListExpiredPending reads candidates for the cron sweep (72h transfer timeout active scan):
	// SELECT * FROM channel_transfers WHERE status='pending' AND expires_at < ?
	// ORDER BY expires_at ASC LIMIT ?.
	//
	// A cross-channel full-table scan (without channel_id), hence a non-transactional read; the per-row expiry + expiry push is orchestrated by the service
	// layer cron, and each row is guaranteed by the `WHERE status='pending'` guard of ExpireIfPendingTx
	// to be processed exactly once (rows already flipped first by the lazy path / a concurrent instance get rows=0 and are skipped, with no duplicate push).
	// limit is the per-sweep cap; candidates not cleared are continued in the next scheduling cycle.
	ListExpiredPending(apiCtx *apicontext.ApiContext, now time.Time, limit int) ([]*modelgorm.ChannelTransfer, error)

	// ListActivePendingByPubkey gets all "still active" pending transfers under a pubkey
	// (EVENT-001 presence online re-push):
	// SELECT * FROM channel_transfers
	// WHERE status='pending' AND (from_pubkey=? OR to_pubkey=?) AND expires_at > ?
	// ORDER BY created_at DESC.
	//
	// The pubkey matches both from_pubkey (the original channel owner, multiple devices) and to_pubkey (the transferee), aligned with the rule
	// "transferOwner audience = original channel owner + transferee". expires_at>now filters out, at the SQL level, rows that have expired but
	// have not yet been flipped by cron - this path is only responsible for restoring "still alive banners", and does not do lazy-expiry writes or push
	// expired (revocation is handled by transferOwner(expired) in the cron / departure path).
	// Non-transactional read-only (presence is high-frequency, read-only without locks); uses idx_transfers_pending_{to,from}_pubkey.
	ListActivePendingByPubkey(apiCtx *apicontext.ApiContext, pubkey string, now time.Time) ([]*modelgorm.ChannelTransfer, error)
}

// ChannelTransfer is the GORM implementation of ChannelTransferRepository.
type ChannelTransfer struct {
	db     *infra.ChannelClient
	Config model.Env
}

// NewChannelTransferRepository constructs a ChannelTransferRepository (provided by fx; returns an interface to ease test mocking).
func NewChannelTransferRepository(db *infra.ChannelClient, cfg model.Env) ChannelTransferRepository {
	return &ChannelTransfer{db: db, Config: cfg}
}

func (r *ChannelTransfer) GetByTransferIDForUpdateTx(tx *gorm.DB, transferID, channelID string) (*modelgorm.ChannelTransfer, error) {
	var row modelgorm.ChannelTransfer
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("transfer_id = ? AND channel_id = ?", transferID, channelID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *ChannelTransfer) UpdateStatusFromPendingTx(tx *gorm.DB, id int64, newStatus string) (int64, error) {
	res := tx.Model(&modelgorm.ChannelTransfer{}).
		Where("id = ? AND status = ?", id, modelgorm.TransferStatusPending).
		Updates(map[string]any{
			"status":      newStatus,
			"resolved_at": gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *ChannelTransfer) ExpireIfPendingTx(tx *gorm.DB, id int64) (int64, error) {
	res := tx.Model(&modelgorm.ChannelTransfer{}).
		Where("id = ? AND status = ?", id, modelgorm.TransferStatusPending).
		Updates(map[string]any{
			"status":      modelgorm.TransferStatusExpired,
			"resolved_at": gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *ChannelTransfer) ListPendingByChannelForUpdateTx(tx *gorm.DB, channelID string) ([]*modelgorm.ChannelTransfer, error) {
	var rows []*modelgorm.ChannelTransfer
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("channel_id = ? AND status = ?", channelID, modelgorm.TransferStatusPending).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *ChannelTransfer) CreateTx(tx *gorm.DB, row *modelgorm.ChannelTransfer) error {
	return tx.Create(row).Error
}

func (r *ChannelTransfer) ListExpiredPending(apiCtx *apicontext.ApiContext, now time.Time, limit int) ([]*modelgorm.ChannelTransfer, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	var rows []*modelgorm.ChannelTransfer
	err := r.db.DB.WithContext(apiCtx.Context).
		Where("status = ? AND expires_at < ?", modelgorm.TransferStatusPending, now).
		Order("expires_at ASC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListExpiredPending - failed to query timed-out pending transfers: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *ChannelTransfer) ListActivePendingByPubkey(apiCtx *apicontext.ApiContext, pubkey string, now time.Time) ([]*modelgorm.ChannelTransfer, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	var rows []*modelgorm.ChannelTransfer
	err := r.db.DB.WithContext(apiCtx.Context).
		Where("status = ? AND (from_pubkey = ? OR to_pubkey = ?) AND expires_at > ?",
			modelgorm.TransferStatusPending, pubkey, pubkey, now).
		Order("created_at DESC").
		Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListActivePendingByPubkey - failed to query active pending transfers of the pubkey: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *ChannelTransfer) ExpireAllPendingByChannelIDTx(tx *gorm.DB, channelID string, now time.Time) (int64, error) {
	res := tx.Model(&modelgorm.ChannelTransfer{}).
		Where("channel_id = ? AND status = ?", channelID, modelgorm.TransferStatusPending).
		Updates(map[string]any{
			"status":      modelgorm.TransferStatusExpired,
			"resolved_at": now,
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
