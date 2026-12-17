package gorm

import "time"

// Channel is the basic channel info (docs/design/table-definitions.md channels).
//
// Persistence conventions:
//   - does not include member_count (derived at response time by COUNT over channel_members);
//   - does not include member_limit / admin_limit (they belong to the global system_config);
//   - is_joinable / default_anonymous / created_at / updated_at rely on DB defaults,
//     INSERT does not explicitly assign zero values, and the default tag prevents GORM zero values from overwriting.
type Channel struct {
	ID   string `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
	// AlphabeticIndex precomputed columns (backfilled by the conversion script; empty = pending refresh):
	// name_romaji is the A-Z sort key within a group, name_group is the grouping bucket (language code / # / ?).
	NameRomaji   string `gorm:"column:name_romaji;default:''"`
	NameGroup    string `gorm:"column:name_group;default:''"`
	Description  string `gorm:"column:description"`
	AvatarURL    string `gorm:"column:avatar_url"`
	Announcement string `gorm:"column:announcement"`
	OwnerPubkey  string `gorm:"column:owner_pubkey"`
	IsMuted      bool   `gorm:"column:is_muted"`
	// Relies on the DB DEFAULT: INSERT does not assign explicitly
	DefaultAnonymous bool       `gorm:"column:default_anonymous;default:false"`
	IsSearchable     bool       `gorm:"column:is_searchable"`
	IsJoinable       bool       `gorm:"column:is_joinable;default:true"`
	CreatedAt        time.Time  `gorm:"column:created_at;default:NOW()"`
	UpdatedAt        time.Time  `gorm:"column:updated_at;default:NOW()"`
	DeletedAt        *time.Time `gorm:"column:deleted_at"`
}

func (Channel) TableName() string { return "channels" }
