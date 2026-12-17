package gorm

import "time"

// ChannelBlacklist is the authoritative source of the channel blacklist (docs/design/table-definitions.md channel_blacklist).
//
// Set in the same transaction as channel_members.left_at (on ban set left_at + write this table;
// on unban delete from this table). Both banning and unbanning keep the unlinked channel_members row (not physically deleted,
// the unbanned user stays in the left state and must join again). Writes are handled by [API-017] addBlacklist.
// id / created_at rely on DB defaults, INSERT does not assign explicitly.
type ChannelBlacklist struct {
	ID             int64     `gorm:"column:id;primaryKey"`
	ChannelID      string    `gorm:"column:channel_id;uniqueIndex:uk_blacklist_channel_pubkey,priority:1"`
	Pubkey         string    `gorm:"column:pubkey;uniqueIndex:uk_blacklist_channel_pubkey,priority:2"`
	OperatorPubkey string    `gorm:"column:operator_pubkey"`
	CreatedAt      time.Time `gorm:"column:created_at;default:NOW()"`
}

func (ChannelBlacklist) TableName() string { return "channel_blacklist" }
