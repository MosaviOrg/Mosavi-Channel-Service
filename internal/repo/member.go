package repo

import (
	"errors"
	"time"

	"gorm.io/datatypes"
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

// MemberRepository is the data access interface for M-domain member management (API-011/012/014/015/016).
//
// Conventions (same pattern as repo/channel.go):
//   - Non-transactional queries use r.db.DB; a miss returns (nil/false/empty slice, nil) and is not treated as an error.
//   - Writes inside a transaction take tx *gorm.DB as the second parameter (passed in by the service's DoTx).
//   - Single-table CRUD / queries only, no business judgment.
type MemberRepository interface {
	// ===== Pre-transaction queries (non-transactional, using r.db.DB) =====

	// GetActiveChannel loads the channel and checks liveness (deleted_at IS NULL); not found / dissolved returns (nil, nil).
	GetActiveChannel(ctx *apicontext.ApiContext, channelID string) (*modelgorm.Channel, error)
	// GetSystemConfig reads the global system_config(id=1); not found returns (nil, nil).
	GetSystemConfig(ctx *apicontext.ApiContext) (*modelgorm.SystemConfig, error)
	// CountActiveMembers is the current number of active members: COUNT(*) WHERE channel_id=? AND left_at IS NULL.
	CountActiveMembers(ctx *apicontext.ApiContext, channelID string) (int, error)
	// ListActiveMemberPubkeys lists the pubkeys of all channel members (left_at IS NULL); returned in ascending
	// pubkey order (to keep the push audience list stable and make ita spy literal assertions easy). audience fetch:
	// Called by the API-011/012/013/014/015/016 push updateMetadata / updateMember to-all-members scenarios,
	// fetching data after the transaction commits.
	ListActiveMemberPubkeys(ctx *apicontext.ApiContext, channelID string) ([]string, error)
	// GetLinkCodeByChannelID gets the channel's currently valid link_code (is_revoked=false, takes the latest by
	// last_reset_at descending); not found returns ("", nil). Same definition as repo/channel.go.
	GetLinkCodeByChannelID(ctx *apicontext.ApiContext, channelID string) (string, error)
	// IsBlacklisted tells whether the caller is in the channel blacklist (single pubkey hit check).
	IsBlacklisted(ctx *apicontext.ApiContext, channelID, pubkey string) (bool, error)
	// ListBlacklisted returns in batch the set of pubkeys among the invitees that hit the blacklist.
	ListBlacklisted(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]struct{}, error)
	// ListActivePubkeys returns in batch the set of members among pubkeys that are currently active (left_at IS NULL).
	ListActivePubkeys(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]struct{}, error)
	// GetMember reads a member row (including detached ones, for liveness checks / reactivation); not found returns (nil, nil).
	GetMember(ctx *apicontext.ApiContext, channelID, pubkey string) (*modelgorm.ChannelMember, error)
	// ListMembers reads member rows in batch (including detached ones), indexed by pubkey.
	ListMembers(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMember, error)
	// GetRoleTrait reads the caller's role trait (trait_category='role'); not found returns (nil, nil).
	GetRoleTrait(ctx *apicontext.ApiContext, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error)
	// ListRoleTraits reads the target role traits in batch, indexed by pubkey (trait_category='role').
	ListRoleTraits(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMemberTrait, error)
	// CountAdmins is the current total number of admins: COUNT(*) WHERE trait_category='role' AND trait_type='admin'.
	CountAdmins(ctx *apicontext.ApiContext, channelID string) (int, error)
	// MaxChannelSeq is the current maximum channel_seq in the channel (0 if no members); the first INSERT takes +1.
	MaxChannelSeq(ctx *apicontext.ApiContext, channelID string) (int, error)
	// ListAdminAndOwnerMembers reads back the owner + all admin members (API-011 response memberList).
	ListAdminAndOwnerMembers(ctx *apicontext.ApiContext, channelID string) ([]MemberWithRole, error)

	// ===== Reads inside business transactions (tx is passed in by DoTx; locked liveness check as the first step + same-transaction consistent reads) =====

	// GetActiveChannelByIDWithLockTx is the locked liveness check inside a transaction: WHERE id=? AND deleted_at IS NULL
	// FOR UPDATE; not found / dissolved returns (nil, nil). The lock is held until commit, eliminating TOCTOU.
	GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error)
	// GetRoleTraitTx reads the caller's role trait (trait_category='role') inside a transaction; not found returns (nil, nil).
	GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error)
	// ListMembersTx reads member rows in batch inside a transaction (including detached ones), indexed by pubkey.
	ListMembersTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMember, error)
	// ListRoleTraitsTx reads the target role traits in batch inside a transaction, indexed by pubkey (trait_category='role').
	ListRoleTraitsTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMemberTrait, error)
	// CountAdminsTx is the total number of admins inside a transaction: COUNT(*) WHERE trait_category='role' AND trait_type='admin'.
	CountAdminsTx(tx *gorm.DB, channelID string) (int, error)
	// GetSystemConfigTx reads the global system_config(id=1) inside a transaction; not found returns (nil, nil).
	GetSystemConfigTx(tx *gorm.DB) (*modelgorm.SystemConfig, error)
	// CountActiveMembersTx is the current number of active members inside a transaction: COUNT(*) WHERE channel_id=? AND left_at IS NULL.
	CountActiveMembersTx(tx *gorm.DB, channelID string) (int, error)
	// IsBlacklistedTx is the single-pubkey blacklist hit check inside a transaction.
	IsBlacklistedTx(tx *gorm.DB, channelID, pubkey string) (bool, error)
	// GetMemberTx reads a member row inside a transaction (including detached ones); not found returns (nil, nil).
	GetMemberTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMember, error)
	// MaxChannelSeqTx is the current maximum channel_seq in the channel inside a transaction (0 if no members); the first INSERT takes +1.
	MaxChannelSeqTx(tx *gorm.DB, channelID string) (int, error)
	// ListBlacklistedTx returns in batch, inside a transaction, the set of pubkeys among the invitees that hit the blacklist.
	ListBlacklistedTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]struct{}, error)
	// DeleteBlacklistTx removes from the blacklist in batch inside a transaction (API-019). Idempotent: deletes as many rows as hit, 0 rows is not an error; returns the number of rows actually deleted.
	DeleteBlacklistTx(tx *gorm.DB, channelID string, pubkeys []string) (int64, error)
	// ListActivePubkeysTx returns in batch, inside a transaction, the set of members among pubkeys that are currently active (left_at IS NULL).
	ListActivePubkeysTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]struct{}, error)
	// NowTx returns the current transaction's NOW() (= transaction_timestamp(), constant within a transaction). Used by detach-type
	// write paths (API-013/014/017) to get the bump time, overriding the updatedAt of the Switchboard push snapshot,
	// so it is consistent with the three columns left_at / channel_members.updated_at / channels.updated_at.
	NowTx(tx *gorm.DB) (time.Time, error)

	// ===== Writes inside business transactions (tx is passed in by DoTx) =====

	// UpsertMemberTx writes the first INSERT or reactivates a member row (ON CONFLICT updates left_at/is_hidden/
	// joined_at/updated_at). **Only used for** first join or reactivation after leaving (left_at non-empty).
	UpsertMemberTx(tx *gorm.DB, row *modelgorm.ChannelMember) error
	// UpsertMemberTxIdempotent is an idempotent write for an already-active member (ON CONFLICT only updates is_hidden/updated_at,
	// and does not touch joined_at/channel_seq/left_at).
	// It is **not referenced in production**: a repeated join by an already-active member is now rejected directly by the service layer with
	// AlreadyJoined(7625) (no longer written to the DB overwriting is_hidden); this method is temporarily kept (to limit the change surface,
	// leaving the interface/mock untouched) and can be cleaned up later.
	UpsertMemberTxIdempotent(tx *gorm.DB, row *modelgorm.ChannelMember) error
	// UpsertRoleTraitTx writes / idempotently writes a role trait (ON CONFLICT unique key DO UPDATE).
	UpsertRoleTraitTx(tx *gorm.DB, row *modelgorm.ChannelMemberTrait) error
	// DeactivateMemberTx detaches a member: left_at=now + left_info snapshot (with the left_at IS NULL
	// condition to prevent repeated detaching from overwriting the timestamp). leftInfo is the full ChannelMetadata JSON snapshot at the time of leaving
	// (used by API-014); nil means left_info is not written (other leaving paths such as voluntary exit may pass nil).
	DeactivateMemberTx(tx *gorm.DB, channelID, pubkey string, leftInfo datatypes.JSON) error
	// GetLinkCodeByChannelIDTx gets the channel's currently valid link_code inside a transaction (is_revoked=false, takes the latest by
	// last_reset_at descending); not found returns ("", nil). The in-transaction consistent version.
	GetLinkCodeByChannelIDTx(tx *gorm.DB, channelID string) (string, error)
	// DeleteRoleTraitTypeTx deletes the role row of a given trait_type for the given pubkey (role exclusivity / removal).
	DeleteRoleTraitTypeTx(tx *gorm.DB, channelID, pubkey, traitType string) error
	// CreateAuditLogTx writes an audit log entry inside a business transaction.
	CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error

	// CreateBlacklistTx API-017 block: writes channel_blacklist rows in batch
	// (ON CONFLICT (channel_id,pubkey) DO NOTHING, concurrency-idempotent; a conflict means it was already
	// blocked by someone else, not an error and treated as success). Returns nil directly when rows is empty.
	CreateBlacklistTx(tx *gorm.DB, rows []*modelgorm.ChannelBlacklist) error

	// BumpMemberUpdatedAtTx when API-017 blocks a target who has already left (left_at non-empty), only bumps
	// channel_members.updated_at (blocking is a change to "my view of that channel" + the API-032
	// since delta baseline); does not touch left_at / left_info. With the left_at IS NOT NULL condition,
	// it only affects rows that have left (active rows are handled by DeactivateMemberTx).
	BumpMemberUpdatedAtTx(tx *gorm.DB, channelID, pubkey string) error

	// UpdateRoleTraitTypeLevelTx API-006 accept step 7: UPDATE trait_type + trait_level by (channel_id, pubkey,
	// trait_category='role'); the row is expected to already exist.
	// Only updates role-category traits and does not touch permission_deny.
	UpdateRoleTraitTypeLevelTx(tx *gorm.DB, channelID, pubkey, newTraitType string, newTraitLevel int) error

	// UpdateIsHiddenFalseTx API-006 accept step 8: sets is_hidden to false when the transferee's original is_hidden=true.
	// The is_hidden=true condition provides idempotency protection (rows=0 when already not hidden, no error); only affects the specified row.
	UpdateIsHiddenFalseTx(tx *gorm.DB, channelID, pubkey string) error

	// TouchActiveMembersUpdatedAtTx API-006 accept step 8.5: after the transfer changes owner,
	// bumps updated_at=NOW() of the active member rows (left_at IS NULL) of the specified pubkeys. The role swap
	// (step 7) only changes channel_member_traits and not channel_members, while the API-032 my-channels
	// list does delta sync by channel_members.updated_at>since, so both from/to must be bumped explicitly,
	// otherwise the delta lists of the transferee / original owner miss this owner change (column COMMENT: events that change "my
	// view of that channel" must bump this column). With left_at IS NULL it only affects active rows.
	TouchActiveMembersUpdatedAtTx(tx *gorm.DB, channelID string, pubkeys []string) error

	// ListMembersByPubkeysAsMemberWithRole API-006 accept push-phase read-back:
	// gets the ChannelMember view by [from_pubkey, to_pubkey] (including the role after the role swap).
	// Used for data.memberList of Switchboard updateMember event 2.
	// Sorted by pubkey ASC to keep spy assertions stable.
	ListMembersByPubkeysAsMemberWithRole(ctx *apicontext.ApiContext, channelID string, pubkeys []string) ([]MemberWithRole, error)
}

// MemberWithRole is the owner/admin read-back result (join channel_members + channel_member_traits).
type MemberWithRole struct {
	Pubkey      string
	Role        string
	IsHidden    bool
	Alias       string
	AliasRomaji string // alias AlphabeticIndex in-group sort key (precomputed column, read directly on the read path, not computed on the fly)
	AliasGroup  string // alias AlphabeticIndex group bucket code (precomputed column)
	ChannelSeq  int    // join order within the channel
	JoinedAt    int64  // milliseconds
	UpdatedAt   int64  // milliseconds
}

// Member is the GORM implementation of MemberRepository.
type Member struct {
	db     *infra.ChannelClient
	Config model.Env
}

// NewMemberRepository constructs a MemberRepository (provided by fx; returns an interface to ease test mocking).
func NewMemberRepository(db *infra.ChannelClient, cfg model.Env) MemberRepository {
	return &Member{db: db, Config: cfg}
}

func (r *Member) GetActiveChannel(ctx *apicontext.ApiContext, channelID string) (*modelgorm.Channel, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.Channel
	err := r.db.DB.WithContext(ctx.Context).
		Where("id = ? AND deleted_at IS NULL", channelID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetActiveChannel - not found or dissolved: %s", constants.LogPrefixRepo, channelID)
			return nil, nil
		}
		logger.Debugf("%s GetActiveChannel - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Member) GetSystemConfig(ctx *apicontext.ApiContext) (*modelgorm.SystemConfig, error) {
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

func (r *Member) GetLinkCodeByChannelID(ctx *apicontext.ApiContext, channelID string) (string, error) {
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

func (r *Member) CountActiveMembers(ctx *apicontext.ApiContext, channelID string) (int, error) {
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

func (r *Member) ListActiveMemberPubkeys(ctx *apicontext.ApiContext, channelID string) ([]string, error) {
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

func (r *Member) IsBlacklisted(ctx *apicontext.ApiContext, channelID, pubkey string) (bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelBlacklist{}).
		Where("channel_id = ? AND pubkey = ?", channelID, pubkey).Count(&n).Error
	if err != nil {
		logger.Debugf("%s IsBlacklisted - query failed: %v", constants.LogPrefixRepo, err)
		return false, err
	}
	return n > 0, nil
}

func (r *Member) ListBlacklisted(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]struct{}, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]struct{})
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelBlacklist
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey IN ?", channelID, pubkeys).Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListBlacklisted - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, row := range rows {
		result[row.Pubkey] = struct{}{}
	}
	return result, nil
}

func (r *Member) ListActivePubkeys(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]struct{}, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]struct{})
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelMember
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey IN ? AND left_at IS NULL", channelID, pubkeys).Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListActivePubkeys - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, row := range rows {
		result[row.Pubkey] = struct{}{}
	}
	return result, nil
}

func (r *Member) GetMember(ctx *apicontext.ApiContext, channelID, pubkey string) (*modelgorm.ChannelMember, error) {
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

func (r *Member) ListMembers(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMember, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]*modelgorm.ChannelMember)
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelMember
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey IN ?", channelID, pubkeys).Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListMembers - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for i := range rows {
		row := rows[i]
		result[row.Pubkey] = &row
	}
	return result, nil
}

func (r *Member) GetRoleTrait(ctx *apicontext.ApiContext, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.ChannelMemberTrait
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "role").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetRoleTrait - not found: %s/%s", constants.LogPrefixRepo, channelID, logmask.Pubkey(pubkey))
			return nil, nil
		}
		logger.Debugf("%s GetRoleTrait - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return &row, nil
}

func (r *Member) ListRoleTraits(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMemberTrait, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]*modelgorm.ChannelMemberTrait)
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelMemberTrait
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey IN ? AND trait_category = ?", channelID, pubkeys, "role").
		Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListRoleTraits - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for i := range rows {
		row := rows[i]
		result[row.Pubkey] = &row
	}
	return result, nil
}

func (r *Member) CountAdmins(ctx *apicontext.ApiContext, channelID string) (int, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMemberTrait{}).
		Where("channel_id = ? AND trait_category = ? AND trait_type = ?", channelID, "role", "admin").
		Count(&n).Error
	if err != nil {
		logger.Debugf("%s CountAdmins - query failed: %v", constants.LogPrefixRepo, err)
		return 0, err
	}
	return int(n), nil
}

func (r *Member) MaxChannelSeq(ctx *apicontext.ApiContext, channelID string) (int, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var max *int
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ?", channelID).
		Select("MAX(channel_seq)").Scan(&max).Error
	if err != nil {
		logger.Debugf("%s MaxChannelSeq - query failed: %v", constants.LogPrefixRepo, err)
		return 0, err
	}
	if max == nil {
		return 0, nil
	}
	return *max, nil
}

func (r *Member) ListAdminAndOwnerMembers(ctx *apicontext.ApiContext, channelID string) ([]MemberWithRole, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// owner + all admins: channel_member_traits (trait_type in {owner,admin}) join channel_members.
	type joined struct {
		Pubkey      string
		Role        string
		IsHidden    bool
		Alias       string
		AliasRomaji string
		AliasGroup  string
		ChannelSeq  int
		JoinedAt    int64
		UpdatedAt   int64
	}
	var rows []joined
	err := r.db.DB.WithContext(ctx.Context).
		Table("channel_member_traits AS t").
		Select(`t.pubkey AS pubkey, t.trait_type AS role, m.is_hidden AS is_hidden, m.alias AS alias,
			m.alias_romaji AS alias_romaji, m.alias_group AS alias_group,
			m.channel_seq AS channel_seq,
			(EXTRACT(EPOCH FROM m.joined_at) * 1000)::bigint AS joined_at,
			(EXTRACT(EPOCH FROM m.updated_at) * 1000)::bigint AS updated_at`).
		Joins("JOIN channel_members AS m ON m.channel_id = t.channel_id AND m.pubkey = t.pubkey").
		Where("t.channel_id = ? AND t.trait_category = ? AND t.trait_type IN ? AND m.left_at IS NULL",
			channelID, "role", []string{"owner", "admin"}).
		Order("m.channel_seq ASC").
		Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s ListAdminAndOwnerMembers - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	// joined has exactly the same field names / types / order as MemberWithRole, so it can be converted directly.
	// If fields are added to or removed from MemberWithRole in the future, this will fail to compile, forcing joined to be updated in sync.
	result := make([]MemberWithRole, 0, len(rows))
	for _, row := range rows {
		result = append(result, MemberWithRole(row))
	}
	return result, nil
}

func (r *Member) UpsertMemberTx(tx *gorm.DB, row *modelgorm.ChannelMember) error {
	// ON CONFLICT (channel_id,pubkey) DO UPDATE: reactivates left_at/joined_at/updated_at/is_hidden;
	// channel_seq keeps its original value (not in the update columns); alias does not overwrite an existing value.
	// **Only used for** first join or reactivation after leaving (left_at non-empty). A repeated join by an already-active member
	// is intercepted and rejected in the service layer with AlreadyJoined(7625) and never reaches the write.
	if err := tx.Clauses(onConflictUpdate(
		[]string{"channel_id", "pubkey"},
		[]string{"is_hidden", "joined_at", "updated_at", "left_at"},
	)).Create(row).Error; err != nil {
		return err
	}
	// first join / reactivation makes memberCount +1 (a channel data change) -> bump the channel metadata
	// version time, so the myChannelList (S2S-002) delta converges this channel's memberCount in recovery scenarios.
	return bumpChannelMetadataVersionTx(tx, row.ChannelID)
}

func (r *Member) UpsertMemberTxIdempotent(tx *gorm.DB, row *modelgorm.ChannelMember) error {
	// ON CONFLICT (channel_id,pubkey) DO UPDATE: only is_hidden/updated_at;
	// joined_at / channel_seq / left_at / alias keep their original values.
	// Not referenced in production (an already-active rejoin is now rejected with AlreadyJoined 7625); kept pending cleanup.
	return tx.Clauses(onConflictUpdate(
		[]string{"channel_id", "pubkey"},
		[]string{"is_hidden", "updated_at"},
	)).Create(row).Error
}

func (r *Member) UpsertRoleTraitTx(tx *gorm.DB, row *modelgorm.ChannelMemberTrait) error {
	// Unique key uk_traits_channel_pubkey_cat_type; on conflict updates trait_level / operator_pubkey (idempotent).
	return tx.Clauses(onConflictUpdate(
		[]string{"channel_id", "pubkey", "trait_category", "trait_type"},
		[]string{"trait_level", "operator_pubkey"},
	)).Create(row).Error
}

func (r *Member) DeactivateMemberTx(tx *gorm.DB, channelID, pubkey string, leftInfo datatypes.JSON) error {
	// With the left_at IS NULL condition, to prevent repeated detaching from overwriting the timestamp.
	updates := map[string]any{
		"left_at":    gorm.Expr("NOW()"),
		"updated_at": gorm.Expr("NOW()"),
	}
	if leftInfo != nil {
		updates["left_info"] = leftInfo
	}
	res := tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey = ? AND left_at IS NULL", channelID, pubkey).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	// bump the channel metadata version time only when an active member was actually detached (RowsAffected>0, memberCount -1);
	// repeated detaching of an already-left row (0 rows) does not produce useless version churn.
	if res.RowsAffected > 0 {
		return bumpChannelMetadataVersionTx(tx, channelID)
	}
	return nil
}

// NowTx returns the current transaction's NOW() (= transaction_timestamp(), constant within a transaction).
// Within the same detach transaction, left_at / channel_members.updated_at / channels.updated_at all take this value,
// so detach-type write paths use this method's return value to override the updatedAt of the Switchboard push snapshot, keeping it consistent with the three columns.
func (r *Member) NowTx(tx *gorm.DB) (time.Time, error) {
	var now time.Time
	if err := tx.Raw("SELECT NOW()").Scan(&now).Error; err != nil {
		return time.Time{}, err
	}
	return now, nil
}

// bumpChannelMetadataVersionTx raises the channel metadata version time (channels.updated_at).
//
// memberCount is a field of ChannelMetadata, and its change is also a "channel data
// change" as defined by the contract (ChannelMetadata.updatedAt) and must be reflected in updatedAt, so the myChannelList
// (S2S-002) delta converges memberCount in the "missed the push while offline, recovery falls back to delta" scenario.
// **Called only by write paths where the member count really changes** (join / reactivation / detach); rename / appoint-dismiss admin / hide only bump
// channel_members.updated_at (going through the memberList delta) and do not call this function.
// The channels row is already locked FOR UPDATE in the first step of the member write transaction (locked liveness check), so there is no extra lock contention.
func bumpChannelMetadataVersionTx(tx *gorm.DB, channelID string) error {
	return tx.Model(&modelgorm.Channel{}).
		Where("id = ? AND deleted_at IS NULL", channelID).
		Update("updated_at", gorm.Expr("NOW()")).Error
}

func (r *Member) GetLinkCodeByChannelIDTx(tx *gorm.DB, channelID string) (string, error) {
	var row modelgorm.ChannelInviteLink
	err := tx.Where("channel_id = ? AND is_revoked = ?", channelID, false).
		Order("last_reset_at DESC").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return row.LinkCode, nil
}

func (r *Member) DeleteRoleTraitTypeTx(tx *gorm.DB, channelID, pubkey, traitType string) error {
	return tx.Where("channel_id = ? AND pubkey = ? AND trait_category = ? AND trait_type = ?",
		channelID, pubkey, "role", traitType).
		Delete(&modelgorm.ChannelMemberTrait{}).Error
}

func (r *Member) CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error {
	return tx.Create(row).Error
}

func (r *Member) CreateBlacklistTx(tx *gorm.DB, rows []*modelgorm.ChannelBlacklist) error {
	if len(rows) == 0 {
		return nil
	}
	// ON CONFLICT (channel_id,pubkey) DO NOTHING: if someone else blocked it at the same instant -> the conflict
	// is skipped without error (API-017 idempotent success). id / created_at rely on DB defaults.
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{
		{Name: "channel_id"}, {Name: "pubkey"},
	}, DoNothing: true}).Create(rows).Error
}

func (r *Member) BumpMemberUpdatedAtTx(tx *gorm.DB, channelID, pubkey string) error {
	// With the left_at IS NOT NULL condition: only bumps rows that have left; active rows are unaffected
	// (active targets go through the detach UPDATE of DeactivateMemberTx).
	return tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey = ? AND left_at IS NOT NULL", channelID, pubkey).
		Update("updated_at", gorm.Expr("NOW()")).Error
}

// ===== Reads inside business transactions (locked liveness check as the first step + same-transaction consistent reads, tx is passed in by DoTx) =====

func (r *Member) GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error) {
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

func (r *Member) GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error) {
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

func (r *Member) ListMembersTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMember, error) {
	result := make(map[string]*modelgorm.ChannelMember)
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelMember
	if err := tx.Where("channel_id = ? AND pubkey IN ?", channelID, pubkeys).Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		row := rows[i]
		result[row.Pubkey] = &row
	}
	return result, nil
}

func (r *Member) ListRoleTraitsTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]*modelgorm.ChannelMemberTrait, error) {
	result := make(map[string]*modelgorm.ChannelMemberTrait)
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelMemberTrait
	if err := tx.Where("channel_id = ? AND pubkey IN ? AND trait_category = ?", channelID, pubkeys, "role").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		row := rows[i]
		result[row.Pubkey] = &row
	}
	return result, nil
}

func (r *Member) CountAdminsTx(tx *gorm.DB, channelID string) (int, error) {
	var n int64
	if err := tx.Model(&modelgorm.ChannelMemberTrait{}).
		Where("channel_id = ? AND trait_category = ? AND trait_type = ?", channelID, "role", "admin").
		Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

func (r *Member) GetSystemConfigTx(tx *gorm.DB) (*modelgorm.SystemConfig, error) {
	var row modelgorm.SystemConfig
	err := tx.Where("id = ?", 1).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Member) CountActiveMembersTx(tx *gorm.DB, channelID string) (int, error) {
	var n int64
	if err := tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND left_at IS NULL", channelID).Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

func (r *Member) IsBlacklistedTx(tx *gorm.DB, channelID, pubkey string) (bool, error) {
	var n int64
	if err := tx.Model(&modelgorm.ChannelBlacklist{}).
		Where("channel_id = ? AND pubkey = ?", channelID, pubkey).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *Member) GetMemberTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMember, error) {
	var row modelgorm.ChannelMember
	err := tx.Where("channel_id = ? AND pubkey = ?", channelID, pubkey).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Member) MaxChannelSeqTx(tx *gorm.DB, channelID string) (int, error) {
	var max *int
	if err := tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ?", channelID).
		Select("MAX(channel_seq)").Scan(&max).Error; err != nil {
		return 0, err
	}
	if max == nil {
		return 0, nil
	}
	return *max, nil
}

func (r *Member) ListBlacklistedTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]struct{}, error) {
	result := make(map[string]struct{})
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelBlacklist
	if err := tx.Where("channel_id = ? AND pubkey IN ?", channelID, pubkeys).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.Pubkey] = struct{}{}
	}
	return result, nil
}

// DeleteBlacklistTx removes from the blacklist in batch (API-019). Located by uk_blacklist_channel_pubkey;
// deletes as many rows as hit, 0 rows is not an error (idempotent); does not touch channel_members (an unblocked user is simply a non-member).
func (r *Member) DeleteBlacklistTx(tx *gorm.DB, channelID string, pubkeys []string) (int64, error) {
	if len(pubkeys) == 0 {
		return 0, nil
	}
	res := tx.Where("channel_id = ? AND pubkey IN ?", channelID, pubkeys).
		Delete(&modelgorm.ChannelBlacklist{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *Member) ListActivePubkeysTx(tx *gorm.DB, channelID string, pubkeys []string) (map[string]struct{}, error) {
	result := make(map[string]struct{})
	if len(pubkeys) == 0 {
		return result, nil
	}
	var rows []modelgorm.ChannelMember
	if err := tx.Where("channel_id = ? AND pubkey IN ? AND left_at IS NULL", channelID, pubkeys).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.Pubkey] = struct{}{}
	}
	return result, nil
}

// ===== Methods shared by the API-006 transfer service (accept cascading actions + push audience / memberList read-back) =====

func (r *Member) UpdateRoleTraitTypeLevelTx(tx *gorm.DB, channelID, pubkey, newTraitType string, newTraitLevel int) error {
	return tx.Model(&modelgorm.ChannelMemberTrait{}).
		Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "role").
		Updates(map[string]any{
			"trait_type":  newTraitType,
			"trait_level": newTraitLevel,
		}).Error
}

func (r *Member) UpdateIsHiddenFalseTx(tx *gorm.DB, channelID, pubkey string) error {
	return tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey = ? AND is_hidden = ?", channelID, pubkey, true).
		Updates(map[string]any{
			"is_hidden":  false,
			"updated_at": gorm.Expr("NOW()"),
		}).Error
}

func (r *Member) TouchActiveMembersUpdatedAtTx(tx *gorm.DB, channelID string, pubkeys []string) error {
	// Only bumps updated_at of active rows (left_at IS NULL); an empty input returns directly.
	if len(pubkeys) == 0 {
		return nil
	}
	return tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey IN ? AND left_at IS NULL", channelID, pubkeys).
		Update("updated_at", gorm.Expr("NOW()")).Error
}

func (r *Member) ListMembersByPubkeysAsMemberWithRole(ctx *apicontext.ApiContext, channelID string, pubkeys []string) ([]MemberWithRole, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make([]MemberWithRole, 0, len(pubkeys))
	if len(pubkeys) == 0 {
		return result, nil
	}
	type joined struct {
		Pubkey    string
		Role      string
		IsHidden  bool
		Alias     string
		JoinedAt  int64
		UpdatedAt int64
	}
	var rows []joined
	err := r.db.DB.WithContext(ctx.Context).
		Table("channel_members AS m").
		Select(`m.pubkey AS pubkey,
			COALESCE(t.trait_type, 'member') AS role,
			m.is_hidden AS is_hidden,
			m.alias AS alias,
			(EXTRACT(EPOCH FROM m.joined_at) * 1000)::bigint AS joined_at,
			(EXTRACT(EPOCH FROM m.updated_at) * 1000)::bigint AS updated_at`).
		Joins(`LEFT JOIN channel_member_traits AS t
			ON t.channel_id = m.channel_id AND t.pubkey = m.pubkey AND t.trait_category = 'role'`).
		Where("m.channel_id = ? AND m.pubkey IN ?", channelID, pubkeys).
		Order("m.pubkey ASC").
		Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s ListMembersByPubkeysAsMemberWithRole - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, row := range rows {
		result = append(result, MemberWithRole{
			Pubkey:    row.Pubkey,
			Role:      row.Role,
			IsHidden:  row.IsHidden,
			Alias:     row.Alias,
			JoinedAt:  row.JoinedAt,
			UpdatedAt: row.UpdatedAt,
		})
	}
	return result, nil
}

// onConflictUpdate builds the ON CONFLICT (columns) DO UPDATE SET updateCols=excluded.* clause.
//
// gorm clause.OnConflict: Columns = conflict unique key columns, DoUpdates = columns overwritten with EXCLUDED values;
// columns not listed (such as channel_seq / alias) keep their original values on conflict.
func onConflictUpdate(conflictCols, updateCols []string) clause.OnConflict {
	cols := make([]clause.Column, 0, len(conflictCols))
	for _, c := range conflictCols {
		cols = append(cols, clause.Column{Name: c})
	}
	return clause.OnConflict{
		Columns:   cols,
		DoUpdates: clause.AssignmentColumns(updateCols),
	}
}
