package api005applychangeowner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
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

// Business constants (API-005 endpoint: POST /v1/channels/{channelId}/owner/change).
const (
	apiMethod        = "POST"
	apiPathTemplate  = "/v1/channels/{channelId}/owner/change"
	testChannelID    = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	testChannelName  = "Photography Lovers"                                               // channels.name in seed data.sql (channel owner transfer push channelName + Push title)
	testCallerPubkey = "a0000000000000000000000000000000000000000000000000000000000000ff" // owner (initiator)
	testTargetM1     = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983" // m1 (example targetPubkey)
	testTargetA1     = "b1111111111111111111111111111111111111111111111111111111111111b1" // a1 (admin transferee)
	testTargetH1     = "c2222222222222222222222222222222222222222222222222222222222222c2" // h1 (stealth member transferee)
	testTargetMx     = "d3333333333333333333333333333333333333333333333333333333333333d3" // mx (detached member / CASE-009 old pending transferee)
	testOutsider     = "e4444444444444444444444444444444444444444444444444444444444444e4" // outsider (not joined)
	testMemberCaller = "f5555555555555555555555555555555555555555555555555555555555555f5" // CASE-010 regular member caller
	testAdminCaller  = "a6666666666666666666666666666666666666666666666666666666666666a6" // CASE-011 admin caller
	testTargetM2     = "b7777777777777777777777777777777777777777777777777777777777777b7" // m2 (another regular member)
)

// Table cleanup list (tables written by any step, in reverse foreign key dependency order: child tables first / channels last).
var truncateTables = []string{
	"channel_notifications",
	"channel_audit_logs",
	"channel_transfers",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// Weak assertion rules (weak-assertion fields in the DSL; ordered by JSON path in dictionary order).
var weakRules = util.WeakRules{
	"data.applyId":   "length-ge:1",
	"data.expiredAt": "nonzero",
}

// Package-level shared - injected after fx assembly.
var (
	testEngine    *gin.Engine
	testDB        *infra.ChannelClient
	testSpyNotify *util.ChannelNotifierSpy
	testSpyNotif  *util.NotificationNotifierSpy // notification red dot snapshot interception point
	testSpyPush   *util.PushSenderSpy
	t0            time.Time
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyNotify = &util.ChannelNotifierSpy{}
	testSpyNotif = &util.NotificationNotifierSpy{}
	testSpyPush = &util.PushSenderSpy{}

	app := fxapp.NewServer(
		fx.Decorate(func(_ sbnotifier.ChannelNotifier) sbnotifier.ChannelNotifier { return testSpyNotify }),
		// N domain red dot snapshot NotificationNotifier interception point (NotifyNoticeArrived).
		fx.Decorate(func(_ sbnotifier.NotificationNotifier) sbnotifier.NotificationNotifier { return testSpyNotif }),
		fx.Decorate(func(_ pushnotifier.PushSender) pushnotifier.PushSender { return testSpyPush }),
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

// nopRelayChannelNotifier satisfies the five-method relaynotifier.ChannelNotifier interface, used as a
// placeholder when service-mock CASEs construct the service (the relay channel does not take part in assertions).
// util.RelayChannelNotifierSpy cannot be used - the latter lacks NotifyChannelDisbanded and does not implement the interface.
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

// runIntegrationSuccess is not extracted into a common helper - each CASE function calls util.* inline (see below).
// Note: this comment only states the intent, there is no function body.

// CASE-001: owner normally initiates a transfer to a member in the channel
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertTransferPushSuccess(t, testChannelID, testChannelName, testTargetM1, testCallerPubkey)
	assertNoticeArrived(t, []string{testTargetM1, testCallerPubkey})
}

// CASE-002: owner initiates a transfer to an admin in the channel
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertTransferPushSuccess(t, testChannelID, testChannelName, testTargetA1, testCallerPubkey)
	assertNoticeArrived(t, []string{testTargetA1, testCallerPubkey})
}

// CASE-003: the transferee is a stealth member
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertTransferPushSuccess(t, testChannelID, testChannelName, testTargetH1, testCallerPubkey)
	assertNoticeArrived(t, []string{testTargetH1, testCallerPubkey})
}

// CASE-004: targetPubkey is empty / not 64-digit HEX
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-005: the transferee is the caller themself
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-006: the transferee is not in the channel (never joined)
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-007: the transferee is detached (left_at non-empty)
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-009: an active pending transfer already exists (concurrency)
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-010: regular member call (insufficient permission)
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testMemberCaller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testMemberCaller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-011: admin call (insufficient permission)
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testAdminCaller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": testAdminCaller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-012: call by a non-channel-member
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testOutsider}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testOutsider,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-013: missing Pubkey header
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-015: channelId is not 64-digit HEX
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))

	path := strings.Replace(apiPathTemplate, "{channelId}", "xyz", 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-015")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-015")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-015"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertNoTransferPush(t)
	assertNoticeArrived(t, nil)
}

// CASE-016: a historically resolved transfer does not block
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-016")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-016")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-016"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertTransferPushSuccess(t, testChannelID, testChannelName, testTargetM1, testCallerPubkey)
	assertNoticeArrived(t, []string{testTargetM1, testCallerPubkey})
}

// CASE-017: expired pending does not block (past 72h but cron has not run)
func TestCASE_017(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-017")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	assertTransferPushSuccess(t, testChannelID, testChannelName, testTargetM1, testCallerPubkey)
	assertNoticeArrived(t, []string{testTargetM1, testCallerPubkey})
}

// assertTransferPushSuccess success path push assertion (transferOwner + transfer-invitation push spy assertions):
//   - Switchboard transferOwner 1 entry: Status=pending / Target=transferee / ChannelId=channelId /
//     From=caller; MemberList and ActiveMemberPubkeys are both empty (pending does not send event 2)
//   - transfer-invitation push 1 entry: Kind=pending / Recipient=transferee / Sender=caller / ChannelID=channelId /
//     ChannelName=channel name (channel owner transfer push)
func assertTransferPushSuccess(t *testing.T, channelID, channelName, target, caller string) {
	t.Helper()
	sb := testSpyNotify.OwnerTransferSnapshot()
	if len(sb) != 1 {
		t.Fatalf("transferOwner push count should be 1, got %d", len(sb))
	}
	call := sb[0]
	if call.Transfer == nil {
		t.Fatalf("transferOwner Transfer payload is nil")
	}
	if call.Transfer.Status != "pending" {
		t.Fatalf("transferOwner Status got=%q want=pending", call.Transfer.Status)
	}
	if call.Transfer.TargetPubkey != target {
		t.Fatalf("transferOwner TargetPubkey got=%q want=%q", call.Transfer.TargetPubkey, target)
	}
	if call.Transfer.ChannelId != channelID {
		t.Fatalf("transferOwner ChannelId got=%q want=%q", call.Transfer.ChannelId, channelID)
	}
	if call.FromPubkey != caller {
		t.Fatalf("transferOwner FromPubkey got=%q want=%q", call.FromPubkey, caller)
	}
	if len(call.MemberList) != 0 {
		t.Fatalf("transferOwner MemberList should be empty, got %d", len(call.MemberList))
	}
	if len(call.ActiveMemberPubkeys) != 0 {
		t.Fatalf("transferOwner ActiveMemberPubkeys should be empty, got %d", len(call.ActiveMemberPubkeys))
	}

	// Transfer-invitation push transport-level assertion: the real transferPushNotifier produces the real MessageBody (transfer push template).
	if !testSpyPush.WaitForPushes(1, 2*time.Second) {
		t.Fatal("transfer-invitation push async delivery timed out")
	}
	push := testSpyPush.PushSenderSnapshot()
	if len(push) != 1 {
		t.Fatalf("transfer-invitation push count should be 1, got %d", len(push))
	}
	c := push[0]
	if c.Body.MsgType != 0 {
		t.Fatalf("transfer-invitation push MsgType got=%d want=0", c.Body.MsgType)
	}
	if c.Body.ChatType != 13 {
		t.Fatalf("transfer-invitation push ChatType got=%d want=13", c.Body.ChatType)
	}
	if c.Body.ChatID != channelID {
		t.Fatalf("transfer-invitation push ChatID got=%q want=%q", c.Body.ChatID, channelID)
	}
	if c.Body.ChannelName != channelName {
		t.Fatalf("transfer-invitation push ChannelName got=%q want=%q", c.Body.ChannelName, channelName)
	}
	if c.Body.Content != "channel_transfer_ownership_pending_push_content" {
		t.Fatalf("transfer-invitation push Content got=%q want=channel_transfer_ownership_pending_push_content", c.Body.Content)
	}
	if c.Body.EventID != "" {
		t.Fatalf("transfer-invitation push EventID got=%q want=empty", c.Body.EventID)
	}
	if c.Body.Username != "" {
		t.Fatalf("transfer-invitation push Username got=%q want=empty", c.Body.Username)
	}
	if c.SenderPubkey != caller {
		t.Fatalf("transfer-invitation push SenderPubkey got=%q want=%q", c.SenderPubkey, caller)
	}
	var extra struct {
		Pubkey string `json:"pubkey"`
	}
	if err := json.Unmarshal([]byte(c.Body.Extra), &extra); err != nil {
		t.Fatalf("transfer-invitation push Extra parse failed: %v (extra=%q)", err, c.Body.Extra)
	}
	if extra.Pubkey != target {
		t.Fatalf("transfer-invitation push Extra.pubkey (recipient) got=%q want=%q", extra.Pubkey, target)
	}
}

// assertNoTransferPush push assertion for error / rollback / validation-rejected paths: transferOwner 0 entries + transfer-invitation push 0 entries.
func assertNoTransferPush(t *testing.T) {
	t.Helper()
	if n := len(testSpyNotify.OwnerTransferSnapshot()); n != 0 {
		t.Fatalf("transferOwner push count should be 0, got %d", n)
	}
	// Wait with a short timeout, expect false (no delivery).
	if testSpyPush.WaitForPushes(1, 300*time.Millisecond) {
		t.Fatalf("transfer-invitation push count should be 0")
	}
}

// assertNoticeArrived notification red dot snapshot assertion: NotifyNoticeArrived is called once for each of
// expectPubkeys (order irrelevant, unreadCount>=1, syncAt≈now); empty expectPubkeys means zero calls
// (error / rollback / validation-rejected paths do not write notifications or push red dots).
func assertNoticeArrived(t *testing.T, expectPubkeys []string) {
	t.Helper()
	calls := testSpyNotif.NoticeArrivedSnapshot()
	if len(calls) != len(expectPubkeys) {
		t.Fatalf("expected %d NotifyNoticeArrived call(s), got %d (%+v)", len(expectPubkeys), len(calls), calls)
	}
	seen := map[string]bool{}
	for _, c := range calls {
		seen[c.Pubkey] = true
		if c.UnreadCount < 1 {
			t.Fatalf("expected unreadCount>=1 for pubkey=%s, got %d", c.Pubkey, c.UnreadCount)
		}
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

// CASE-008: channel does not exist / disbanded (service layer + mock injection; the locked channels liveness query returns empty -> 7603)
func TestCASE_008(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannelRepo := mocks.NewMockChannelRepository(ctrl)
	mockMemberRepo := mocks.NewMockMemberRepository(ctrl)
	mockTransferRepo := mocks.NewMockChannelTransferRepository(ctrl)
	mockNotifRepo := mocks.NewMockNotificationRepository(ctrl)

	// Step 1 (locked liveness / role check): the locked liveness query returns empty (channel does not exist / disbanded) -> LoadActiveChannelAndRequireRole returns ChannelNotFound.
	// LoadActiveChannelAndRequireRole calls GetActiveChannelByIDWithLockTx via s.memberRepo (not channelRepo).
	mockMemberRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).Return(nil, nil)

	notifSpy := &util.NotificationNotifierSpy{}
	svc := service.NewChannelTransferService(
		mockChannelRepo, mockMemberRepo, mockTransferRepo, mockNotifRepo,
		testDB,
		&util.ChannelNotifierSpy{},
		notifSpy,
		nopRelayChannelNotifier{},
		util.NopNames,
		&util.TransferPushNotifierSpy{},
		model.Env{},
	)

	_, err := svc.ApplyChangeOwner(apicontext.New(), testChannelID, req.ApplyChangeOwnerParams{TargetPubkey: testTargetM1}, testCallerPubkey)
	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != 7603 {
		t.Fatalf("code got=%d want=7603", xerr.Code)
	}
	// Notification: returns as soon as the liveness check fails, no notification written, no red dot pushed.
	if got := len(notifSpy.NoticeArrivedSnapshot()); got != 0 {
		t.Fatalf("expected 0 NotifyNoticeArrived (channel not found), got %d", got)
	}
}

// CASE-014: DB write failure (transaction rollback; mock channel_transfers INSERT throws an error -> 7502)
func TestCASE_014(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockChannelRepo := mocks.NewMockChannelRepository(ctrl)
	mockMemberRepo := mocks.NewMockMemberRepository(ctrl)
	mockTransferRepo := mocks.NewMockChannelTransferRepository(ctrl)
	mockNotifRepo := mocks.NewMockNotificationRepository(ctrl)

	traitLevel := 0 // owner
	// Step 1 (locked liveness / role check): liveness hit + owner role trait hit (both called via s.memberRepo).
	mockMemberRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testCallerPubkey}, nil)
	mockMemberRepo.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{ChannelID: testChannelID, Pubkey: testCallerPubkey, TraitCategory: "role", TraitType: "owner", TraitLevel: &traitLevel}, nil)
	// Step 2 transferee validation: active member hit.
	mockMemberRepo.EXPECT().GetMemberTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMember{ChannelID: testChannelID, Pubkey: testTargetM1}, nil)
	// Step 3 concurrency validation: no pending.
	mockTransferRepo.EXPECT().ListPendingByChannelForUpdateTx(gomock.Any(), gomock.Any()).
		Return(nil, nil)
	// Step 4 validity period read from system_config: returns the baseline of 4320 minutes.
	mockMemberRepo.EXPECT().GetSystemConfigTx(gomock.Any()).
		Return(&modelgorm.SystemConfig{TransferExpireMinutes: 4320}, nil)
	// Step 4 INSERT channel_transfers throws an error -> rollback -> classifyDBError -> 7502.
	mockTransferRepo.EXPECT().CreateTx(gomock.Any(), gomock.Any()).
		Return(errors.New("mock channel_transfers INSERT error"))

	notifSpy := &util.NotificationNotifierSpy{}
	svc := service.NewChannelTransferService(
		mockChannelRepo, mockMemberRepo, mockTransferRepo, mockNotifRepo,
		testDB,
		&util.ChannelNotifierSpy{},
		notifSpy,
		nopRelayChannelNotifier{},
		util.NopNames,
		&util.TransferPushNotifierSpy{},
		model.Env{},
	)

	_, err := svc.ApplyChangeOwner(apicontext.New(), testChannelID, req.ApplyChangeOwnerParams{TargetPubkey: testTargetM1}, testCallerPubkey)
	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != 7502 {
		t.Fatalf("code got=%d want=7502", xerr.Code)
	}
	// Notification: transaction rolled back (INSERT threw an error), the notification write comes after the INSERT and was not reached; the post-transaction red dot push is not executed either.
	if got := len(notifSpy.NoticeArrivedSnapshot()); got != 0 {
		t.Fatalf("expected 0 NotifyNoticeArrived (tx rollback), got %d", got)
	}
}

// CASE-018: the transfer validity period is read from system_config.transfer_expire_minutes (removes hardcoding).
// Reuse the CASE-001 happy path seed, change transfer_expire_minutes to 10 minutes, assert the response
// data.expiredAt ≈ now + 10min (within the window [now+9min, now+11min]), proving the config drives the validity period
// and the hardcoded 72h is no longer used.
func TestCASE_018_TransferExpireFromConfig(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables) // reset the system_config baseline (4320)
	testSpyNotify.Reset()
	testSpyNotif.Reset()
	testSpyPush.Reset()
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	// Override the validity period to 10 minutes (truncate has reset the baseline to 4320, explicitly lowered here).
	if _, err := testDB.Db.Exec("UPDATE system_config SET transfer_expire_minutes = 10 WHERE id = 1"); err != nil {
		t.Fatalf("failed to change transfer_expire_minutes: %v", err)
	}
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) }) // prevent leaking into other test cases

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	callAt := time.Now()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	expiredAtMs, ok := util.LookupJSONValue(t, resp, "data.expiredAt").(float64)
	if !ok {
		t.Fatalf("data.expiredAt is not a number body=%s", string(resp))
	}
	lo := callAt.Add(9 * time.Minute).UnixMilli()
	hi := callAt.Add(11 * time.Minute).UnixMilli()
	if int64(expiredAtMs) < lo || int64(expiredAtMs) > hi {
		t.Fatalf("expiredAt=%d is not within [now+9min, now+11min]=[%d,%d], config not in effect", int64(expiredAtMs), lo, hi)
	}
}
