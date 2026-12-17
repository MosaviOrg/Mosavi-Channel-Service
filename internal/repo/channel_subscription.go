package repo

import (
	"context"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
)

// ChannelSubscription determines valid members in a single primary-DB query, avoiding stitching together snapshots from different points in time.
type ChannelSubscription struct{ db *infra.ChannelClient }

// NewChannelSubscription constructs the read-only subscription data source.
func NewChannelSubscription(db *infra.ChannelClient) *ChannelSubscription {
	return &ChannelSubscription{db: db}
}

// Channels are not filtered by mute or invisible status; dissolved, left and blocked channels are excluded.
// (channel_id,pubkey) is unique, so the result has no duplicates; sorting and comparison are handled uniformly by the subscription manager.
func (r *ChannelSubscription) Channels(ctx context.Context, pubkey string) ([]string, error) {
	var ids []string
	err := r.db.DB.WithContext(ctx).Raw(`SELECT m.channel_id
FROM channel_members m JOIN channels c ON c.id=m.channel_id
WHERE m.pubkey=? AND m.left_at IS NULL AND c.deleted_at IS NULL
AND NOT EXISTS (SELECT 1 FROM channel_blacklist b WHERE b.channel_id=m.channel_id AND b.pubkey=m.pubkey)`, pubkey).Scan(&ids).Error
	return ids, err
}
