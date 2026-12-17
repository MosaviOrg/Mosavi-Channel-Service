package gorm

import "time"

// ChannelTransfer is the channel transfer record (docs/design/table-definitions.md channel_transfers).
//
// status values (following the API contract, canceled is used, not the revoked in the table DDL CHECK;
// the revoked in that CHECK is treated as a typo):
//   - pending: initial state after API-005 initiates
//   - accepted / rejected: advanced by API-006 action=accept/reject
//   - canceled: advanced by API-006 action=cancel
//   - expired: the 72h scheduled job or lazy detection by this API
//
// id is BIGSERIAL, auto-incremented on the DB side, used only as the internal primary key / FK / row lock and not exposed externally.
// transfer_id is the public applyId: generated as a UUID by the service layer when API-005 initiates (uuid.NewString()),
// varchar(64) UNIQUE; API-006 locates the transfer record by transfer_id (aligned with the Mosavi-Group-Service
// group_owner_transfers.transfer_id convention).
// expires_at is assigned explicitly when API-005 initiates (now + 72h), and resolved_at is assigned by
// API-006 in the same transaction after the status advances. created_at relies on the DB default.
type ChannelTransfer struct {
	ID         int64      `gorm:"column:id;primaryKey"`
	TransferID string     `gorm:"column:transfer_id;type:varchar(64)"`
	ChannelID  string     `gorm:"column:channel_id;index:idx_transfers_channel_status,priority:1"`
	FromPubkey string     `gorm:"column:from_pubkey"`
	ToPubkey   string     `gorm:"column:to_pubkey"`
	Status     string     `gorm:"column:status;index:idx_transfers_channel_status,priority:2;default:pending"`
	ExpiresAt  time.Time  `gorm:"column:expires_at"`
	ResolvedAt *time.Time `gorm:"column:resolved_at"`
	CreatedAt  time.Time  `gorm:"column:created_at;default:NOW()"`
}

func (ChannelTransfer) TableName() string { return "channel_transfers" }

// Transfer status literals (follow the API contract: canceled, not revoked).
const (
	TransferStatusPending  = "pending"
	TransferStatusAccepted = "accepted"
	TransferStatusRejected = "rejected"
	TransferStatusCanceled = "canceled"
	TransferStatusExpired  = "expired"
)
