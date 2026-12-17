package gorm

import "time"

// SystemConfig is the global singleton config (docs/design/table-definitions.md system_config, the whole table has only one row, id=1).
//
// createChannel only does a defensive SELECT (id=1, validating member_limit / admin_limit);
// this API does not create the row itself (the migration seed guarantees it exists).
type SystemConfig struct {
	ID          int16 `gorm:"column:id;primaryKey"`
	MemberLimit int   `gorm:"column:member_limit"`
	AdminLimit  int   `gorm:"column:admin_limit"`
	// Search thresholds (API-025/038 aggregated search; both are configurable):
	// a matching channel must have active member count >= SearchMemberThreshold and be created for at least SearchCreatedDays days.
	SearchMemberThreshold int `gorm:"column:search_member_threshold;default:100"`
	SearchCreatedDays     int `gorm:"column:search_created_days;default:7"`
	// Transfer request validity (minutes): 72h = 4320 min by default (configurable).
	TransferExpireMinutes int       `gorm:"column:transfer_expire_minutes;default:4320"`
	UpdatedAt             time.Time `gorm:"column:updated_at;default:NOW()"`
}

func (SystemConfig) TableName() string { return "system_config" }
