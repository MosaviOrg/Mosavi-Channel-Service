package gorm

import (
	"time"

	"gorm.io/datatypes"
)

// ChannelAuditLog is the write-operation audit log (docs/design/table-definitions.md channel_audit_logs).
//
// Succeeds or fails together with the business transaction; one API call = one record.
// payload: the request body JSON re-serialized in structured form (not the raw request bytes).
// id / created_at rely on DB defaults, INSERT does not assign explicitly.
type ChannelAuditLog struct {
	ID             int64          `gorm:"column:id;primaryKey"`
	OperatorPubkey string         `gorm:"column:operator_pubkey"`
	ChannelID      *string        `gorm:"column:channel_id"`
	APIPath        string         `gorm:"column:api_path"`
	Payload        datatypes.JSON `gorm:"column:payload"`
	CreatedAt      time.Time      `gorm:"column:created_at;default:NOW()"`
}

func (ChannelAuditLog) TableName() string { return "channel_audit_logs" }
