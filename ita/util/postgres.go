package util

// postgres.go: testcontainers-go shared PG container wrapper.
//
// Through testcontainers `Reuse: true` + a fixed container name, multi-package tests **share one PG container**:
//   - the first process to enter pulls the image / starts the container
//   - later processes attach to the existing container within the same daemon (zero startup overhead)
//   - the container stays alive until the docker daemon restarts / it is explicitly deleted; the reaper sidecar reclaims orphans as a fallback
//
// Isolation: every test package uses an **independent schema** (deriveSchemaName derives it from the test binary name),
// each package runs its own AutoMigrate to create tables in the same PG container, completely eliminating cross-package data residue (such as the residue left by a package in
// channel_invite_links being carried out by a package that runs later).
//
// Serialization: the advisory lock is still kept -- schema isolation solves "data residue", but multiple packages concurrently creating schemas /
// AutoMigrate would contend for the PG shared catalog (pg_namespace etc.) causing DDL races; the advisory lock
// serializes schema creation + migration. The lock is bound to a single connection and released when the process exits and the connection closes, no explicit unlock needed.

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	sharedPGContainerName = "mosavi-channel-test-pg"
	sharedPGImage         = "postgres:16-alpine"
	sharedPGUser          = "postgres"
	sharedPGPassword      = "postgres"
	sharedPGDatabase      = "channel_test"
	sharedPGSchema        = "mosavi_channel"
	// advisoryLockID any stable int64; all test packages in the same container contend for this lock.
	advisoryLockID = int64(920191919)
)

var (
	startOnce sync.Once
	startErr  error
	// heldLockDB holds the connection established by acquireAdvisoryLock (SetMaxOpenConns(1)),
	// keeping the session-level pg_advisory_lock until the process exits.
	// It is assigned but never read, hence the unused false positive -- **do not delete**: once deleted the *sql.DB loses its reference,
	// and as soon as the connection closes the lock is released, multi-package parallel writes are no longer serialized, causing intermittent ITA failures that are extremely hard to locate.
	heldLockDB     *sql.DB //nolint:unused // keep-alive reference, maintains the session-level advisory lock, do not delete
	heldLockDBOnce sync.Once
)

// StartSharedPostgres starts (or attaches to) the singleton PG container and writes the connection info into the CHANNEL_TEST_DB_* env.
// Idempotent within the same process; across processes it reuses the container with the same name through testcontainers `Reuse: true`.
//
// Afterwards it calls acquireAdvisoryLock to serialize multi-package parallel writes.
func StartSharedPostgres(ctx context.Context) error {
	startOnce.Do(func() {
		startErr = doStartSharedPostgres(ctx)
	})
	if startErr != nil {
		return startErr
	}
	return acquireAdvisoryLock(ctx)
}

func doStartSharedPostgres(ctx context.Context) error {
	req := testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: sharedPGImage,
			Name:  sharedPGContainerName,
			Env: map[string]string{
				"POSTGRES_USER":     sharedPGUser,
				"POSTGRES_PASSWORD": sharedPGPassword,
				"POSTGRES_DB":       sharedPGDatabase,
			},
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor: wait.ForAll(
				wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
				wait.ForListeningPort("5432/tcp"),
			).WithDeadline(60 * time.Second),
			Labels: map[string]string{
				"org.mosavi.test-shared-pg": "1",
			},
		},
		Started: true,
		Reuse:   true,
	}
	c, err := testcontainers.GenericContainer(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to start the PG container: %w", err)
	}

	host, err := c.Host(ctx)
	if err != nil {
		return fmt.Errorf("failed to read the container host: %w", err)
	}
	port, err := c.MappedPort(ctx, "5432/tcp")
	if err != nil {
		return fmt.Errorf("failed to read the container mapped port: %w", err)
	}

	// Writes the CHANNEL_TEST_DB_* env, consumed by applyTestEnvOverride in internal/model/env.go.
	setEnvIfEmpty("CHANNEL_TEST_DB_HOST", host)
	setEnvIfEmpty("CHANNEL_TEST_DB_PORT", port.Port())
	setEnvIfEmpty("CHANNEL_TEST_DB_USER", sharedPGUser)
	setEnvIfEmpty("CHANNEL_TEST_DB_PASSWORD", sharedPGPassword)
	setEnvIfEmpty("CHANNEL_TEST_DB_DATABASE", sharedPGDatabase)
	setEnvIfEmpty("CHANNEL_TEST_DB_SCHEMA", deriveSchemaName())

	// Pre-create the schema dedicated to this test package (independent per package, eliminates cross-package data residue).
	return ensureSchema(ctx, host, port.Port(), os.Getenv("CHANNEL_TEST_DB_SCHEMA"))
}

// deriveSchemaName derives an independent schema name for the current test package, eliminating cross-package data residue caused by multiple packages sharing a schema.
// Source: the test binary name (os.Args[0], go test compiles each package as <pkg>.test) -> unique per package.
// When CHANNEL_TEST_DB_SCHEMA has been set externally the external value is respected (CI fixed schema scenario).
func deriveSchemaName() string {
	if s := os.Getenv("CHANNEL_TEST_DB_SCHEMA"); s != "" {
		return s
	}
	base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".test")
	if base == "" {
		return sharedPGSchema
	}
	// Sanitize into a valid PG identifier: lowercase, everything non-alphanumeric converted to _.
	var b strings.Builder
	b.WriteString("ita_")
	for _, r := range strings.ToLower(base) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func setEnvIfEmpty(k, v string) {
	if os.Getenv(k) == "" {
		_ = os.Setenv(k, v)
	}
}

func ensureSchema(ctx context.Context, host, port, schema string) error {
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		host, port, sharedPGUser, sharedPGPassword, sharedPGDatabase)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	// Wait until the PG in the container accepts connections (WaitingFor should already guarantee it, but retry for 5s as insurance)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := db.PingContext(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out pinging the container PG")
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, err = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema)
	return err
}

// acquireAdvisoryLock blocks contending for the lock on advisoryLockID; called only once per process.
// The lock is bound to a single connection and released when the process exits and the connection closes.
func acquireAdvisoryLock(ctx context.Context) error {
	var lockErr error
	heldLockDBOnce.Do(func() {
		host := os.Getenv("CHANNEL_TEST_DB_HOST")
		port := os.Getenv("CHANNEL_TEST_DB_PORT")
		if host == "" || port == "" {
			lockErr = fmt.Errorf("advisoryLock: CHANNEL_TEST_DB_HOST/PORT is not set")
			return
		}
		dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable application_name=testlock-%d",
			host, port, sharedPGUser, sharedPGPassword, sharedPGDatabase, os.Getpid())
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			lockErr = err
			return
		}
		db.SetMaxOpenConns(1) // lock bound to a single connection
		if _, err := db.ExecContext(ctx, "SELECT pg_advisory_lock($1)", advisoryLockID); err != nil {
			db.Close()
			lockErr = fmt.Errorf("failed to acquire the advisory lock: %w", err)
			return
		}
		heldLockDB = db
	})
	return lockErr
}
