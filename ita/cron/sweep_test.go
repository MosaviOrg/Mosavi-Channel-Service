// Package cron E2E: real-DB verification of the channel transfer 72h timeout sweep.
//
// Uses the unified ita/util infrastructure (testcontainers PG + one independent schema per package),
// assembled with app.NewCron (consistent with the production cron process: no HTTP server / no Switchboard
// Run loop), directly takes the injected *service.Cron and calls SweepExpiredTransfers.
//
// Usage: go test ./ita/cron/ -v -count=1 (requires Docker to start testcontainers PG).
package cron

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

const (
	e2eChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	e2eFromOwner = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51" // original owner
	e2eToRecv    = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983" // transferee
)

var (
	testCron *service.Cron
	testDB   *infra.ChannelClient
)

func TestMain(m *testing.M) {
	util.RequireTestEnv()

	app := fxapp.NewCron(
		fx.Populate(&testCron, &testDB),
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

// cleanTables clears the tables involved in the sweep (each test cleans up itself).
func cleanTables(t *testing.T) {
	t.Helper()
	for _, tbl := range []string{"channel_notification_read_status", "channel_notifications", "channel_transfers"} {
		if err := testDB.DB.Exec("DELETE FROM " + tbl).Error; err != nil {
			t.Fatalf("failed to clear table %s: %v", tbl, err)
		}
	}
}

// seedPendingTransferWithNotices directly inserts one timed-out pending transfer + pending notifications on both sides.
func seedPendingTransferWithNotices(t *testing.T, applyID string, expiresAt time.Time) {
	t.Helper()
	nowMs := time.Now().UnixMilli()
	expMs := expiresAt.UnixMilli()

	tr := &modelgorm.ChannelTransfer{
		TransferID: applyID,
		ChannelID:  e2eChannelID,
		FromPubkey: e2eFromOwner,
		ToPubkey:   e2eToRecv,
		Status:     modelgorm.TransferStatusPending,
		ExpiresAt:  expiresAt,
	}
	if err := testDB.DB.Create(tr).Error; err != nil {
		t.Fatalf("failed to seed channel_transfers: %v", err)
	}

	content, err := json.Marshal(res.ChannelOwnerTransferNoticeContent{
		ChannelId:       e2eChannelID,
		ApplyId:         applyID,
		FromOwnerPubkey: e2eFromOwner,
		ToOwnerPubkey:   e2eToRecv,
		Status:          modelgorm.TransferStatusPending,
		CreatedAt:       nowMs,
		ExpiredAt:       expMs,
	})
	if err != nil {
		t.Fatalf("marshal content failed: %v", err)
	}
	statusInfo := []byte(`{"status":"pending","resolvedAt":0}`)
	for _, pk := range []string{e2eToRecv, e2eFromOwner} {
		exp := expMs
		row := &modelgorm.ChannelNotification{
			NoticeID:   uuid.NewString(),
			ChannelID:  e2eChannelID,
			Pubkey:     pk,
			NoticeType: modelgorm.NoticeTypeOwnerTransfer,
			Content:    content,
			StatusInfo: statusInfo,
			CreatedAt:  nowMs,
			ExpiredAt:  &exp,
		}
		if err := testDB.DB.Create(row).Error; err != nil {
			t.Fatalf("failed to seed channel_notifications(%s): %v", pk, err)
		}
	}
}

// TestSweepExpiredTransfers_E2E real-DB verification: a timed-out pending record is flipped to expired by the sweep +
// the status_info of the notices on both sides advances in sync + idempotent (the second sweep no longer hits).
func TestSweepExpiredTransfers_E2E(t *testing.T) {
	cleanTables(t)
	applyID := uuid.NewString()
	// Expired: expires_at is 1 hour ago.
	seedPendingTransferWithNotices(t, applyID, time.Now().Add(-time.Hour))

	apiCtx := apicontext.New()
	cnt, err := testCron.SweepExpiredTransfers(apiCtx)
	if err != nil {
		t.Fatalf("SweepExpiredTransfers err = %v", err)
	}
	if cnt != 1 {
		t.Fatalf("expired = %d, want 1", cnt)
	}

	// The transfer record flips to expired + resolved_at is populated.
	var got modelgorm.ChannelTransfer
	if err := testDB.DB.Where("transfer_id = ?", applyID).First(&got).Error; err != nil {
		t.Fatalf("failed to read back the transfer record: %v", err)
	}
	if got.Status != modelgorm.TransferStatusExpired {
		t.Errorf("status = %q, want expired", got.Status)
	}
	if got.ResolvedAt == nil {
		t.Errorf("resolved_at = nil, want non-null")
	}

	// The status_info of notifications on both sides advances to expired.
	var notices []modelgorm.ChannelNotification
	if err := testDB.DB.Where("channel_id = ?", e2eChannelID).Find(&notices).Error; err != nil {
		t.Fatalf("failed to read back notifications: %v", err)
	}
	if len(notices) != 2 {
		t.Fatalf("notification count = %d, want 2 (both sides)", len(notices))
	}
	for _, n := range notices {
		if !strings.Contains(string(n.StatusInfo), modelgorm.TransferStatusExpired) {
			t.Errorf("notification(%s) status_info=%s, not advanced to expired", n.Pubkey, string(n.StatusInfo))
		}
	}

	// Idempotent: the second sweep no longer hits (already not pending).
	cnt2, err := testCron.SweepExpiredTransfers(apiCtx)
	if err != nil {
		t.Fatalf("second sweep err = %v", err)
	}
	if cnt2 != 0 {
		t.Errorf("second sweep expired = %d, want 0 (idempotent)", cnt2)
	}
}

// TestSweepExpiredTransfers_E2E_LazyExpiredNoRepush verifies that lazily expired records are not resent: cron only scans status='pending',
// rows already flipped to expired first by the lazy expiry path (MaybeExpireTransfer) are not processed again and not pushed again.
//
// Assertions give triple evidence: ① cnt=0 (already expired is not among the pending candidates); ② resolved_at is not
// overwritten by the cron NOW() (before==after, proving no second stamp); ③ the status_info of the notices on both sides
// stays at pending (not advanced by cron, proving no second processing / no resend).
func TestSweepExpiredTransfers_E2E_LazyExpiredNoRepush(t *testing.T) {
	cleanTables(t)
	applyID := uuid.NewString()
	// First persist a timed-out pending record + pending notifications on both sides.
	seedPendingTransferWithNotices(t, applyID, time.Now().Add(-time.Hour))
	// Simulate that the lazy path (on API-005/006 access) already flipped it to expired first: set status=expired +
	// a resolved_at earlier than now (notifications stay at pending, making it easy to verify that cron does not advance them a second time).
	if err := testDB.DB.Model(&modelgorm.ChannelTransfer{}).
		Where("transfer_id = ?", applyID).
		Updates(map[string]any{
			"status":      modelgorm.TransferStatusExpired,
			"resolved_at": time.Now().Add(-30 * time.Minute),
		}).Error; err != nil {
		t.Fatalf("failed to preset lazily expired row: %v", err)
	}
	// resolved_at baseline (value actually stored in the DB, avoids timezone/precision assumptions).
	var before modelgorm.ChannelTransfer
	if err := testDB.DB.Where("transfer_id = ?", applyID).First(&before).Error; err != nil {
		t.Fatalf("failed to read baseline: %v", err)
	}

	cnt, err := testCron.SweepExpiredTransfers(apicontext.New())
	if err != nil {
		t.Fatalf("SweepExpiredTransfers err = %v", err)
	}
	// ① already expired is not among the status='pending' candidates -> no hit.
	if cnt != 0 {
		t.Fatalf("expired = %d, want 0 (lazily expired rows must not be handled again by cron)", cnt)
	}

	// ② resolved_at is not overwritten (proving the row was not processed a second time / pushed again).
	var after modelgorm.ChannelTransfer
	if err := testDB.DB.Where("transfer_id = ?", applyID).First(&after).Error; err != nil {
		t.Fatalf("failed to read back the transfer record: %v", err)
	}
	if after.Status != modelgorm.TransferStatusExpired {
		t.Errorf("status = %q, want expired (unchanged)", after.Status)
	}
	if before.ResolvedAt == nil || after.ResolvedAt == nil || !before.ResolvedAt.Equal(*after.ResolvedAt) {
		t.Errorf("resolved_at was overwritten: before=%v after=%v (cron must not stamp twice)", before.ResolvedAt, after.ResolvedAt)
	}

	// ③ The status_info of the notices on both sides stays at pending (cron did not advance -> no second processing).
	var notices []modelgorm.ChannelNotification
	if err := testDB.DB.Where("channel_id = ?", e2eChannelID).Find(&notices).Error; err != nil {
		t.Fatalf("failed to read back notifications: %v", err)
	}
	if len(notices) != 2 {
		t.Fatalf("notification count = %d, want 2 (both sides)", len(notices))
	}
	for _, n := range notices {
		if !strings.Contains(string(n.StatusInfo), modelgorm.TransferStatusPending) {
			t.Errorf("notification(%s) status_info=%s, should still be pending (cron must not advance lazily expired rows)", n.Pubkey, string(n.StatusInfo))
		}
	}
}

// TestSweepExpiredTransfers_E2E_NotYetExpired (not yet expired, untouched) verifies that a pending record that has not timed out is not flipped by the sweep.
func TestSweepExpiredTransfers_E2E_NotYetExpired(t *testing.T) {
	cleanTables(t)
	applyID := uuid.NewString()
	// Not expired: expires_at is 1 hour later.
	seedPendingTransferWithNotices(t, applyID, time.Now().Add(time.Hour))

	cnt, err := testCron.SweepExpiredTransfers(apicontext.New())
	if err != nil {
		t.Fatalf("SweepExpiredTransfers err = %v", err)
	}
	if cnt != 0 {
		t.Fatalf("expired = %d, want 0 (not yet due)", cnt)
	}

	var got modelgorm.ChannelTransfer
	if err := testDB.DB.Where("transfer_id = ?", applyID).First(&got).Error; err != nil {
		t.Fatalf("failed to read back the transfer record: %v", err)
	}
	if got.Status != modelgorm.TransferStatusPending {
		t.Errorf("status = %q, want pending (must not flip before expiry)", got.Status)
	}
}
