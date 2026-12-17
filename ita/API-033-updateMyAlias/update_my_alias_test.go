package api033updatemyalias

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-033 endpoint)
const (
	apiMethod        = "PUT"
	apiPathTemplate  = "/v1/channels/{channelId}/member/alias"
	testCallerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
	testChannelID    = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
)

// Table cleanup list (in reverse dependency order: child tables first / parent tables last)
var truncateTables = []string{
	"channel_audit_logs",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// Weak assertion rules (the response data is an empty object, so there are no matching field paths)
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

// switchboardDataRules alias-update updateMember event weak assertion rules.
// Compares against fixture CASE-NNN/output/switchboard-data.json ({memberList} root structure corresponds to
// the alias-update updateMember inner data; this scenario carries no metadata, only memberList,
// memberList always has length 1 (the caller's latest entry)).
//
// After the service transaction, the full MemberListRow fields are read back to build res.ChannelMember; joinedAt /
// updatedAt are runtime DB timestamps, compared with timestamp:near; channelId uses a 64 HEX
// regex (fixture placeholder); role / isHidden / alias / pubkey are compared for equality;
// name / avatar keep the stub empty string.
var switchboardDataRules = util.WeakRules{
	"memberList.0.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.0.joinedAt":  "timestamp:near",
	"memberList.0.updatedAt": "timestamp:near",
}

// Package-level shared - injected after fx assembly
var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
	t0         time.Time
	// testSpyMemberQueryNotifier test-time Switchboard channel
	// MemberQueryNotifier spy instance. fx.Decorate replaces sbnotifier.MemberQueryNotifier
	// the injected object is this spy, which intercepts the call to service.MemberQuery.UpdateMyAlias
	// sbNotifier.NotifyAliasUpdated (arguments: callerPubkey + member).
	testSpyMemberQueryNotifier *util.MemberQueryNotifierSpy
	// testSpyRelayPublisher test-time Relay channel RelayPublisher spy.
	// The alias update does not send Relay gray text (silent by design); this spy is used for the reverse assertion
	// Snapshot()==[], verifying that the service did not call the Relay channel by mistake.
	testSpyRelayPublisher *util.RelayPublisherSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberQueryNotifier = &util.MemberQueryNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	app := fxapp.NewServer(
		// replace the Switchboard channel MemberQueryNotifier injected object with the spy
		// (business-object-layer cut point, obtains callerPubkey + *res.ChannelMember).
		fx.Decorate(func(_ sbnotifier.MemberQueryNotifier) sbnotifier.MemberQueryNotifier {
			return testSpyMemberQueryNotifier
		}),
		// replace the Relay channel RelayPublisher transport injected object with the spy.
		// The alias update does not send Relay; this decorate is used for the reverse assertion Snapshot()==[].
		fx.Decorate(func(_ relaynotifier.RelayPublisher) relaynotifier.RelayPublisher {
			return testSpyRelayPublisher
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

// CASE-001: set alias (normal)
//
// A7 asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyAliasUpdated -> testSpyMemberQueryNotifier
//     intercepts, asserts callerPubkey + member (compared with the switchboard-data.json fixture,
//     corresponding to the inner data={memberList} of the updateMember event, memberList has 1 entry, the caller's latest).
//   - Relay channel: the alias update does not send Relay (silent by design); reverse assertion
//     testSpyRelayPublisher.Snapshot()==[].
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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

	// Verify the Switchboard channel data: business-object-layer cut point, the spy receives callerPubkey + member,
	// compared with the switchboard-data.json fixture ({memberList:[caller's latest entry]}).
	aliasCalls := testSpyMemberQueryNotifier.AliasUpdatedSnapshot()
	if len(aliasCalls) != 1 {
		t.Fatalf("expected 1 NotifyAliasUpdated call, got %d", len(aliasCalls))
	}
	call := aliasCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.Member == nil {
		t.Fatalf("expected non-nil Member in NotifyAliasUpdated call")
	}
	// Compare the inner structure of the switchboard wire data ({memberList:[*member]}), same convention as the
	// alias-update updateMember event data.
	sbWire := struct {
		MemberList any `json:"memberList"`
	}{
		MemberList: []any{call.Member},
	}
	gotJSON, err := json.Marshal(sbWire)
	if err != nil {
		t.Fatalf("marshal sbWire: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-001"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)

	// Verify the Relay channel: the alias update does not send gray text, reverse assertion that the spy received no event.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 0 {
		t.Fatalf("expected 0 Relay PublishAsync calls (updateMyAlias sends no Relay event), got %d", len(relayCalls))
	}
}

// CASE-002: modify an existing alias
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-003: clear the alias (pass an empty string)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-004: alias too long
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-005: alias field missing (not passed)
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-006: missing Pubkey header
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{}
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
}

// CASE-007: not an active channel member
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-008: DB write failure (transaction rollback) -- service-layer mock injection
func TestCASE_008(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberQueryRepository(ctrl)
	// Locked membership check: first step inside DoTx IsActiveMemberWithLockTx -> UPDATE channel_members alias (throws error and rolls back).
	mockRepo.EXPECT().IsActiveMemberWithLockTx(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil)
	mockRepo.EXPECT().UpdateMemberAliasTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(int64(0), errors.New("mock channel_members UPDATE error"))

	// After the transaction rolls back, the push path is not taken (push is called only after the transaction commits successfully), so
	// the memberQueryRepo parameter of NewMemberQueryNotifier is not called by ListActiveMemberPubkeys
	// in this CASE; using the same mockRepo as a placeholder is enough, no extra EXPECT needed.
	svc := service.NewMemberQueryService(mockRepo, testDB, sbnotifier.NewMemberQueryNotifier(util.NopSb, mockRepo), util.NopProfile, model.Env{})
	apiCtx := apicontext.New()
	alias := "x"
	_, err := svc.UpdateMyAlias(apiCtx, testChannelID, req.UpdateMyAliasParams{Alias: &alias}, testCallerPubkey)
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
}

// CASE-009: alias contains a control character (C0)
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-010: alias contains the DEL character
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-011: alias contains a C1 control character
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-012: alias contains emoji (allowed)
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-013: encrypted channel round trip (NIP-44) - same data as CASE-001, verify request decryption + response encryption are transparent.
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": util.TestClientPubkey}
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-013")), util.TestClientPubkey)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": util.TestClientPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}
