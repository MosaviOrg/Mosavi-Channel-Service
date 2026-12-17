package api021channelnoticelist

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-021 endpoint; this API has no path / query / body parameters)
const (
	apiMethod = "GET"
	apiPath   = "/v1/channels/notices"

	// Caller = notification recipient pubkey (takes the API example content.toOwnerPubkey,
	// notifications are held per pubkey, the caller is the inbox owner)
	testCallerPubkey = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"

	// The following constants are referenced directly as literal HEX by the fixtures (data.sql / response.json) of each CASE,
	// there is no symbol reference on the Go side, hence the unused false positive - the declarations are kept here as a semantics → HEX lookup table, do not delete.

	// Preset channel A (takes the API example content.channelId)
	testChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2" //nolint:unused // referenced by CASE-001~008 / 010 / 011 fixtures
	// Preset channel B (CASE-005 cross-channel aggregation; follows the existing second-channel literal HEX convention of this repo, see API-006 testChannelIDB)
	testChannelIDB = "7a510f96d5e537add7f438eb0870910b779da399adf217a77615316ed39951dc" //nolint:unused // referenced by the CASE-005 fixture

	// Transfer initiator pubkey (takes the API example content.fromOwnerPubkey)
	testFromOwnerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51" //nolint:unused // referenced by CASE-001~008 / 010 / 011 fixtures
)

// Table cleanup list (written tables in reverse: read_status / notifications ← channels).
// mosavi_user.user_profile: data source for the fromName/toName real-name fallback (TestMain creates a stub table).
var truncateTables = []string{
	"channel_notification_read_status",
	"channel_notifications",
	"channel_members",
	"channels",
	"mosavi_user.user_profile",
}

// Weak assertion rules (expanded index by index over the three notices[0..2] of the normal-path response.json):
//   - noticeId: non-empty / notice- prefix or 64 HEX
//   - content.channelId / fromOwnerPubkey / toOwnerPubkey: 64 lowercase HEX
//   - content.applyId: non-empty string
//   - content.createdAt / expiredAt (JSON number): the seed fixed historical ms values pass through as is,
//     compared by full equality (not in weakRules; the mini-DSL regex only works on strings, timestamp:near requires close to now, neither fits fixed historical ms)
var weakRules = util.WeakRules{
	"data.notices.0.content.applyId":         "length-ge:1",
	"data.notices.0.content.channelId":       "regex:^[0-9a-f]{64}$",
	"data.notices.0.content.fromOwnerPubkey": "regex:^[0-9a-f]{64}$",
	"data.notices.0.content.toOwnerPubkey":   "regex:^[0-9a-f]{64}$",
	"data.notices.0.noticeId":                "regex:^(notice-.+|[0-9a-f]{64})$",
	"data.notices.1.content.applyId":         "length-ge:1",
	"data.notices.1.content.channelId":       "regex:^[0-9a-f]{64}$",
	"data.notices.1.content.fromOwnerPubkey": "regex:^[0-9a-f]{64}$",
	"data.notices.1.content.toOwnerPubkey":   "regex:^[0-9a-f]{64}$",
	"data.notices.1.noticeId":                "regex:^(notice-.+|[0-9a-f]{64})$",
	"data.notices.2.content.applyId":         "length-ge:1",
	"data.notices.2.content.channelId":       "regex:^[0-9a-f]{64}$",
	"data.notices.2.content.fromOwnerPubkey": "regex:^[0-9a-f]{64}$",
	"data.notices.2.content.toOwnerPubkey":   "regex:^[0-9a-f]{64}$",
	"data.notices.2.noticeId":                "regex:^(notice-.+|[0-9a-f]{64})$",
}

// switchboardDataRules: weak assertion rules for the Switchboard red-dot-clearing snapshot dispatch data.
// Compared against fixture CASE-NNN/output/switchboard-data.json. syncAt is generated dynamically at runtime
// (NOW watermark), uses the timestamp:near weak assertion; unreadCount/hasUnread/latestNoticeAt
// are compared by full equality.
var switchboardDataRules = util.WeakRules{"syncAt": "timestamp:near"}

// Package-level shared - injected after fx assembly
var (
	testEngine           *gin.Engine
	testDB               *infra.ChannelClient
	t0                   time.Time
	testSpyNotifNotifier *util.NotificationNotifierSpy // Switchboard red-dot-clearing snapshot push cut point
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyNotifNotifier = &util.NotificationNotifierSpy{}
	app := fxapp.NewServer(
		// inject a spy to replace the real NotificationNotifier, observing the NotifyNotificationRead arguments
		fx.Decorate(func(_ sbnotifier.NotificationNotifier) sbnotifier.NotificationNotifier {
			return testSpyNotifNotifier
		}),
		fx.Populate(&testEngine, &testDB),
		fx.NopLogger,
	)
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}
	// the fromName/toName real-name fallback reads mosavi_user.user_profile directly (same physical DB across
	// schemas). The test container has no mosavi_user, so build a schema + stand-in table (same as API-002; -p 1 serial,
	// DROP first then CREATE to ensure the schema in the shared container is the latest), data is INSERTed by each CASE data.sql.
	if _, err := testDB.Db.Exec(`CREATE SCHEMA IF NOT EXISTS mosavi_user`); err != nil {
		fmt.Fprintf(os.Stderr, "create mosavi_user schema stub: %v\n", err)
		os.Exit(1)
	}
	if _, err := testDB.Db.Exec(`DROP TABLE IF EXISTS mosavi_user.user_profile`); err != nil {
		fmt.Fprintf(os.Stderr, "drop mosavi_user.user_profile stub: %v\n", err)
		os.Exit(1)
	}
	if _, err := testDB.Db.Exec(
		`CREATE TABLE mosavi_user.user_profile (
			pubkey      CHAR(64) PRIMARY KEY,
			name        VARCHAR(255) NOT NULL DEFAULT '',
			avatar      TEXT NOT NULL DEFAULT '',
			name_romaji TEXT NOT NULL DEFAULT '',
			name_group  VARCHAR(8) NOT NULL DEFAULT ''
		)`); err != nil {
		fmt.Fprintf(os.Stderr, "create mosavi_user.user_profile stub: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func caseDir(id string) string { return "./" + id }

// assertSwitchboardWire reuse: serialize the red-dot-clearing snapshot arguments intercepted by the spy into wire JSON,
// and compare with CASE-NNN/output/switchboard-data.json (syncAt uses a weak assertion).
// Before calling, make sure calls already contains 1 push.
func assertSwitchboardWire(t *testing.T, id string, call util.NotifyNotificationReadCall) {
	t.Helper()
	gotJSON, err := json.Marshal(map[string]any{
		"unreadCount":    0,
		"hasUnread":      false,
		"syncAt":         call.SyncAt,
		"latestNoticeAt": call.LatestNoticeAt,
	})
	if err != nil {
		t.Fatalf("marshal switchboard wire: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir(id), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)
}

// CASE-001: first read with notifications (first advance of the watermark)
func TestCASE_001(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	// Scenario with notifications: the spy should have 1 push, latestNoticeAt non-zero
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB NotifyNotificationRead call, got %d", len(calls))
	}
	if calls[0].CallerPubkey != testCallerPubkey {
		t.Fatalf("expected caller=%s, got %s", testCallerPubkey, calls[0].CallerPubkey)
	}
	if calls[0].LatestNoticeAt == 0 {
		t.Fatalf("expected latestNoticeAt != 0 (has notices), got 0")
	}
	if calls[0].SyncAt == 0 {
		t.Fatalf("expected syncAt != 0, got 0")
	}
	assertSwitchboardWire(t, "CASE-001", calls[0])
}

// CASE-002: second read (watermark already exists, refreshed to NOW)
func TestCASE_002(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	if calls[0].LatestNoticeAt == 0 {
		t.Fatalf("expected latestNoticeAt != 0, got 0")
	}
	assertSwitchboardWire(t, "CASE-002", calls[0])
}

// CASE-003: empty notifications (user never had notifications)
func TestCASE_003(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	// Empty-notification scenario: still pushes 1 clearing snapshot, latestNoticeAt fixed to 0
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call (an empty notice is still pushed), got %d", len(calls))
	}
	if calls[0].LatestNoticeAt != 0 {
		t.Fatalf("expected latestNoticeAt=0 (empty notice list), got %d", calls[0].LatestNoticeAt)
	}
	if calls[0].SyncAt == 0 {
		t.Fatalf("expected syncAt != 0, got 0")
	}
	assertSwitchboardWire(t, "CASE-003", calls[0])
}

// CASE-004: soft-deleted notifications are not returned
func TestCASE_004(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	assertSwitchboardWire(t, "CASE-004", calls[0])
}

// CASE-005: cross-channel notification aggregation
func TestCASE_005(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	assertSwitchboardWire(t, "CASE-005", calls[0])
}

// CASE-006: historical notifications of a quit channel are still visible
func TestCASE_006(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	assertSwitchboardWire(t, "CASE-006", calls[0])
}

// CASE-007: stealth member can see own notifications
func TestCASE_007(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	assertSwitchboardWire(t, "CASE-007", calls[0])
}

// CASE-008: sorted by created_at DESC
func TestCASE_008(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	assertSwitchboardWire(t, "CASE-008", calls[0])
}

// CASE-009: missing Pubkey header
func TestCASE_009(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

	headers := map[string]string{} // do not pass Pubkey
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": "",
		"apiPath":      apiMethod + " " + apiPath,
	})
	// Rejected at the parameter layer (7404): push stage not reached, spy empty
	if got := len(testSpyNotifNotifier.NotificationReadSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d calls", got)
	}
}

// CASE-010: encrypted channel round trip (NIP-44)
func TestCASE_010(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	// The encrypted caller must use the valid curve point util.TestClientPubkey (the arbitrary HEX of a plaintext caller is not on the curve)
	headers := map[string]string{"Pubkey": util.TestClientPubkey}
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-010")), util.TestClientPubkey)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": util.TestClientPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	assertSwitchboardWire(t, "CASE-010", calls[0])
}

// CASE-011: push: after the call, multiple devices receive the clearing snapshot (scenario with notifications)
func TestCASE_011(t *testing.T) {
	testSpyNotifNotifier.Reset()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
	// Scenario with notifications: 1 push, unreadCount=0 / hasUnread=false / syncAt non-zero / latestNoticeAt=latest notification created_at
	calls := testSpyNotifNotifier.NotificationReadSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB NotifyNotificationRead call, got %d", len(calls))
	}
	if calls[0].CallerPubkey != testCallerPubkey {
		t.Fatalf("expected caller=%s, got %s", testCallerPubkey, calls[0].CallerPubkey)
	}
	if calls[0].SyncAt == 0 {
		t.Fatalf("expected syncAt != 0, got 0")
	}
	if calls[0].LatestNoticeAt == 0 {
		t.Fatalf("expected latestNoticeAt != 0 (has notices), got 0")
	}
	assertSwitchboardWire(t, "CASE-011", calls[0])
}
