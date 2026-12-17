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
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
)

// ChannelRepository is the data access interface of the channel aggregate root (G4 impl<->test contract: interface-based so it can be mocked).
//
// Conventions:
//   - Non-transactional queries use r.db.DB; not found returns (nil/false, nil) and is not treated as an error.
//   - Writes inside a transaction take tx *gorm.DB as the second parameter (passed in by the service's DoTx).
//   - Single-table CRUD / queries only, no business judgment.
type ChannelRepository interface {
	// GetSystemConfig reads the global system_config(id=1); not found returns (nil, nil).
	GetSystemConfig(ctx *apicontext.ApiContext) (*modelgorm.SystemConfig, error)
	// UpdateSystemConfig partially updates the global system_config(id=1): only SETs the columns in fields
	// (GORM refreshes updated_at automatically); a single-table write needs no transaction; returns the whole updated row. An empty fields is
	// guarded by the caller (no empty UPDATE is issued). A missing singleton row (RowsAffected=0) returns (nil, nil).
	UpdateSystemConfig(ctx *apicontext.ApiContext, fields map[string]any) (*modelgorm.SystemConfig, error)
	// ChannelIDExists is the channelId conflict pre-check (before the transaction).
	ChannelIDExists(ctx *apicontext.ApiContext, id string) (bool, error)
	// LinkCodeExists is the table-wide uniqueness pre-check of link_code (before the transaction).
	LinkCodeExists(ctx *apicontext.ApiContext, code string) (bool, error)
	// GetLinkCodeByChannelID gets the channel's currently valid link_code (is_revoked=false, takes the latest by
	// last_reset_at descending); not found returns ("", nil).
	GetLinkCodeByChannelID(ctx *apicontext.ApiContext, channelID string) (string, error)
	// GetInviteLinkByCode looks up the whole invite_link row by link_code (including channel_id +
	// is_revoked), for API-004 previewByLinkCode; not found returns (nil, nil).
	// A row that exists but has is_revoked=true is also returned (the is_revoked field is for the service layer to judge -> 7604).
	GetInviteLinkByCode(ctx *apicontext.ApiContext, linkCode string) (*modelgorm.ChannelInviteLink, error)
	// CountActiveMembers derives memberCount: COUNT(*) WHERE channel_id=? AND left_at IS NULL.
	CountActiveMembers(ctx *apicontext.ApiContext, channelID string) (int, error)
	// ListActiveMemberPubkeys lists the pubkeys of all channel members (left_at IS NULL); returned in ascending
	// pubkey order (to keep the push audience list stable and make ita spy literal assertions easy). audience fetch:
	// called by scenarios such as the API-002 updateChannel updateMetadata push to all members, fetching data after the transaction commits.
	ListActiveMemberPubkeys(ctx *apicontext.ApiContext, channelID string) ([]string, error)
	// GetChannelByID reads back the channels row (to get DB default timestamps etc.); not found returns (nil, nil).
	GetChannelByID(ctx *apicontext.ApiContext, id string) (*modelgorm.Channel, error)
	// GetMember reads back the given member row (to get the DB default joined_at / updated_at); not found returns (nil, nil).
	GetMember(ctx *apicontext.ApiContext, channelID, pubkey string) (*modelgorm.ChannelMember, error)

	// GetActiveChannelByID is the liveness-check read: WHERE id=? AND deleted_at IS NULL;
	// returns (nil, nil) both when it does not exist and when it is soft-deleted.
	GetActiveChannelByID(ctx *apicontext.ApiContext, id string) (*modelgorm.Channel, error)
	// GetRoleTraitType reads the caller's role: the trait_type (owner/admin/member) of the trait_category='role'
	// row in channel_member_traits; not found returns ("", nil).
	GetRoleTraitType(ctx *apicontext.ApiContext, channelID, pubkey string) (string, error)
	// ListOwnerAdminTraits gets the role traits of the owner + all admins (API-002 response memberList).
	ListOwnerAdminTraits(ctx *apicontext.ApiContext, channelID string) ([]modelgorm.ChannelMemberTrait, error)

	// The following are writes inside business transactions (tx is passed in by DoTx):
	CreateChannelTx(tx *gorm.DB, row *modelgorm.Channel) error
	CreateMemberTx(tx *gorm.DB, row *modelgorm.ChannelMember) error
	CreateMemberTraitTx(tx *gorm.DB, row *modelgorm.ChannelMemberTrait) error
	CreateInviteLinkTx(tx *gorm.DB, row *modelgorm.ChannelInviteLink) error
	CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error
	// UpdateChannelFieldsTx is a partial update: only SETs the columns in fields (including the updated_at
	// already set by the caller); if fields is empty no UPDATE is issued (API-002 step 1).
	UpdateChannelFieldsTx(tx *gorm.DB, channelID string, fields map[string]any) error

	// Common in-transaction helpers: locked liveness check + read the caller's role, same definition as memberRepo.

	// GetActiveChannelByIDWithLockTx is the locked liveness check inside a transaction: WHERE id=? AND deleted_at IS NULL
	// FOR UPDATE; not found / dissolved returns (nil, nil). The lock is held until commit, eliminating TOCTOU.
	GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error)
	// GetRoleTraitTx reads the caller's role trait (trait_category='role') inside a transaction; not found returns (nil, nil).
	GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error)

	// Transaction methods dedicated to API-009 dissolve channel (separate from the common liveness helper):

	// LoadChannelWithLockTx reads the channels row with a lock inside a transaction, **without** the deleted_at IS NULL
	// filter (the key difference from GetActiveChannelByIDWithLockTx). Used for the dissolve idempotency liveness check:
	// the service layer branches on whether deleted_at is empty (empty = not dissolved, go through owner validation; non-empty = already dissolved, return
	// idempotent SUCCESS). Returns (nil, nil) if it physically does not exist.
	LoadChannelWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error)
	// DisbandChannelTx step 2 soft delete: UPDATE channels SET deleted_at=?, updated_at=?
	// WHERE id=? AND deleted_at IS NULL. The deleted_at IS NULL guard prevents a race from soft-deleting again and
	// overwriting the timestamp; returns the number of affected rows.
	DisbandChannelTx(tx *gorm.DB, channelID string, now time.Time) (int64, error)
	// RevokeAllInviteLinksByChannelIDTx step 3: UPDATE channel_invite_links
	// SET is_revoked=true WHERE channel_id=? AND is_revoked=false. Invalidates in batch all
	// active invite links of the channel; with no active links, 0 rows are affected without error.
	RevokeAllInviteLinksByChannelIDTx(tx *gorm.DB, channelID string) error
}

// Channel is the GORM implementation of ChannelRepository.
type Channel struct {
	db     *infra.ChannelClient
	Config model.Env
}

// NewChannel constructs a ChannelRepository (provided by fx; returns an interface to ease test mocking).
func NewChannel(db *infra.ChannelClient, cfg model.Env) ChannelRepository {
	return &Channel{db: db, Config: cfg}
}

func (r *Channel) GetSystemConfig(ctx *apicontext.ApiContext) (*modelgorm.SystemConfig, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.SystemConfig
	err := r.db.DB.WithContext(ctx.Context).Where("id = ?", 1).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetSystemConfig - system_config(id=1) does not exist", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GetSystemConfig - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Channel) UpdateSystemConfig(ctx *apicontext.ApiContext, fields map[string]any) (*modelgorm.SystemConfig, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.SystemConfig
	res := r.db.DB.WithContext(ctx.Context).
		Model(&row).
		Clauses(clause.Returning{}).
		Where("id = ?", 1).
		Updates(fields)
	if res.Error != nil {
		logger.Debugf("%s UpdateSystemConfig - update failed: %v", constants.LogPrefixRepo, res.Error)
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		logger.Debugf("%s UpdateSystemConfig - system_config(id=1) does not exist", constants.LogPrefixRepo)
		return nil, nil
	}
	return &row, nil
}

func (r *Channel) ChannelIDExists(ctx *apicontext.ApiContext, id string) (bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.Channel{}).Where("id = ?", id).Count(&n).Error
	if err != nil {
		logger.Debugf("%s ChannelIDExists - query failed: %v", constants.LogPrefixRepo, err)
		return false, err
	}
	return n > 0, nil
}

func (r *Channel) LinkCodeExists(ctx *apicontext.ApiContext, code string) (bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelInviteLink{}).Where("link_code = ?", code).Count(&n).Error
	if err != nil {
		logger.Debugf("%s LinkCodeExists - query failed: %v", constants.LogPrefixRepo, err)
		return false, err
	}
	return n > 0, nil
}

func (r *Channel) GetLinkCodeByChannelID(ctx *apicontext.ApiContext, channelID string) (string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.ChannelInviteLink
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND is_revoked = ?", channelID, false).
		Order("last_reset_at DESC").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetLinkCodeByChannelID - not found: %s", constants.LogPrefixRepo, channelID)
			return "", nil
		}
		logger.Debugf("%s GetLinkCodeByChannelID - query failed: %v", constants.LogPrefixRepo, err)
		return "", err
	}
	return row.LinkCode, nil
}

func (r *Channel) GetInviteLinkByCode(ctx *apicontext.ApiContext, linkCode string) (*modelgorm.ChannelInviteLink, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.ChannelInviteLink
	err := r.db.DB.WithContext(ctx.Context).
		Where("link_code = ?", linkCode).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetInviteLinkByCode - not found", constants.LogPrefixRepo)
			return nil, nil
		}
		logger.Debugf("%s GetInviteLinkByCode - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Channel) CountActiveMembers(ctx *apicontext.ApiContext, channelID string) (int, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND left_at IS NULL", channelID).Count(&n).Error
	if err != nil {
		logger.Debugf("%s CountActiveMembers - query failed: %v", constants.LogPrefixRepo, err)
		return 0, err
	}
	return int(n), nil
}

func (r *Channel) ListActiveMemberPubkeys(ctx *apicontext.ApiContext, channelID string) ([]string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var pubkeys []string
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND left_at IS NULL", channelID).
		Order("pubkey ASC").
		Pluck("pubkey", &pubkeys).Error
	if err != nil {
		logger.Debugf("%s ListActiveMemberPubkeys - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return pubkeys, nil
}

func (r *Channel) GetChannelByID(ctx *apicontext.ApiContext, id string) (*modelgorm.Channel, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.Channel
	err := r.db.DB.WithContext(ctx.Context).Where("id = ?", id).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetChannelByID - not found: %s", constants.LogPrefixRepo, id)
			return nil, nil
		}
		logger.Debugf("%s GetChannelByID - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Channel) GetMember(ctx *apicontext.ApiContext, channelID, pubkey string) (*modelgorm.ChannelMember, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.ChannelMember
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey = ?", channelID, pubkey).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetMember - not found: %s/%s", constants.LogPrefixRepo, channelID, logmask.Pubkey(pubkey))
			return nil, nil
		}
		logger.Debugf("%s GetMember - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Channel) CreateChannelTx(tx *gorm.DB, row *modelgorm.Channel) error {
	return tx.Create(row).Error
}

func (r *Channel) CreateMemberTx(tx *gorm.DB, row *modelgorm.ChannelMember) error {
	return tx.Create(row).Error
}

func (r *Channel) CreateMemberTraitTx(tx *gorm.DB, row *modelgorm.ChannelMemberTrait) error {
	return tx.Create(row).Error
}

func (r *Channel) CreateInviteLinkTx(tx *gorm.DB, row *modelgorm.ChannelInviteLink) error {
	return tx.Create(row).Error
}

func (r *Channel) CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error {
	return tx.Create(row).Error
}

func (r *Channel) GetActiveChannelByID(ctx *apicontext.ApiContext, id string) (*modelgorm.Channel, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.Channel
	err := r.db.DB.WithContext(ctx.Context).
		Where("id = ? AND deleted_at IS NULL", id).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetActiveChannelByID - does not exist or dissolved: %s", constants.LogPrefixRepo, id)
			return nil, nil
		}
		logger.Debugf("%s GetActiveChannelByID - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Channel) GetRoleTraitType(ctx *apicontext.ApiContext, channelID, pubkey string) (string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.ChannelMemberTrait
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "role").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetRoleTraitType - no role trait: %s/%s", constants.LogPrefixRepo, channelID, logmask.Pubkey(pubkey))
			return "", nil
		}
		logger.Debugf("%s GetRoleTraitType - query failed: %v", constants.LogPrefixRepo, err)
		return "", err
	}
	return row.TraitType, nil
}

func (r *Channel) ListOwnerAdminTraits(ctx *apicontext.ApiContext, channelID string) ([]modelgorm.ChannelMemberTrait, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var rows []modelgorm.ChannelMemberTrait
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND trait_category = ? AND trait_type IN ?",
			channelID, "role", []string{"owner", "admin"}).
		Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListOwnerAdminTraits - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *Channel) UpdateChannelFieldsTx(tx *gorm.DB, channelID string, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	return tx.Model(&modelgorm.Channel{}).Where("id = ?", channelID).Updates(fields).Error
}

// Common validation helper: locked liveness check inside a transaction + caller role (same definition as memberRepo).

func (r *Channel) GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error) {
	var row modelgorm.Channel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND deleted_at IS NULL", channelID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Channel) GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error) {
	var row modelgorm.ChannelMemberTrait
	err := tx.Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "role").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// Implementation of the transaction methods dedicated to API-009 dissolve channel.

func (r *Channel) LoadChannelWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error) {
	var row modelgorm.Channel
	// Without the deleted_at IS NULL filter: dissolved rows must also be read, for the service layer's idempotent branching.
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", channelID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Channel) DisbandChannelTx(tx *gorm.DB, channelID string, now time.Time) (int64, error) {
	res := tx.Model(&modelgorm.Channel{}).
		Where("id = ? AND deleted_at IS NULL", channelID).
		Updates(map[string]any{
			"deleted_at": now,
			"updated_at": now,
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *Channel) RevokeAllInviteLinksByChannelIDTx(tx *gorm.DB, channelID string) error {
	return tx.Model(&modelgorm.ChannelInviteLink{}).
		Where("channel_id = ? AND is_revoked = ?", channelID, false).
		Update("is_revoked", true).Error
}
