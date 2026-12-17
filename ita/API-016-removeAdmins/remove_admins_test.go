package api016removeadmins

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

// Business constants (API-016 endpoint). The path contains a {channelId} placeholder: the HTTP call replaces it in place,
// the audit api_path uses the curly-brace template verbatim, ${apiPath} in result.sql takes the template.
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/admins/remove"
)

// Fixed pubkey / channelId fixtures (64 HEX), consistent with the literals in each CASE data.sql.
var (
	testChannelID    = strings.Repeat("c", 64) // channel
	testCallerPubkey = strings.Repeat("a", 64) // caller = owner
)

// Table cleanup list (written / precondition business tables in reverse, child tables first).
var truncateTables = []string{
	"channel_audit_logs",
	"channel_member_traits",
	"channel_members",
	"channels",
}

// msg uses strip-bracket-eq (the server returns xerror.Msg with a [XX] prefix, fixtures write the short message).
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

// switchboardDataRules: weak assertion rules for the Switchboard channel updateMember event.
// Compares against fixture CASE-NNN/output/switchboard-data.json ({memberList} root structure corresponds to
// the inner data of the remove-admin updateMember event; this scenario carries no metadata, only memberList).
//
// memberList.<idx>.joinedAt/updatedAt use timestamp:near - dismissal does not touch the channel_members row,
// joined_at keeps its original value, updated_at is the DB literal, the fixture writes 0.
var switchboardDataRules = util.WeakRules{
	"memberList.0.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.0.joinedAt":  "timestamp:near",
	"memberList.0.updatedAt": "timestamp:near",
	"memberList.1.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.1.joinedAt":  "timestamp:near",
	"memberList.1.updatedAt": "timestamp:near",
}

// eventDataRules: weak assertion rules for the Relay channelAdminRemoved gray text event.
// Same semantics as the API-011 / API-012 / API-014 / API-015 eventDataRules: the spy is cut at the RelayPublisher transport layer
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
	// intercepts the arguments when service.Member.RemoveAdmins calls sbNotifier.NotifyAdminsRemoved
	// (callerPubkey / channelID / removed / members).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyRelayPublisher: test-time Relay channel RelayPublisher spy
	// instance. The interception point is at the transport layer (PublishAsync argument nostr.Event), used to verify that
	// wire structure of the channelAdminRemoved gray text event built by memberNotifier_impl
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
		// (business object layer cut point; takes callerPubkey + removed + members).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		// replace the Relay channel RelayPublisher transport injection with a spy
		// (wire layer interception point, gets the complete nostr.Event structure). memberNotifier_impl still runs
		// real implementations; after building the gray text channelAdminRemoved event, all call this spy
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
	// The unique indexes are created uniformly by AutoMigrate of infra/db.go (uniqueIndex tag),
	// no manual creation here.
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func caseDir(id string) string { return "./" + id }

func reqPath() string {
	return strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
}

func resultVars() map[string]string {
	return map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	}
}

func runIntegration(t *testing.T, id string, headers map[string]string) {
	t.Helper()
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

// runIntegrationEncrypted follows the same flow as runIntegration, but goes through the encrypted channel (request body encrypted + response decrypted).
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

func ownerHeaders() map[string]string { return map[string]string{"pubkey": testCallerPubkey} }

// CASE-001: owner dismisses a1/a2 normally
//
// A6 asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyAdminsRemoved -> testSpyMemberNotifier
//     intercepts it; assert callerPubkey + removed + members (compared with the switchboard-data.json
//     fixture, corresponding to the inner data={memberList} of the updateMember event).
//   - Relay channel: transport layer interception point, the gray text built by memberNotifier_impl
//     the channelAdminRemoved event is intercepted by testSpyRelayPublisher; assert the wire
//     structure (kind=4001 / tags / content.type=channelAdminRemoved).
//     Audience = 1 per dismissed member (a1 + a2, 2 in total; by contract "service sends only 1
//     all-member event, the client picks the template by p tag + role", the service does not split events by 3 perspectives).
func TestCASE_001(t *testing.T) {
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
	// removed / members, compared with the switchboard-data.json fixture.
	removedCalls := testSpyMemberNotifier.AdminsRemovedSnapshot()
	if len(removedCalls) != 1 {
		t.Fatalf("expected 1 NotifyAdminsRemoved call, got %d", len(removedCalls))
	}
	call := removedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if len(call.Removed) != 2 {
		t.Fatalf("expected 2 removed pubkeys, got %d", len(call.Removed))
	}
	if len(call.Members) != 2 {
		t.Fatalf("expected 2 members in NotifyAdminsRemoved call, got %d", len(call.Members))
	}
	// Compare the inner structure of the switchboard wire data ({memberList}), same semantics as the
	// remove-admin updateMember event data.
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
	// the built gray text channelAdminRemoved event; a single p=channelID (info does not carry
	// per-target pubkey, one for the whole batch), compared with the event.json fixture.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call (channelAdminRemoved), got %d", len(relayCalls))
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

// CASE-004: list empty after filtering (all already left / non-admin) -> 7606
func TestCASE_004(t *testing.T) { runIntegration(t, "CASE-004", ownerHeaders()) }

// CASE-005: pubkeys is empty -> 7400
func TestCASE_005(t *testing.T) { runIntegration(t, "CASE-005", ownerHeaders()) }

// CASE-006: pubkeys element invalid -> 7400
func TestCASE_006(t *testing.T) { runIntegration(t, "CASE-006", ownerHeaders()) }

// CASE-007: missing Pubkey header -> 7404
func TestCASE_007(t *testing.T) { runIntegration(t, "CASE-007", map[string]string{}) }

// CASE-008: channel does not exist / disbanded -> 7603 (integration: channel not seeded)
func TestCASE_008(t *testing.T) { runIntegration(t, "CASE-008", ownerHeaders()) }

// CASE-009: DB write failure (transaction rollback) -> 7502 (service-mock: UpsertRoleTraitTx throws an error)
func TestCASE_009(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	a1 := strings.Repeat("1", 64)
	ownerLevel := 0
	adminLevel := 1
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), testChannelID).
		Return(&modelgorm.Channel{ID: testChannelID}, nil)
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), testChannelID, testCallerPubkey).
		Return(&modelgorm.ChannelMemberTrait{TraitType: "owner", TraitLevel: &ownerLevel}, nil)
	mockRepo.EXPECT().ListMembersTx(gomock.Any(), testChannelID, gomock.Any()).
		Return(map[string]*modelgorm.ChannelMember{a1: {Pubkey: a1}}, nil)
	mockRepo.EXPECT().ListRoleTraitsTx(gomock.Any(), testChannelID, gomock.Any()).
		Return(map[string]*modelgorm.ChannelMemberTrait{a1: {Pubkey: a1, TraitType: "admin", TraitLevel: &adminLevel}}, nil)
	mockRepo.EXPECT().UpsertRoleTraitTx(gomock.Any(), gomock.Any()).
		Return(errors.New("channel_member_traits UPSERT error"))

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, nil, nil, nil, nil, nil, nil, model.Env{})
	_, err := svc.RemoveAdmins(apicontext.New(), testChannelID,
		req.RemoveAdminsParams{Pubkeys: []string{a1}}, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-010: dismissal targets include a non-admin (1 admin + 1 member) -> code=0, a1 demoted, m1 goes to failed
func TestCASE_010(t *testing.T) { runIntegration(t, "CASE-010", ownerHeaders()) }

// CASE-011: E2E create -> invite -> appoint -> dismiss
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t)
	e2eInviteMembers(t, chID, m1)
	e2eAddAdmins(t, chID, m1)

	status, resp := e2eRemoveAdmins(t, chID, m1)
	if status != 200 {
		t.Fatalf("removeAdmins HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	assertIsMember(t, chID, m1)
}

// CASE-012: E2E appoint -> dismiss -> appoint -> dismiss (idempotent repeat)
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t)
	e2eInviteMembers(t, chID, m1)
	e2eAddAdmins(t, chID, m1)
	if status, resp := e2eRemoveAdmins(t, chID, m1); status != 200 {
		t.Fatalf("removeAdmins#1 status=%d body=%s", status, string(resp))
	}
	e2eAddAdmins(t, chID, m1)

	status, resp := e2eRemoveAdmins(t, chID, m1)
	if status != 200 {
		t.Fatalf("removeAdmins#2 status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	assertIsMember(t, chID, m1)
}

// CASE-013: E2E appoint -> member leaves -> dismiss (target already not in the channel -> 7606)
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	m1 := strings.Repeat("1", 64)

	chID := e2eCreateChannel(t)
	e2eInviteMembers(t, chID, m1)
	e2eAddAdmins(t, chID, m1)
	// owner leaves on behalf (this service has no self-quit API): RemoveMembers sets left_at + deletes role
	if status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/members/remove", ownerHeaders(),
		[]byte(fmt.Sprintf(`{"pubkeys":[%q]}`, m1))); status != 200 {
		t.Fatalf("removeMembers status=%d body=%s", status, string(resp))
	}

	status, resp := e2eRemoveAdmins(t, chID, m1)
	if status != 200 {
		t.Fatalf("removeAdmins HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
}

// CASE-014: encrypted channel round trip (NIP-44) - same data as CASE-001, verify request decryption + response encryption are transparent.
func TestCASE_014(t *testing.T) { runIntegrationEncrypted(t, "CASE-014", ownerHeaders()) }

// ---- E2E helpers (only for CASE-011~013 multi-API orchestration) ----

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
	if status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/members/invite", ownerHeaders(),
		[]byte(fmt.Sprintf(`{"pubkeys":[%q],"eventList":[]}`, pubkey))); status != 200 {
		t.Fatalf("inviteMembers status=%d body=%s", status, string(resp))
	}
}

func e2eAddAdmins(t *testing.T, chID, pubkey string) {
	t.Helper()
	if status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/admins", ownerHeaders(),
		[]byte(fmt.Sprintf(`{"pubkeys":[%q]}`, pubkey))); status != 200 {
		t.Fatalf("addAdmins status=%d body=%s", status, string(resp))
	}
}

func e2eRemoveAdmins(t *testing.T, chID, pubkey string) (int, []byte) {
	t.Helper()
	return util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+"/admins/remove", ownerHeaders(),
		[]byte(fmt.Sprintf(`{"pubkeys":[%q]}`, pubkey)))
}

func assertIsMember(t *testing.T, chID, pubkey string) {
	t.Helper()
	var cnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role'
		     AND trait_type='member' AND trait_level=2`, chID, pubkey).Scan(&cnt); err != nil {
		t.Fatalf("query member trait: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("expected %s to be member (1 row), got %d rows", pubkey, cnt)
	}
	var adminCnt int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND pubkey=$2 AND trait_category='role' AND trait_type='admin'`,
		chID, pubkey).Scan(&adminCnt); err != nil {
		t.Fatalf("query admin trait: %v", err)
	}
	if adminCnt != 0 {
		t.Fatalf("expected %s old admin role row to be deleted, %d rows remain", pubkey, adminCnt)
	}
}
