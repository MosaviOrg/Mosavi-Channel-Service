package infra

import (
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// DoTx runs fn inside a transaction.
//
// Aligned with docs/design/er-diagram.md: cross-table write operations (member join, quit, ban, disband,
// transfer, etc.) are chained with this wrapper in the service layer. Returning an error inside fn automatically Rolls back,
// returning nil automatically Commits.
func (c *ChannelClient) DoTx(ctx *apicontext.ApiContext, fn func(tx *gorm.DB) error) error {
	return c.DB.WithContext(ctx.Context).Transaction(fn)
}
