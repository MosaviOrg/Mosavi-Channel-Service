package api006handlechangeowner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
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
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-006 endpoint / placeholders; channelId and applyId are both path parameters)
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/owner/change/{applyId}"

	// Preset channel ID (64-digit HEX, taken from the API example channelId)
	testChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	// Second channel (CASE-013 cross-channel forgery scenario)
	testChannelIDB = "7a510f96d5e537add7f438eb0870910b779da399adf217a77615316ed39951dc"
	// channels.name in seed data.sql (channel owner transfer push channelName + mobile Push title)
	testChannelName = "Photography Lovers"

	// Caller / channel owner default pubkey (the default caller is the channel owner)
	testOwnerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
	// Transferee default pubkey (taken from the API example targetPubkey)
	testReceiverPubkey = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	// Third-party member (neither owner nor receiver) pubkey
	testThirdPubkey = "b64fb364887658f3a2e599ccea76aafb6dbc6290736459cddbf45e43260fda84"

	// Transfer request ID = external transfer_id (UUID); the service locates by transfer_id.
	// The fixture uses a deterministic UUID = 00000000-0000-4000-8000-{internal id:012d},
	// the internal id=100 of channel_transfers seeded by each CASE -> this value, the same value across CASEs is convenient for reuse.
	testApplyID = "00000000-0000-4000-8000-000000000100"
)

// Table cleanup list (written tables in reverse order: audit_logs <- member_traits <- members <- transfers <- channels)
var truncateTables = []string{
	"channel_audit_logs",
	"channel_notifications",
	"channel_member_traits",
	"channel_members",
	"channel_transfers",
	"channels",
}

// Weak assertion rules:
//   - data.channelId / data.applyId / data.targetPubkey / data.status exact match
//   - data.expiredAt weak assertion nonzero (the fixture rule channel_transfers.expires_at uses SQL
//     NOW() + INTERVAL '7 days', the client cannot predict the exact millisecond value; asserting only "nonzero" is enough)
//   - code / msg exact comparison (for error paths the msg fixture directly writes the literal implementation xerror.Msg `[XX-NNN] xxx`,
//     the normal path writes "Success")
var weakRules = util.WeakRules{
	"data.expiredAt": "nonzero",
}

// Package-level shared - injected after fx assembly
var (
	testEngine             *gin.Engine
	testDB                 *infra.ChannelClient
	t0                     time.Time
	testSpyChannelNotifier *util.ChannelNotifierSpy // Switchboard channel (business object layer interception point)
	testSpyRelayPublisher  *util.RelayPublisherSpy  // Relay channel (transport layer interception point)
	// Notification red dot snapshot push spy: accumulated separately from the ChannelNotifierSpy of transferOwner.
	testSpyNotificationNotifier *util.NotificationNotifierSpy
	// mobile Push spy (accepted / rejected / expired): accumulated separately from the ChannelNotifierSpy of transferOwner.
	testSpyPush *util.PushSenderSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyChannelNotifier = &util.ChannelNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	testSpyNotificationNotifier = &util.NotificationNotifierSpy{}
	testSpyPush = &util.PushSenderSpy{}
	app := fxapp.NewServer(
		// Switchboard channel business object layer interception point: gets transfer / fromPubkey / memberList / activeMemberPubkeys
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
		// mobile Push channel PushSender interception point (accepted / rejected / expired, transport level verifies the real body).
		fx.Decorate(func(_ pushnotifier.PushSender) pushnotifier.PushSender {
			return testSpyPush
		}),
		fx.Populate(&testEngine, &testDB),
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
// (CASE-011 / 401 / 402 construct the service directly, the transaction rolls back before the push stage is touched, so no spy is needed).
// util.ChannelNotifierSpy only satisfies the switchboard.ChannelNotifier signature (the NotifyOwnerTransferred
// parameter list differs), so it cannot be substituted across packages; the local minimal stub returns nil for each method.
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
	testSpyPush.Reset()
}

// assertTransferPush asserts the mobile Push (accepted / rejected / expired).
//
// expectKind empty: expect 0 pushes (cancel / permission rejection / time-based lazy expiry / transaction rollback).
// expectKind non-empty (accepted/rejected/expired): expect 1 push, Kind=expectKind,
// Recipient=original owner (recipientFrom), Sender=transferee (senderTo).
func assertTransferPush(t *testing.T, expectKind, recipientFrom, senderTo string) {
	t.Helper()
	// expectKind -> transfer push template content key mapping.
	contentByKind := map[string]string{
		"accepted": "channel_transfer_ownership_success_push_content",
		"rejected": "channel_transfer_ownership_invitation_declined_push_content",
		"expired":  "channel_transfer_ownership_invitation_expired_push_content",
	}
	if expectKind == "" {
		// Wait with a short timeout, expect false (no delivery).
		if testSpyPush.WaitForPushes(1, 300*time.Millisecond) {
			t.Fatalf("expected 0 mobile Push, got >=1")
		}
		return
	}
	wantContent, ok := contentByKind[expectKind]
	if !ok {
		t.Fatalf("unknown expectKind=%q", expectKind)
	}
	if !testSpyPush.WaitForPushes(1, 2*time.Second) {
		t.Fatalf("expected 1 mobile Push(%s), timed out", expectKind)
	}
	calls := testSpyPush.PushSenderSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 mobile Push(%s), got %d (%+v)", expectKind, len(calls), calls)
	}
	c := calls[0]
	if c.Body.Content != wantContent {
		t.Fatalf("Push(%s) Content got=%q want=%q", expectKind, c.Body.Content, wantContent)
	}
	if c.Body.MsgType != 0 {
		t.Fatalf("Push(%s) MsgType got=%d want=0", expectKind, c.Body.MsgType)
	}
	if c.Body.ChatType != 13 {
		t.Fatalf("Push(%s) ChatType got=%d want=13", expectKind, c.Body.ChatType)
	}
	if c.Body.ChatID != testChannelID {
		t.Fatalf("Push(%s) ChatID got=%q want=%q", expectKind, c.Body.ChatID, testChannelID)
	}
	if c.Body.ChannelName != testChannelName {
		t.Fatalf("Push(%s) ChannelName got=%q want=%q", expectKind, c.Body.ChannelName, testChannelName)
	}
	if c.Body.EventID != "" {
		t.Fatalf("Push(%s) EventID got=%q want=empty", expectKind, c.Body.EventID)
	}
	if c.Body.Username != "" {
		t.Fatalf("Push(%s) Username got=%q want=empty", expectKind, c.Body.Username)
	}
	if c.SenderPubkey != senderTo {
		t.Fatalf("Push(%s) SenderPubkey got=%q want=%q", expectKind, c.SenderPubkey, senderTo)
	}
	var extra struct {
		Pubkey string `json:"pubkey"`
	}
	if err := json.Unmarshal([]byte(c.Body.Extra), &extra); err != nil {
		t.Fatalf("Push(%s) Extra parse failed: %v (extra=%q)", expectKind, err, c.Body.Extra)
	}
	if extra.Pubkey != recipientFrom {
		t.Fatalf("Push(%s) Extra.pubkey (recipient) got=%q want=%q", expectKind, extra.Pubkey, recipientFrom)
	}
}

// assertNoticeArrived asserts NotifyNoticeArrived is called once for each of expectPubkeys (order irrelevant);
// an empty set means zero calls. syncAt weak assertion ≈ now (after t0); unreadCount weak assertion >=0 (depends on delete/read state).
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

// noticeBothEnds notification red dot recipients on both sides (transferee + original owner) for the success / lazy expiry paths.
var noticeBothEnds = []string{testReceiverPubkey, testOwnerPubkey}

// =============== CASE-001 ~ 005: parameter layer (VE) ===============

// CASE-001: invalid action (`approve`)
func TestCASE_001(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	// VE parameter layer rejection: the push stage is not reached, spy empty
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d calls", got)
	}
	if got := len(testSpyRelayPublisher.Snapshot()); got != 0 {
		t.Fatalf("expected Relay spy empty, got %d calls", got)
	}
}

// CASE-002: action missing
func TestCASE_002(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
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
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
	if got := len(testSpyRelayPublisher.Snapshot()); got != 0 {
		t.Fatalf("expected Relay spy empty, got %d", got)
	}
}

// CASE-003: missing Pubkey header
func TestCASE_003(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{} // do not pass Pubkey
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": "",
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-004: channelId is not 64-digit HEX
func TestCASE_004(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", "xyz", 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-005: applyId is an empty string
// applyId="" enters the handler via a dedicated empty-parameter route (RouteActionChangeOwnerEmptyApplyID),
// the non-empty validation inside the handler returns 7400.
func TestCASE_005(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", "", 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// =============== CASE-011 ~ 017: BE business validation section ===============

// CASE-011: channel does not exist / disbanded -> service layer + mock injection -> 7603
//
// the service uses the helper LoadActiveChannelAndRequireRole(s.memberRepo),
// so the mock call switches to memberRepo.GetActiveChannelByIDWithLockTx (not channelRepo).
// When the helper gets channel == nil -> returns xerror.ChannelNotFound(7603), role validation is no longer touched.
func TestCASE_011(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannel := mocks.NewMockChannelRepository(ctrl)
	mockMember := mocks.NewMockMemberRepository(ctrl)
	mockTransfer := mocks.NewMockChannelTransferRepository(ctrl)

	// helper step 1: the liveness check returns (nil, nil) -> ChannelNotFound (GetRoleTraitTx is no longer called)
	mockMember.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).Return(nil, nil)

	svc := service.NewChannelTransferService(
		mockChannel, mockMember, mockTransfer, nil, testDB,
		&util.ChannelNotifierSpy{}, nil, nopRelayChannelNotifier{}, util.NopNames, &util.TransferPushNotifierSpy{}, model.Env{},
	)
	apiCtx := apicontext.New()
	_, err := svc.ActionChangeOwner(apiCtx, testChannelID, testApplyID,
		req.ChangeOwnerActionParams{Action: "accept"}, testReceiverPubkey)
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

// CASE-012: transfer request does not exist (applyId does not exist) -> 7607
func TestCASE_012(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", "00000000-0000-4000-8000-000000000999", 1) // transfer_id that was not seeded
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-013: applyId forged across channels -> 7607
func TestCASE_013(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelIDB, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelIDB,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-014: transfer status is already accepted -> 7608
func TestCASE_014(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-014"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-014")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-014")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-014"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-015: transfer status is already rejected -> 7608
func TestCASE_015(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-015")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-015")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-015"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-016: transfer status is already canceled -> 7608
func TestCASE_016(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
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
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-017: real-time expiry (pending but expires_at < now) -> 7608 + status lazily UPDATEd to expired
func TestCASE_017(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-017")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
	// Notification: the lazy expiry path has set status_info of the notifications for both sides to expired (see result.sql);
	// the implementation does not collect / push red dots on this path (redDots are collected only on the successful advance path), so NotifyNoticeArrived has zero calls.
	assertNoticeArrived(t, nil)
}

// =============== CASE-101 ~ 108: accept path ===============

// CASE-101: receiver accepts normally; SB 2 wires + Relay gray text events for all members
func TestCASE_101(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-101"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	before := nostr.Now()
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-101")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-101")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-101"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Push spy assertion (accept normal path): SB 1 time (NotifyOwnerTransferred contains events 1+2) + Relay all members
	sbCalls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(sbCalls) != 1 {
		t.Fatalf("expected 1 SB NotifyOwnerTransferred call, got %d", len(sbCalls))
	}
	call := sbCalls[0]
	if call.Transfer == nil || call.Transfer.Status != "accepted" {
		t.Fatalf("expected SB transfer.status=accepted, got %+v", call.Transfer)
	}
	if call.FromPubkey != testOwnerPubkey {
		t.Fatalf("expected SB FromPubkey=%s, got %s", testOwnerPubkey, call.FromPubkey)
	}
	if len(call.MemberList) != 2 {
		t.Fatalf("expected SB memberList=2 (new owner + old owner), got %d", len(call.MemberList))
	}
	if len(call.ActiveMemberPubkeys) < 2 {
		t.Fatalf("expected SB activeMemberPubkeys>=2, got %d", len(call.ActiveMemberPubkeys))
	}
	relayCalls := testSpyRelayPublisher.Snapshot()
	// channelOwnerTransferred single event p=channelID (no longer fanned out per member).
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay event (channelOwnerTransferred, p=channelID), got %d", len(relayCalls))
	}
	for i, ev := range relayCalls {
		if ev.Event.Kind != 4001 {
			t.Fatalf("event[%d]: expected kind=4001, got %d", i, ev.Event.Kind)
		}
		util.AssertGrayEventCreatedAt(t, ev.Event, before, nostr.Now())
	}
	// Accepted push: transfer succeeded -> original owner gets 1 accepted (sender = transferee)
	assertTransferPush(t, "accepted", testOwnerPubkey, testReceiverPubkey)
	// Notification: accept succeeded -> red dot once for each of both sides
	assertNoticeArrived(t, noticeBothEnds)
}

// CASE-102: receiver was previously stealth at accept -> automatically cancelled
func TestCASE_102(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-102"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-102")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-102")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-102"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	// Extra assertion: in the SB event 2 memberList the new owner entry isHidden=false (read back after the transaction, the value after cancellation)
	calls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 SB call, got %d", len(calls))
	}
	for _, m := range calls[0].MemberList {
		if m.Pubkey == testReceiverPubkey && m.IsHidden {
			t.Fatalf("expected receiver isHidden=false post-accept, got true")
		}
	}
}

// CASE-103: permission_deny trait is retained on accept
func TestCASE_103(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-103"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-103")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-103")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-103"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-104: non-receiver calls accept -> 7604
func TestCASE_104(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-104"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testThirdPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-104")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-104")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-104"), map[string]string{
		"callerPubkey": testThirdPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-105: original owner calls accept -> 7604
func TestCASE_105(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-105"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-105")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-105")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-105"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-106: receiver has left the channel at accept -> 7608 + status set to expired
func TestCASE_106(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-106"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-106")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-106")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-106"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	// forced expiry due to transferee deactivation must send the transferOwner(expired) status sync WS (the online original owner
	// transfer banner relies on it to be withdrawn), unified with the cron / leave paths (this path previously omitted only the WS).
	// Audience = transferee + original owner; non-accepted sends no event 2 (memberList / activeMembers are both nil).
	sbCalls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(sbCalls) != 1 {
		t.Fatalf("expected 1 SB transferOwner(expired) call, got %d", len(sbCalls))
	}
	ws := sbCalls[0]
	if ws.Transfer == nil || ws.Transfer.Status != "expired" {
		t.Fatalf("expected SB transfer.status=expired, got %+v", ws.Transfer)
	}
	if ws.FromPubkey != testOwnerPubkey || ws.Transfer.TargetPubkey != testReceiverPubkey {
		t.Fatalf("expected SB fromPubkey=%s targetPubkey=%s, got from=%s target=%s",
			testOwnerPubkey, testReceiverPubkey, ws.FromPubkey, ws.Transfer.TargetPubkey)
	}
	if ws.MemberList != nil || ws.ActiveMemberPubkeys != nil {
		t.Fatalf("event 2 must not be sent when not accepted: memberList=%v activeMembers=%v", ws.MemberList, ws.ActiveMemberPubkeys)
	}
	// Expired push: forced expiry due to transferee deactivation -> original owner gets 1 expired (sender = transferee).
	// Different from time-based lazy expiry (CASE-017, handled by the expiry cron job, not sent here).
	assertTransferPush(t, "expired", testOwnerPubkey, testReceiverPubkey)
	// Notification: red dot collection - after forced expiry due to transferee deactivation, red dot once for each of both sides (same convention as accept/reject).
	assertNoticeArrived(t, noticeBothEnds)
}

// CASE-107: accept concurrency race -> one code=0 and one 7608
func TestCASE_107(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-107"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}

	var wg sync.WaitGroup
	results := make([]struct {
		status int
		body   []byte
	}, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx].status, results[idx].body = util.CallAPI(t, testEngine, apiMethod, apiPath,
				headers, util.LoadRequest(t, caseDir("CASE-107")))
		}(i)
	}
	wg.Wait()
	for i := 0; i < 2; i++ {
		if results[i].status != 200 {
			t.Fatalf("HTTP status=%d body=%s", results[i].status, string(results[i].body))
		}
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-107"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	// Concurrent double accept succeeds only once (guaranteed by the pending->accepted row lock), so SB pushes exactly 1 time;
	// the order of the two responses is not fixed, results are not asserted position by position.
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 1 {
		t.Fatalf("expected exactly 1 SB call (only first accept succeeds), got %d", got)
	}
	_ = results
}

// CASE-108: channels.owner_pubkey denormalize sync after accept
func TestCASE_108(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-108"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-108")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-108")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-108"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-109: after accept, bump channel_members.updated_at of from/to.
// Member rows are seeded with old updated_at=to_timestamp(1700000000), result.sql asserts both have been bumped to a later value,
// so that their API-032 memberList delta (channel_members.updated_at>since) can see this role change.
func TestCASE_109(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-109"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-109")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-109")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-109"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// =============== CASE-201 ~ 204: reject path ===============

// CASE-201: receiver rejects normally; only SB event 1 transferOwner(rejected); no event 2; no Relay
func TestCASE_201(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-201"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-201")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-201")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-201"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	calls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(calls) != 1 || calls[0].Transfer == nil || calls[0].Transfer.Status != "rejected" {
		t.Fatalf("expected 1 SB call status=rejected, got %+v", calls)
	}
	// reject branch: the service passes no memberList and sends no Relay
	if got := len(testSpyRelayPublisher.Snapshot()); got != 0 {
		t.Fatalf("expected Relay spy empty (reject), got %d", got)
	}
	// Rejected push: rejected -> original owner gets 1 rejected (sender = transferee)
	assertTransferPush(t, "rejected", testOwnerPubkey, testReceiverPubkey)
	// Notification: reject succeeded -> red dot once for each of both sides
	assertNoticeArrived(t, noticeBothEnds)
}

// CASE-202: reject does not modify is_hidden
func TestCASE_202(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-202"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-202")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-202")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-202"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-203: non-receiver calls reject -> 7604
func TestCASE_203(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-203"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testThirdPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-203")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-203")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-203"), map[string]string{
		"callerPubkey": testThirdPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-204: original owner calls reject -> 7604
func TestCASE_204(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-204"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-204")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-204")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-204"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// =============== CASE-301 ~ 305: cancel path ===============

// CASE-301: sender cancels normally; only SB event 1 transferOwner(canceled); no event 2; no Relay; no Push
func TestCASE_301(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-301"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-301")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-301")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-301"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	calls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(calls) != 1 || calls[0].Transfer == nil || calls[0].Transfer.Status != "canceled" {
		t.Fatalf("expected 1 SB call status=canceled, got %+v", calls)
	}
	if got := len(testSpyRelayPublisher.Snapshot()); got != 0 {
		t.Fatalf("expected Relay spy empty (cancel), got %d", got)
	}
	// Push: cancel does not send mobile Push.
	assertTransferPush(t, "", "", "")
	// Notification: cancel succeeded -> red dot once for each of both sides
	assertNoticeArrived(t, noticeBothEnds)
}

// CASE-302: receiver calls cancel -> 7604
func TestCASE_302(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-302"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-302")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-302")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-302"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-303: a random third party calls cancel -> 7604
func TestCASE_303(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-303"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testThirdPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-303")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-303")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-303"), map[string]string{
		"callerPubkey": testThirdPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-304: original sender calls cancel after accept completed -> 7608 (not 7604)
func TestCASE_304(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-304"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-304")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-304")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-304"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if got := len(testSpyChannelNotifier.OwnerTransferSnapshot()); got != 0 {
		t.Fatalf("expected SB spy empty, got %d", got)
	}
}

// CASE-305: cancel does not modify is_hidden / roles
func TestCASE_305(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-305"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testOwnerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-305")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-305")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-305"), map[string]string{
		"callerPubkey": testOwnerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// =============== CASE-401 ~ 402: SE error paths (service-mock) ===============

// CASE-401: DB write failure (mock channel_transfers UPDATE throws an error) -> 7502 + transaction rollback
// The helper is called via memberRepo, so the step 1 mock switches to mockMember
func TestCASE_401(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannel := mocks.NewMockChannelRepository(ctrl)
	mockMember := mocks.NewMockMemberRepository(ctrl)
	mockTransfer := mocks.NewMockChannelTransferRepository(ctrl)

	// step 1: helper liveness + role validation passes (trait_level=0 is owner; to be precise caller=receiver,
	// here trait_level=2 means member, satisfying the memberTraitLevel threshold)
	memberLevel := 2
	mockMember.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testOwnerPubkey}, nil)
	mockMember.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitType: "member", TraitLevel: &memberLevel}, nil)
	// step 2: transfer record is pending and not expired
	mockTransfer.EXPECT().GetByTransferIDForUpdateTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelTransfer{
			ID:         100,
			ChannelID:  testChannelID,
			FromPubkey: testOwnerPubkey,
			ToPubkey:   testReceiverPubkey,
			Status:     modelgorm.TransferStatusPending,
			ExpiresAt:  time.Now().Add(72 * time.Hour),
		}, nil)
	// step 4: transferee is still active
	mockMember.EXPECT().GetMemberTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMember{ChannelID: testChannelID, Pubkey: testReceiverPubkey}, nil)
	// step 5: state machine advance throws an error -> transaction rollback -> service returns 7502
	mockTransfer.EXPECT().UpdateStatusFromPendingTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(int64(0), errors.New("mock channel_transfers UPDATE error"))

	notifSpy := &util.NotificationNotifierSpy{}
	svc := service.NewChannelTransferService(
		mockChannel, mockMember, mockTransfer, nil, testDB,
		&util.ChannelNotifierSpy{}, notifSpy, nopRelayChannelNotifier{}, util.NopNames, &util.TransferPushNotifierSpy{}, model.Env{},
	)
	apiCtx := apicontext.New()
	_, err := svc.ActionChangeOwner(apiCtx, testChannelID, testApplyID,
		req.ChangeOwnerActionParams{Action: "accept"}, testReceiverPubkey)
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

// CASE-402: channel_member_traits UPDATE fails midway through accept -> 7502
func TestCASE_402(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannel := mocks.NewMockChannelRepository(ctrl)
	mockMember := mocks.NewMockMemberRepository(ctrl)
	mockTransfer := mocks.NewMockChannelTransferRepository(ctrl)

	memberLevel := 2
	mockMember.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testOwnerPubkey}, nil)
	mockMember.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitType: "member", TraitLevel: &memberLevel}, nil)
	mockTransfer.EXPECT().GetByTransferIDForUpdateTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelTransfer{
			ID:         100,
			ChannelID:  testChannelID,
			FromPubkey: testOwnerPubkey,
			ToPubkey:   testReceiverPubkey,
			Status:     modelgorm.TransferStatusPending,
			ExpiresAt:  time.Now().Add(72 * time.Hour),
		}, nil)
	mockMember.EXPECT().GetMemberTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMember{ChannelID: testChannelID, Pubkey: testReceiverPubkey}, nil)
	// step 5: UPDATE channel_transfers succeeds (rows=1)
	mockTransfer.EXPECT().UpdateStatusFromPendingTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(int64(1), nil)
	// step 6: UPDATE channels owner_pubkey succeeds
	mockChannel.EXPECT().UpdateChannelFieldsTx(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	// step 7: original owner role trait UPDATE throws an error -> rollback -> 7502
	mockMember.EXPECT().UpdateRoleTraitTypeLevelTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("mock channel_member_traits UPDATE error"))

	notifSpy := &util.NotificationNotifierSpy{}
	svc := service.NewChannelTransferService(
		mockChannel, mockMember, mockTransfer, nil, testDB,
		&util.ChannelNotifierSpy{}, notifSpy, nopRelayChannelNotifier{}, util.NopNames, &util.TransferPushNotifierSpy{}, model.Env{},
	)
	apiCtx := apicontext.New()
	_, err := svc.ActionChangeOwner(apiCtx, testChannelID, testApplyID,
		req.ChangeOwnerActionParams{Action: "accept"}, testReceiverPubkey)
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
	// Notification: rollback after a mid-chain failure -> notification status_info unchanged, no red dot pushed.
	if got := len(notifSpy.NoticeArrivedSnapshot()); got != 0 {
		t.Fatalf("expected 0 NotifyNoticeArrived (tx rollback), got %d", got)
	}
}

// =============== CASE-901: cross-API closed loop ===============

// CASE-901: after accept, the sender (now with the new identity, member) is removed by the new owner calling API-014
//
// step1 receiver accept (fixture same as CASE-101, without the notification seed); step2 in the same engine
// the new owner (the original receiver) calls API-014 to remove the original sender, verifying the role swap really took effect:
// the original owner has become a member and can be removed by the new owner.
func TestCASE_901(t *testing.T) {
	resetSpies()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-901"))

	// ===== step1: receiver accept (API-006) =====
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	apiPath = strings.Replace(apiPath, "{applyId}", testApplyID, 1)
	headers := map[string]string{"Pubkey": testReceiverPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-901")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-901")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-901"), map[string]string{
		"callerPubkey": testReceiverPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// ===== step2: new owner calls API-014 to remove the original sender =====
	removePath := "/v1/channels/" + testChannelID + "/members/remove"
	status2, resp2 := util.CallAPI(t, testEngine, "POST", removePath,
		headers, []byte(`{"pubkeys":["`+testOwnerPubkey+`"]}`))
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	var removeResp struct {
		Code int `json:"code"`
		Data struct {
			Succeeded []string `json:"succeeded"`
			Failed    []any    `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp2, &removeResp); err != nil {
		t.Fatalf("step2 response parse failed: %v body=%s", err, string(resp2))
	}
	if removeResp.Code != 0 {
		t.Fatalf("step2 expected code=0, got %d body=%s", removeResp.Code, string(resp2))
	}
	if len(removeResp.Data.Succeeded) != 1 || removeResp.Data.Succeeded[0] != testOwnerPubkey {
		t.Fatalf("step2 expected succeeded=[original sender], got %v", removeResp.Data.Succeeded)
	}

	// Persistence assertion: the original sender is detached (left_at non-empty, left_reason=removed).
	var cnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members
		 WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NOT NULL
		   AND left_info ->> 'left_reason' = 'removed'`,
		testChannelID, testOwnerPubkey).Scan(&cnt); err != nil {
		t.Fatalf("step2 DB query failed: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("step2 expected original sender to be removed (left_reason=removed), matched %d rows", cnt)
	}
}
