package api014removemembers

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
	"gorm.io/datatypes"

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

// Business constants (API-014 endpoint; channelId is a path parameter)
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/members/remove"
	// Preset channel ID (64 HEX), same in each CASE input/data.sql
	testChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	// Caller pubkey (default owner; for CASE-003/005/007 where the caller is not owner, use the corresponding admin/member literal)
	testCallerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
)

// Table cleanup list (reverse of the write steps: audit_logs <- traits <- members <- channels)
// channel_invite_links is not on this API write path, but the metadata consistency read reads it;
// when running in batch, rows left by other packages make the response linkCode non-empty, so it must be cleaned too.
var truncateTables = []string{
	"channel_audit_logs",
	"channel_invite_links",
	"channel_member_traits",
	"channel_members",
	"channel_transfers",     // test case for transfer expiry linked to transferee removal
	"channel_notifications", // transfer notifications for both sides
	"channels",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
}

// Weak assertion rules:
//   - succeeded / failed[].pubkey/reason set equality ignoring order - the dev-test-gen weakRules translation table
//     has no set-equality DSL, AssertResponseBody defaults to full equality by array index position, so the fixture is written in the order the server actually
//     produces (the implementation iterates in input order).
//   - msg on error paths uses strip-bracket-eq (the implementation xerror.Msg has a `[XX-NNN]` prefix; the fixture writes the
//     short message, and ita/util/AssertResponseBody strips the prefix before comparing).
var weakRules = util.WeakRules{
	"data.metadata.createdAt": "timestamp:near",
	"data.metadata.updatedAt": "timestamp:near",
	"msg":                     "strip-bracket-eq",
}

// switchboardDataRules: weak assertion rules for Switchboard channel event 2 (updateMetadata).
// Compares against fixture CASE-NNN/output/switchboard-data.json ({metadata, memberList}
// root structure corresponds to the inner data of the removal updateMetadata event (event 2); memberList is the
// post-operation owner+admin list attached).
//
// metadata.linkCode uses regex:^(.{10,})?$ (accepts an empty string + a string of length >=10),
// to avoid literal linkCode differences across CASE seeds; same semantics as API-012.
var switchboardDataRules = util.WeakRules{
	"metadata.channelId":     "regex:^[0-9a-f]{64}$",
	"metadata.linkCode":      "regex:^(.{10,})?$",
	"metadata.createdAt":     "timestamp:near",
	"metadata.updatedAt":     "timestamp:near",
	"memberList.*.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.*.joinedAt":  "timestamp:near",
	"memberList.*.updatedAt": "timestamp:near",
}

// eventDataRules: weak assertion rules for the Relay channelMemberRemoved gray text event.
// Same semantics as the API-011 / API-012 eventDataRules: the spy is cut at the RelayPublisher transport layer and intercepts
// **unsigned** events (pubkey/id/sig are empty strings); the fixture also writes empty strings for full-equality comparison;
// the dynamic created_at uses a nonzero weak assertion.
var eventDataRules = util.WeakRules{
	"created_at": "nonzero",
	// the nonce tag (10 random digits, differs on every test run) uses the regex weak assertion.
	"tags.2.1": "regex:^[0-9]{10}$",
}

// Package-level shared - injected after fx assembly
var (
	testEngine          *gin.Engine
	testDB              *infra.ChannelClient
	subscriptionManager *subscription.Manager
	t0                  time.Time
	// testSpyMemberNotifier: test-time Switchboard channel MemberNotifier
	// spy instance. fx.Decorate replaces the injected sbnotifier.MemberNotifier with this spy,
	// intercepts the arguments when service.Member.RemoveMembers calls sbNotifier.NotifyMembersRemoved
	// (callerPubkey / channelID / removed / metadata).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyRelayPublisher: test-time Relay channel RelayPublisher spy
	// instance. The interception point is at the transport layer (PublishAsync argument nostr.Event), used to verify that
	// wire structure of the channelMemberRemoved gray text event built by memberNotifier_impl
	// conforms to the gray-text message Event contract.
	testSpyRelayPublisher *util.RelayPublisherSpy
	// testSpyPush: Push channel TransferPushNotifier spy: when removing the transferee expires a pending
	// transfer, the expired push (NotifyTransferExpired) is sent after the transaction; this spy intercepts it for assertions.
	testSpyPush *util.TransferPushNotifierSpy
	// testSpyChannelNotifier: Switchboard channel ChannelNotifier spy: when removing the transferee
	// expires the transfer, a transferOwner(expired) state-sync WS is sent after the transaction (NotifyOwnerTransferred,
	// newly injected transferSbNotifier in Member); this spy intercepts it for assertions.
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
		// replace the Switchboard channel MemberNotifier injection with a spy
		// (business object layer cut point; takes callerPubkey + removed + metadata).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		// replace the Relay channel RelayPublisher transport injection with a spy
		// (wire layer interception point, gets the complete nostr.Event structure). memberNotifier_impl still runs
		// real implementations; after building the gray text channelMemberRemoved event, all call this spy
		// PublishAsync and are recorded.
		fx.Decorate(func(_ relaynotifier.RelayPublisher) relaynotifier.RelayPublisher {
			return testSpyRelayPublisher
		}),
		// replace the injected NameResolver with a deterministic derived-name stub, so that the username/operatorUsername
		// of the gray text event content can be asserted predictably.
		fx.Decorate(func(_ relaynotifier.NameResolver) relaynotifier.NameResolver {
			return util.NameStub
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

// CASE-001: owner removes a member normally
//
// A4 asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyMembersRemoved -> testSpyMemberNotifier
//     intercepts it; assert callerPubkey + removed + metadata (compared with the switchboard-data.json
//     fixture, corresponding to the inner data of event 2 updateMetadata).
//   - Relay channel: transport layer interception point, the gray text built by memberNotifier_impl
//     the channelMemberRemoved event is intercepted by testSpyRelayPublisher; assert the wire
//     structure (kind=4001 / tags / content.type=channelMemberRemoved).
//     Audience = all channel members (owner, 1 person; m1 is already detached so naturally not included) + the removed member (m1, 1 person),
//     2 in total; compare one by one: same content, different p tags.
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	before := nostr.Now()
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

	// Verify Switchboard channel data: business object layer interception point, the spy gets callerPubkey /
	// removed / metadata, compared with the switchboard-data.json fixture.
	removedCalls := testSpyMemberNotifier.RemovedSnapshot()
	if len(removedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMembersRemoved call, got %d", len(removedCalls))
	}
	call := removedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if call.Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	if len(call.Removed) != 1 {
		t.Fatalf("expected 1 removed pubkey, got %d", len(call.Removed))
	}
	// removeMember event 1 carries the removed member object. CASE-001 removes 1 regular
	// member (no mosavi_user.user_profile row -> name/avatar are empty strings).
	if len(call.RemovedMembers) != 1 {
		t.Fatalf("expected 1 removed member object, got %d", len(call.RemovedMembers))
	}
	rm := call.RemovedMembers[0]
	if rm.Pubkey != call.Removed[0] {
		t.Fatalf("removed member pubkey got=%s want=%s", rm.Pubkey, call.Removed[0])
	}
	if rm.ChannelId != testChannelID {
		t.Fatalf("removed member channelId got=%s want=%s", rm.ChannelId, testChannelID)
	}
	if rm.Role != "member" {
		t.Fatalf("removed member role got=%s want=member", rm.Role)
	}
	if rm.IsHidden {
		t.Fatalf("removed member isHidden got=true want=false")
	}
	if rm.Name != "" || rm.Avatar != "" {
		t.Fatalf("removed member name/avatar got=%q/%q want empty (no mosavi_user.user_profile row)", rm.Name, rm.Avatar)
	}
	if rm.JoinedAt <= 0 {
		t.Fatalf("removed member joinedAt got=%d want>0", rm.JoinedAt)
	}
	// after removal, member.updatedAt / metadata.updatedAt reflect the detach time and must equal the DB
	// bumped channel_members.updated_at / channels.updated_at (same-transaction NOW(), the two are equal).
	wantMemberMs := util.MemberUpdatedAtMs(t, testDB.Db, testChannelID, rm.Pubkey)
	wantChannelMs := util.ChannelUpdatedAtMs(t, testDB.Db, testChannelID)
	if rm.UpdatedAt != wantMemberMs {
		t.Fatalf("removed member.updatedAt got=%d want=%d (== channel_members.updated_at)", rm.UpdatedAt, wantMemberMs)
	}
	if call.Metadata.UpdatedAt != wantChannelMs {
		t.Fatalf("removed metadata.updatedAt got=%d want=%d (== channels.updated_at)", call.Metadata.UpdatedAt, wantChannelMs)
	}
	if rm.UpdatedAt != call.Metadata.UpdatedAt {
		t.Fatalf("removed member.updatedAt=%d should == metadata.updatedAt=%d (same transaction NOW())", rm.UpdatedAt, call.Metadata.UpdatedAt)
	}
	// Compare the inner structure of the switchboard wire data ({metadata, memberList}), same semantics as the
	// removal updateMetadata event 2 data (attached
	// post-operation owner+admin memberList).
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
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-001"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)

	// Verify Relay channel data: transport layer interception point, the spy gets what memberNotifier_impl
	// the built gray text channelMemberRemoved event; a single p=channelID,
	// the message branches (operator / removed oneself / other members) are distinguished by the client from its own identity + its message lookup table.
	relayCalls := testSpyRelayPublisher.Snapshot()
	// Expect 1 channelMemberRemoved (single p=channelID).
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call (channelMemberRemoved), got %d", len(relayCalls))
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

// assertRemoveGrayCase runs one removal case, asserting response / SQL / Relay gray text
// content.info of channelMemberRemoved (username / allAnonymous
// aggregated by the removed members is_hidden). Switchboard only verifies the call exists + the removed count.
func assertRemoveGrayCase(t *testing.T, caseID string, wantRemoved int) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(caseID))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir(caseID)))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(caseID)), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir(caseID), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	removedCalls := testSpyMemberNotifier.RemovedSnapshot()
	if len(removedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMembersRemoved call, got %d", len(removedCalls))
	}
	if got := len(removedCalls[0].Removed); got != wantRemoved {
		t.Fatalf("removed length got=%d want=%d", got, wantRemoved)
	}

	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call (channelMemberRemoved), got %d", len(relayCalls))
	}
	gotEventJSON, err := json.Marshal(relayCalls[0].Event)
	if err != nil {
		t.Fatalf("marshal nostr.Event: %v", err)
	}
	expectedEventJSON, err := os.ReadFile(filepath.Join(caseDir(caseID), "output", "event.json"))
	if err != nil {
		t.Fatalf("read event.json: %v", err)
	}
	util.AssertResponseBody(t, gotEventJSON, expectedEventJSON, eventDataRules, t0)
}

// CASE-020: owner removes 2 fully stealth members -> allAnonymous=true / username=""
func TestCASE_020(t *testing.T) { assertRemoveGrayCase(t, "CASE-020", 2) }

// CASE-021: owner removes 1 stealth + 1 non-stealth -> allAnonymous=false / username=first non-stealth member
func TestCASE_021(t *testing.T) { assertRemoveGrayCase(t, "CASE-021", 2) }

// CASE-002: owner removes an admin
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-003: admin removes a member (caller=admin a1)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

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

// CASE-004: batch (1 success + 1 already not in the channel)
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-005: admin tries to remove an admin (caller=admin a1, target=admin a2)
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	caller := "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-006: remove oneself (owner pubkey appears in pubkeys)
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-007: regular member calls (insufficient permission, caller=member m2)
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	caller := "c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5"
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": caller}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	util.AssertCommits(t, subscriptionManager, commits, 0) // insufficient permission, transaction not committed
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": caller,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-008: pubkeys is empty
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))
	testSpyMemberNotifier.Reset()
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-009: pubkeys element invalid (not 64 HEX)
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

// CASE-010: missing Pubkey header
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{}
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

// CASE-011: channel does not exist / disbanded - service layer + mock injection -> 7603
func TestCASE_011(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	// Before the transaction, query linkCode succeeds (returns a non-nil literal per the business precondition flow). Snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("", nil)
	// The first locked liveness check in DoTx returns (nil, nil) -> service returns ChannelNotFound(7603).
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).Return(nil, nil)

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.RemoveMembers(apiCtx, testChannelID, req.RemoveMembersParams{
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

// CASE-012: DB write failure (transaction rollback) - service layer + mock injection -> 7502
func TestCASE_012(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)
	// snapshot memberCount is always 0, CountActiveMembers is no longer queried.
	mockRepo.EXPECT().GetLinkCodeByChannelID(gomock.Any(), gomock.Any()).Return("linkcode01", nil)
	// Inside DoTx: liveness check OK -> caller role=owner -> target classification (m1=member valid) -> UPDATE throws an error and rolls back.
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), gomock.Any()).
		Return(&modelgorm.Channel{ID: testChannelID, OwnerPubkey: testCallerPubkey}, nil)
	ownerLevel := 0 // LoadActiveChannelAndRequireRole compares numeric values, the mock must fill trait_level
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&modelgorm.ChannelMemberTrait{TraitCategory: "role", TraitType: "owner", TraitLevel: &ownerLevel}, nil)
	mockRepo.EXPECT().ListMembersTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(map[string]*modelgorm.ChannelMember{
			"cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc": {
				ChannelID: testChannelID,
				Pubkey:    "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc",
			},
		}, nil)
	mockRepo.EXPECT().ListRoleTraitsTx(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(map[string]*modelgorm.ChannelMemberTrait{}, nil)
	mockRepo.EXPECT().DeactivateMemberTx(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(errors.New("mock channel_members UPDATE error"))

	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, repo.NewChannelTransferRepository(testDB, model.Env{}), repo.NewNotificationRepository(testDB, model.Env{}), sbnotifier.NewNotificationNotifier(util.NopSb), &util.TransferPushNotifierSpy{}, nil, nil, model.Env{})
	apiCtx := apicontext.New()
	_, err := svc.RemoveMembers(apiCtx, testChannelID, req.RemoveMembersParams{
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
	if xerr.Code != 7502 {
		t.Fatalf("expected code 7502 (DatabaseExecutionError), got %d (msg=%s)", xerr.Code, xerr.Msg)
	}
	_ = datatypes.JSON{}
}

// CASE-013: all invalid (all already not in the channel) -> 7606
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-014: pubkeys exceeds the limit (1001 items) -> 7400
func TestCASE_014(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-014"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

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

// CASE-015: left_info snapshot written (owner removes a member)
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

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

// CASE-016: permission_deny trait retained
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-016")))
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

// CASE-017: cross-API state machine closed loop (remove -> reactivate)
//
// step1 calls this API to remove m1 (fixture same as CASE-001); step2 uses the same engine to call as m1
// API-011 self-service join, verifying API-014 does not touch is_hidden: after reactivation is_hidden is overwritten by the API-011
// isHidden parameter OR the channel default_anonymous (DB default FALSE).
func TestCASE_017(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	// ===== step1: owner removes m1 (API-014)=====
	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-017")))
	if status != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// ===== step2: m1 self-service join (API-011, isHidden=false)=====
	const m1Pubkey = "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"
	joinPath := "/v1/channels/" + testChannelID + "/join"
	status2, resp2 := util.CallAPI(t, testEngine, "POST", joinPath,
		map[string]string{"Pubkey": m1Pubkey}, []byte(`{"isHidden":false}`))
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
		testChannelID, m1Pubkey).Scan(&cnt); err != nil {
		t.Fatalf("step2 DB query failed: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("step2 expected m1 to be reactivated (left_at IS NULL and is_hidden=FALSE), matched %d rows", cnt)
	}
}

// CASE-018: metadata.memberCount after-removal semantics
//
// Preset known active count N=4 (owner+m1+m2+m3); removing m1,m2 -> post-operation memberCount=2;
// differs from left_info.memberCount (N=4 before the transaction, cross-checked by the result.sql assertion).
func TestCASE_018(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-018"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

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
}

// CASE-019: updateMetadata memberList semantics after owner removes an admin
//
// seed: owner (caller) + admin a1 (target) + admin a2; mosavi_user.user_profile preset with owner / a2 profiles.
// Assert memberList = [owner, a2] (channel_seq ascending):
//   - does not include the removed a1 (the point of this case: the list refreshes immediately when the removed member is an admin)
//   - name/avatar are backfilled with real values from mosavi_user.user_profile (real values when the row exists; CASE-001 covers empty strings when no row)
func TestCASE_019(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-019"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-019")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-019")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-019"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	removedCalls := testSpyMemberNotifier.RemovedSnapshot()
	if len(removedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMembersRemoved call, got %d", len(removedCalls))
	}
	call := removedCalls[0]
	// CASE-019 owner removes admin a1, removeMember member.role=admin
	// (a1 has no mosavi_user.user_profile row -> name/avatar are empty strings).
	if len(call.RemovedMembers) != 1 {
		t.Fatalf("expected 1 removed member object, got %d", len(call.RemovedMembers))
	}
	if rm := call.RemovedMembers[0]; rm.Pubkey != call.Removed[0] || rm.Role != "admin" || rm.Name != "" || rm.Avatar != "" {
		t.Fatalf("removed admin member got={%s,%s,name=%q,avatar=%q} want={%s,admin,empty,empty}", rm.Pubkey, rm.Role, rm.Name, rm.Avatar, call.Removed[0])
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
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-019"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)
}

// CASE-022: batch remove transferee B + non-transferee C -> only B pending transfer expires
//
// Assert: B/C both detached; only the transfer with to=B has status=expired + resolved_at; notifications on both sides advance to expired;
// after the transaction only 1 expired push is sent (recipient=original owner, sender=B).
func TestCASE_022(t *testing.T) {
	receiverB := "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc"
	nonReceiverC := "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"

	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-022"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyPush.Reset()
	testSpyChannelNotifier.Reset()

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"Pubkey": testCallerPubkey} // owner removes
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-022")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-022"), map[string]string{
		"channelId":    testChannelID,
		"receiverB":    receiverB,
		"nonReceiverC": nonReceiverC,
		"ownerPubkey":  testCallerPubkey,
	})

	// Only B matches as transferee, only 1 expired push is sent after the transaction (recipient=owner, sender=B).
	var expired []util.TransferPushCall
	for _, c := range testSpyPush.TransferPushSnapshot() {
		if c.Kind == "expired" {
			expired = append(expired, c)
		}
	}
	if len(expired) != 1 {
		t.Fatalf("expected 1 expired push, got %d", len(expired))
	}
	if expired[0].RecipientPubkey != testCallerPubkey || expired[0].SenderPubkey != receiverB {
		t.Fatalf("expired push wrong audience: recipient=%s sender=%s, expected owner=%s / receiver=%s",
			expired[0].RecipientPubkey, expired[0].SenderPubkey, testCallerPubkey, receiverB)
	}

	// only B matches the transfer expiry, 1 transferOwner(expired) WS should be sent after the transaction
	// (fromPubkey=original owner, targetPubkey=B, status=expired; event 2 is not sent unless accepted).
	wsCalls := testSpyChannelNotifier.OwnerTransferSnapshot()
	if len(wsCalls) != 1 {
		t.Fatalf("expected 1 transferOwner(expired) WS, got %d", len(wsCalls))
	}
	ws := wsCalls[0]
	if ws.Transfer == nil || ws.Transfer.Status != modelgorm.TransferStatusExpired {
		t.Fatalf("WS status error: %+v", ws.Transfer)
	}
	if ws.FromPubkey != testCallerPubkey || ws.Transfer.TargetPubkey != receiverB {
		t.Fatalf("WS wrong audience: fromPubkey=%s targetPubkey=%s, expected owner=%s / receiver=%s",
			ws.FromPubkey, ws.Transfer.TargetPubkey, testCallerPubkey, receiverB)
	}
	if ws.Transfer.ChannelId != testChannelID {
		t.Fatalf("WS channelId error: %s", ws.Transfer.ChannelId)
	}
	if ws.MemberList != nil || ws.ActiveMemberPubkeys != nil {
		t.Fatalf("event 2 must not be sent when not accepted: memberList=%v activeMembers=%v", ws.MemberList, ws.ActiveMemberPubkeys)
	}
}
