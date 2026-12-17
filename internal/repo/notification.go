package repo

import (
	"errors"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// NotificationRepository is the data access interface of the N domain (notifications).
//
// Carries the method sets of two operations: channelNoticeList (API-021 read + watermark upsert) and
// deleteChannelNotices (API-022 soft delete + audit).
//
// Conventions (same definition as ChannelRepository):
//   - In-transaction methods take tx *gorm.DB as the second parameter (passed in by the service's DoTx).
//   - A row not found returns (nil, nil) and is not treated as an error.
//   - Single-table CRUD / queries only, no business judgment.
//
// Interface-based to ease test mock injection in the service layer.
type NotificationRepository interface {
	// ===== channelNoticeList (API-021) =====

	// ListByPubkeyTx gets the caller's undeleted notifications, by created_at DESC (newest first).
	// WHERE pubkey=? AND deleted_at IS NULL; uses idx_notifications_user_list.
	// No LIMIT: the write-side cap of 100 rows is a natural safeguard. An empty set returns (empty slice, nil).
	ListByPubkeyTx(tx *gorm.DB, callerPubkey string) ([]modelgorm.ChannelNotification, error)
	// GetReadStatusByPubkeyTx gets the caller's watermark row (for computing the old
	// last_read_at of unreadCount_pre); not found returns (nil, nil).
	GetReadStatusByPubkeyTx(tx *gorm.DB, callerPubkey string) (*modelgorm.ChannelNotificationReadStatus, error)
	// CountUnreadByPubkeyTx counts the unread number before advancing (for monitoring/logs, not in the response):
	// COUNT(*) WHERE pubkey=? AND deleted_at IS NULL AND created_at > lastReadAt.
	CountUnreadByPubkeyTx(tx *gorm.DB, callerPubkey string, lastReadAt int64) (int64, error)
	// UpsertReadStatusTx advances the watermark: ON CONFLICT(pubkey) DO UPDATE
	// last_read_notice_id / last_read_at. When lastReadNoticeID is nil (empty-notification scenario),
	// NULL is written.
	UpsertReadStatusTx(tx *gorm.DB, callerPubkey string, lastReadNoticeID *string, lastReadAt int64) error
	// ListActiveAliases gets in batch the non-empty in-channel nicknames of present members (fills in API-021 read-side
	// fromName/toName). WHERE (channel_id, pubkey) IN pairs AND left_at IS NULL
	// AND alias <> ''; returns map[pair]alias, and a miss does not set the key. An empty pairs set short-circuits and returns an empty map.
	// Read-only outside transactions (called when assembling the list response, unrelated to the watermark transaction).
	ListActiveAliases(ctx *apicontext.ApiContext, pairs []ChannelPubkeyPair) (map[ChannelPubkeyPair]string, error)

	// ===== deleteChannelNotices (API-022) =====

	// SoftDeleteNoticesTx soft-deletes the caller's own notifications (API-022 transaction step 1).
	// WHERE pubkey=caller AND deleted_at IS NULL; when noticeIDs is non-empty, appends
	// notice_id IN (...) (mode A, delete specified), and when noticeIDs is empty no IN clause is added
	// (mode B, clear all). SET deleted_at=nowMs. Returns rowsAffected (= deletedCount).
	//
	// The ownership filter WHERE pubkey must not be downgraded (to prevent deleting others' notifications); the idempotency filter WHERE deleted_at
	// IS NULL guarantees a second soft delete hits 0 rows.
	SoftDeleteNoticesTx(tx *gorm.DB, pubkey string, noticeIDs []string, nowMs int64) (int64, error)
	// CreateAuditLogTx INSERT channel_audit_logs (API-022 transaction step 2,
	// channel_id=NULL global operation); reuses the ChannelAuditLog gorm model.
	CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error

	// ===== Notification write =====

	// CreateNotificationTx INSERTs one row of channel_notifications (event-driven by channel transfer etc.;
	// called by the service inside a business transaction). notice_id / content / status_info are built by the service.
	CreateNotificationTx(tx *gorm.DB, row *modelgorm.ChannelNotification) error
	// UpdateStatusByApplyIDTx advances status_info of all notification rows of the same transfer by applyId (both sides:
	// one row each for the transferee + the original owner, with different notice_id and the same content.applyId). pubkeys passes both sides
	// of that transfer (transferee + original owner) to hit idx_notifications_user_list(pubkey) and avoid a full table scan;
	// matches pubkey IN pubkeys AND notice_type='owner_transfer' AND deleted_at IS NULL
	// AND content->>'applyId'=applyID; SET status_info=statusInfo.
	// Returns rowsAffected (normally 2; fewer if rows were already soft-deleted).
	UpdateStatusByApplyIDTx(tx *gorm.DB, applyID string, pubkeys []string, statusInfo datatypes.JSON) (int64, error)
	// TrimOver100Tx physically cleans up to the per-pubkey cap of 100 rows: deletes the earliest rows of that pubkey beyond
	// the latest 100 (created_at DESC). Called in the same transaction as CreateNotificationTx.
	TrimOver100Tx(tx *gorm.DB, pubkey string) error
}

// Notification is the GORM implementation of NotificationRepository.
// ChannelPubkeyPair is the (channel_id, pubkey) composite key (used by the batch alias fetch).
type ChannelPubkeyPair struct {
	ChannelID string
	Pubkey    string
}

type Notification struct {
	db     *infra.ChannelClient
	Config model.Env
}

// NewNotificationRepository constructs a NotificationRepository (provided by fx; returns an interface to ease test mocking).
func NewNotificationRepository(db *infra.ChannelClient, cfg model.Env) NotificationRepository {
	return &Notification{db: db, Config: cfg}
}

// ===== channelNoticeList (API-021) =====

func (r *Notification) ListByPubkeyTx(tx *gorm.DB, callerPubkey string) ([]modelgorm.ChannelNotification, error) {
	var rows []modelgorm.ChannelNotification
	err := tx.Where("pubkey = ? AND deleted_at IS NULL", callerPubkey).
		Order("created_at DESC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Notification) GetReadStatusByPubkeyTx(tx *gorm.DB, callerPubkey string) (*modelgorm.ChannelNotificationReadStatus, error) {
	var row modelgorm.ChannelNotificationReadStatus
	err := tx.Where("pubkey = ?", callerPubkey).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Notification) CountUnreadByPubkeyTx(tx *gorm.DB, callerPubkey string, lastReadAt int64) (int64, error) {
	var cnt int64
	err := tx.Model(&modelgorm.ChannelNotification{}).
		Where("pubkey = ? AND deleted_at IS NULL AND created_at > ?", callerPubkey, lastReadAt).
		Count(&cnt).Error
	if err != nil {
		return 0, err
	}
	return cnt, nil
}

func (r *Notification) UpsertReadStatusTx(tx *gorm.DB, callerPubkey string, lastReadNoticeID *string, lastReadAt int64) error {
	row := modelgorm.ChannelNotificationReadStatus{
		Pubkey:           callerPubkey,
		LastReadNoticeID: lastReadNoticeID,
		LastReadAt:       lastReadAt,
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "pubkey"}},
		DoUpdates: clause.AssignmentColumns([]string{"last_read_notice_id", "last_read_at"}),
	}).Create(&row).Error
}

// ===== deleteChannelNotices (API-022) =====

func (r *Notification) ListActiveAliases(ctx *apicontext.ApiContext, pairs []ChannelPubkeyPair) (map[ChannelPubkeyPair]string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	out := make(map[ChannelPubkeyPair]string, len(pairs))
	if len(pairs) == 0 {
		return out, nil
	}
	tuples := make([][]interface{}, 0, len(pairs))
	for _, p := range pairs {
		tuples = append(tuples, []interface{}{p.ChannelID, p.Pubkey})
	}
	var rows []modelgorm.ChannelMember
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Select("channel_id", "pubkey", "alias").
		Where("(channel_id, pubkey) IN ? AND left_at IS NULL AND alias <> ''", tuples).
		Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListActiveAliases - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, m := range rows {
		out[ChannelPubkeyPair{ChannelID: m.ChannelID, Pubkey: m.Pubkey}] = m.Alias
	}
	return out, nil
}

func (r *Notification) SoftDeleteNoticesTx(tx *gorm.DB, pubkey string, noticeIDs []string, nowMs int64) (int64, error) {
	// A single UPDATE statement (driven by the IN clause, no loop); clear mode drops the IN clause,
	// and goes through idx_notifications_user_list (pubkey, created_at DESC) WHERE deleted_at IS NULL, a
	// partial index that guarantees scan efficiency.
	q := tx.Model(&modelgorm.ChannelNotification{}).
		Where("pubkey = ? AND deleted_at IS NULL", pubkey)
	if len(noticeIDs) > 0 {
		// The IN clause naturally deduplicates: duplicate IDs in the same request body are not double-counted in rowsAffected.
		q = q.Where("notice_id IN ?", noticeIDs)
	}
	res := q.Update("deleted_at", nowMs)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *Notification) CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error {
	return tx.Create(row).Error
}

// ===== Notification write =====

func (r *Notification) CreateNotificationTx(tx *gorm.DB, row *modelgorm.ChannelNotification) error {
	return tx.Create(row).Error
}

func (r *Notification) UpdateStatusByApplyIDTx(tx *gorm.DB, applyID string, pubkeys []string, statusInfo datatypes.JSON) (int64, error) {
	// pubkey IN pubkeys hits idx_notifications_user_list (pubkey as the leading column), avoiding a full-table JSONB scan;
	// content->>'applyId' precisely matches the two rows of the same transfer among the candidate rows of both sides (PG syntax); notice_type
	// is restricted to owner_transfer, and deleted_at IS NULL skips rows already deleted by the user.
	res := tx.Model(&modelgorm.ChannelNotification{}).
		Where("pubkey IN ? AND notice_type = ? AND deleted_at IS NULL AND content->>'applyId' = ?",
			pubkeys, modelgorm.NoticeTypeOwnerTransfer, applyID).
		Update("status_info", statusInfo)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *Notification) TrimOver100Tx(tx *gorm.DB, pubkey string) error {
	// Physically deletes the earliest rows of the pubkey beyond the "latest 100 (created_at DESC)".
	// The subquery anchors the retained set; soft-deleted rows are counted too (the cap semantics are by physical row count).
	return tx.Exec(`
		DELETE FROM channel_notifications
		WHERE pubkey = ?
		  AND id NOT IN (
		    SELECT id FROM channel_notifications
		    WHERE pubkey = ?
		    ORDER BY created_at DESC
		    LIMIT 100
		  )`, pubkey, pubkey).Error
}
