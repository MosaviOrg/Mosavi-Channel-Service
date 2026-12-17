package repo

import (
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// PreferenceRepository is the data access interface for my channel list (myChannelList, reused via InternalMyChannelList).
//
// Conventions (same definition as repo/channel.go):
//   - Non-transactional queries use r.db.DB; a miss returns (nil/false, nil) and is not treated as an error.
//   - Single-table CRUD / queries only, no business judgment.
type PreferenceRepository interface {
	// ListMyMembershipsSince API-032 step 1: queries by caller pubkey all "me-related"
	// channel_members rows (including left ones), filtered by updated_at>since (since is 13-digit milliseconds,
	// 0 means full). Uses idx_channel_members_pubkey_updated.
	ListMyMembershipsSince(ctx *apicontext.ApiContext, pubkey string, sinceMillis int64) ([]modelgorm.ChannelMember, error)
	// GetChannelsByIDs API-032 step 2: reads channel meta in batch (judging deleted_at -> disbanded).
	GetChannelsByIDs(ctx *apicontext.ApiContext, ids []string) ([]modelgorm.Channel, error)
	// ListBlacklistedChannelIDs API-032 step 3: in which channels the caller is blocked (authoritative source:
	// channel_blacklist has a row).
	ListBlacklistedChannelIDs(ctx *apicontext.ApiContext, pubkey string, channelIDs []string) ([]string, error)
	// CountActiveMembers API-032 memberCount derivation: COUNT(*) WHERE
	// channel_id=? AND left_at IS NULL (same definition as API-002).
	CountActiveMembers(ctx *apicontext.ApiContext, channelID string) (int, error)
	// GetLinkCodeByChannelID gets the channel's currently valid link_code (is_revoked=false, takes the latest by
	// last_reset_at descending); not found returns ("", nil). Same definition as repo/channel.go.
	GetLinkCodeByChannelID(ctx *apicontext.ApiContext, channelID string) (string, error)
	// ListActiveChannelIDs API-032 (L2): list of channel IDs where self is currently an active member
	// (pubkey=self AND left_at IS NULL). Only IDs are fetched, to delimit the scope of the "others' changes scan".
	ListActiveChannelIDs(ctx *apicontext.ApiContext, pubkey string) ([]string, error)
	// ListChangedMembersByChannels API-032 (L2): fetches in batch, within the given channel set,
	// the rows of active members (left_at IS NULL) with updated_at>since (sinceMillis<=0 means full).
	// A single IN query avoids N+1; the service layer groups by channelID and extracts by alias/trait.
	ListChangedMembersByChannels(ctx *apicontext.ApiContext, channelIDs []string, sinceMillis int64) ([]modelgorm.ChannelMember, error)
	// ListRoleTraitsByChannels API-032 (L2): fetches in batch the role-category
	// traits (trait_type in {owner, admin}) of the given channel set, in a single IN query.
	ListRoleTraitsByChannels(ctx *apicontext.ApiContext, channelIDs []string) ([]modelgorm.ChannelMemberTrait, error)
	// ListLeftMembersByChannels API-032: fetches in batch, within the given channel set, the rows of members who have left
	// (left_at IS NOT NULL) with updated_at>since, for delivering the delta of others leaving the group.
	// A single IN query; the service layer uses left_info.role / alias to decide whether they were a "previously deliverable target".
	ListLeftMembersByChannels(ctx *apicontext.ApiContext, channelIDs []string, sinceMillis int64) ([]modelgorm.ChannelMember, error)
	// GetMyViewMaxUpdatedAt API-032: the maximum updated_at of this user's full view
	// (13-digit milliseconds). The scan domain is the same as the delta emit domain, since is treated as 0, no pagination:
	//   1. all of self's member rows (any state, including left)
	//   2. the channels rows of self-related channels (where a self member row exists) (including dissolved soft-deleted rows, no soft-delete filter)
	//   3. all member rows within self's active channels (including others' left rows)
	// Returns 0 when there are no records at all.
	GetMyViewMaxUpdatedAt(ctx *apicontext.ApiContext, pubkey string) (int64, error)
}

// Preference is the GORM implementation of PreferenceRepository.
type Preference struct {
	db     *infra.ChannelClient
	Config model.Env
}

// NewPreferenceRepository constructs a PreferenceRepository (provided by fx; returns an interface to ease test mocking).
func NewPreferenceRepository(db *infra.ChannelClient, cfg model.Env) PreferenceRepository {
	return &Preference{db: db, Config: cfg}
}

func (r *Preference) ListMyMembershipsSince(ctx *apicontext.ApiContext, pubkey string, sinceMillis int64) ([]modelgorm.ChannelMember, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// since is a 13-digit millisecond timestamp, converted to TIMESTAMPTZ to compare with updated_at;
	// since<=0 is treated as a first sync returning the full set (the condition is always true, no updated_at filter is added).
	// Includes rows that have left (no left_at IS NULL filter): the disbanded/isBlocked states need to return a gray state.
	q := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("pubkey = ?", pubkey)
	if sinceMillis > 0 {
		// filter by "the millisecond updatedAt returned to the client > since" (ChannelMember.updatedAt
		// = 13-digit millisecond cursor), aligned with the metadata side (Go `UnixMilli(channels.updated_at) > since`).
		// channel_members.updated_at has microsecond precision, and a direct `> to_timestamp(since)` would, because of the sub-millisecond remainder,
		// wrongly hit when since = the row's millisecond value (and the client taking max(millisecond value) as since would never converge).
		// `>= UnixMilli(since+1)` is equivalent to "strictly > since after millisecond truncation", and still uses an updated_at index range scan.
		q = q.Where("updated_at >= ?", time.UnixMilli(sinceMillis+1))
	}

	var rows []modelgorm.ChannelMember
	if err := q.Order("updated_at ASC").Find(&rows).Error; err != nil {
		logger.Debugf("%s ListMyMembershipsSince - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *Preference) GetChannelsByIDs(ctx *apicontext.ApiContext, ids []string) ([]modelgorm.Channel, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	if len(ids) == 0 {
		return nil, nil
	}
	var rows []modelgorm.Channel
	if err := r.db.DB.WithContext(ctx.Context).
		Where("id IN ?", ids).Find(&rows).Error; err != nil {
		logger.Debugf("%s GetChannelsByIDs - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *Preference) ListBlacklistedChannelIDs(ctx *apicontext.ApiContext, pubkey string, channelIDs []string) ([]string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	if len(channelIDs) == 0 {
		return nil, nil
	}
	// channel_blacklist is the authoritative source of the blacklist; a row means the caller is blocked in that channel.
	var ids []string
	if err := r.db.DB.WithContext(ctx.Context).
		Table("channel_blacklist").
		Where("pubkey = ? AND channel_id IN ?", pubkey, channelIDs).
		Pluck("channel_id", &ids).Error; err != nil {
		logger.Debugf("%s ListBlacklistedChannelIDs - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return ids, nil
}

func (r *Preference) GetLinkCodeByChannelID(ctx *apicontext.ApiContext, channelID string) (string, error) {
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

func (r *Preference) CountActiveMembers(ctx *apicontext.ApiContext, channelID string) (int, error) {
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

func (r *Preference) ListActiveChannelIDs(ctx *apicontext.ApiContext, pubkey string) ([]string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var ids []string
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("pubkey = ? AND left_at IS NULL", pubkey).
		Pluck("channel_id", &ids).Error
	if err != nil {
		logger.Debugf("%s ListActiveChannelIDs - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return ids, nil
}

func (r *Preference) ListChangedMembersByChannels(ctx *apicontext.ApiContext, channelIDs []string, sinceMillis int64) ([]modelgorm.ChannelMember, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	if len(channelIDs) == 0 {
		return nil, nil
	}
	// Rows of active members (left_at IS NULL) with updated_at>since; sinceMillis<=0 means full.
	// A single IN query covers all of self's active channels, avoiding per-channel N+1.
	q := r.db.DB.WithContext(ctx.Context).
		Where("channel_id IN ? AND left_at IS NULL", channelIDs)
	if sinceMillis > 0 {
		// strictly > since after millisecond truncation (aligned with the metadata side, see the ListMyMembershipsSince comment).
		q = q.Where("updated_at >= ?", time.UnixMilli(sinceMillis+1))
	}

	var rows []modelgorm.ChannelMember
	if err := q.Find(&rows).Error; err != nil {
		logger.Debugf("%s ListChangedMembersByChannels - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

// ListLeftMembersByChannels: rows of members who have left (left_at IS NOT NULL) with updated_at>since,
// for API-032 delivery of others' leave deltas. The dual of ListChangedMembersByChannels (left side left_at
// non-empty), with the same millisecond boundary definition (>= UnixMilli(since+1)). Not called when sinceMillis<=0 (a first sync does not send departures).
func (r *Preference) ListLeftMembersByChannels(ctx *apicontext.ApiContext, channelIDs []string, sinceMillis int64) ([]modelgorm.ChannelMember, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	if len(channelIDs) == 0 {
		return nil, nil
	}
	q := r.db.DB.WithContext(ctx.Context).
		Where("channel_id IN ? AND left_at IS NOT NULL", channelIDs)
	if sinceMillis > 0 {
		q = q.Where("updated_at >= ?", time.UnixMilli(sinceMillis+1))
	}

	var rows []modelgorm.ChannelMember
	if err := q.Find(&rows).Error; err != nil {
		logger.Debugf("%s ListLeftMembersByChannels - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *Preference) ListRoleTraitsByChannels(ctx *apicontext.ApiContext, channelIDs []string) ([]modelgorm.ChannelMemberTrait, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	if len(channelIDs) == 0 {
		return nil, nil
	}
	var rows []modelgorm.ChannelMemberTrait
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id IN ? AND trait_category = ? AND trait_type IN ?",
			channelIDs, "role", []string{"owner", "admin"}).
		Find(&rows).Error
	if err != nil {
		logger.Debugf("%s ListRoleTraitsByChannels - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

// The three subqueries of myViewMaxUpdatedAtSQL correspond to scan domains 1/2/3 in the interface comment; the channels part is a bare query
// without a deleted_at filter (for a dissolved soft-deleted row, updated_at = the dissolve time and must take part in the comparison);
// when all sets are empty COALESCE falls to the epoch, and UnixMilli on the Go side returns 0.
const myViewMaxUpdatedAtSQL = `
SELECT GREATEST(
  COALESCE((SELECT MAX(updated_at) FROM channel_members WHERE pubkey = @pubkey), to_timestamp(0)),
  COALESCE((SELECT MAX(c.updated_at) FROM channels c
             WHERE c.id IN (SELECT channel_id FROM channel_members WHERE pubkey = @pubkey)), to_timestamp(0)),
  COALESCE((SELECT MAX(cm.updated_at) FROM channel_members cm
             WHERE cm.channel_id IN (SELECT channel_id FROM channel_members
                                      WHERE pubkey = @pubkey AND left_at IS NULL)), to_timestamp(0))
) AS max_ts`

func (r *Preference) GetMyViewMaxUpdatedAt(ctx *apicontext.ApiContext, pubkey string) (int64, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row struct {
		MaxTs time.Time
	}
	err := r.db.DB.WithContext(ctx.Context).
		Raw(myViewMaxUpdatedAtSQL, map[string]any{"pubkey": pubkey}).
		Scan(&row).Error
	if err != nil {
		logger.Debugf("%s GetMyViewMaxUpdatedAt - query failed: %v", constants.LogPrefixRepo, err)
		return 0, err
	}
	// Truncated to milliseconds, consistent with the delta comparison (API updatedAt = 13-digit milliseconds); an empty set (epoch) -> 0.
	return row.MaxTs.UnixMilli(), nil
}
