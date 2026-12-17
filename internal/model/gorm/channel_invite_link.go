package gorm

import "time"

// ChannelInviteLink is the invite link reset history (docs/design/table-definitions.md channel_invite_links).
//
// link_code: of the form "ch_" + 12 random chars [0-9a-zA-Z] (total length 15), unique across the table.
// The ch_ prefix was fixed by the decision, used by the gateway to route by prefix to channel-service / group-service.
// last_reset_at / created_at rely on the DB default NOW(), INSERT does not assign zero values explicitly.
type ChannelInviteLink struct {
	ID          int64     `gorm:"column:id;primaryKey"`
	ChannelID   string    `gorm:"column:channel_id"`
	LinkCode    string    `gorm:"column:link_code;uniqueIndex:uk_invite_link_code"`
	IsRevoked   bool      `gorm:"column:is_revoked"`
	LastResetAt time.Time `gorm:"column:last_reset_at;default:NOW()"`
	CreatedAt   time.Time `gorm:"column:created_at;default:NOW()"`
}

func (ChannelInviteLink) TableName() string { return "channel_invite_links" }
