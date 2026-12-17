package gorm

import (
	"time"

	"gorm.io/datatypes"
)

// ChannelMember is a channel member + user-perspective traces (docs/design/table-definitions.md channel_members).
//
// left_at IS NULL means a currently active member; joined_at / updated_at rely on DB defaults,
// INSERT does not assign zero values explicitly (the default tag prevents zero values from overwriting).
type ChannelMember struct {
	ID         int64  `gorm:"column:id;primaryKey"`
	ChannelID  string `gorm:"column:channel_id;uniqueIndex:uk_channel_members_channel_pubkey,priority:1;uniqueIndex:uk_channel_members_channel_seq,priority:1"`
	Pubkey     string `gorm:"column:pubkey;uniqueIndex:uk_channel_members_channel_pubkey,priority:2"`
	ChannelSeq int    `gorm:"column:channel_seq;uniqueIndex:uk_channel_members_channel_seq,priority:2"`
	IsHidden   bool   `gorm:"column:is_hidden"`
	Alias      string `gorm:"column:alias"`
	// AlphabeticIndex precomputed columns (backfilled by the conversion script; empty = pending refresh):
	// alias_romaji is the A-Z sort key within a group, alias_group is the grouping bucket (language code / # / ?).
	AliasRomaji string         `gorm:"column:alias_romaji;default:''"`
	AliasGroup  string         `gorm:"column:alias_group;default:''"`
	Extensions  datatypes.JSON `gorm:"column:extensions"`
	JoinedAt    time.Time      `gorm:"column:joined_at;default:NOW()"`
	UpdatedAt   time.Time      `gorm:"column:updated_at;default:NOW()"`
	LeftAt      *time.Time     `gorm:"column:left_at"`
	LeftInfo    datatypes.JSON `gorm:"column:left_info"`
}

func (ChannelMember) TableName() string { return "channel_members" }
