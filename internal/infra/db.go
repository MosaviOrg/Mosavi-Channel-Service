package infra

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelGorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// ChannelClient wraps the GORM client of the channel service and the underlying *sql.DB.
//
// Aligned with docs/design/er-diagram.md: all cross-table write operations (member join, quit, ban, disband)
// are chained with a transaction in the service layer (infra/transaction.go provides the transaction wrapper).
type ChannelClient struct {
	DB *gorm.DB
	Db *sql.DB
}

func NewChannelClient(cfg model.Env) *ChannelClient {
	db, sqlDB := genChannelClient(cfg)
	return &ChannelClient{DB: db, Db: sqlDB}
}

func genChannelClient(cfg model.Env) (*gorm.DB, *sql.DB) {
	dsn := buildDSN(cfg)

	gormCfg := &gorm.Config{
		// Slow statements and statement errors at WARN through the service logger, with placeholders instead of
		// bound values (see gorm_logger.go).
		Logger: newGormLogger(gormSlowThreshold),
	}

	db, err := gorm.Open(postgres.Open(dsn), gormCfg)
	if err != nil {
		log.Fatalf("failed to open the database: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("failed to get the database handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetMaxIdleConns(50)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)
	sqlDB.SetConnMaxIdleTime(30 * time.Minute)

	log.Infof("channel db connected (schema=%s)", cfg.DBConfig.Schema)

	autoMigrate(db)

	return db, sqlDB
}

// autoMigrate lands all GORM model tables in the internal/model/gorm package into the current schema.
// GORM AutoMigrate is idempotent: it only adds missing tables/columns/indexes and does not reclaim dropped fields,
// destructive changes such as DROP/ALTER TYPE must go through explicit SQL migrations.
// The list must correspond one-to-one with the models carrying TableName() in the gorm package; add new models here at the same time.
func autoMigrate(db *gorm.DB) {
	startTime := time.Now()

	tables := []interface{}{
		&modelGorm.Channel{},
		&modelGorm.ChannelMember{},
		&modelGorm.ChannelMemberTrait{},
		&modelGorm.ChannelBlacklist{},
		&modelGorm.ChannelInviteLink{},
		&modelGorm.ChannelAuditLog{},
		&modelGorm.ChannelTransfer{},
		&modelGorm.ChannelNotification{},
		&modelGorm.ChannelNotificationReadStatus{},
		&modelGorm.SystemConfig{},
	}

	log.Infof("db migration start: %d tables", len(tables))
	if err := db.Migrator().AutoMigrate(tables...); err != nil {
		log.Errorf("db migration failed after %s: %v", time.Since(startTime), err)
		return
	}
	migrateChannelTransferID(db)
	createIndexes(db)
	backfillChannelLinkCodePrefix(db)
	seedSystemConfig(db)
	log.Infof("db migration complete: %d tables in %s", len(tables), time.Since(startTime))
}

// seedSystemConfig seeds the baseline row of the global singleton system_config (docs/design/table-definitions.md: the whole table has only one row, id=1).
// AutoMigrate only creates tables without seeding data, so the baseline row is added here; values take the column defaults (member_limit 19999 / admin_limit 10).
// A struct insert is used instead of raw SQL: the seed automatically follows changes to SystemConfig fields.
// OnConflict DoNothing is idempotent and does not overwrite ops adjustments to the thresholds.
func seedSystemConfig(db *gorm.DB) {
	cfg := modelGorm.SystemConfig{ID: 1, MemberLimit: 19999, AdminLimit: 10, SearchMemberThreshold: 100, SearchCreatedDays: 7, TransferExpireMinutes: 4320}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&cfg).Error; err != nil {
		log.Errorf("seed system_config failed: %v", err)
	}
}

// createIndexes adds the indexes in docs/design/table-definitions.md that gorm tags cannot express accurately
// (including DESC ordering / partial WHERE conditions). Unique indexes are already created by the model uniqueIndex tags during
// AutoMigrate; only regular / partial indexes are handled here. Statements follow the DDL verbatim, and `IF NOT EXISTS` makes them idempotent.
func createIndexes(db *gorm.DB) {
	stmts := []string{
		`CREATE INDEX IF NOT EXISTS idx_channels_search ON channels (deleted_at, is_searchable, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_channels_name ON channels (deleted_at, name)`,
		`CREATE INDEX IF NOT EXISTS idx_channel_members_active_hidden ON channel_members (channel_id, is_hidden) WHERE left_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_channel_members_pubkey_updated ON channel_members (pubkey, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_traits_expires ON channel_member_traits (expires_at) WHERE expires_at IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_invite_links_active ON channel_invite_links (channel_id, is_revoked, last_reset_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_channel_time ON channel_audit_logs (channel_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_operator_time ON channel_audit_logs (operator_pubkey, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_path_time ON channel_audit_logs (api_path, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_transfers_expires_pending ON channel_transfers (expires_at) WHERE status = 'pending'`,
		// EVENT-001 presence-online resend queries active pending rows by pubkey: each branch of (from_pubkey OR to_pubkey)
		// uses its own partial index; WHERE status='pending' indexes only active rows (expired rows naturally drop out once the cron flips them).
		`CREATE INDEX IF NOT EXISTS idx_transfers_pending_to_pubkey ON channel_transfers (to_pubkey) WHERE status = 'pending'`,
		`CREATE INDEX IF NOT EXISTS idx_transfers_pending_from_pubkey ON channel_transfers (from_pubkey) WHERE status = 'pending'`,
		`CREATE INDEX IF NOT EXISTS idx_notifications_user_list ON channel_notifications (pubkey, created_at DESC) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_notifications_expired ON channel_notifications (expired_at) WHERE expired_at IS NOT NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_transfers_transfer_id ON channel_transfers (transfer_id)`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			log.Errorf("create index failed: %v | stmt=%s", err, stmt)
		}
	}
}

// migrateChannelTransferID adds the transfer_id column (the public applyId, UUID) to channel_transfers.
// AutoMigrate automatically adds this column for new DBs / old DBs missing the column (model tag), but does not backfill NULLs in existing rows,
// nor does it create the unique index (partial/special indexes are all created explicitly in createIndexes). This step:
//  1. ADD COLUMN IF NOT EXISTS (a fallback for paths outside AutoMigrate, idempotent);
//  2. backfills historical NULL rows with random UUIDs (gen_random_uuid(), built in since PG13+) - ensuring existing data satisfies the unique constraint;
//  3. the unique index is created uniformly by idx_transfers_transfer_id in createIndexes.
//
// Destructive changes go through explicit SQL (see the autoMigrate comment); the statements are idempotent and can be run repeatedly.
func migrateChannelTransferID(db *gorm.DB) {
	stmts := []string{
		`ALTER TABLE channel_transfers ADD COLUMN IF NOT EXISTS transfer_id VARCHAR(64)`,
		`UPDATE channel_transfers SET transfer_id = gen_random_uuid()::text WHERE transfer_id IS NULL`,
	}
	for _, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			log.Errorf("migrate channel_transfers.transfer_id failed: %v | stmt=%s", err, stmt)
		}
	}
}

// backfillChannelLinkCodePrefix adds the ch_ prefix to existing channel_invite_links.link_code values
// (decision: the gateway routes to channel-service / group-service by prefix).
// WHERE NOT LIKE 'ch\_%' ESCAPE '\' guarantees idempotency: legacy linkCodes get the prefix once,
// and rows that already have the prefix update 0 rows on a second run; compatible with the uk_invite_link_code unique index
// (legacy rows had no prefix before, so concatenation cannot collide with existing prefixed rows). A failure does not block startup.
func backfillChannelLinkCodePrefix(db *gorm.DB) {
	const stmt = `UPDATE channel_invite_links SET link_code = 'ch_' || link_code WHERE link_code NOT LIKE 'ch\_%' ESCAPE '\'`
	res := db.Exec(stmt)
	if res.Error != nil {
		log.Errorf("backfill channel link_code prefix failed: %v", res.Error)
		return
	}
	if res.RowsAffected > 0 {
		log.Infof("backfill channel link_code prefix: %d rows updated", res.RowsAffected)
	}
}

// buildDSN builds the PostgreSQL connection URL. url.URL / url.UserPassword / url.Values percent-encode the user,
// password, database and parameters, so characters such as @ / ? % : & in a password cannot break the URL (and pgx
// cannot quote a half-parsed password in a parse error).
//
// The time zone is appended unescaped and last: the GORM postgres driver reads it from the raw DSN text with a regular
// expression and passes it to time.LoadLocation without unescaping, so "Asia/Tokyo" must not become "Asia%2FTokyo".
// IANA zone names contain only letters, digits, '/', '_', '+' and '-'.
func buildDSN(cfg model.Env) string {
	db := cfg.DBConfig
	q := url.Values{}
	q.Set("sslmode", db.SSLMode)
	if db.Schema != "" {
		q.Set("search_path", db.Schema)
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(db.User, db.Password),
		Host:     net.JoinHostPort(db.Host, db.Port),
		Path:     "/" + db.Database,
		RawQuery: q.Encode(),
	}
	return u.String() + "&timezone=" + db.TimeZone
}

// QueryContext / ExecContext allow running raw SQL (bypassing GORM, for complex statistics or migration helpers)
func (c *ChannelClient) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	return c.Db.QueryContext(ctx, query, args...)
}

func (c *ChannelClient) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return c.Db.ExecContext(ctx, query, args...)
}
