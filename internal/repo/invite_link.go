package repo

import (
	"time"

	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// InviteLinkRepository handles invite code expiry and automatic code rotation (hemostasis fix).
//
// No table change: channel_invite_links is already a "reset history" (multiple rows per channel; the read side takes the latest non-revoked row by last_reset_at
// descending). Rotating the code = appending a new row; the old row is not revoked and expires naturally,
// so concurrent rotation / an old code that was just shared will not be overwritten or invalidated (grace period = remaining validity of the old code).
type InviteLinkRepository interface {
	// ListChannelsWithStaleLink finds, among channelIDs, the channels whose "latest non-revoked code issue time < staleBefore".
	// Issue time = GREATEST(created_at, last_reset_at); channels without a non-revoked code (dissolved / all revoked) are not returned.
	ListChannelsWithStaleLink(ctx *apicontext.ApiContext, channelIDs []string, staleBefore time.Time) ([]string, error)
	// RotateLinkIfStale takes a per-channel advisory lock inside a transaction and re-checks; if still stale and the channel is not dissolved, it appends a new code
	// and bumps channels.updated_at (so the members' incremental sync API-032 delivers the new linkCode).
	// Returns whether a new code was actually appended (under concurrency only one request appends).
	RotateLinkIfStale(ctx *apicontext.ApiContext, channelID, newCode string, staleBefore time.Time) (bool, error)
}

// InviteLink is the InviteLinkRepository implementation.
type InviteLink struct {
	db *infra.ChannelClient
}

// NewInviteLinkRepository constructs an InviteLinkRepository (provided by fx).
func NewInviteLinkRepository(db *infra.ChannelClient) InviteLinkRepository {
	return &InviteLink{db: db}
}

func (r *InviteLink) ListChannelsWithStaleLink(ctx *apicontext.ApiContext, channelIDs []string, staleBefore time.Time) ([]string, error) {
	if len(channelIDs) == 0 {
		return nil, nil
	}
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var ids []string
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelInviteLink{}).
		Select("channel_id").
		Where("channel_id IN ? AND is_revoked = ?", channelIDs, false).
		Group("channel_id").
		Having("MAX(GREATEST(created_at, last_reset_at)) < ?", staleBefore).
		Pluck("channel_id", &ids).Error
	if err != nil {
		logger.Debugf("%s ListChannelsWithStaleLink - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return ids, nil
}

func (r *InviteLink) RotateLinkIfStale(ctx *apicontext.ApiContext, channelID, newCode string, staleBefore time.Time) (bool, error) {
	rotated := false
	err := r.db.DoTx(ctx, func(tx *gorm.DB) error {
		// Serialize code rotation for the same channel (released automatically at transaction end); the channels row is not locked, to avoid blocking against business writes.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "channel_invite_link:"+channelID).Error; err != nil {
			return err
		}
		var active int64
		if err := tx.Model(&modelgorm.Channel{}).
			Where("id = ? AND deleted_at IS NULL", channelID).Count(&active).Error; err != nil {
			return err
		}
		if active == 0 {
			return nil
		}
		var total, fresh int64
		if err := tx.Model(&modelgorm.ChannelInviteLink{}).
			Where("channel_id = ? AND is_revoked = ?", channelID, false).Count(&total).Error; err != nil {
			return err
		}
		if total == 0 {
			return nil // all revoked: respect the revocation, do not auto-add a code
		}
		if err := tx.Model(&modelgorm.ChannelInviteLink{}).
			Where("channel_id = ? AND is_revoked = ? AND GREATEST(created_at, last_reset_at) >= ?", channelID, false, staleBefore).
			Count(&fresh).Error; err != nil {
			return err
		}
		if fresh > 0 {
			return nil // a concurrent request has already rotated
		}
		if err := tx.Create(&modelgorm.ChannelInviteLink{ChannelID: channelID, LinkCode: newCode}).Error; err != nil {
			return err
		}
		if err := tx.Model(&modelgorm.Channel{}).
			Where("id = ? AND deleted_at IS NULL", channelID).
			Update("updated_at", gorm.Expr("NOW()")).Error; err != nil {
			return err
		}
		rotated = true
		return nil
	})
	if err != nil {
		logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())
		logger.Debugf("%s RotateLinkIfStale - code rotation failed channel=%s: %v", constants.LogPrefixRepo, channelID, err)
		return false, err
	}
	return rotated, nil
}
