// Package presenceresend E2E: real-DB verification of the repo SQL for the EVENT-001 WS online resend.
//
// Uses the unified ita/util infrastructure (testcontainers PG + one independent schema per package), assembles with app.NewCron
// to obtain the injected repo.ChannelTransferRepository and directly verifies the
// SQL semantics of ListActivePendingByPubkey (hit in both directions / expiry only filtered / pending only / created_at DESC) -- the parts that mock unit tests
// cannot cover. The handler branch logic and notifier wire are covered by pure
// unit tests in internal/service/switchboard.
//
// Usage: go test ./ita/EVENT-001-presenceResendTransfer/ -v -count=1 (requires Docker).
package presenceresend

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

const (
	pkReceiver = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983" // transferee (to_pubkey)
	pkOwner    = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51" // original owner (from_pubkey)
	pkOther    = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff" // unrelated third party
)

var (
	testRepo repo.ChannelTransferRepository
	testDB   *infra.ChannelClient
)

func TestMain(m *testing.M) {
	util.RequireTestEnv()

	app := fxapp.NewCron(
		fx.Populate(&testRepo, &testDB),
		fx.NopLogger,
	)
	if err := app.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "fx construct: %v\n", err)
		os.Exit(1)
	}
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func cleanTable(t *testing.T) {
	t.Helper()
	if err := testDB.DB.Exec("DELETE FROM channel_transfers").Error; err != nil {
		t.Fatalf("failed to clear channel_transfers table: %v", err)
	}
}

// seed inserts one transfer record directly (status / expires_at / created_at / both pubkeys are controllable).
func seed(t *testing.T, channelID, from, to, status string, expiresAt, createdAt time.Time) string {
	t.Helper()
	applyID := uuid.NewString()
	row := &modelgorm.ChannelTransfer{
		TransferID: applyID,
		ChannelID:  channelID,
		FromPubkey: from,
		ToPubkey:   to,
		Status:     status,
		ExpiresAt:  expiresAt,
		CreatedAt:  createdAt,
	}
	if err := testDB.DB.Create(row).Error; err != nil {
		t.Fatalf("failed to seed channel_transfers: %v", err)
	}
	return applyID
}

func chanID(suffix string) string {
	// 64 hex channel ID: fixed prefix + padding (only needs to be unique, authenticity is not validated).
	base := "1111111111111111111111111111111111111111111111111111111111111111"
	return base[:len(base)-len(suffix)] + suffix
}

// CASE-01/02: hit in both directions, transferee direction (to_pubkey) and original owner direction (from_pubkey).
func TestListActivePendingByPubkey_BothDirections(t *testing.T) {
	cleanTable(t)
	now := time.Now()
	future := now.Add(48 * time.Hour)

	// The transferee pkReceiver is the to_pubkey of channel A; and also the from_pubkey of channel B (he initiated a transfer elsewhere).
	aRecv := seed(t, chanID("aa"), pkOwner, pkReceiver, modelgorm.TransferStatusPending, future, now)
	bFrom := seed(t, chanID("bb"), pkReceiver, pkOther, modelgorm.TransferStatusPending, future, now)
	// A transfer unrelated to pkReceiver (neither from nor to), should not hit.
	_ = seed(t, chanID("cc"), pkOwner, pkOther, modelgorm.TransferStatusPending, future, now)

	rows, err := testRepo.ListActivePendingByPubkey(apicontext.New(), pkReceiver, now)
	if err != nil {
		t.Fatalf("ListActivePendingByPubkey err = %v", err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.TransferID] = true
	}
	if len(rows) != 2 || !got[aRecv] || !got[bFrom] {
		t.Fatalf("expected 2 hits (to direction %s + from direction %s), got %d: %v", aRecv, bFrom, len(rows), got)
	}
}

// CASE-03: pending but expires_at < now -> filtered out (no resend of a dead banner).
func TestListActivePendingByPubkey_ExcludesExpiredByTime(t *testing.T) {
	cleanTable(t)
	now := time.Now()
	seed(t, chanID("aa"), pkOwner, pkReceiver, modelgorm.TransferStatusPending, now.Add(-time.Hour), now.Add(-2*time.Hour))

	rows, err := testRepo.ListActivePendingByPubkey(apicontext.New(), pkReceiver, now)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("expires_at<now should be filtered out, got %d rows", len(rows))
	}
}

// CASE-04: non-pending (accepted/rejected/canceled/expired) is never returned.
func TestListActivePendingByPubkey_OnlyPending(t *testing.T) {
	cleanTable(t)
	now := time.Now()
	future := now.Add(48 * time.Hour)
	for _, st := range []string{
		modelgorm.TransferStatusAccepted,
		modelgorm.TransferStatusRejected,
		modelgorm.TransferStatusCanceled,
		modelgorm.TransferStatusExpired,
	} {
		seed(t, chanID("d"+st[:1]), pkOwner, pkReceiver, st, future, now)
	}

	rows, err := testRepo.ListActivePendingByPubkey(apicontext.New(), pkReceiver, now)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("non-pending should all be excluded, got %d rows", len(rows))
	}
}

// CASE-05: multiple active records across multiple channels -> all returned + sorted by created_at DESC.
func TestListActivePendingByPubkey_MultiOrderedByCreatedDesc(t *testing.T) {
	cleanTable(t)
	now := time.Now()
	future := now.Add(48 * time.Hour)
	// Three records inserted with increasing created_at, expected to be returned in DESC order.
	older := seed(t, chanID("a1"), pkOwner, pkReceiver, modelgorm.TransferStatusPending, future, now.Add(-3*time.Hour))
	mid := seed(t, chanID("a2"), pkOwner, pkReceiver, modelgorm.TransferStatusPending, future, now.Add(-2*time.Hour))
	newer := seed(t, chanID("a3"), pkOwner, pkReceiver, modelgorm.TransferStatusPending, future, now.Add(-time.Hour))

	rows, err := testRepo.ListActivePendingByPubkey(apicontext.New(), pkReceiver, now)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if rows[0].TransferID != newer || rows[1].TransferID != mid || rows[2].TransferID != older {
		t.Fatalf("created_at DESC order is wrong: %s / %s / %s (expected %s / %s / %s)",
			rows[0].TransferID, rows[1].TransferID, rows[2].TransferID, newer, mid, older)
	}
}

// CASE-06: no hit -> empty, no error.
func TestListActivePendingByPubkey_NoMatch(t *testing.T) {
	cleanTable(t)
	now := time.Now()
	seed(t, chanID("aa"), pkOwner, pkOther, modelgorm.TransferStatusPending, now.Add(48*time.Hour), now)

	rows, err := testRepo.ListActivePendingByPubkey(apicontext.New(), pkReceiver, now)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("no hit should return empty, got %d rows", len(rows))
	}
}
