package api035disablemyhiddeninchannel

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
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-035 endpoint)
const (
	apiMethod        = "PUT"
	apiPathTemplate  = "/v1/channels/{channelId}/member/hidden"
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

// Weak assertion rules (the response data is an empty object, so there are no matching field paths;
// msg uses strip-bracket-eq to tolerate the server-side [XX] short code prefix).
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

// switchboardDataRules disable-hidden updateMember event weak assertion rules (audience = the caller's own devices).
// Compares against fixture CASE-NNN/output/switchboard-data.json ({memberList} root structure corresponds to
// the disable-hidden updateMember inner data; this scenario carries no metadata, only memberList,
// memberList always has length 1 (the caller's latest entry)).
// joinedAt / updatedAt are runtime DB timestamps, compared with timestamp:near; channelId uses a 64 HEX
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
	// testSpyMemberQueryNotifier test-time Switchboard channel MemberQueryNotifier spy.
	// fx.Decorate replaces the sbnotifier.MemberQueryNotifier injected object with this spy, intercepting
	// the call of service.MemberQuery.DisableMyHiddenInChannel to sbNotifier.NotifyHiddenDisabled
	// (arguments: callerPubkey + member), asserting audience=[caller].
	testSpyMemberQueryNotifier *util.MemberQueryNotifierSpy
	// testSpyRelayPublisher: disabling hidden mode does not send Relay gray text (by design); this spy is used for
	// the reverse assertion Snapshot()==[], verifying that the service did not call the Relay channel by mistake.
	testSpyRelayPublisher *util.RelayPublisherSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberQueryNotifier = &util.MemberQueryNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	app := fxapp.NewServer(
		// Replace the Switchboard channel MemberQueryNotifier injected object with the spy (business-object-layer cut point).
		fx.Decorate(func(_ sbnotifier.MemberQueryNotifier) sbnotifier.MemberQueryNotifier {
			return testSpyMemberQueryNotifier
		}),
		// Replace the Relay channel RelayPublisher transport injected object with the spy (reverse assertion that Relay is not sent).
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

// CASE-001: lift stealth (normal)
//
// Assert both channels together:
//   - Switchboard channel: sbNotifier.NotifyHiddenDisabled -> testSpyMemberQueryNotifier
//     intercepts, asserts callerPubkey (audience=[caller]) + member (compared with switchboard-data.json,
//     corresponding to the inner data={memberList} of the updateMember event, memberList has 1 entry, the caller's latest).
//   - Relay channel: disabling hidden mode does not send Relay gray text; reverse assertion testSpyRelayPublisher.Snapshot()==[].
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

	// Verify the Switchboard channel data: the spy receives callerPubkey + member, audience=[caller].
	hiddenCalls := testSpyMemberQueryNotifier.HiddenDisabledSnapshot()
	if len(hiddenCalls) != 1 {
		t.Fatalf("expected 1 NotifyHiddenDisabled call, got %d", len(hiddenCalls))
	}
	call := hiddenCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.Member == nil {
		t.Fatalf("expected non-nil Member in NotifyHiddenDisabled call")
	}
	if call.Member.IsHidden {
		t.Fatalf("expected member.IsHidden=false after disable, got true")
	}
	// Compare the inner structure of the switchboard wire data ({memberList:[*member]}).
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

	// Verify the Relay channel: disabling hidden mode does not send gray text, reverse assertion that the spy received no event.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 0 {
		t.Fatalf("expected 0 Relay PublishAsync calls (disableMyHiddenInChannel sends no Relay event), got %d", len(relayCalls))
	}
}

// CASE-002: idempotent: originally already non-stealth (is_hidden=false; UPDATE is still executed to refresh updated_at, audit is still written, push is still sent)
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

	// Push is also sent when idempotent, audience=[caller].
	hiddenCalls := testSpyMemberQueryNotifier.HiddenDisabledSnapshot()
	if len(hiddenCalls) != 1 {
		t.Fatalf("expected 1 NotifyHiddenDisabled call, got %d", len(hiddenCalls))
	}
	call := hiddenCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.Member == nil {
		t.Fatalf("expected non-nil Member in NotifyHiddenDisabled call")
	}
	if call.Member.IsHidden {
		t.Fatalf("expected member.IsHidden=false, got true")
	}
	sbWire := struct {
		MemberList any `json:"memberList"`
	}{
		MemberList: []any{call.Member},
	}
	gotJSON, err := json.Marshal(sbWire)
	if err != nil {
		t.Fatalf("marshal sbWire: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-002"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)

	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 0 {
		t.Fatalf("expected 0 Relay PublishAsync calls (disableMyHiddenInChannel sends no Relay event), got %d", len(relayCalls))
	}
}

// CASE-003: isHidden field missing (not passed) -> 7400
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

// CASE-004: isHidden passed as true -> 7400 (enum only allows false)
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

// CASE-005: missing Pubkey header -> 7404
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{}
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

// CASE-006: not an active channel member (left_at non-null) -> 7640
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-007: caller is the owner -> 7604 (role gate)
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

// CASE-008: caller is an admin -> 7604 (role gate)
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-009: DB write failure (transaction rollback) -> 7502 -- service-layer mock injection.
//
// Call order inside DoTx (service.member_query.go DisableMyHiddenInChannel):
//
//	① IsActiveMemberWithLockTx -> true (member liveness check passes)
//	② RequireRoleEq (via channelRepo / ChannelRoleResolver):
//	     GetActiveChannelByIDWithLockTx -> non-nil Channel (channel liveness check passes)
//	     GetRoleTraitTx -> member role (trait_level=2, role gate passes)
//	③ UpdateMemberHiddenTx -> throws error (verifies transaction rollback + no push sent)
//
// DoTx seam: inject a real testDB as *infra.ChannelClient (assembled by fx.Populate), the mock only hits the repo interface layer.
func TestCASE_009(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberQueryRepository(ctrl)

	// ① member liveness check passes.
	mockRepo.EXPECT().IsActiveMemberWithLockTx(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil)
	// ② RequireRoleEq channel liveness check: returns an active channel (DeletedAt=nil). Literals are test constants / the minimal valid business values of the DDL.
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testCallerPubkey}, nil)
	// ② RequireRoleEq role equality: caller is a member (trait_level=2), role gate passes.
	memberLevel := 2
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{
			ChannelID:     testChannelID,
			Pubkey:        testCallerPubkey,
			TraitCategory: "role",
			TraitType:     "member",
			TraitLevel:    &memberLevel,
		}, nil)
	// ③ UPDATE channel_members throws error -> transaction rollback -> 7502.
	mockRepo.EXPECT().UpdateMemberHiddenTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(int64(0), errors.New("mock channel_members UPDATE error"))

	// After the transaction rolls back the push path is not taken; the memberQueryRepo parameter of NotifyHiddenDisabled is not called in this CASE,
	// using the same mockRepo as a placeholder is enough, no extra EXPECT needed.
	svc := service.NewMemberQueryService(
		mockRepo,
		testDB,
		sbnotifier.NewMemberQueryNotifier(util.NopSb, mockRepo),
		util.NopProfile,
		model.Env{},
	)
	apiCtx := apicontext.New()
	isHidden := false
	_, err := svc.DisableMyHiddenInChannel(apiCtx, testChannelID, req.DisableMyHiddenParams{IsHidden: &isHidden}, testCallerPubkey)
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

// CASE-010: encrypted channel round trip (NIP-44) -- same data as CASE-001, caller=util.TestClientPubkey,
// verifies that request decryption + response encryption are transparent (persisted result is the same as plaintext).
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))
	testSpyMemberQueryNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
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
}

// CASE-011: active member but the channel is disbanded -> 7603 (ChannelNotFound).
// Disbanding only sets channels.deleted_at and does not touch member left_at, so the caller passes the member liveness check (step 1),
// and hits the RequireRoleEq channel liveness check (step 2) returning 7603.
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
