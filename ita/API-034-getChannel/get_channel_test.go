package api034getchannel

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
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-034 endpoint).
// The path contains the {channelId} placeholder: the HTTP call replaces it in place with testChannelID.
const (
	apiMethod       = "GET"
	apiPathTemplate = "/v1/channels/{channelId}"
)

// Fixed pubkey / channelId fixtures (64-digit HEX, aligned with the API example literals).
var (
	testChannelID      = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	testCallerPubkey   = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51" // owner / default caller
	testOutsiderPubkey = strings.Repeat("b", 64)                                            // non-member / blacklisted scenario
)

// Table cleanup list (the read path involves channels / channel_members / channel_invite_links
// the three read tables + test seeds touch channel_member_traits / channel_blacklist; cleaned in reverse foreign-key dependency order.
// channel_audit_logs is also listed: the read-only endpoint writes no audit, but truncate guarantees isolation between multi-package tests.
var truncateTables = []string{
	"channel_audit_logs",
	"channel_invite_links",
	"channel_blacklist",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// Weak assertion: msg uses strip-bracket-eq (the actual xerror.Msg carries a `[XX]` prefix, fixtures use the short text);
// createdAt / updatedAt are NOW() at seed time, compared with timestamp:near.
var weakRules = util.WeakRules{
	"data.metadata.createdAt": "timestamp:near",
	"data.metadata.updatedAt": "timestamp:near",
	"msg":                     "strip-bracket-eq",
}

// Package-level shared - injected after fx assembly.
var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
	t0         time.Time
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	app := fxapp.NewServer(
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

// reqPath replaces {channelId} in the template in place with the actual channel ID.
func reqPath(channelID string) string {
	return strings.Replace(apiPathTemplate, "{channelId}", channelID, 1)
}

func ownerHeaders() map[string]string { return map[string]string{"pubkey": testCallerPubkey} }

func outsiderHeaders() map[string]string { return map[string]string{"pubkey": testOutsiderPubkey} }

// runIntegration: truncate -> seed -> GET -> response weak assertion + result.sql assertion.
func runIntegration(t *testing.T, id, channelID string, headers map[string]string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPI(t, testEngine, apiMethod, reqPath(channelID), headers, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)

	// result.sql uses the callerPubkey literal variable (the caller in headers is not necessarily testCallerPubkey;
	// CASE-002/003 use the outsider, the variable below is injected according to the actual caller of this run).
	caller := testCallerPubkey
	if pk, ok := headers["pubkey"]; ok {
		caller = pk
	}
	util.AssertResultSQL(t, testDB.Db, caseDir(id), map[string]string{
		"callerPubkey": caller,
		"channelId":    channelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// runQueryEncrypted: same flow as runIntegration, but through the encrypted channel (GET encrypts only the response).
func runQueryEncrypted(t *testing.T, id, channelID string, headers map[string]string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	caller := testCallerPubkey
	if pk, ok := headers["pubkey"]; ok {
		caller = pk
	}
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, reqPath(channelID), headers, nil, caller)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir(id), map[string]string{
		"callerPubkey": caller,
		"channelId":    channelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-001: channel exists, caller is a member (owner)
func TestCASE_001(t *testing.T) { runIntegration(t, "CASE-001", testChannelID, ownerHeaders()) }

// CASE-002: channel exists, caller is not a member (non-members can query)
func TestCASE_002(t *testing.T) { runIntegration(t, "CASE-002", testChannelID, outsiderHeaders()) }

// CASE-003: channel exists, caller is blacklisted (this endpoint does not check the blacklist)
func TestCASE_003(t *testing.T) { runIntegration(t, "CASE-003", testChannelID, outsiderHeaders()) }

// CASE-004: memberCount derivation convention (3 active members preset)
func TestCASE_004(t *testing.T) { runIntegration(t, "CASE-004", testChannelID, ownerHeaders()) }

// CASE-005: linkCode has no active link -> returns ""
func TestCASE_005(t *testing.T) { runIntegration(t, "CASE-005", testChannelID, ownerHeaders()) }

// CASE-006: channel does not exist -> 7603 (service-mock)
func TestCASE_006(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockChannelRepository(ctrl)
	mockRepo.EXPECT().GetActiveChannelByID(gomock.Any(), testChannelID).Return(nil, nil)

	svc := service.NewChannel(mockRepo, nil, nil, testDB, service.NewSeedGenerator(), sbnotifier.NewChannelNotifier(util.NopSb, mockRepo), nil, relaynotifier.NewChannelNotifier(util.NopRelay), util.NopNames, model.Env{})
	_, err := svc.GetChannelMetadata(apicontext.New(), testChannelID, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.ChannelNotFound.Code {
		t.Fatalf("expected code=%d, got %d", xerror.ChannelNotFound.Code, xerr.Code)
	}
}

// CASE-007: channel disbanded (deleted_at non-null) -> 7603 (integration: GetActiveChannelByID filters it itself)
func TestCASE_007(t *testing.T) { runIntegration(t, "CASE-007", testChannelID, ownerHeaders()) }

// CASE-008: invalid channelId -> 7400 (intercepted by controller)
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	status, resp := util.CallAPI(t, testEngine, apiMethod,
		strings.Replace(apiPathTemplate, "{channelId}", "xyz", 1), ownerHeaders(), nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    "xyz",
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-009: missing Pubkey header -> 7404 (intercepted by controller)
func TestCASE_009(t *testing.T) {
	runIntegration(t, "CASE-009", testChannelID, map[string]string{})
}

// CASE-010: DB query failure -> 7502 (service-mock: GetActiveChannelByID throws an error)
func TestCASE_010(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockChannelRepository(ctrl)
	mockRepo.EXPECT().GetActiveChannelByID(gomock.Any(), testChannelID).
		Return(nil, errors.New("channels query error"))

	svc := service.NewChannel(mockRepo, nil, nil, testDB, service.NewSeedGenerator(), sbnotifier.NewChannelNotifier(util.NopSb, mockRepo), nil, relaynotifier.NewChannelNotifier(util.NopRelay), util.NopNames, model.Env{})
	_, err := svc.GetChannelMetadata(apicontext.New(), testChannelID, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-011: E2E create -> query (consistent read immediately after write)
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)

	chID := e2eCreateChannel(t, "e2e-011")

	status, resp := util.CallAPI(t, testEngine, apiMethod, reqPath(chID), ownerHeaders(), nil)
	if status != 200 {
		t.Fatalf("getChannel status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("expected code=0, got %v; body=%s", code, string(resp))
	}
	if id := util.LookupJSONString(t, resp, "data.metadata.channelId"); id != chID {
		t.Fatalf("channelId mismatch: expected %s got %s", chID, id)
	}
	if name := util.LookupJSONString(t, resp, "data.metadata.name"); name != "e2e-011" {
		t.Fatalf("name mismatch: %s", name)
	}
	if mc := util.LookupJSONValue(t, resp, "data.metadata.memberCount"); mc != float64(1) {
		t.Fatalf("memberCount expected 1, got %v", mc)
	}
	if lc := util.LookupJSONString(t, resp, "data.metadata.linkCode"); lc == "" {
		t.Fatalf("linkCode should not be empty (CreateChannel should generate it)")
	}
}

// CASE-012: E2E create -> invite -> quit -> query (cross-endpoint verification of memberCount derivation)
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)

	m1 := strings.Repeat("1", 64)
	chID := e2eCreateChannel(t, "e2e-012")
	e2eInviteMembers(t, chID, m1)
	e2eQuitChannel(t, chID, m1)

	status, resp := util.CallAPI(t, testEngine, apiMethod, reqPath(chID), ownerHeaders(), nil)
	if status != 200 {
		t.Fatalf("getChannel status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("expected code=0, got %v; body=%s", code, string(resp))
	}
	if mc := util.LookupJSONValue(t, resp, "data.metadata.memberCount"); mc != float64(1) {
		t.Fatalf("memberCount expected 1 (only the owner after m1 quit), got %v", mc)
	}
}

// CASE-013: encrypted channel round trip (NIP-44) -- same data as CASE-001; GET encrypts only the response, verifies decryption is transparent.
// caller uses util.TestClientPubkey (paired with TestServerPrivKey, a test client public key confirmed to be on the secp256k1
// curve); API-034 does not require the caller to be a member, so there is no need to align with the fixture
// owner pubkey.
func TestCASE_013(t *testing.T) {
	runQueryEncrypted(t, "CASE-013", testChannelID, map[string]string{"pubkey": util.TestClientPubkey})
}

// ---- E2E helpers (only for multi-endpoint orchestration in CASE-011/012) ----

func e2eCreateChannel(t *testing.T, name string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{"name": name},
	})
	status, resp := util.CallAPI(t, testEngine, "POST", "/v1/channels", ownerHeaders(), body)
	if status != 200 {
		t.Fatalf("createChannel status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("createChannel expected code=0, got %v; body=%s", code, string(resp))
	}
	return util.LookupJSONString(t, resp, "data.metadata.channelId")
}

func e2eInviteMembers(t *testing.T, chID, pubkey string) {
	t.Helper()
	body := []byte(fmt.Sprintf(`{"pubkeys":[%q],"eventList":[]}`, pubkey))
	status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/members/invite", ownerHeaders(), body)
	if status != 200 {
		t.Fatalf("inviteMembers status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("inviteMembers expected code=0, got %v; body=%s", code, string(resp))
	}
}

func e2eQuitChannel(t *testing.T, chID, pubkey string) {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "DELETE",
		"/v1/channels/"+chID+"/member/quit",
		map[string]string{"pubkey": pubkey}, nil)
	if status != 200 {
		t.Fatalf("quitChannel status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("quitChannel expected code=0, got %v; body=%s", code, string(resp))
	}
}
