package api009dissolvechannel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nbd-wtf/go-nostr"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-009 endpoint; channelId is a path parameter)
const (
	apiMethod       = "DELETE"
	apiPathTemplate = "/v1/channels/{channelId}"

	// Preset channel ID (64-digit HEX, same value as other API ita cases to keep conventions consistent)
	testChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"

	// Caller / channel owner default pubkey
	testOwnerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
	// admin pubkey (CASE-007)
	testAdminPubkey = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	// Regular member pubkey (CASE-008)
	testMemberPubkey = "b64fb364887658f3a2e599ccea76aafb6dbc6290736459cddbf45e43260fda84"
	// Non-member pubkey (CASE-009)
	testNonMemberPubkey = "c41bd4dafd587f4b88ebd19c7819fd7cdd6f4724e71674301e21e624bbdd91dd"
)

// Table cleanup list (written tables in reverse order: audit_logs <- invite_links <- transfers <-
// member_traits <- members <- channels; clear the foreign key dependent side first)
var truncateTables = []string{
	"channel_audit_logs",
	"channel_notifications",
	"channel_invite_links",
	"channel_transfers",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// Weak assertion rules:
//   - msg / code and static metadata fields compared exactly
//   - the timestamps in the disband response data.metadata are dynamic values (createdAt = channel creation time,
//     updatedAt = disband time), using the timestamp:near weak assertion (lower bound t0); the other metadata
//     fields (memberCount=0 / disbanded=true / linkCode="" etc.) compared exactly
//   - error response data={}: the path does not match the rules, unaffected
var weakRules = util.WeakRules{
	"data.metadata.createdAt": "timestamp:near",
	"data.metadata.updatedAt": "timestamp:near",
}

// Package-level shared - injected after fx assembly
var (
	testEngine             *gin.Engine
	testDB                 *infra.ChannelClient
	subscriptionManager    *subscription.Manager
	t0                     time.Time
	testSpyChannelNotifier *util.ChannelNotifierSpy // Switchboard channel (business object layer interception point)
	testSpyRelayPublisher  *util.RelayPublisherSpy  // Relay channel (transport layer interception point)
	// Notification red dot snapshot push spy: pushed when the disband terminates a pending transfer.
	testSpyNotificationNotifier *util.NotificationNotifierSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyChannelNotifier = &util.ChannelNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	testSpyNotificationNotifier = &util.NotificationNotifierSpy{}
	app := fxapp.NewServer(
		// Switchboard channel business object layer interception point: gets callerPubkey / channelID / metadata
		fx.Decorate(func(_ sbnotifier.ChannelNotifier) sbnotifier.ChannelNotifier {
			return testSpyChannelNotifier
		}),
		// Relay channel transport layer interception point: gets the complete nostr.Event wire
		fx.Decorate(func(_ relaynotifier.RelayPublisher) relaynotifier.RelayPublisher {
			return testSpyRelayPublisher
		}),
		// N domain red dot snapshot NotificationNotifier interception point (NotifyNoticeArrived).
		fx.Decorate(func(_ sbnotifier.NotificationNotifier) sbnotifier.NotificationNotifier {
			return testSpyNotificationNotifier
		}),
		fx.Populate(&testEngine, &testDB, &subscriptionManager),
		fx.NopLogger,
	)
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func caseDir(id string) string { return "./" + id }

// nopRelayChannelNotifier is the service-mock CASE placeholder implementation of relay.ChannelNotifier
// (CASE-005 / 012 construct the service directly, the transaction rolls back / rejects before the push stage is touched, so no spy is needed).
// util.ChannelNotifierSpy only satisfies the switchboard.ChannelNotifier signature and cannot be substituted across packages;
// the local minimal stub returns nil for each method.
type nopRelayChannelNotifier struct{}

func (nopRelayChannelNotifier) NotifyChannelCreated(_ *apicontext.ApiContext, _, _, _ string, _ map[string]string) error {
	return nil
}
func (nopRelayChannelNotifier) NotifyChannelUpdated(_ *apicontext.ApiContext, _, _, _ string, _ bool, _ relaynotifier.ChannelUpdateFlags, _ map[string]string) error {
	return nil
}
func (nopRelayChannelNotifier) NotifyOwnerTransferred(_ *apicontext.ApiContext, _, _, _ string, _ []string, _ map[string]string) error {
	return nil
}
func (nopRelayChannelNotifier) NotifyChannelDisbanded(_ *apicontext.ApiContext, _, _ string, _ map[string]string) error {
	return nil
}
func (nopRelayChannelNotifier) NotifyAnnouncementPublished(_ *apicontext.ApiContext, _, _ string, _ req.NostrEvent) error {
	return nil
}

// resetSpies is called at the entry of each integration CASE to prevent cross-CASE contamination.
func resetSpies() {
	testSpyChannelNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyNotificationNotifier.Reset()
}

// assertNoticeArrived asserts NotifyNoticeArrived is called once for each of expectPubkeys (order irrelevant);
// An empty set means zero calls. syncAt weak assertion ≈ now (after t0).
func assertNoticeArrived(t *testing.T, expectPubkeys []string) {
	t.Helper()
	calls := testSpyNotificationNotifier.NoticeArrivedSnapshot()
	if len(calls) != len(expectPubkeys) {
		t.Fatalf("expected %d NotifyNoticeArrived call(s), got %d (%+v)", len(expectPubkeys), len(calls), calls)
	}
	seen := map[string]bool{}
	for _, c := range calls {
		seen[c.Pubkey] = true
		if c.SyncAt < t0.UnixMilli() {
			t.Fatalf("expected syncAt ≈ now (>=t0) for pubkey=%s, got %d", c.Pubkey, c.SyncAt)
		}
	}
	for _, pk := range expectPubkeys {
		if !seen[pk] {
			t.Fatalf("expected NotifyNoticeArrived for pubkey=%s, not found", pk)
		}
	}
}

// =============== CASE-001 ~ 002: owner disbands normally + push ===============

// CASE-001: owner disbands normally (minimal channel with no invite link / no admins)
func TestCASE_001(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	before := nostr.Now()
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	util.AssertCommits(t, subscriptionManager, commits, 1)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Push spy assertion: SB 1 NotifyChannelDisbanded (all members = the owner themself) + Relay 1 gray text event
	sbCalls := testSpyChannelNotifier.DisbandedSnapshot()
	if len(sbCalls) != 1 {
		t.Fatalf("expected 1 SB NotifyChannelDisbanded call, got %d", len(sbCalls))
	}
	// Push payload disbanded-state convention: memberCount=0 / disbanded=true / linkCode="" (same snapshot as the response body).
	if m := sbCalls[0].Metadata; m == nil || m.MemberCount != 0 || !m.Disbanded || m.LinkCode != "" {
		t.Fatalf("expected SB metadata memberCount=0/disbanded=true/linkCode=\"\", got %+v", m)
	}
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay event (owner only), got %d", len(relayCalls))
	}
	for i, ev := range relayCalls {
		if ev.Event.Kind != 4001 {
			t.Fatalf("event[%d]: expected kind=4001, got %d", i, ev.Event.Kind)
		}
		util.AssertGrayEventCreatedAt(t, ev.Event, before, nostr.Now())
	}
}

// CASE-002: owner disbands (with invite link + admin + regular members)
func TestCASE_002(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Push spy assertion: SB 1 time (all 4 pubkeys) + Relay 1 gray text event (single p=channelID)
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 1 {
		t.Fatalf("expected 1 SB NotifyChannelDisbanded call, got %d", got)
	}
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay event (channelDissolved, p=channelID), got %d", len(relayCalls))
	}
	for i, ev := range relayCalls {
		if ev.Event.Kind != 4001 {
			t.Fatalf("event[%d]: expected kind=4001, got %d", i, ev.Event.Kind)
		}
	}
}

// =============== CASE-003 ~ 004: cross-API linkage ===============

// CASE-003: after the owner disbands, call API-002 edit (the write API fails the liveness check after disbanding and returns 7603)
func TestCASE_003(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}

	// step1: DELETE disband
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)

	// step2: PUT edit on the same channelId -> liveness check fails, returns 7603
	status2, resp2 := util.CallAPI(t, testEngine, "PUT", apiPath,
		headers, []byte(`{"name":"x"}`))
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	if code := int(util.LookupJSONValue(t, resp2, "code").(float64)); code != 7603 {
		t.Fatalf("step2 expected code 7603, got %d body=%s", code, string(resp2))
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-004: after the owner disbands, a non-member calls API-011 join (returns 7603, not 7604)
func TestCASE_004(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)

	// step1: DELETE disband (caller A=owner)
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		map[string]string{"Pubkey": testOwnerPubkey}, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)

	// step2: POST join (caller B=non-member) -> 7603
	joinPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1) + "/join"
	status2, resp2 := util.CallAPI(t, testEngine, "POST", joinPath,
		map[string]string{"Pubkey": testNonMemberPubkey}, []byte(`{"isHidden":false}`))
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	if code := int(util.LookupJSONValue(t, resp2, "code").(float64)); code != 7603 {
		t.Fatalf("step2 expected code 7603, got %d body=%s", code, string(resp2))
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// =============== CASE-005: channel physically does not exist (service-mock) ===============

// CASE-005: channel physically does not exist -> 7603 (service layer + mock injection)
//
// LoadChannelWithLockTx returns (nil, nil) -> the service decides ch==nil -> ChannelNotFound(7603).
func TestCASE_005(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannel := mocks.NewMockChannelRepository(ctrl)
	mockTransfer := mocks.NewMockChannelTransferRepository(ctrl)

	// Step 1: the locked liveness check returns (nil, nil) -> physically does not exist -> ChannelNotFound
	mockChannel.EXPECT().LoadChannelWithLockTx(gomock.Any(), gomock.Any()).Return(nil, nil)

	svc := service.NewChannel(
		mockChannel, mockTransfer, nil, testDB, nil,
		&util.ChannelNotifierSpy{}, nil, nopRelayChannelNotifier{}, util.NopNames, model.Env{},
	)
	apiCtx := apicontext.New()
	_, err := svc.DisbandChannel(apiCtx, testChannelID, testOwnerPubkey)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != 7603 {
		t.Fatalf("expected code 7603, got %d (msg=%s)", xerr.Code, xerr.Msg)
	}
}

// =============== CASE-006: already disbanded idempotent ===============

// CASE-006: already disbanded idempotent (repeated DELETE) - step2 does not rewrite the timestamp / no more audit / no re-push
func TestCASE_006(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}

	// step1: first DELETE
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)

	// After step1, SB / Relay each trigger 1 push
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 1 {
		t.Fatalf("step1 expected 1 SB call, got %d", got)
	}

	// step2: DELETE on the same channelId again -> idempotent SUCCESS
	commits := subscriptionManager.Commits.Load()
	status2, resp2 := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	util.AssertCommits(t, subscriptionManager, commits, 0) // already disbanded idempotent, no change does not trigger
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	util.AssertResponseBody(t, resp2, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)

	// step2 idempotent does not trigger a push: SB / Relay totals are still 1 each
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 1 {
		t.Fatalf("step2 expected SB total still 1 (idempotent no push), got %d", got)
	}
	if got := len(testSpyRelayPublisher.Snapshot()); got != 1 {
		t.Fatalf("step2 expected Relay total still 1 (idempotent no push), got %d", got)
	}

	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	// Notification: the channel has no pending transfer, and step2 idempotent does not trigger; NotifyNoticeArrived has zero calls
	assertNoticeArrived(t, nil)
}

// =============== CASE-007 ~ 009: insufficient permission (integration) ===============

// CASE-007: admin call (owner-only, admin is also rejected) -> 7604
func TestCASE_007(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testAdminPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testAdminPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-008: regular member call (role < owner is rejected) -> 7604
func TestCASE_008(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testMemberPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": testMemberPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-009: non-member call (a missing trait row is treated as role > owner) -> 7604
func TestCASE_009(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testNonMemberPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": testNonMemberPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// =============== CASE-010 ~ 011: parameter / header validation precondition ===============

// CASE-010: channelId is not 64-digit HEX -> 7400 (path layer validation precondition)
func TestCASE_010(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", "abc", 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-011: missing Pubkey header -> 7404 (header validation precondition)
func TestCASE_011(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{} // do not pass Pubkey
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": "",
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// =============== CASE-012: DB write failure (transaction rollback, service-mock) ===============

// CASE-012: DB write failure (mock channels UPDATE throws an error) -> 7502 + transaction rollback
//
// Step 1 liveness + owner validation passes; step 2 DisbandChannelTx throws an error -> rollback -> 7502.
func TestCASE_012(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannel := mocks.NewMockChannelRepository(ctrl)
	mockTransfer := mocks.NewMockChannelTransferRepository(ctrl)

	ownerLevel := 0
	// Step 1: the locked liveness check returns a row that is not soft-deleted (deleted_at=nil)
	mockChannel.EXPECT().LoadChannelWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testOwnerPubkey}, nil)
	// Step 1: owner validation passes (trait_level=0)
	mockChannel.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitType: "owner", TraitLevel: &ownerLevel}, nil)
	// Step 2: soft delete channels throws an error -> transaction rollback -> 7502
	mockChannel.EXPECT().DisbandChannelTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(int64(0), errors.New("mock channels UPDATE error"))

	notifSpy := &util.NotificationNotifierSpy{}
	svc := service.NewChannel(
		mockChannel, mockTransfer, nil, testDB, nil,
		&util.ChannelNotifierSpy{}, notifSpy, nopRelayChannelNotifier{}, util.NopNames, model.Env{},
	)
	apiCtx := apicontext.New()
	_, err := svc.DisbandChannel(apiCtx, testChannelID, testOwnerPubkey)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != 7502 {
		t.Fatalf("expected code 7502, got %d (msg=%s)", xerr.Code, xerr.Msg)
	}
	// Notification: transaction rollback -> notification status_info unchanged, no red dot pushed.
	if got := len(notifSpy.NoticeArrivedSnapshot()); got != 0 {
		t.Fatalf("expected 0 NotifyNoticeArrived (tx rollback), got %d", got)
	}
}

// =============== CASE-013: read side linkage after the invite link is invalidated ===============

// CASE-013: after disbanding, read API-032 myChannelList, this channel disbanded=true / linkCode degrades to an empty string
func TestCASE_013(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}

	// step1: DELETE disband
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)

	// step2: read API-032 myChannelList to verify read side linkage after disbanding. The public /v1/me/channels was already
	// migrated to Mosavi-Api-Service at the cutover, this service keeps only the internal S2S (pubkey via query, no Pubkey header).
	status2, resp2 := util.CallAPI(t, testEngine, "GET", "/internal/v1/me/channels?pubkey="+testOwnerPubkey,
		map[string]string{}, []byte{})
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	if code := int(util.LookupJSONValue(t, resp2, "code").(float64)); code != 0 {
		t.Fatalf("step2 expected code 0, got %d body=%s", code, string(resp2))
	}
	// disbanded=true / linkCode="" are derived by the read side metadata; this assertion verifies the read side does not error (linkage closed loop).
	// The exact metadata field assertion depends on the API-032 metadataList structure; this test verifies only the cross-API call closed loop.

	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// =============== CASE-014: left_at is not rewritten (boundary) ===============

// CASE-014: channel_members.left_at is not rewritten (boundary: disband does not detach members)
func TestCASE_014(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-014"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-014")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-014")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-014"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Push spy assertion: SB 1 time (all members = 3 active members) + Relay 1 event (single p=channelID)
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 1 {
		t.Fatalf("expected 1 SB call, got %d", got)
	}
	if got := len(testSpyRelayPublisher.Snapshot()); got != 1 {
		t.Fatalf("expected 1 Relay event (channelDissolved, p=channelID), got %d", got)
	}
}

// =============== CASE-015: encrypted channel round trip (NIP-44) ===============

// CASE-015: encrypted channel round trip (same as CASE-001 but encrypted; verify EncryptMiddleware is transparent to normal business)
func TestCASE_015(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	// The encrypted caller must use a valid public key on the secp256k1 curve (util.TestClientPubkey), consistent with the seed
	// owner_pubkey; the middleware uses the Pubkey header for NIP-44 ECDH to encrypt the response.
	headers := map[string]string{"Pubkey": util.TestClientPubkey}
	// DELETE has no body: peerPubkey is passed as caller (= the Pubkey header value), same convention as the API-034 encryption CASE,
	// to trigger EncryptMiddleware response encryption; compare the plaintext after decryption.
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, apiPath,
		headers, nil, util.TestClientPubkey)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-015")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-015"), map[string]string{
		"callerPubkey": util.TestClientPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// =============== CASE-016 ~ 017: terminate-transfer linkage ===============

// CASE-016: terminate an in-progress transfer flow on disband (pending -> expired)
func TestCASE_016(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-016")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-016")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-016"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 1 {
		t.Fatalf("expected 1 SB call, got %d", got)
	}
	// Notification: for the pending transfer terminated by the disband, red dot once for each of both sides (transferee + original owner)
	assertNoticeArrived(t, []string{testAdminPubkey, testOwnerPubkey})
}

// CASE-017: disband with no pending transfer does not error (rows=0 tolerated; historical accepted is not rewritten)
func TestCASE_017(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-017")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.DisbandedSnapshot()); got != 1 {
		t.Fatalf("expected 1 SB call, got %d", got)
	}
	// Notification: no pending transfer (historical accepted), notification status_info is not rewritten, zero red dots
	assertNoticeArrived(t, nil)
}
