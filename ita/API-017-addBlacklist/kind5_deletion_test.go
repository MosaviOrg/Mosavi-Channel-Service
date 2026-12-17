package api017addblacklist

// blacklisting cascades to message clearing: delegated dispatch test for cascaded message clearing.
//
// The responsibility of cascaded message clearing (delete the blacklisted member messages of the last 24h + dispatch kind5) has moved to Mosavi-Api-Service (`POST /internal/v1/events/deletions`,
// which owns user-message deletion). The channel service memberNotifier.NotifyMessagesDeleted only makes a single delegated call to
// MemberEventDeleter, so ita verifies at this layer:
//   - CASE-022 / 030: delegated arguments (channelID + pubkeys, multiple blacklisted members merged into one call).
//   - CASE-028: strong consistency gate - Mosavi-Api-Service failure -> AddBlacklist returns RelayPublishFailed(7503)
//     and Switchboard is not dispatched (the transaction is committed and not rolled back).
//   - CASE-029: no valid target -> no delegation triggered, blacklisting succeeds idempotently.
//
// Logic such as the kind5 wire structure / content ordering / over-threshold splitting / no-message degradation has moved to Mosavi-Api-Service,
// covered by its unit tests, outside the scope of the channel service ita.

import (
	"errors"
	"reflect"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// pubkeys of blacklisted members for kind5 tests (kind5Victim1 reuses m1 from CASE-001; CASE-030 second person).
const (
	kind5Victim1 = "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"
	kind5Victim2 = "e224e4dc9ee9c128b1a7405dd9545a2c26a8479cd34ba2078a00ae92d0fd8795"
)

// newKind5Notifier builds a Relay MemberNotifier injected only with the spy deleter (for the cascaded message clearing delegation test).
func newKind5Notifier(spy *util.MemberEventDeleterSpy) relaynotifier.MemberNotifier {
	return relaynotifier.NewMemberNotifier(util.NopRelay, spy)
}

// CASE-022: cascaded message clearing delegated normally (channelID + a single blacklisted member).
func TestCASE_022(t *testing.T) {
	spy := &util.MemberEventDeleterSpy{}
	if err := newKind5Notifier(spy).NotifyMessagesDeleted(apicontext.New(), testChannelID, []string{kind5Victim1}); err != nil {
		t.Fatalf("NotifyMessagesDeleted err: %v", err)
	}
	calls := spy.Snapshot()
	if len(calls) != 1 || calls[0].ChannelID != testChannelID ||
		!reflect.DeepEqual(calls[0].Pubkeys, []string{kind5Victim1}) {
		t.Fatalf("DeleteMemberEvents delegate received unexpected arguments: %+v", calls)
	}
}

// CASE-030: multiple blacklisted members merged into one delegation (Pubkeys contains all targets).
func TestCASE_030(t *testing.T) {
	spy := &util.MemberEventDeleterSpy{}
	if err := newKind5Notifier(spy).NotifyMessagesDeleted(apicontext.New(), testChannelID, []string{kind5Victim1, kind5Victim2}); err != nil {
		t.Fatalf("NotifyMessagesDeleted err: %v", err)
	}
	calls := spy.Snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected a single merged delegation, got %d", len(calls))
	}
	if !reflect.DeepEqual(calls[0].Pubkeys, []string{kind5Victim1, kind5Victim2}) {
		t.Fatalf("pubkeys not merged: %v", calls[0].Pubkeys)
	}
}

// CASE-028: atomic rollback - Mosavi-Api-Service cascaded message clearing fails -> AddBlacklist returns RelayPublishFailed(7503),
// and **the whole blacklisting transaction rolls back**: blacklist not written, member still active, role not deleted; Switchboard is not dispatched.
func TestCASE_028(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-028"))

	realRepo := repo.NewMemberRepository(testDB, model.Env{})
	failSpy := &util.MemberEventDeleterSpy{Err: errors.New("api service unavailable")}
	sbSpy := &util.MemberNotifierSpy{}
	svc := service.NewMemberService(realRepo, nil, testDB, sbSpy, newKind5Notifier(failSpy), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), nil, nil, nil, nil, model.Env{})

	_, err := svc.AddBlacklist(apicontext.New(), testChannelID,
		req.AddBlacklistParams{Pubkeys: []string{kind5Victim1}}, testCallerPubkey)

	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok || xerr.Code != 7503 {
		t.Fatalf("expected 7503 RelayPublishFailed, got %v", err)
	}
	if n := len(failSpy.Snapshot()); n != 1 {
		t.Fatalf("the cascading message cleanup should be delegated once, got %d", n)
	}
	if n := len(sbSpy.BlacklistedSnapshot()); n != 0 {
		t.Fatalf("Switchboard must not send when the cascading message cleanup fails, got %d", n)
	}

	// Option A: transaction rollback - the blacklist should not be written
	var blCount int
	if e := testDB.Db.QueryRow(
		"SELECT COUNT(*) FROM channel_blacklist WHERE channel_id=$1 AND pubkey=$2",
		testChannelID, kind5Victim1).Scan(&blCount); e != nil {
		t.Fatalf("query channel_blacklist failed: %v", e)
	}
	if blCount != 0 {
		t.Fatalf("a failed cascading message cleanup should roll back, channel_blacklist should have no record, got %d", blCount)
	}
	// Member is still active (left_at is still empty, DeactivateMemberTx has been rolled back)
	var activeCount int
	if e := testDB.Db.QueryRow(
		"SELECT COUNT(*) FROM channel_members WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NULL",
		testChannelID, kind5Victim1).Scan(&activeCount); e != nil {
		t.Fatalf("query channel_members failed: %v", e)
	}
	if activeCount != 1 {
		t.Fatalf("members should still be registered after rollback (left_at IS NULL), got active=%d", activeCount)
	}
}

// CASE-029: no valid target (all already_blocked) -> blacklisted is empty -> cascaded message clearing delegation not triggered,
// blacklisting succeeds idempotently (code=0).
func TestCASE_029(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-029"))

	realRepo := repo.NewMemberRepository(testDB, model.Env{})
	spy := &util.MemberEventDeleterSpy{}
	sbSpy := &util.MemberNotifierSpy{}
	svc := service.NewMemberService(realRepo, nil, testDB, sbSpy, newKind5Notifier(spy), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), nil, nil, nil, nil, model.Env{})

	result, err := svc.AddBlacklist(apicontext.New(), testChannelID,
		req.AddBlacklistParams{Pubkeys: []string{kind5Victim1}}, testCallerPubkey)
	if err != nil {
		t.Fatalf("an already blacklisted target should succeed idempotently (code=0), got %v", err)
	}
	if len(result.Succeeded) != 0 {
		t.Fatalf("succeeded should be empty without valid targets, got %v", result.Succeeded)
	}
	if len(spy.Snapshot()) != 0 {
		t.Fatalf("no cascading message cleanup delegation should be triggered without valid targets")
	}
}
