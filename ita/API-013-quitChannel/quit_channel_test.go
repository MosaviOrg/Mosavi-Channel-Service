package api013quitchannel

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
	"gorm.io/datatypes"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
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

// Business constants (API-013 endpoint; channelId is a path parameter)
const (
	apiMethod       = "DELETE"
	apiPathTemplate = "/v1/channels/{channelId}/member/quit"
	// Preset channel ID (64-digit HEX), same convention as input/data.sql of each CASE (same channelId as API-014)
	testChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	// Caller pubkey (default member m1; CASE-002 admin / CASE-008 owner are overridden inside the function)
	testCallerPubkey = "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"
	testOwnerPubkey  = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
	testAdminPubkey  = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
)

// Table cleanup list (write steps in reverse order: audit_logs <- invite_links <- traits <- members <- channels;
// mosavi_user.user_profile is the table stand-in for the memberList name/avatar backfill)
var truncateTables = []string{
	"channel_audit_logs",
	"channel_invite_links",
	"channel_member_traits",
	"channel_members",
	"channel_transfers",     // case for the transferee quitting the channel and triggering transfer expiry
	"channel_notifications", // transfer notifications for both sides
	"channels",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
}

// Weak assertion rules:
//   - data.metadata.createdAt / updatedAt: 13-digit milliseconds; non-zero (timestamp:near)
//   - msg on error paths uses strip-bracket-eq (the implementation xerror.Msg contains the `[XX-NNN]` prefix; fixture writes the short message text)
//   - the remaining fields (channelId / name / description / avatar / announcement / linkCode / memberCount /
//     publicSearchEnabled / allMuted / disbanded) compared exactly (the assertion convention section states this explicitly)
var weakRules = util.WeakRules{
	"data.metadata.createdAt": "timestamp:near",
	"data.metadata.updatedAt": "timestamp:near",
	"msg":                     "strip-bracket-eq",
}

// switchboardDataRules weak assertion rules for data pushed on the Switchboard channel (NotifyMemberQuit arguments callerPubkey
// + channelID + metadata + memberList assembled and serialized). Compared against fixture
// CASE-NNN/output/switchboard-data.json. quitSnapshot = {metadata, memberList}
// (quit-type updateMetadata contract; the event 1 literal channelId alone is already asserted separately by channelID).
// The memberList entry timestamps use wildcard rules.
var switchboardDataRules = util.WeakRules{
	"metadata.createdAt":     "timestamp:near",
	"metadata.updatedAt":     "timestamp:near",
	"memberList.*.joinedAt":  "timestamp:near",
	"memberList.*.updatedAt": "timestamp:near",
}

// Package-level shared - injected after fx assembly
var (
	testEngine          *gin.Engine
	testDB              *infra.ChannelClient
	subscriptionManager *subscription.Manager
	t0                  time.Time
	// testSpyMemberNotifier test-time Switchboard channel MemberNotifier
	// spy instance. fx.Decorate replaces the injected sbnotifier.MemberNotifier with this spy,
	// intercepting the arguments of service.Member.QuitChannel calling sbNotifier.NotifyMemberQuit
	// (callerPubkey + channelID + *res.ChannelMetadata).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyRelayPublisher test-time Relay channel RelayPublisher spy
	// instance. This API sends no Relay broadcast event (by design),
	// the spy is configured to assert that the PublishAsync call count is 0.
	testSpyRelayPublisher *util.RelayPublisherSpy
	// testSpyPush test-time Push channel TransferPushNotifier spy. When a transferee quits the channel
	// causing a pending transfer to expire, the expired push (NotifyTransferExpired) is sent after the transaction, and this spy intercepts and asserts it.
	testSpyPush *util.TransferPushNotifierSpy
	// testSpyChannelNotifier test-time Switchboard channel ChannelNotifier spy.
	// When a transferee quitting the channel causes the transfer to expire, the transferOwner(expired) status sync WS is sent after the transaction
	// (NotifyOwnerTransferred, newly injected transferSbNotifier in Member), and this spy intercepts and asserts it.
	testSpyChannelNotifier *util.ChannelNotifierSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberNotifier = &util.MemberNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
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
		// replace the injected Switchboard channel MemberNotifier with a spy
		// (business object layer cut point; takes callerPubkey + channelID + *res.ChannelMetadata).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		// replace the Relay channel RelayPublisher transport injection with a spy.
		// This API does not send Relay; the spy is used to assert no calls (PublishAsync is never triggered).
		fx.Decorate(func(_ relaynotifier.RelayPublisher) relaynotifier.RelayPublisher {
			return testSpyRelayPublisher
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

// CASE-001: member quits normally
//
// A8 asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyMemberQuit -> testSpyMemberNotifier
//     intercepts it; assert callerPubkey + channelID + *res.ChannelMetadata (consistent with
//     switchboard-data.json fixture).
//   - Relay channel: this API does not send Relay broadcast events (by design),
//     assert testSpyRelayPublisher.Snapshot() is empty.
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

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

	// Verify the Switchboard channel: business object layer cut point; the spy receives the NotifyMemberQuit arguments
	// (callerPubkey + channelID + *res.ChannelMetadata).
	quitCalls := testSpyMemberNotifier.QuitSnapshot()
	if len(quitCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberQuit call, got %d", len(quitCalls))
	}
	call := quitCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if call.Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	// memberQuit event 1 carries the quitting member object. In CASE-001 the quitter is a regular member
	// (no mosavi_user.user_profile row -> name/avatar are empty strings).
	if call.Member.Pubkey != testCallerPubkey {
		t.Fatalf("quit member pubkey got=%s want=%s", call.Member.Pubkey, testCallerPubkey)
	}
	if call.Member.ChannelId != testChannelID {
		t.Fatalf("quit member channelId got=%s want=%s", call.Member.ChannelId, testChannelID)
	}
	if call.Member.Role != "member" {
		t.Fatalf("quit member role got=%s want=member", call.Member.Role)
	}
	if call.Member.IsHidden {
		t.Fatalf("quit member isHidden got=true want=false")
	}
	if call.Member.Name != "" || call.Member.Avatar != "" {
		t.Fatalf("quit member name/avatar got=%q/%q want empty (no mosavi_user.user_profile row)", call.Member.Name, call.Member.Avatar)
	}
	if call.Member.JoinedAt <= 0 {
		t.Fatalf("quit member joinedAt got=%d want>0", call.Member.JoinedAt)
	}
	// after quitting, member.updatedAt / metadata.updatedAt reflect the detach time and must equal the DB
	// bumped channel_members.updated_at / channels.updated_at (same-transaction NOW(), the two are equal).
	wantMemberMs := util.MemberUpdatedAtMs(t, testDB.Db, testChannelID, testCallerPubkey)
	wantChannelMs := util.ChannelUpdatedAtMs(t, testDB.Db, testChannelID)
	if call.Member.UpdatedAt != wantMemberMs {
		t.Fatalf("quit member.updatedAt got=%d want=%d (== channel_members.updated_at)", call.Member.UpdatedAt, wantMemberMs)
	}
	if call.Metadata.UpdatedAt != wantChannelMs {
		t.Fatalf("quit metadata.updatedAt got=%d want=%d (== channels.updated_at)", call.Metadata.UpdatedAt, wantChannelMs)
	}
	if call.Member.UpdatedAt != call.Metadata.UpdatedAt {
		t.Fatalf("quit member.updatedAt=%d should == metadata.updatedAt=%d (same transaction NOW())", call.Member.UpdatedAt, call.Metadata.UpdatedAt)
	}
	// Assemble quitSnapshot: {metadata, memberList} (quit-type updateMetadata
	// contract; event 1 channelId is already asserted separately via call.ChannelID).
	gotSnapshot := map[string]any{"metadata": call.Metadata, "memberList": call.MemberList}
	gotJSON, err := json.Marshal(gotSnapshot)
	if err != nil {
		t.Fatalf("marshal quit snapshot: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-001"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)

	// Verify the Relay channel: this API does not send Relay broadcast events, PublishAsync is never called.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 0 {
		t.Fatalf("expected 0 Relay PublishAsync call (quitChannel sends no Relay event), got %d", len(relayCalls))
	}

	// Quitting again takes the idempotent path: no actual change, so no subscription update is triggered.
	commits = subscriptionManager.Commits.Load()
	if status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-001"))); status != 200 {
		t.Fatalf("idempotent quit HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertCommits(t, subscriptionManager, commits, 0)
}

// CASE-002: admin quits normally (caller=admin a1)
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	caller := testAdminPubkey
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// admin quits, memberQuit member.role=admin.
	quitCalls := testSpyMemberNotifier.QuitSnapshot()
	if len(quitCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberQuit call, got %d", len(quitCalls))
	}
	if m := quitCalls[0].Member; m.Pubkey != caller || m.Role != "admin" {
		t.Fatalf("quit member got={%s,%s} want={admin a1,admin}", m.Pubkey, m.Role)
	}
}

// CASE-003: rejoin after quitting (state machine closed loop; two-phase integration CASE)
//
// step1 calls this API to quit (fixture assertions follow the CASE-003 directory); step2 uses the same engine to call API-011
// self-service join (requireApproval=false), verifying that API-013 quit does not touch is_hidden,
// rejoin is overwritten by the API-011 isHidden parameter OR the channel default_anonymous.
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	// ===== step1: caller quits (API-013)=====
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// ===== step2: API-011 caller self-service join (isHidden=false; channel default_anonymous=FALSE)=====
	joinPath := "/v1/channels/" + testChannelID + "/join"
	status2, resp2 := util.CallAPI(t, testEngine, "POST", joinPath,
		headers, []byte(`{"isHidden":false}`))
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	var joinResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(resp2, &joinResp); err != nil {
		t.Fatalf("step2 response parse failed: %v body=%s", err, string(resp2))
	}
	if joinResp.Code != 0 {
		t.Fatalf("step2 expected code=0, got %d body=%s", joinResp.Code, string(resp2))
	}

	// Reactivation assertion: left_at back to NULL; is_hidden = isHidden(false) OR default_anonymous(FALSE) = FALSE.
	var cnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members
		 WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NULL AND is_hidden=FALSE`,
		testChannelID, testCallerPubkey).Scan(&cnt); err != nil {
		t.Fatalf("step2 DB query failed: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("step2 expected caller to be reactivated (left_at IS NULL and is_hidden=FALSE), matched %d rows", cnt)
	}
}

// CASE-004: invalid channelId (not 64 HEX) -> 7400
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	// channelId="xyz" is not 64 HEX, intercepted by path validation
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", "xyz", 1)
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

// CASE-005: missing Pubkey header -> 7404
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-006: channel does not exist / disbanded - service layer + mock injection -> 7603
func TestCASE_006(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	// Before the transaction, query linkCode (for the left_info snapshot) succeeds and returns the default value. Snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("", nil)
	// The first locked liveness check in DoTx returns (nil, nil) -> service returns ChannelNotFound(7603).
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).Return(nil, nil)

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.QuitChannel(apiCtx, testChannelID, testCallerPubkey)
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

// CASE-007: caller is not in the channel (idempotent success; real PG seed + spy pusher)
//
// Idempotent success: returns code=0, no audit write / no Switchboard push / no DB change.
// Calls svc.QuitChannel directly (bypassing the controller to inject the spy pusher); testDB is real PG.
//
// This CASE does not use the fx engine; it builds its own service + local spy injection (the global
// spy from fx-decorate is only for the engine path; direct service-mock calls need a spy of the same type).
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	caseSpy := &util.MemberNotifierSpy{}
	// Use the real repo implementation + real testDB, replacing only the pusher with a spy; takes the real PG path.
	realRepo := repo.NewMemberRepository(testDB, model.Env{})
	svc := service.NewMemberService(realRepo, nil, testDB, caseSpy, relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	result, err := svc.QuitChannel(apiCtx, testChannelID, testCallerPubkey)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if result == nil || result.Metadata.ChannelId != testChannelID {
		t.Fatalf("expected metadata.channelId=%s, got %+v", testChannelID, result)
	}
	// The idempotent path does not push Switchboard.
	if got := len(caseSpy.QuitSnapshot()); got != 0 {
		t.Fatalf("expected NotifyMemberQuit not called (idempotent path), got %d", got)
	}
	// No DB change (caller still has left_at NOT NULL; no new audit).
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-008: owner calls quit -> 7624 OwnerCannotQuit
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	caller := testOwnerPubkey
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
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

// CASE-009: metadata.memberCount after-operation semantics (before 3 -> 2)
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-010: left_info snapshot written (detach; full ChannelMetadata JSONB)
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-011: permission_deny trait retained (defensive protection)
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-012: DB write failure (transaction rollback) - service layer + mock injection -> 7502
func TestCASE_012(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	// snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("linkcode01", nil)
	// Inside DoTx: liveness check OK -> caller role=member -> active (left_at IS NULL) -> UPDATE throws an error and rolls back.
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testOwnerPubkey}, nil)
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitCategory: "role", TraitType: "member"}, nil)
	mockRepo.EXPECT().GetMemberTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMember{ChannelID: testChannelID, Pubkey: testCallerPubkey, LeftAt: nil}, nil)
	mockRepo.EXPECT().DeactivateMemberTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("mock channel_members UPDATE error"))

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.QuitChannel(apiCtx, testChannelID, testCallerPubkey)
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
	_ = datatypes.JSON{}
}

// CASE-013: Switchboard dual-event trigger (service layer + mock repo + spy pusher)
//
// Verify: (1) NotifyMemberQuit is called once (caller only, correct channelId, non-empty metadata);
//
//	(2) other MemberNotifierSpy methods (Joined / Invited / Removed / AdminsAdded /
//	  AdminsRemoved) are never called (this API only triggers Quit).
//
// This CASE does not use the fx engine; it builds its own service + local spy injection (same as CASE-007).
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)

	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	// Before the transaction, query linkCode succeeds (for the left_info snapshot). Snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("linkcode01", nil)
	// Full-chain mock inside DoTx: liveness check OK -> caller role=member -> active -> detach -> delete role -> audit -> compute metadata.
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, Name: "Photography Lovers", OwnerPubkey: testOwnerPubkey}, nil)
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitCategory: "role", TraitType: "member"}, nil)
	mockRepo.EXPECT().GetMemberTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMember{ChannelID: testChannelID, Pubkey: testCallerPubkey, LeftAt: nil}, nil)
	mockRepo.EXPECT().DeactivateMemberTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	mockRepo.EXPECT().DeleteRoleTraitTypeTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	mockRepo.EXPECT().CreateAuditLogTx(gomock.Any(), gomock.Any()).Return(nil)
	mockRepo.EXPECT().CountActiveMembersTx(gomock.Any(), gomock.Any()).Return(1, nil)
	mockRepo.EXPECT().GetLinkCodeByChannelIDTx(gomock.Any(), gomock.Any()).Return("linkcode01", nil)
	// After detach, take this transaction NOW() to override the pushed updatedAt.
	mockRepo.EXPECT().NowTx(gomock.Any()).Return(time.UnixMilli(1700000000000), nil)
	// Post-transaction memberList assembly: owner+admin read back, 1 owner remaining.
	mockRepo.EXPECT().ListAdminAndOwnerMembers(gomock.Any(), gomock.Any()).
		Return([]repo.MemberWithRole{{Pubkey: testOwnerPubkey, Role: "owner", ChannelSeq: 1}}, nil)

	caseSpy := &util.MemberNotifierSpy{}
	svc := service.NewMemberService(mockRepo, nil, testDB, caseSpy, relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.QuitChannel(apiCtx, testChannelID, testCallerPubkey)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	// Assert NotifyMemberQuit is called once, with correct channelId / callerPubkey / metadata.
	quitCalls := caseSpy.QuitSnapshot()
	if len(quitCalls) != 1 {
		t.Fatalf("expected NotifyMemberQuit called 1 time, got %d", len(quitCalls))
	}
	if quitCalls[0].ChannelID != testChannelID {
		t.Fatalf("NotifyMemberQuit channelID got=%s want=%s", quitCalls[0].ChannelID, testChannelID)
	}
	if quitCalls[0].CallerPubkey != testCallerPubkey {
		t.Fatalf("NotifyMemberQuit callerPubkey got=%s want=%s", quitCalls[0].CallerPubkey, testCallerPubkey)
	}
	if quitCalls[0].Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	// Assert memberList is attached: 1 remaining owner.
	if got := len(quitCalls[0].MemberList); got != 1 {
		t.Fatalf("expected memberList 1 entry (owner), got %d", got)
	}
	if quitCalls[0].MemberList[0].Pubkey != testOwnerPubkey || quitCalls[0].MemberList[0].Role != "owner" {
		t.Fatalf("memberList[0] got=%+v want pubkey=%s role=owner", quitCalls[0].MemberList[0], testOwnerPubkey)
	}
	// Assert no other spy method was called (this API only triggers Quit).
	if got := len(caseSpy.JoinedSnapshot()); got != 0 {
		t.Fatalf("expected JoinedSnapshot empty, got %d", got)
	}
	if got := len(caseSpy.InvitedSnapshot()); got != 0 {
		t.Fatalf("expected InvitedSnapshot empty, got %d", got)
	}
	if got := len(caseSpy.RemovedSnapshot()); got != 0 {
		t.Fatalf("expected RemovedSnapshot empty, got %d", got)
	}
	if got := len(caseSpy.AdminsAddedSnapshot()); got != 0 {
		t.Fatalf("expected AdminsAddedSnapshot empty, got %d", got)
	}
	if got := len(caseSpy.AdminsRemovedSnapshot()); got != 0 {
		t.Fatalf("expected AdminsRemovedSnapshot empty, got %d", got)
	}
}

// CASE-014: E2E (CreateChannel->InviteMembers->QuitChannel; caller=m1 invitee quits)
//
// Does not preset tables such as channels; builds step by step via the APIs; calls this API after the precondition APIs all return code=0;
// Final assertions: m1 left_at is non-null + left_info is non-null + role row deleted; owner is still in.
func TestCASE_014(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	owner := testOwnerPubkey
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t, owner, "e2e")
	e2eInviteMembers(t, owner, chID, m1)

	// caller=m1 quits
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", chID, 1)
	headers := map[string]string{"Pubkey": m1}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-014")))
	if status != 200 {
		t.Fatalf("quitChannel HTTP status=%d body=%s", status, string(resp))
	}
	// Final response code=0 (weak assertion on metadata runtime fields; channelId checked for full equality against chID).
	assertQuitOK(t, resp, chID)
	// DB: m1 detached + role deleted; owner still in
	assertMemberLeftAndRoleDeleted(t, chID, m1)
	assertOwnerStillIn(t, chID, owner)
}

// CASE-015: E2E (CreateChannel->InviteMembers->permission_deny INSERT->Quit->Join->Quit)
//
// Verify the permission_deny trait is always retained across multiple quit/reactivation rounds (closed loop against bypassing mute).
// Every step has code=0; the permission_deny row count stays 1; at the end m1 role is deleted.
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	owner := testOwnerPubkey
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t, owner, "e2e-perm")
	e2eInviteMembers(t, owner, chID, m1)

	// The service INSERTs the m1 permission_deny trait (mute) directly - not via an API (no such write API).
	if _, err := testDB.Db.Exec(
		`INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
		 VALUES ($1, $2, 'permission_deny', 'mute', 1, $3)`, chID, m1, owner); err != nil {
		t.Fatalf("INSERT permission_deny trait: %v", err)
	}
	assertPermDenyCount(t, chID, m1, 1) // baseline

	quitPath := strings.Replace(apiPathTemplate, "{channelId}", chID, 1)
	quitHeaders := map[string]string{"Pubkey": m1}

	// First quit
	if status, resp := util.CallAPI(t, testEngine, apiMethod, quitPath, quitHeaders, []byte(`{}`)); status != 200 {
		t.Fatalf("quit#1 status=%d body=%s", status, string(resp))
	}
	assertMemberLeftAndRoleDeleted(t, chID, m1)
	assertPermDenyCount(t, chID, m1, 1) // permission_deny retained

	// Reactivation: API-011 JoinChannel (isHidden=false)
	if status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/join", quitHeaders, []byte(`{"isHidden":false}`)); status != 200 {
		t.Fatalf("joinChannel status=%d body=%s", status, string(resp))
	}
	assertMemberRejoinedAsMember(t, chID, m1)
	assertPermDenyCount(t, chID, m1, 1) // permission_deny still retained

	// Second quit
	status, resp := util.CallAPI(t, testEngine, apiMethod, quitPath, quitHeaders, []byte(`{}`))
	if status != 200 {
		t.Fatalf("quit#2 status=%d body=%s", status, string(resp))
	}
	assertQuitOK(t, resp, chID)
	assertMemberLeftAndRoleDeleted(t, chID, m1)
	assertPermDenyCount(t, chID, m1, 1) // permission_deny still retained
}

// CASE-016: encrypted channel round trip (NIP-44) - same data as CASE-001, verify EncryptMiddleware is transparent
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-016")), testCallerPubkey)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-016")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-016"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-017: updateMetadata memberList semantics after admin quits
//
// seed: owner + admin a1 (caller) + admin a2; mosavi_user.user_profile preset with owner / a2 profiles.
// Assert memberList = [owner, a2] (channel_seq ascending):
//   - does not include the quit a1 (the point of this case: the list refreshes immediately when the quitter is an admin)
//   - name/avatar are backfilled with real values from mosavi_user.user_profile (real values when the row exists; CASE-001 covers empty strings when no row)
func TestCASE_017(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	caller := testAdminPubkey
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-017")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	quitCalls := testSpyMemberNotifier.QuitSnapshot()
	if len(quitCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberQuit call, got %d", len(quitCalls))
	}
	call := quitCalls[0]
	gotSnapshot := map[string]any{"metadata": call.Metadata, "memberList": call.MemberList}
	gotJSON, err := json.Marshal(gotSnapshot)
	if err != nil {
		t.Fatalf("marshal quit snapshot: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-017"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)
}

// ---- E2E helpers (only for CASE-014/015 multi-API orchestration) ----

func e2eCreateChannel(t *testing.T, owner, name string) string {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST", "/v1/channels",
		map[string]string{"Pubkey": owner},
		[]byte(fmt.Sprintf(`{"metadata":{"name":%q}}`, name)))
	if status != 200 {
		t.Fatalf("createChannel status=%d body=%s", status, string(resp))
	}
	return util.LookupJSONString(t, resp, "data.metadata.channelId")
}

func e2eInviteMembers(t *testing.T, owner, chID, pubkey string) {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/members/invite",
		map[string]string{"Pubkey": owner},
		[]byte(fmt.Sprintf(`{"pubkeys":[%q],"eventList":[]}`, pubkey)))
	if status != 200 {
		t.Fatalf("inviteMembers status=%d body=%s", status, string(resp))
	}
}

// assertQuitOK checks the quitChannel response: code=0 + metadata.channelId equals chID.
func assertQuitOK(t *testing.T, resp []byte, chID string) {
	t.Helper()
	code := util.LookupJSONString(t, resp, "msg")
	if code != "Success" {
		t.Fatalf("expected msg=Success, got body=%s", string(resp))
	}
	got := util.LookupJSONString(t, resp, "data.metadata.channelId")
	if got != chID {
		t.Fatalf("metadata.channelId got=%s want=%s", got, chID)
	}
}

// assertMemberLeftAndRoleDeleted checks: member left_at is non-null + left_info is non-null; role row deleted.
func assertMemberLeftAndRoleDeleted(t *testing.T, chID, pubkey string) {
	t.Helper()
	var leftCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members
		   WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NOT NULL AND left_info IS NOT NULL`,
		chID, pubkey).Scan(&leftCnt); err != nil {
		t.Fatalf("query channel_members: %v", err)
	}
	if leftCnt != 1 {
		t.Fatalf("expected %s left_at non-null + left_info non-null (1 row), got %d rows", pubkey, leftCnt)
	}
	var roleCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role'`, chID, pubkey).Scan(&roleCnt); err != nil {
		t.Fatalf("query role trait: %v", err)
	}
	if roleCnt != 0 {
		t.Fatalf("expected %s role row to be deleted, %d rows remain", pubkey, roleCnt)
	}
}

// assertMemberRejoinedAsMember checks after reactivation: left_at is NULL + role=member trait rebuilt.
func assertMemberRejoinedAsMember(t *testing.T, chID, pubkey string) {
	t.Helper()
	var activeCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members
		   WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NULL`,
		chID, pubkey).Scan(&activeCnt); err != nil {
		t.Fatalf("query channel_members: %v", err)
	}
	if activeCnt != 1 {
		t.Fatalf("expected %s left_at IS NULL after reactivation (1 row), got %d rows", pubkey, activeCnt)
	}
	var memberCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role' AND trait_type='member'`,
		chID, pubkey).Scan(&memberCnt); err != nil {
		t.Fatalf("query member role trait: %v", err)
	}
	if memberCnt != 1 {
		t.Fatalf("expected %s role=member row to be rebuilt after reactivation (1 row), got %d rows", pubkey, memberCnt)
	}
}

// assertPermDenyCount checks the permission_deny trait row count.
func assertPermDenyCount(t *testing.T, chID, pubkey string, want int) {
	t.Helper()
	var cnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='permission_deny'`,
		chID, pubkey).Scan(&cnt); err != nil {
		t.Fatalf("query permission_deny trait: %v", err)
	}
	if cnt != want {
		t.Fatalf("expected %s permission_deny=%d rows, got %d rows", pubkey, want, cnt)
	}
}

// assertOwnerStillIn checks the owner is still in the channel (left_at IS NULL + role=owner).
func assertOwnerStillIn(t *testing.T, chID, owner string) {
	t.Helper()
	var cnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members
		   WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NULL`,
		chID, owner).Scan(&cnt); err != nil {
		t.Fatalf("query owner channel_members: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("expected owner to remain (1 row with left_at IS NULL), got %d rows", cnt)
	}
	var roleCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role' AND trait_type='owner'`,
		chID, owner).Scan(&roleCnt); err != nil {
		t.Fatalf("query owner role trait: %v", err)
	}
	if roleCnt != 1 {
		t.Fatalf("expected owner role=owner (1 row), got %d rows", roleCnt)
	}
}

// CASE-018: transferee quits voluntarily -> their pending transfer as transferee is set to expired in the same transaction
//
// Assert: transfer status=expired + resolved_at; owner_transfer notification status_info on both sides advances to expired;
// after the transaction send the expired push (NotifyTransferExpired, recipient=original owner, sender=transferee).
func TestCASE_018(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-018"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyPush.Reset()
	testSpyChannelNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey} // transferee B (member) quits the channel
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-018")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-018"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"ownerPubkey":  testOwnerPubkey,
	})

	// Expired push: the transferee leaving expires the transfer; after the transaction push to the original owner (recipient=owner, sender=transferee).
	var expired []util.TransferPushCall
	for _, c := range testSpyPush.TransferPushSnapshot() {
		if c.Kind == "expired" {
			expired = append(expired, c)
		}
	}
	if len(expired) != 1 {
		t.Fatalf("expected 1 expired push, got %d", len(expired))
	}
	if expired[0].RecipientPubkey != testOwnerPubkey || expired[0].SenderPubkey != testCallerPubkey {
		t.Fatalf("expired push wrong audience: recipient=%s sender=%s, expected owner=%s / receiver=%s",
			expired[0].RecipientPubkey, expired[0].SenderPubkey, testOwnerPubkey, testCallerPubkey)
	}
	if expired[0].ChannelID != testChannelID || expired[0].ChannelName != "Photography Lovers" {
		t.Fatalf("expired push wrong channel info: id=%s name=%s", expired[0].ChannelID, expired[0].ChannelName)
	}

	// after leaving expires the transfer, a transferOwner(expired) state-sync WS must be sent after the transaction
	// (the transfer banner of the online original owner is revoked by it). Audience = transferee + original owner, all their devices:
	// data.status=expired, targetPubkey=transferee, fromPubkey=original owner; not sent unless accepted
	// event 2 (memberList / activeMembers are both nil).
	wsCalls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(wsCalls) != 1 {
		t.Fatalf("expected 1 transferOwner(expired) WS, got %d", len(wsCalls))
	}
	ws := wsCalls[0]
	if ws.Transfer == nil || ws.Transfer.Status != modelgorm.TransferStatusExpired {
		t.Fatalf("WS status error: %+v", ws.Transfer)
	}
	if ws.FromPubkey != testOwnerPubkey || ws.Transfer.TargetPubkey != testCallerPubkey {
		t.Fatalf("WS wrong audience: fromPubkey=%s targetPubkey=%s, expected owner=%s / receiver=%s",
			ws.FromPubkey, ws.Transfer.TargetPubkey, testOwnerPubkey, testCallerPubkey)
	}
	if ws.Transfer.ChannelId != testChannelID {
		t.Fatalf("WS channelId error: %s", ws.Transfer.ChannelId)
	}
	if ws.MemberList != nil || ws.ActiveMemberPubkeys != nil {
		t.Fatalf("event 2 must not be sent when not accepted: memberList=%v activeMembers=%v", ws.MemberList, ws.ActiveMemberPubkeys)
	}
}
