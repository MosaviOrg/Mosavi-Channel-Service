package api015addadmins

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
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-015 endpoint).
// The path contains a {channelId} placeholder: the HTTP call replaces it in place with testChannelID; the audit api_path
// uses the curly-brace template verbatim, so ${apiPath} in result.sql still takes the template.
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/admins"
)

// Fixed pubkey / channelId fixtures (64-digit HEX). Consistent with the literals of data.sql in each CASE.
var (
	testChannelID    = strings.Repeat("c", 64) // channel
	testCallerPubkey = strings.Repeat("a", 64) // caller = owner
)

// Table cleanup list (written / precondition business tables in reverse, child tables first).
// system_config is a permanent global row: not cleared; TestMain loads the baseline and each CASE data.sql UPSERTs as needed.
var truncateTables = []string{
	"channel_audit_logs",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// Weak assertion rule: msg uses strip-bracket-eq - the server returns xerror.Msg with a [XX] prefix,
// fixtures write the short message, and full equality holds after stripping the prefix (this repo's xerror prefix convention).
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

// switchboardDataRules: weak assertion rules for the Switchboard channel updateMember event.
// Compares against fixture CASE-NNN/output/switchboard-data.json ({memberList} root structure corresponds to
// the inner data of the add-admin updateMember event; this scenario carries no metadata, only memberList).
//
// memberList.<idx>.joinedAt/updatedAt use timestamp:near - appointment goes through UPSERT
// keeping the original joined_at, updated_at is the transaction commit time; the DB literal is non-0, the fixture writes 0.
var switchboardDataRules = util.WeakRules{
	"memberList.0.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.0.joinedAt":  "timestamp:near",
	"memberList.0.updatedAt": "timestamp:near",
	"memberList.1.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.1.joinedAt":  "timestamp:near",
	"memberList.1.updatedAt": "timestamp:near",
}

// eventDataRules: weak assertion rules for the Relay channelAdminAdded gray text event.
// Same semantics as the API-011 / API-012 / API-014 eventDataRules: the spy is cut at the RelayPublisher transport layer
// the intercepted event is **unsigned** (pubkey/id/sig empty strings); the fixture also writes empty strings
// for exact comparison; the dynamic created_at uses the nonzero weak assertion.
var eventDataRules = util.WeakRules{
	"created_at": "nonzero",
	// the nonce tag (10 random digits, differs on every test run) uses the regex weak assertion.
	"tags.2.1": "regex:^[0-9]{10}$",
}

// Package-level shared - injected after fx assembly.
var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
	t0         time.Time
	// testSpyMemberNotifier: test-time Switchboard channel MemberNotifier
	// spy instance. fx.Decorate replaces the injected sbnotifier.MemberNotifier with this spy,
	// intercepts the arguments when service.Member.AddAdmins calls sbNotifier.NotifyAdminsAdded
	// (callerPubkey / channelID / added / members).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyRelayPublisher: test-time Relay channel RelayPublisher spy
	// instance. The interception point is at the transport layer (PublishAsync argument nostr.Event), used to verify that
	// wire structure of the channelAdminAdded gray text event built by memberNotifier_impl
	// conforms to the gray-text message Event contract.
	testSpyRelayPublisher *util.RelayPublisherSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberNotifier = &util.MemberNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	app := fxapp.NewServer(
		// replace the Switchboard channel MemberNotifier injection with a spy
		// (business object layer cut point; takes callerPubkey + added + members).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		// replace the Relay channel RelayPublisher transport injection with a spy
		// (wire layer interception point, gets the complete nostr.Event structure). memberNotifier_impl still runs
		// real implementations; after building the gray text channelAdminAdded event, all call this spy
		// PublishAsync and are recorded.
		fx.Decorate(func(_ relaynotifier.RelayPublisher) relaynotifier.RelayPublisher {
			return testSpyRelayPublisher
		}),
		// replace the injected NameResolver with a deterministic derived-name stub, so that the username/operatorUsername
		// of the gray text event content can be asserted predictably.
		fx.Decorate(func(_ relaynotifier.NameResolver) relaynotifier.NameResolver {
			return util.NameStub
		}),
		fx.Populate(&testEngine, &testDB),
		fx.NopLogger,
	)
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}
	// indexes (uniqueIndex tag + createIndexes) and the system_config baseline (id=1, member_limit 19999,
	// admin_limit 10) are all created uniformly by the AutoMigrate flow of infra/db.go, no manual creation here.
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func caseDir(id string) string { return "./" + id }

// reqPath replaces {channelId} in the template in place with the actual channel ID.
func reqPath() string {
	return strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
}

// resultVars provides closed variables for result.sql (caller / audit api_path template).
func resultVars() map[string]string {
	return map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	}
}

// restoreSystemConfig resets system_config to the AutoMigrate baseline (member_limit 19999 / admin_limit 10).
// data.sql of CASE-006/013 uses DO UPDATE to lower the threshold (admin_limit=2) to test the limit; system_config is a global
// singleton, not cleaned by truncate, so after lowering it would pollute later test packages in the shared DB (such as the large-capacity E2E of API-024). So reset after use.
func restoreSystemConfig() {
	_, _ = testDB.Db.Exec(`UPDATE system_config SET member_limit = 19999, admin_limit = 10 WHERE id = 1`)
}

// runIntegration does not abstract business assertions, it only removes pure boilerplate repetition between CASEs (truncate->seed->call->assert).
func runIntegration(t *testing.T, id string, headers map[string]string) {
	t.Helper()
	t.Cleanup(restoreSystemConfig) // undo the data.sql changes to the global system_config, to avoid polluting later packages
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	status, resp := util.CallAPI(t, testEngine, apiMethod, reqPath(),
		headers, util.LoadRequest(t, caseDir(id)))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir(id), resultVars())
}

func ownerHeaders() map[string]string { return map[string]string{"pubkey": testCallerPubkey} }

// runIntegrationEncrypted follows the same flow as runIntegration, but goes through the encrypted channel (request body encrypted + response decrypted).
// Reuses the same CASE data: verifies EncryptMiddleware is transparent to a normal business round trip.
func runIntegrationEncrypted(t *testing.T, id string, headers map[string]string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, reqPath(),
		headers, util.LoadRequest(t, caseDir(id)), testCallerPubkey)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir(id), resultVars())
}

// CASE-001: owner appoints normally (m1/m2 active and non-stealth)
//
// A5 asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyAdminsAdded -> testSpyMemberNotifier
//     intercepts it; assert callerPubkey + added + members (compared with the switchboard-data.json
//     fixture, corresponding to the inner data={memberList} of the updateMember event).
//   - Relay channel: transport layer interception point, the gray text built by memberNotifier_impl
//     the channelAdminAdded event is intercepted by testSpyRelayPublisher; assert the wire
//     structure (kind=4001 / tags / content.type=channelAdminAdded).
//     Audience = 1 per appointed member (m1 + m2, 2 in total; by contract "service sends only 1
//     all-member event, the client picks the template by p tag + role", the service does not split events by 3 perspectives).
func TestCASE_001(t *testing.T) {
	t.Cleanup(restoreSystemConfig)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	before := nostr.Now()
	status, resp := util.CallAPI(t, testEngine, apiMethod, reqPath(),
		ownerHeaders(), util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), resultVars())

	// Verify Switchboard channel data: business object layer interception point, the spy gets callerPubkey /
	// added / members, compared with the switchboard-data.json fixture.
	addedCalls := testSpyMemberNotifier.AdminsAddedSnapshot()
	if len(addedCalls) != 1 {
		t.Fatalf("expected 1 NotifyAdminsAdded call, got %d", len(addedCalls))
	}
	call := addedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if len(call.Added) != 2 {
		t.Fatalf("expected 2 added pubkeys, got %d", len(call.Added))
	}
	if len(call.Members) != 2 {
		t.Fatalf("expected 2 members in NotifyAdminsAdded call, got %d", len(call.Members))
	}
	// Compare the inner structure of the switchboard wire data ({memberList}), same semantics as the
	// add-admin updateMember event data.
	sbWire := struct {
		MemberList any `json:"memberList"`
	}{
		MemberList: call.Members,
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

	// Verify Relay channel data: transport layer interception point, the spy gets what memberNotifier_impl
	// the built gray text channelAdminAdded event; a single p=channelID (info does not carry
	// per-target pubkey, one for the whole batch), compared with the event.json fixture.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call (channelAdminAdded), got %d", len(relayCalls))
	}
	// the gray text event createdAt should be the current time +1s
	for _, grayEv := range relayCalls {
		if grayEv.Event.Kind == 4001 {
			util.AssertGrayEventCreatedAt(t, grayEv.Event, before, nostr.Now())
		}
	}
	gotEventJSON, err := json.Marshal(relayCalls[0].Event)
	if err != nil {
		t.Fatalf("marshal nostr.Event: %v", err)
	}
	expectedEventJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-001"), "output", "event.json"))
	if err != nil {
		t.Fatalf("read event.json: %v", err)
	}
	util.AssertResponseBody(t, gotEventJSON, expectedEventJSON, eventDataRules, t0)
}

// CASE-002: batch (1 success + 1 already not in the channel)
func TestCASE_002(t *testing.T) { runIntegration(t, "CASE-002", ownerHeaders()) }

// CASE-003: non-owner call (admin) -> 7604
func TestCASE_003(t *testing.T) { runIntegration(t, "CASE-003", ownerHeaders()) }

// CASE-004: list empty after filtering -> 7606
func TestCASE_004(t *testing.T) { runIntegration(t, "CASE-004", ownerHeaders()) }

// CASE-005: contains a stealth member (whole batch rejected) -> 7630
func TestCASE_005(t *testing.T) { runIntegration(t, "CASE-005", ownerHeaders()) }

// CASE-006: strictly > limit -> 7631
func TestCASE_006(t *testing.T) { runIntegration(t, "CASE-006", ownerHeaders()) }

// CASE-007: pubkeys is empty -> 7400
func TestCASE_007(t *testing.T) { runIntegration(t, "CASE-007", ownerHeaders()) }

// CASE-008: pubkeys element invalid -> 7400
func TestCASE_008(t *testing.T) { runIntegration(t, "CASE-008", ownerHeaders()) }

// CASE-009: missing Pubkey header -> 7404
func TestCASE_009(t *testing.T) { runIntegration(t, "CASE-009", map[string]string{}) }

// CASE-010: channel does not exist / disbanded -> 7603 (integration: channel not seeded, GetActiveChannel returns nil)
func TestCASE_010(t *testing.T) { runIntegration(t, "CASE-010", ownerHeaders()) }

// CASE-011: DB write failure (transaction rollback) -> 7502 (service-mock: UpsertRoleTraitTx throws an error)
func TestCASE_011(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	m1 := strings.Repeat("1", 64)
	ownerLevel := 0
	// The whole flow is inside the transaction: mock all Tx read variants (DoTx injects the tx of the real testDB, the mock ignores the tx argument).
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), testChannelID).
		Return(&modelgorm.Channel{ID: testChannelID}, nil)
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), testChannelID, testCallerPubkey).
		Return(&modelgorm.ChannelMemberTrait{TraitType: "owner", TraitLevel: &ownerLevel}, nil)
	mockRepo.EXPECT().ListMembersTx(gomock.Any(), testChannelID, gomock.Any()).
		Return(map[string]*modelgorm.ChannelMember{m1: {Pubkey: m1}}, nil)
	mockRepo.EXPECT().ListRoleTraitsTx(gomock.Any(), testChannelID, gomock.Any()).
		Return(map[string]*modelgorm.ChannelMemberTrait{}, nil)
	mockRepo.EXPECT().GetSystemConfigTx(gomock.Any()).
		Return(&modelgorm.SystemConfig{AdminLimit: 10}, nil)
	mockRepo.EXPECT().CountAdminsTx(gomock.Any(), testChannelID).Return(0, nil)
	mockRepo.EXPECT().UpsertRoleTraitTx(gomock.Any(), gomock.Any()).
		Return(errors.New("channel_member_traits UPSERT error"))

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, nil, nil, nil, nil, nil, nil, model.Env{})
	_, err := svc.AddAdmins(apicontext.New(), testChannelID,
		req.AddAdminsParams{Pubkeys: []string{m1}}, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-012: pubkeys contains the owner itself (whole batch rejected) -> 7632
func TestCASE_012(t *testing.T) { runIntegration(t, "CASE-012", ownerHeaders()) }

// CASE-013: pubkeys contains an existing admin (silently dropped) -> code=0
func TestCASE_013(t *testing.T) { runIntegration(t, "CASE-013", ownerHeaders()) }

// CASE-014: E2E create group -> add members -> appoint (no preset tables, all built via APIs)
func TestCASE_014(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t)
	e2eInviteMembers(t, chID, m1)

	status, resp := util.CallAPI(t, testEngine, apiMethod,
		strings.Replace(apiPathTemplate, "{channelId}", chID, 1),
		ownerHeaders(), []byte(fmt.Sprintf(`{"pubkeys":[%q]}`, m1)))
	if status != 200 {
		t.Fatalf("addAdmins HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-014")), weakRules, t0)
	assertIsAdmin(t, chID, m1)
}

// CASE-015: E2E create -> add members -> appoint -> remove -> appoint again (verify re-appointment after removal works, role restored)
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t)
	e2eInviteMembers(t, chID, m1)
	body := []byte(fmt.Sprintf(`{"pubkeys":[%q]}`, m1))

	// First appointment
	if status, resp := util.CallAPI(t, testEngine, apiMethod,
		strings.Replace(apiPathTemplate, "{channelId}", chID, 1), ownerHeaders(), body); status != 200 {
		t.Fatalf("addAdmins#1 status=%d body=%s", status, string(resp))
	}
	assertIsAdmin(t, chID, m1)

	// Remove admins
	if status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/admins/remove", ownerHeaders(), body); status != 200 {
		t.Fatalf("removeAdmins status=%d body=%s", status, string(resp))
	}

	// Appoint again
	status, resp := util.CallAPI(t, testEngine, apiMethod,
		strings.Replace(apiPathTemplate, "{channelId}", chID, 1), ownerHeaders(), body)
	if status != 200 {
		t.Fatalf("addAdmins#2 status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-015")), weakRules, t0)
	assertIsAdmin(t, chID, m1)
}

// CASE-016: encrypted channel round trip (NIP-44) - same data as CASE-001, verify request decryption + response encryption are transparent.
func TestCASE_016(t *testing.T) { runIntegrationEncrypted(t, "CASE-016", ownerHeaders()) }

// ---- E2E helpers (only for CASE-014/015 multi-API orchestration) ----

func e2eCreateChannel(t *testing.T) string {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST", "/v1/channels",
		ownerHeaders(), []byte(`{"metadata":{"name":"e2e"}}`))
	if status != 200 {
		t.Fatalf("createChannel status=%d body=%s", status, string(resp))
	}
	return util.LookupJSONString(t, resp, "data.metadata.channelId")
}

func e2eInviteMembers(t *testing.T, chID, pubkey string) {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/members/invite",
		ownerHeaders(), []byte(fmt.Sprintf(`{"pubkeys":[%q],"eventList":[]}`, pubkey)))
	if status != 200 {
		t.Fatalf("inviteMembers status=%d body=%s", status, string(resp))
	}
}

func assertIsAdmin(t *testing.T, chID, pubkey string) {
	t.Helper()
	var cnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role'
		     AND trait_type='admin' AND trait_level=1`, chID, pubkey).Scan(&cnt); err != nil {
		t.Fatalf("query admin trait: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("expected %s to be admin (1 row), got %d rows", pubkey, cnt)
	}
	// The old member role row must be deleted (one role per person).
	var memberCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role' AND trait_type='member'`,
		chID, pubkey).Scan(&memberCnt); err != nil {
		t.Fatalf("query member trait: %v", err)
	}
	if memberCnt != 0 {
		t.Fatalf("expected %s old member role row to be deleted, %d rows remain", pubkey, memberCnt)
	}
}
