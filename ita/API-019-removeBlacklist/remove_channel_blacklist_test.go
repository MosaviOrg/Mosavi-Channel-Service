package api019removeblacklist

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
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Endpoint: POST /v1/channels/{channelId}/blacklist/remove (API-019; the audit api_path uses this template)
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/blacklist/remove"

	// Test channel ID (64 HEX); a deterministic literal is used
	testChannelID = "1111111111111111111111111111111111111111111111111111111111111111"

	// caller pubkey: owner / admin / member (deterministic literals)
	testCallerPubkey = "2222222222222222222222222222222222222222222222222222222222222222" // owner
	testAdminPubkey  = "3333333333333333333333333333333333333333333333333333333333333333"
	testMemberPubkey = "4444444444444444444444444444444444444444444444444444444444444444"
)

// Table cleanup list (written tables, in reverse FK dependency order: child tables first / channels last)
var truncateTables = []string{
	"channel_audit_logs",
	"channel_blacklist",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// Weak assertion rules: response data is an empty object {}, fully static, no timestamp / derived fields → empty map
var weakRules = util.WeakRules{}

// Package-level shared - injected after fx assembly
var (
	testEngine          *gin.Engine
	testDB              *infra.ChannelClient
	subscriptionManager *subscription.Manager
	t0                  time.Time
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	app := fxapp.NewServer(
		fx.Populate(&testEngine, &testDB, &subscriptionManager),
		// Inject an empty ProfileFetcher to replace the production relay fetch: CASE-015 (E2E) calls 018 listChannelBlacklist,
		// which fills name/avatar via ProfileFetcher; this test has no real relay and only asserts that the pubkey hits, an empty implementation is enough and deterministic.
		// Only affects the path that goes through profiles (018, used only by CASE-015), CASE-001~014 are unaffected.
		fx.Decorate(func(relaynotifier.ProfileFetcher) relaynotifier.ProfileFetcher {
			return util.NopProfile
		}),
		fx.NopLogger,
	)
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}

	if _, err := testDB.Db.Exec(`CREATE SCHEMA IF NOT EXISTS mosavi_user`); err != nil {
		fmt.Fprintf(os.Stderr, "create mosavi_user schema stub: %v\n", err)
		os.Exit(1)
	}
	// after the mv_user_profile materialized view was dropped, production queries read mosavi_user.user_profile /
	// user_preferences directly (cross-schema in the same physical database). The test container has no mosavi_user, so a schema + table stand-ins are created here;
	// columns are the superset required by the callers (name/avatar backfill, name_romaji/name_group sorting, require_approval preference),
	// data is INSERTed directly by each CASE data.sql. -p 1 runs serially, DROP first then CREATE so the schema in the shared container is up to date.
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
	if _, err := testDB.Db.Exec(
		`CREATE TABLE IF NOT EXISTS mosavi_user.user_preferences (
			pubkey           CHAR(64) PRIMARY KEY,
			require_approval BOOLEAN NOT NULL DEFAULT FALSE
		)`); err != nil {
		fmt.Fprintf(os.Stderr, "create mosavi_user.user_preferences stub: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func caseDir(id string) string { return "./" + id }

// CASE-001: owner removes normally
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	util.AssertCommits(t, subscriptionManager, commits, 1)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-002: admin removes normally
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testAdminPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testAdminPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-003: batch (1 hit + 1 not in the blacklist, idempotent)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-004: none in the blacklist (idempotent success)
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-004")))
	util.AssertCommits(t, subscriptionManager, commits, 0) // none in the blacklist, no change so no trigger
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-005: regular member calls
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testMemberPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testMemberPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-006: non-member calls
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testMemberPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testMemberPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-007: pubkeys is empty
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-008: pubkeys element invalid
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-009: missing Pubkey header
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{} // no Pubkey header
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-010: channel physically does not exist
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-011: DB write failure (transaction rollback) - service layer + mock injection
func TestCASE_011(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	// The common locked liveness / role check passes first: active channel + owner role (TraitLevel points to 0, ≤ adminTraitLevel=1)
	ownerLevel := 0
	mockRepo.EXPECT().
		GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testCallerPubkey}, nil)
	mockRepo.EXPECT().
		GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{
			ChannelID:     testChannelID,
			Pubkey:        testCallerPubkey,
			TraitCategory: "role",
			TraitType:     "owner",
			TraitLevel:    &ownerLevel,
		}, nil)
	// DELETE throws an error → service via classifyDBError → 7502
	mockRepo.EXPECT().ListBlacklistedTx(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	mockRepo.EXPECT().
		DeleteBlacklistTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(int64(0), errors.New("DeleteBlacklistTx error"))

	// DoTx seam: inject the real testDB as *infra.ChannelClient (fx wiring)
	svc := service.NewMemberService(mockRepo, nil, testDB, nil, nil, util.NopNames, nil, nil, nil, nil, nil, nil, model.Env{})

	apiCtx := apicontext.New()
	var params req.RemoveBlacklistParams
	_ = json.Unmarshal(util.LoadRequest(t, caseDir("CASE-011")), &params)

	err := svc.RemoveBlacklist(apiCtx, testChannelID, params, testCallerPubkey)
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

// CASE-012: channel_members row retained after unblocking
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-013: encrypted channel round trip (NIP-44)
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))

	// The encrypted caller must be a valid secp256k1 curve point (NIP-44 ECDH)
	encCaller := util.TestClientPubkey
	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": encCaller}
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-013")), encCaller)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": encCaller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-014: channel disbanded (trait retained, liveness check required)
func TestCASE_014(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-014"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-014")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-014")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-014"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// ============================================================
// CASE-015: E2E blacklist lifecycle (017 blacklist → 018 list → 019 remove → 011 rejoin, 024 cross-check)
//
// Chain: CreateChannel(owner) → InviteMembers([b1]) → ChannelMemberList(verify b1 is in the list)
//   → AddBlacklist([b1]) → b1 JoinChannel(verify rejected 7620) → ListChannelBlacklist(contains b1)
//   → ChannelMemberList(verify b1 has been kicked) → RemoveBlacklist([b1]) (API under test)
//   → ListChannelBlacklist(empty) → b1 JoinChannel(verify success code=0) → ChannelMemberList(verify b1 back in the list)
//
// Assertions use query responses + DB (channel_blacklist rows / channel_members.left_at), the precondition APIs all return code=0.
// E2E is built step by step via APIs with no preset tables (CASE-015/input/data.sql is only a comment placeholder, result.sql is not read).
// ============================================================

// e2eBlacklistTarget: CASE-015 blacklisted/removed target (deterministic 64 HEX, does not collide with owner/admin/member).
const e2eBlacklistTarget = "5555555555555555555555555555555555555555555555555555555555555555"

func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)

	// 0) CreateChannel(owner=testCallerPubkey)
	chID := e2eCreateChannel(t)
	b1 := e2eBlacklistTarget

	// 1) InviteMembers([b1]) - b1 becomes an active member
	e2eInviteMembers(t, chID, []string{b1})

	// 024(1): b1 is in the active list, left_at is empty
	if !memberInList(t, chID, b1) {
		t.Fatalf("024-1: b1 should be in the member list after the invitation")
	}
	if leftAt := memberLeftAt(t, chID, b1); leftAt != nil {
		t.Fatalf("024-1: b1 channel_members.left_at should be null after the invitation, but it is not")
	}

	// 2) AddBlacklist([b1]) - 017 blacklist
	e2eAddBlacklist(t, chID, []string{b1})

	// After blacklisting, b1 JoinChannel is verified rejected 7620
	if code := e2eJoinChannelCode(t, chID, b1); code != 7620 {
		t.Fatalf("b1 join after being blacklisted expected code=7620, got %d", code)
	}

	// 018(1): the blacklist list contains b1
	if !blacklistContains(t, chID, b1) {
		t.Fatalf("018-1: the blacklist should contain b1 after blacklisting")
	}

	// 024(2): b1 has been kicked (not in the active list), left_at is non-null
	if memberInList(t, chID, b1) {
		t.Fatalf("024-2: b1 should not be in the active member list after blacklisting (kicked)")
	}
	if leftAt := memberLeftAt(t, chID, b1); leftAt == nil {
		t.Fatalf("024-2: b1 channel_members.left_at should be non-null after blacklisting (kicked)")
	}

	// === API under test: 3) RemoveBlacklist([b1]) - 019 remove, expects code=0 / data={} ===
	{
		body, _ := json.Marshal(map[string]any{"pubkeys": []string{b1}})
		path := strings.Replace(apiPathTemplate, "{channelId}", chID, 1)
		status, resp := util.CallAPI(t, testEngine, apiMethod, path,
			map[string]string{"Pubkey": testCallerPubkey}, body)
		if status != 200 {
			t.Fatalf("019 removeBlacklist HTTP status=%d body=%s", status, string(resp))
		}
		if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
			t.Fatalf("019 removeBlacklist expected code=0, got %v (body=%s)", code, string(resp))
		}
		data, ok := util.LookupJSONValue(t, resp, "data").(map[string]any)
		if !ok || len(data) != 0 {
			t.Fatalf("019 removeBlacklist expected data={}, got %v", util.LookupJSONValue(t, resp, "data"))
		}
	}

	// After 019 removal, channel_blacklist has no b1 row (direct DB query)
	if blacklistRowExists(t, chID, b1) {
		t.Fatalf("019 channel_blacklist should no longer have a b1 row after removal")
	}

	// 018(2): the blacklist list does not contain b1
	if blacklistContains(t, chID, b1) {
		t.Fatalf("018-2: the blacklist should not contain b1 after removal")
	}

	// 4) After removal, b1 JoinChannel is verified to succeed (7620 → 0)
	if code := e2eJoinChannelCode(t, chID, b1); code != 0 {
		t.Fatalf("b1 join after removal expected code=0, got %d", code)
	}

	// 024(3): b1 is back in the active list, left_at is empty
	if !memberInList(t, chID, b1) {
		t.Fatalf("024-3: b1 should be back in the active member list after removal and rejoining")
	}
	if leftAt := memberLeftAt(t, chID, b1); leftAt != nil {
		t.Fatalf("024-3: b1 channel_members.left_at should be null after removal and rejoining, but it is not")
	}
}

// ---- CASE-015 E2E helpers (multi-API orchestration, following the API-024 precedent; owner=testCallerPubkey)----

func e2eCreateChannel(t *testing.T) string {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST", "/v1/channels",
		map[string]string{"Pubkey": testCallerPubkey},
		[]byte(`{"metadata":{"name":"blacklist-e2e"}}`))
	if status != 200 {
		t.Fatalf("createChannel status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("createChannel expected code=0, got %v (body=%s)", code, string(resp))
	}
	return util.LookupJSONString(t, resp, "data.metadata.channelId")
}

func e2ePostOwner(t *testing.T, chID, sub string, body []byte) {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+sub, map[string]string{"Pubkey": testCallerPubkey}, body)
	if status != 200 {
		t.Fatalf("POST %s status=%d body=%s", sub, status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("POST %s expected code=0, got %v (body=%s)", sub, code, string(resp))
	}
}

func e2eInviteMembers(t *testing.T, chID string, pubkeys []string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"pubkeys": pubkeys, "eventList": []any{}})
	e2ePostOwner(t, chID, "/members/invite", body)
}

func e2eAddBlacklist(t *testing.T, chID string, pubkeys []string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"pubkeys": pubkeys})
	e2ePostOwner(t, chID, "/blacklist", body)
}

// e2eJoinChannelCode: calls JoinChannel as the joiner and returns the top-level response code (verify rejected 7620 / verify success 0).
func e2eJoinChannelCode(t *testing.T, chID, joiner string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"isHidden": false})
	status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/join", map[string]string{"Pubkey": joiner}, body)
	if status != 200 {
		t.Fatalf("join HTTP status=%d body=%s", status, string(resp))
	}
	code, ok := util.LookupJSONValue(t, resp, "code").(float64)
	if !ok {
		t.Fatalf("join response is missing code (body=%s)", string(resp))
	}
	return int(code)
}

// memberInList: checks via ChannelMemberList (024) whether the pubkey is in the active member list.
func memberInList(t *testing.T, chID, pubkey string) bool {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "GET",
		"/v1/channels/"+chID+"/members?role=all&limit=1000", map[string]string{"Pubkey": testCallerPubkey}, nil)
	if status != 200 {
		t.Fatalf("memberList HTTP status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.memberList").([]any)
	for _, it := range list {
		if m, ok := it.(map[string]any); ok && m["pubkey"] == pubkey {
			return true
		}
	}
	return false
}

// blacklistContains: checks via ListChannelBlacklist (018) whether the pubkey is in the blacklist list.
func blacklistContains(t *testing.T, chID, pubkey string) bool {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "GET",
		"/v1/channels/"+chID+"/blacklist?limit=1000", map[string]string{"Pubkey": testCallerPubkey}, nil)
	if status != 200 {
		t.Fatalf("blacklistList HTTP status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.list").([]any)
	for _, it := range list {
		if m, ok := it.(map[string]any); ok && m["pubkey"] == pubkey {
			return true
		}
	}
	return false
}

// blacklistRowExists: directly queries whether channel_blacklist has a (channel_id, pubkey) row.
func blacklistRowExists(t *testing.T, chID, pubkey string) bool {
	t.Helper()
	var n int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_blacklist WHERE channel_id=$1 AND pubkey=$2`,
		chID, pubkey).Scan(&n); err != nil {
		t.Fatalf("blacklistRowExists: %v", err)
	}
	return n > 0
}

// memberLeftAt: directly queries channel_members.left_at (nil=active in the list; non-nil=left/kicked).
func memberLeftAt(t *testing.T, chID, pubkey string) *time.Time {
	t.Helper()
	var leftAt *time.Time
	if err := testDB.Db.QueryRow(
		`SELECT left_at FROM channel_members WHERE channel_id=$1 AND pubkey=$2`,
		chID, pubkey).Scan(&leftAt); err != nil {
		t.Fatalf("memberLeftAt: %v", err)
	}
	return leftAt
}
