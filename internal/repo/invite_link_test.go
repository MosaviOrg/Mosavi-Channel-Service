package repo

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// newInviteLinkTestDB connects to a real PG (skipped when CHANNEL_TEST_DB_* is not set; CI's ita uses the same set of variables).
func newInviteLinkTestDB(t *testing.T) *infra.ChannelClient {
	t.Helper()
	if os.Getenv("CHANNEL_TEST_DB_HOST") == "" {
		t.Skip("CHANNEL_TEST_DB_* not set, skipping repo tests that require PostgreSQL")
	}
	cfg := model.Env{DBConfig: model.DBConfig{
		Host:     os.Getenv("CHANNEL_TEST_DB_HOST"),
		Port:     os.Getenv("CHANNEL_TEST_DB_PORT"),
		User:     os.Getenv("CHANNEL_TEST_DB_USER"),
		Password: os.Getenv("CHANNEL_TEST_DB_PASSWORD"),
		Database: os.Getenv("CHANNEL_TEST_DB_DATABASE"),
		Schema:   os.Getenv("CHANNEL_TEST_DB_SCHEMA"),
		SSLMode:  "disable",
		TimeZone: "UTC",
	}}
	db := infra.NewChannelClient(cfg)
	t.Cleanup(func() { _ = db.Db.Close() })
	return db
}

func seedChannelWithLink(t *testing.T, db *infra.ChannelClient, channelID, code string, issued time.Time) {
	t.Helper()
	db.DB.Exec("DELETE FROM channel_invite_links WHERE channel_id = ?", channelID)
	db.DB.Exec("DELETE FROM channels WHERE id = ?", channelID)
	if err := db.DB.Create(&modelgorm.Channel{ID: channelID, Name: "n", OwnerPubkey: "o"}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.DB.Exec("UPDATE channels SET updated_at = ? WHERE id = ?", issued, channelID).Error; err != nil {
		t.Fatalf("seed channel updated_at: %v", err)
	}
	if err := db.DB.Exec(
		"INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES (?, ?, false, ?, ?)",
		channelID, code, issued, issued).Error; err != nil {
		t.Fatalf("seed link: %v", err)
	}
}

func TestInviteLinkRotateIfStale(t *testing.T) {
	db := newInviteLinkTestDB(t)
	r := NewInviteLinkRepository(db)
	ctx := &apicontext.ApiContext{Context: context.Background()}
	now := time.Now()
	staleBefore := now.Add(-4 * 24 * time.Hour)

	const ch = "rn2305-stale"
	seedChannelWithLink(t, db, ch, "ch_oldOLDold001", now.Add(-8*24*time.Hour))
	const freshCh = "rn2305-fresh"
	seedChannelWithLink(t, db, freshCh, "ch_freshFRESH01", now.Add(-time.Hour))

	ids, err := r.ListChannelsWithStaleLink(ctx, []string{ch, freshCh, "rn2305-none"}, staleBefore)
	if err != nil || len(ids) != 1 || ids[0] != ch {
		t.Fatalf("ListChannelsWithStaleLink = %v, %v; expected only %s", ids, err, ch)
	}

	// 8 concurrent requests rotate the code at the same time: only one row is appended, and the old code stays non-revoked.
	var wg sync.WaitGroup
	var mu sync.Mutex
	rotated := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, e := r.RotateLinkIfStale(ctx, ch, "ch_newNEWnew0"+string(rune('a'+i)), staleBefore)
			if e != nil {
				t.Errorf("RotateLinkIfStale: %v", e)
			}
			if ok {
				mu.Lock()
				rotated++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if rotated != 1 {
		t.Fatalf("concurrent rotation should succeed only once, actually %d", rotated)
	}
	var rows []modelgorm.ChannelInviteLink
	db.DB.Where("channel_id = ?", ch).Order("last_reset_at DESC").Find(&rows)
	if len(rows) != 2 || rows[1].LinkCode != "ch_oldOLDold001" || rows[1].IsRevoked || rows[0].IsRevoked {
		t.Fatalf("expected 1 new row and the old code not revoked, actually %+v", rows)
	}
	var c modelgorm.Channel
	db.DB.Where("id = ?", ch).First(&c)
	if !c.UpdatedAt.After(now.Add(-time.Minute)) {
		t.Fatalf("channels.updated_at should be bumped, actually %v", c.UpdatedAt)
	}

	// Already rotated: calling again does not append; the list no longer returns it either.
	if ok, _ := r.RotateLinkIfStale(ctx, ch, "ch_again0000001", staleBefore); ok {
		t.Fatal("should not rotate again when a fresh code exists")
	}
	if ids, _ := r.ListChannelsWithStaleLink(ctx, []string{ch}, staleBefore); len(ids) != 0 {
		t.Fatalf("should no longer be judged stale after rotation, actually %v", ids)
	}
}

func TestInviteLinkRotateRespectsRevokeAndDisband(t *testing.T) {
	db := newInviteLinkTestDB(t)
	r := NewInviteLinkRepository(db)
	ctx := &apicontext.ApiContext{Context: context.Background()}
	old := time.Now().Add(-8 * 24 * time.Hour)
	staleBefore := time.Now().Add(-4 * 24 * time.Hour)

	const revoked = "rn2305-revoked"
	seedChannelWithLink(t, db, revoked, "ch_revokedREV01", old)
	db.DB.Exec("UPDATE channel_invite_links SET is_revoked = true WHERE channel_id = ?", revoked)
	if ok, err := r.RotateLinkIfStale(ctx, revoked, "ch_shouldNOT001", staleBefore); ok || err != nil {
		t.Fatalf("should not add a code when all are revoked: ok=%v err=%v", ok, err)
	}

	const disbanded = "rn2305-disbanded"
	seedChannelWithLink(t, db, disbanded, "ch_disbandDIS01", old)
	db.DB.Exec("UPDATE channels SET deleted_at = NOW() WHERE id = ?", disbanded)
	if ok, err := r.RotateLinkIfStale(ctx, disbanded, "ch_shouldNOT002", staleBefore); ok || err != nil {
		t.Fatalf("should not add a code for a dissolved channel: ok=%v err=%v", ok, err)
	}
}
