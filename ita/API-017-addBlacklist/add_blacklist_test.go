package api017addblacklist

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
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-017 endpoint; channelId is a path parameter)
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/blacklist"
	// Preset channel ID (64 HEX), same in each CASE input/data.sql (follows the member-API test convention of this repo)
	testChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	// Caller pubkey (default owner; CASEs whose caller is admin/member use the corresponding literal HEX inside the function body)
	testCallerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
)

// Table cleanup list (reverse of the write steps: audit_logs <- blacklist <- traits <- members <- channels)
// channel_invite_links is not written on the HTTP response path of this API, but the step 7 push metadata consistency read reads it,
// when running in batch, rows left by other packages affect reads, so it is cleaned too (same semantics as API-014).
var truncateTables = []string{
	"channel_audit_logs",
	"channel_blacklist",
	"channel_invite_links",
	"channel_member_traits",
	"channel_members",
	"channel_transfers",     // test case for transfer expiry linked to transferee blacklisting
	"channel_notifications", // transfer notifications for both sides
	"channels",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
}

// Weak assertion rules:
//   - succeeded / failed[].pubkey/reason set equality ignoring order - util.AssertResponseBody has no set-equality
//     DSL, defaults to full equality by array index position; the fixture is written in the order the server actually produces (the implementation iterates in input order).
//   - data.metadata is not output (omitempty) - the response has no such field at all, no rule needed.
//   - msg on error paths uses strip-bracket-eq (the implementation xerror.Msg has a `[XX-NNN]` prefix; the fixture writes the
//     short message, util.AssertResponseBody strips the prefix before comparing).
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

// switchboardDataRules: weak assertion rules for Switchboard channel event 2 (updateMetadata).
// Compares against fixture CASE-NNN/output/switchboard-data.json ({metadata, memberList}
// root structure corresponds to the inner data of the block updateMetadata event (event 2); memberList is the
// post-blacklist owner+admin list attached). Same semantics as API-013/014.
var switchboardDataRules = util.WeakRules{
	"metadata.channelId":     "regex:^[0-9a-f]{64}$",
	"metadata.linkCode":      "regex:^(.{10,})?$",
	"metadata.createdAt":     "timestamp:near",
	"metadata.updatedAt":     "timestamp:near",
	"memberList.*.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.*.joinedAt":  "timestamp:near",
	"memberList.*.updatedAt": "timestamp:near",
}

// Package-level shared - injected after fx assembly
var (
	testEngine          *gin.Engine
	testDB              *infra.ChannelClient
	subscriptionManager *subscription.Manager
	t0                  time.Time
	// testSpyMemberNotifier: test-time Switchboard channel MemberNotifier spy instance.
	// fx.Decorate replaces the sbnotifier.MemberNotifier injection with this spy, intercepting
	// the arguments when service.Member.AddBlacklist calls sbNotifier.NotifyMemberBlacklisted
	// (callerPubkey / channelID / blacklisted / metadata).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyPush: Push channel TransferPushNotifier spy: when blacklisting the transferee makes a pending
	// transfer, the expired push (NotifyTransferExpired) is sent after the transaction; this spy intercepts it for assertions.
	testSpyPush *util.TransferPushNotifierSpy
	// testSpyChannelNotifier: Switchboard channel ChannelNotifier spy: when the transferee is blacklisted
	// expires the transfer, a transferOwner(expired) state-sync WS is sent after the transaction (NotifyOwnerTransferred,
	// newly injected transferSbNotifier in Member); this spy intercepts it for assertions.
	testSpyChannelNotifier *util.ChannelNotifierSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberNotifier = &util.MemberNotifierSpy{}
	testSpyPush = &util.TransferPushNotifierSpy{}
	testSpyChannelNotifier = &util.ChannelNotifierSpy{}
	app := fxapp.NewServer(
		// replace the injected Push channel TransferPushNotifier with a spy, asserting the expired push.
		fx.Decorate(func(_ pushnotifier.TransferPushNotifier) pushnotifier.TransferPushNotifier {
			return testSpyPush
		}),
		// replace the injected Switchboard channel ChannelNotifier with a spy, asserting that after leaving causes
		// the transfer to expire, the transferOwner(expired) WS is sent after the transaction (Member.transferSbNotifier).
		fx.Decorate(func(_ sbnotifier.ChannelNotifier) sbnotifier.ChannelNotifier {
			return testSpyChannelNotifier
		}),
		// Replace the Switchboard channel MemberNotifier injection with a spy (business object layer cut point,
		// takes callerPubkey + blacklisted + metadata).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		fx.Populate(&testEngine, &testDB, &subscriptionManager),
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

// CASE-001: owner blacklists an active member
//
// also asserts the inner data of Switchboard event 2 (updateMetadata):
// {metadata, memberList}, memberList = post-blacklist owner+admin list (this CASE has only
// 1 owner entry, mosavi_user.user_profile has no row -> name/avatar are empty strings).
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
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

	assertSwitchboardData(t, "CASE-001")

	// blacklisting an active member detaches it and bumps channels.updated_at; the updateMetadata
	// metadata.updatedAt must equal the bumped channels.updated_at.
	blCall := testSpyMemberNotifier.BlacklistedSnapshot()[0]
	if got, want := blCall.Metadata.UpdatedAt, util.ChannelUpdatedAtMs(t, testDB.Db, testChannelID); got != want {
		t.Fatalf("blacklist(active) metadata.updatedAt got=%d want=%d (== channels.updated_at, bumped)", got, want)
	}
}

// assertSwitchboardData compares the updateMetadata assembled from the NotifyMemberBlacklisted arguments
// inner data ({metadata, memberList}) with the CASE fixture switchboard-data.json.
func assertSwitchboardData(t *testing.T, caseID string) {
	t.Helper()
	blacklistedCalls := testSpyMemberNotifier.BlacklistedSnapshot()
	if len(blacklistedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberBlacklisted call, got %d", len(blacklistedCalls))
	}
	call := blacklistedCalls[0]
	if call.Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	sbWire := struct {
		Metadata   any `json:"metadata"`
		MemberList any `json:"memberList"`
	}{
		Metadata:   *call.Metadata,
		MemberList: call.MemberList,
	}
	gotJSON, err := json.Marshal(sbWire)
	if err != nil {
		t.Fatalf("marshal sbWire: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir(caseID), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)
}

// CASE-002: owner blacklists an admin (automatic demotion)
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-003: admin blacklists a member (caller=admin a1)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	caller := "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-004: batch (1 success + 1 already in the blacklist)
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-005: blacklist an already-left target (left_at non-null)
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))
	testSpyMemberNotifier.Reset()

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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// gate: blacklisting a purely already-left target does not detach an active member and does not bump channels.updated_at,
	// so the updateMetadata metadata.updatedAt must keep the old pre-blacklist value (== the unchanged
	// channels.updated_at), not wrongly overwritten by this transaction NOW().
	blCalls := testSpyMemberNotifier.BlacklistedSnapshot()
	if len(blCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberBlacklisted call, got %d", len(blCalls))
	}
	if got, want := blCalls[0].Metadata.UpdatedAt, util.ChannelUpdatedAtMs(t, testDB.Db, testChannelID); got != want {
		t.Fatalf("blacklist(already-left) metadata.updatedAt got=%d want=%d (channels.updated_at should stay un-bumped)", got, want)
	}
}

// CASE-006: admin tries to blacklist an admin (sole target, caller=admin a1, target=admin a2)
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	caller := "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-007: blacklist oneself (sole target, caller=owner)
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-008: regular member calls (insufficient permission, caller=member m2)
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	caller := "c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
	util.AssertCommits(t, subscriptionManager, commits, 0) // insufficient permission, transaction not committed
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-009: pubkeys is empty
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-010: pubkeys element invalid (not 64 HEX)
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-011: missing Pubkey header
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-012: channel does not exist / disbanded - service layer + mock injection -> 7603
//
// Before the transaction, query memberCount + linkCode succeeds; inside DoTx the locked liveness check returns (nil, nil)
// -> LoadActiveChannelAndRequireRole returns ChannelNotFound(7603) (same semantics as API-014).
func TestCASE_012(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	// Before the transaction, query linkCode succeeds (returns a non-nil literal per the business precondition flow). Snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("", nil)
	// The first locked liveness check in DoTx returns (nil, nil) -> service returns ChannelNotFound(7603).
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).Return(nil, nil)

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.AddBlacklist(apiCtx, testChannelID, req.AddBlacklistParams{
		Pubkeys: []string{"cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"},
	}, testCallerPubkey)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != 7603 {
		t.Fatalf("expected code 7603 (ChannelNotFound), got %d (msg=%s)", xerr.Code, xerr.Msg)
	}
}

// CASE-013: DB write failure (transaction rollback) - service layer + mock injection -> 7502
//
// Inside DoTx: liveness check OK -> caller role=owner -> target classification (m1=member valid, not in the blacklist)
// -> CreateBlacklistTx throws an error and rolls back; classifyDBError maps it to 7502. The whole DoTx fails and rolls back,
// the post-commit push is not triggered (verify no push is sent).
func TestCASE_013(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	m1 := "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"
	// Before the transaction, query linkCode succeeds. Snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("linkcode01", nil)
	// Inside DoTx: liveness check OK -> caller role=owner.
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testCallerPubkey}, nil)
	ownerLevel := 0 // LoadActiveChannelAndRequireRole compares numerically, the mock must fill trait_level
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitCategory: "role", TraitType: "owner", TraitLevel: &ownerLevel}, nil)
	// Target classification: m1=active member, role=member, not in the blacklist -> valid.
	mockRepo.EXPECT().ListMembersTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(map[string]*modelgorm.ChannelMember{
			m1: {ChannelID: testChannelID, Pubkey: m1},
		}, nil)
	mockRepo.EXPECT().ListRoleTraitsTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(map[string]*modelgorm.ChannelMemberTrait{}, nil)
	mockRepo.EXPECT().ListBlacklistedTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(map[string]struct{}{}, nil)
	// CreateBlacklistTx INSERT throws an error -> DoTx rolls back -> 7502.
	mockRepo.EXPECT().CreateBlacklistTx(gomock.Any(), gomock.Any()).
		Return(errors.New("mock channel_blacklist INSERT error"))

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.AddBlacklist(apiCtx, testChannelID, req.AddBlacklistParams{
		Pubkeys: []string{m1},
	}, testCallerPubkey)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var xerr *xerror.Error
	ok := errors.As(err, &xerr)
	if !ok {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != 7502 {
		t.Fatalf("expected code 7502 (DatabaseExecutionError), got %d (msg=%s)", xerr.Code, xerr.Msg)
	}
}

// CASE-014: all targets invalid (all already in the blacklist)
func TestCASE_014(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-014"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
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

// CASE-015: pubkeys exceeds the limit (1001 items) -> 7400
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-015")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-015")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-015"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-016: cannot rejoin after being blacklisted (cross-API closed loop)
//
// Two-phase integration CASE: step1 calls this API to blacklist m1 (succeeded=[m1]), step2 calls API-011
// (POST /v1/channels/{id}/join, header Pubkey=m1 self-service join) expects code=7620
// (AlreadyBlacklisted), verifying the blacklist takes effect for [API-011] (currently join already checks the blacklist).
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))
	testSpyMemberNotifier.Reset()

	m1 := "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"

	// step1: API-017 blacklists m1, expects succeeded=[m1].
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-016")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-016")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-016"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// step2: API-011 m1 self-service join, expects code=7620 (AlreadyBlacklisted).
	joinPath := strings.Replace("/v1/channels/{channelId}/join", "{channelId}", testChannelID, 1)
	joinHeaders := map[string]string{"Pubkey": m1}
	joinStatus, joinResp := util.CallAPI(t, testEngine, "POST", joinPath,
		joinHeaders, []byte(`{"isHidden":false}`))
	if joinStatus != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", joinStatus, string(joinResp))
	}
	expectedJoin := []byte(`{"code":7620,"msg":"Banned","data":{}}`)
	util.AssertResponseBody(t, joinResp, expectedJoin, weakRules, t0)
}

// CASE-017: updateMetadata push memberCount after-blacklisting semantics
//
// Preset known active count N=3 (owner+m1+m2), blacklisting m1 -> pushed metadata.memberCount=2
// (active count before the transaction - 1). The Switchboard spy business object layer cut point gets metadata, asserting
// MemberCount=2; and assert the HTTP response data does not contain metadata (omitempty, not output).
func TestCASE_017(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))
	testSpyMemberNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-017")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Verify the Switchboard channel push payload: the spy gets metadata, assert after blacklisting
	// memberCount = active count before the transaction - 1 = 3 - 1 = 2.
	blacklistedCalls := testSpyMemberNotifier.BlacklistedSnapshot()
	if len(blacklistedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberBlacklisted call, got %d", len(blacklistedCalls))
	}
	call := blacklistedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if call.Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	if call.Metadata.MemberCount != 2 {
		t.Fatalf("metadata.memberCount got=%d want=2 (3 active before the transaction - 1)", call.Metadata.MemberCount)
	}
}

// CASE-018: addBlock push audience
//
// Blacklist m1 -> addBlock is pushed to all devices of the blacklisted member. The Switchboard spy gets the blacklisted audience list,
// assert audience=[m1] (addBlock goes to the blacklisted member; no Relay gray text).
func TestCASE_018(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-018"))
	testSpyMemberNotifier.Reset()

	m1 := "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-018")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-018")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-018"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Verify the Switchboard channel addBlock audience: the spy gets the blacklisted list, audience=[m1].
	blacklistedCalls := testSpyMemberNotifier.BlacklistedSnapshot()
	if len(blacklistedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberBlacklisted call, got %d", len(blacklistedCalls))
	}
	call := blacklistedCalls[0]
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if len(call.Blacklisted) != 1 || call.Blacklisted[0] != m1 {
		t.Fatalf("blacklisted audience got=%v want=[%s]", call.Blacklisted, m1)
	}
}

// CASE-019: preventive blacklisting (admin blacklists target u1 who has no channel_members row)
func TestCASE_019(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-019"))

	caller := "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-019")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-019")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-019"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-020: admin blacklists an already-left former admin (combined boundary case)
func TestCASE_020(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-020"))

	caller := "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-020")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-020")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-020"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-021: updateMetadata memberList semantics after owner blacklists an admin
//
// seed: owner (caller) + admin a1 (target) + admin a2; mosavi_user.user_profile preset with owner / a2 profiles.
// Assert memberList = [owner, a2] (channel_seq ascending):
//   - does not include the blacklisted a1 (the point of this case: the list refreshes immediately when the blacklisted member is an admin; automatic demotion)
//   - name/avatar are backfilled with real values from mosavi_user.user_profile (real values when the row exists; CASE-001 covers empty strings when no row)
func TestCASE_021(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-021"))
	testSpyMemberNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-021")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-021")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-021"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	assertSwitchboardData(t, "CASE-021")
}

// CASE-032: blacklist active transferee B -> detach + its pending transfer set to expired
//
// Assert: B is in the blacklist and actively detached (left_reason=blocked); the transfer with to=B has status=expired + resolved_at;
// notifications on both sides advance to expired; after the transaction 1 expired push is sent (recipient=original owner, sender=B).
func TestCASE_032(t *testing.T) {
	receiverB := "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"

	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-032"))
	testSpyMemberNotifier.Reset()
	testSpyPush.Reset()
	testSpyChannelNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey} // owner blacklists
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-032")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-032"), map[string]string{
		"channelId":   testChannelID,
		"receiverB":   receiverB,
		"ownerPubkey": testCallerPubkey,
	})

	assertSingleExpiredPush(t, testCallerPubkey, receiverB)
}

// CASE-033: blacklist already-left transferee B -> the stale dirty pending transfer is expired as well (bump only, no detach)
//
// Assert: B is in the blacklist, left_info keeps the original 'left' (not rewritten); the stale pending transfer status=expired;
// notifications on both sides advance to expired; after the transaction 1 expired push is sent (recipient=original owner, sender=B).
func TestCASE_033(t *testing.T) {
	receiverB := "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"

	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-033"))
	testSpyMemberNotifier.Reset()
	testSpyPush.Reset()
	testSpyChannelNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-033")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-033"), map[string]string{
		"channelId":   testChannelID,
		"receiverB":   receiverB,
		"ownerPubkey": testCallerPubkey,
	})

	assertSingleExpiredPush(t, testCallerPubkey, receiverB)
}

// assertSingleExpiredPush asserts that after the transferee leaving expires the transfer, exactly 1 expired push is sent after the transaction
// and 1 transferOwner(expired) WS, and that the sender/receiver audiences are correct.
func assertSingleExpiredPush(t *testing.T, wantOwner, wantReceiver string) {
	t.Helper()
	var expired []util.TransferPushCall
	for _, c := range testSpyPush.TransferPushSnapshot() {
		if c.Kind == "expired" {
			expired = append(expired, c)
		}
	}
	if len(expired) != 1 {
		t.Fatalf("expected 1 expired push, got %d", len(expired))
	}
	if expired[0].RecipientPubkey != wantOwner || expired[0].SenderPubkey != wantReceiver {
		t.Fatalf("expired push wrong audience: recipient=%s sender=%s, expected owner=%s / receiver=%s",
			expired[0].RecipientPubkey, expired[0].SenderPubkey, wantOwner, wantReceiver)
	}

	// after expiry a transferOwner(expired) state-sync WS must be sent (the banner of the online original owner is revoked).
	// Audience = transferee + original owner; fromPubkey=original owner, targetPubkey=transferee, status=expired;
	// event 2 is not sent unless accepted (memberList / activeMembers are both nil).
	wsCalls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(wsCalls) != 1 {
		t.Fatalf("expected 1 transferOwner(expired) WS, got %d", len(wsCalls))
	}
	ws := wsCalls[0]
	if ws.Transfer == nil || ws.Transfer.Status != modelgorm.TransferStatusExpired {
		t.Fatalf("WS status error: %+v", ws.Transfer)
	}
	if ws.FromPubkey != wantOwner || ws.Transfer.TargetPubkey != wantReceiver {
		t.Fatalf("WS wrong audience: fromPubkey=%s targetPubkey=%s, expected owner=%s / receiver=%s",
			ws.FromPubkey, ws.Transfer.TargetPubkey, wantOwner, wantReceiver)
	}
	if ws.Transfer.ChannelId != testChannelID {
		t.Fatalf("WS channelId error: %s", ws.Transfer.ChannelId)
	}
	if ws.MemberList != nil || ws.ActiveMemberPubkeys != nil {
		t.Fatalf("event 2 must not be sent when not accepted: memberList=%v activeMembers=%v", ws.MemberList, ws.ActiveMemberPubkeys)
	}
}
