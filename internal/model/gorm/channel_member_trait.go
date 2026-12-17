package gorm

import "time"

// ChannelMemberTrait is the unified storage for roles + permission restrictions (docs/design/table-definitions.md channel_member_traits).
//
// owner row: trait_category=role, trait_type=owner, trait_level=0
// (scale owner:0 / admin:1 / member:2, a smaller number means higher permission).
// trait_level is nullable (other traits without levels do not write it), hence *int.
// created_at relies on the DB default, INSERT does not assign zero values explicitly.
type ChannelMemberTrait struct {
	ID             int64      `gorm:"column:id;primaryKey"`
	ChannelID      string     `gorm:"column:channel_id;uniqueIndex:uk_traits_channel_pubkey_cat_type,priority:1"`
	Pubkey         string     `gorm:"column:pubkey;uniqueIndex:uk_traits_channel_pubkey_cat_type,priority:2"`
	TraitCategory  string     `gorm:"column:trait_category;uniqueIndex:uk_traits_channel_pubkey_cat_type,priority:3"`
	TraitType      string     `gorm:"column:trait_type;uniqueIndex:uk_traits_channel_pubkey_cat_type,priority:4"`
	TraitLevel     *int       `gorm:"column:trait_level"`
	ExpiresAt      *time.Time `gorm:"column:expires_at"`
	OperatorPubkey string     `gorm:"column:operator_pubkey"`
	CreatedAt      time.Time  `gorm:"column:created_at;default:NOW()"`
}

func (ChannelMemberTrait) TableName() string { return "channel_member_traits" }
