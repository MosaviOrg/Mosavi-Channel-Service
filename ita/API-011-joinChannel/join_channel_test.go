// Package api011joinchannel API-011 joinChannel ita test thin shell.
//
// Mechanically generated. CASE-001~009 / 012 / 013 integration; CASE-010 / 011 service-mock.
//
// Changes:
//   - linkCode weakRule: length-ge:10 -> regex:^ch_[0-9a-zA-Z]{12}$
//   - channel_invite_links.link_code in data.sql literally carries the ch_ prefix (satisfies the new pattern + DB CHECK length>=10)
//   - linkCode in response.json literally carries the ch_ prefix as well
package api011joinchannel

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
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-011 endpoint + audit api_path template).
// path contains the {channelId} placeholder: the HTTP call replaces it in place with strings.Replace with the actual channel ID;
// channel_audit_logs.api_path is written with the original curly-brace template (not replaced).
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/join"
)

// Fixed pubkey / channelId fixtures (64-digit HEX). Consistent with the literals of data.sql in each CASE.
var (
	testChannelID    = strings.Repeat("c", 64)
	testCallerPubkey = strings.Repeat("a", 64)
)

// Table cleanup list (business tables written, in reverse order: audit_logs <- traits <- members <- invite_links <- blacklist <- channels).
// system_config is a globally resident row: not cleared (UPSERTed on demand by each CASE data.sql).
var truncateTables = []string{
	"channel_audit_logs",
	"channel_member_traits",
	"channel_members",
	"channel_blacklist",
	"channel_invite_links",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
	"channels",
}

// Weak assertion rules (weak-assertion fields + leaf field names expanded per the actual indexes of response.json).
// timestamps use timestamp:near (fixture INSERT uses DB DEFAULT NOW(), test start t0 ± range is OK).
// memberCount is controlled by the fixture (owner+admin+caller=3), response.json can simply hardcode the literal value.
//
// "msg" uses strip-bracket-eq - the server returns xerror.Msg with the [XX] prefix, fixtures write the short message text,
// exact equality after the prefix is removed (same convention as API-015; util.AssertResponseBody already implements this DSL).
//
// the linkCode weak assertion rule changed from length-ge:10 to regex:^ch_[0-9a-zA-Z]{12}$
// (prefix ch_ fixed + 12-character random suffix, total length 15; synced with DB CHECK length>=10).
var weakRules = util.WeakRules{
	"data.memberList.0.channelId": "regex:^[0-9a-f]{64}$",
	"data.memberList.1.channelId": "regex:^[0-9a-f]{64}$",
	"data.memberList.2.channelId": "regex:^[0-9a-f]{64}$",
	"data.metadata.channelId":     "regex:^[0-9a-f]{64}$",
	"data.metadata.linkCode":      "regex:^ch_[0-9a-zA-Z]{12}$",
	"data.metadata.createdAt":     "timestamp:near",
	"data.metadata.updatedAt":     "timestamp:near",
	"data.memberList.0.joinedAt":  "timestamp:near",
	"data.memberList.0.updatedAt": "timestamp:near",
	"data.memberList.1.joinedAt":  "timestamp:near",
	"data.memberList.1.updatedAt": "timestamp:near",
	"data.memberList.2.joinedAt":  "timestamp:near",
	"data.memberList.2.updatedAt": "timestamp:near",
	// CASE-016 (in-segment sorting) memberList contains 4 entries; .3.* only matches this CASE, the old CASEs with 3 entries
	// have no index 3 in the expected JSON -> the rule is not looked up (compareJSON looks up rules by the expected path), old CASEs are unaffected.
	"data.memberList.3.channelId": "regex:^[0-9a-f]{64}$",
	"data.memberList.3.joinedAt":  "timestamp:near",
	"data.memberList.3.updatedAt": "timestamp:near",
	"msg":                         "strip-bracket-eq",
}

// switchboardDataRules weak assertion rules for data pushed on the Switchboard channel (Notifier argument *res.Channel serialized).
// Compared against fixture CASE-NNN/output/switchboard-data.json.
// path has no data. prefix (directly corresponds to the {metadata, memberList} root structure).
//
// assembleChannel merges in the self row when the caller is not in the owner+admin subset,
// the 3rd entry of memberList is the caller self (regex/timestamp use the .2.* wildcard, same convention).
var switchboardDataRules = util.WeakRules{
	"memberList.0.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.1.channelId": "regex:^[0-9a-f]{64}$",
	"memberList.2.channelId": "regex:^[0-9a-f]{64}$",
	"metadata.channelId":     "regex:^[0-9a-f]{64}$",
	"metadata.linkCode":      "length-ge:10",
	"metadata.createdAt":     "timestamp:near",
	"metadata.updatedAt":     "timestamp:near",
	"memberList.0.joinedAt":  "timestamp:near",
	"memberList.0.updatedAt": "timestamp:near",
	"memberList.1.joinedAt":  "timestamp:near",
	"memberList.1.updatedAt": "timestamp:near",
	"memberList.2.joinedAt":  "timestamp:near",
	"memberList.2.updatedAt": "timestamp:near",
}

// eventDataRules Relay event weak assertion rules. Compared against fixture CASE-NNN/output/event.json
// (the complete nostr.Event JSON).
//
// The spy is placed at the RelayPublisher transport layer (PublishAsync argument nostr.Event); the
// The intercepted event is **unsigned**: memberNotifier_impl builds the event and calls
// publisher.PublishAsync directly; pubkey / id / sig are signed automatically by the publisher internal worker
// SignKey auto-signing only when actually sending. The fixture pubkey/id/sig are all written as empty strings for exact
// comparison; created_at is generated by nostr.Now() and differs on every test run, so it uses the nonzero weak assertion.
var eventDataRules = util.WeakRules{
	"created_at": "nonzero",
	// the nonce tag (10 random digits, differs on every test run) uses the regex weak assertion.
	"tags.2.1": "regex:^[0-9]{10}$",
}

// Package-level shared - injected after fx assembly.
var (
	subscriptionManager *subscription.Manager
	testEngine          *gin.Engine
	testDB              *infra.ChannelClient
	t0                  time.Time
	// testSpyMemberNotifier test-time Switchboard channel MemberNotifier
	// spy instance. fx.Decorate replaces the injected sbnotifier.MemberNotifier with this spy,
	// intercepting the arguments of service.Member.JoinChannel calling sbNotifier.NotifyMemberJoined
	// (callerPubkey + *res.Channel business object).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyRelayPublisher test-time Relay channel RelayPublisher spy
	// instance. The interception point is at the transport layer (PublishAsync argument nostr.Event), used to verify that
	// the event wire structure (kind / tags / content) built by memberNotifier_impl
	// conforms to the gray-text message Event contract.
	testSpyRelayPublisher *util.RelayPublisherSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberNotifier = &util.MemberNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	app := fxapp.NewServer(
		// replace the injected Switchboard channel MemberNotifier with a spy
		// (business object layer interception point, gets callerPubkey + *res.Channel).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		// replace the injected Relay channel RelayPublisher transport with a spy
		// (wire layer interception point, gets the complete nostr.Event structure). memberNotifier_impl still runs
		// the real implementation; after it builds the event, the PublishAsync call to this spy is recorded.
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

// CASE-001: normal join (public)
//
// A2 asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyMemberJoined -> testSpyMemberNotifier
//     intercepts, asserts callerPubkey + *res.Channel business fields (compared with the switchboard-data.json
//     fixture).
//   - Relay channel: transport layer interception point, the nostr.Event built by memberNotifier_impl
//     is intercepted by testSpyRelayPublisher, asserts the wire structure (kind=4001 / tags /
//     content.type=channelPreviewJoined).
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	before := nostr.Now()
	beforeCommits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	if got := subscriptionManager.Commits.Load(); got != beforeCommits+1 {
		t.Fatalf("subscription commit triggers=%d, before=%d", got, beforeCommits)
	}

	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Verify Switchboard channel data: business object layer interception point, the spy gets the *res.Channel
	// business fields (compared with the switchboard-data.json fixture).
	joinedCalls := testSpyMemberNotifier.JoinedSnapshot()
	if len(joinedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberJoined call, got %d", len(joinedCalls))
	}
	call := joinedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.Channel == nil {
		t.Fatalf("expected non-nil channel")
	}
	gotJSON, err := json.Marshal(call.Channel)
	if err != nil {
		t.Fatalf("marshal channel: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-001"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)

	// Verify Relay channel data: transport layer interception point, the spy gets what memberNotifier_impl
	// nostr.Event (unsigned state) built by channelNotifier_impl, and compares it exactly with the event.json fixture (dynamic
	// field created_at uses the nonzero weak assertion).
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call, got %d", len(relayCalls))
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

// CASE-002: normal join (stealth)
//
// A2 dual-channel assertion (symmetric with CASE-001, only the isHidden branch differs):
//   - Switchboard channel: sbNotifier.NotifyMemberJoined -> testSpyMemberNotifier
//     intercepts, asserts callerPubkey + *res.Channel business fields (caller self row
//     isHidden=true, compared with the switchboard-data.json fixture).
//   - Relay channel: transport layer interception point, the nostr.Event built by memberNotifier_impl
//     is intercepted by testSpyRelayPublisher, asserts the wire structure content.type=
//     channelPreviewJoinedAnon (compared with the event.json fixture).
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Verify Switchboard channel data.
	joinedCalls := testSpyMemberNotifier.JoinedSnapshot()
	if len(joinedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMemberJoined call, got %d", len(joinedCalls))
	}
	call := joinedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.Channel == nil {
		t.Fatalf("expected non-nil channel")
	}
	gotJSON, err := json.Marshal(call.Channel)
	if err != nil {
		t.Fatalf("marshal channel: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-002"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardDataRules, t0)

	// Verify Relay channel data: content.type=channelPreviewJoinedAnon.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call, got %d", len(relayCalls))
	}
	gotEventJSON, err := json.Marshal(relayCalls[0].Event)
	if err != nil {
		t.Fatalf("marshal nostr.Event: %v", err)
	}
	expectedEventJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-002"), "output", "event.json"))
	if err != nil {
		t.Fatalf("read event.json: %v", err)
	}
	util.AssertResponseBody(t, gotEventJSON, expectedEventJSON, eventDataRules, t0)
}

// CASE-003: channel forced stealth overrides the user choice
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-004: reactivation (re-join after quitting)
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-005: isHidden missing -> 7400
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-006: channelId invalid -> 7400
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	// channelId invalid ("xyz"), assembled in place; does not use testChannelID
	path := strings.Replace(apiPathTemplate, "{channelId}", "xyz", 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	beforeCommits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if got := subscriptionManager.Commits.Load(); got != beforeCommits {
		t.Fatalf("subscription commit triggers=%d, before=%d", got, beforeCommits)
	}

	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-007: missing Pubkey header -> 7404
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	// Deliberately do not pass the pubkey header (header validation precondition)
	headers := map[string]string{}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-008: already blacklisted -> 7620
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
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

// CASE-009: member count reached the limit -> 7621; boundary (active+1) > member_limit
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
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

// CASE-010: channel does not exist / disbanded -> 7603 BE ChannelNotFound
// service-mock: table C multi-strategy returns empty / deleted_at non-empty: generated with the leftmost, returns empty.
func TestCASE_010(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	// 0a locked liveness check returns (nil, nil): not found / disbanded
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), testChannelID).
		Return(nil, nil)

	// DoTx injects the real testDB (the locked liveness / role check runs inside it), the mock only hits the repo interface layer. Notifier uses Nop (the error path does not trigger pushes).
	svc := service.NewMemberService(
		mockRepo, nil, testDB,
		sbnotifier.NewMemberNotifier(util.NopSb, mockRepo),
		relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter),
		util.NopNames,
		nil, nil, nil, nil, nil, nil,
		model.Env{},
	)
	isHidden := false
	_, err := svc.JoinChannel(apicontext.New(), testChannelID,
		req.JoinChannelParams{IsHidden: &isHidden}, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.ChannelNotFound.Code {
		t.Fatalf("expected code=%d, got %d", xerror.ChannelNotFound.Code, xerr.Code)
	}
}

// CASE-011: DB write failure (transaction rollback) -> 7502
// service-mock: UpsertMemberTx throws an error to verify transaction rollback + no push sent.
// Table C note column: mock `channel_members` UPSERT throws an error, verify transaction rollback -> 7502.
func TestCASE_011(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	// 0a/0b/0c/0d reads in the same transaction all pass (minimal valid return values; MemberLimit takes the minimum valid
	// business value 1; IsJoinable is the DB default true)
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), testChannelID).
		Return(&modelgorm.Channel{ID: testChannelID, IsJoinable: true}, nil)
	mockRepo.EXPECT().IsBlacklistedTx(gomock.Any(), testChannelID, testCallerPubkey).
		Return(false, nil)
	mockRepo.EXPECT().GetSystemConfigTx(gomock.Any()).
		Return(&modelgorm.SystemConfig{MemberLimit: 1}, nil)
	mockRepo.EXPECT().CountActiveMembersTx(gomock.Any(), testChannelID).Return(0, nil)
	mockRepo.EXPECT().GetMemberTx(gomock.Any(), testChannelID, testCallerPubkey).
		Return(nil, nil)
	mockRepo.EXPECT().MaxChannelSeqTx(gomock.Any(), testChannelID).Return(0, nil)
	// Step 1 UPSERT throws an error (original text of the table C note column)
	mockRepo.EXPECT().UpsertMemberTx(gomock.Any(), gomock.Any()).
		Return(errors.New("channel_members UPSERT error"))

	svc := service.NewMemberService(
		mockRepo, nil, testDB,
		sbnotifier.NewMemberNotifier(util.NopSb, mockRepo),
		relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter),
		util.NopNames,
		nil, nil, nil, nil, nil, nil,
		model.Env{},
	)
	isHidden := false
	_, err := svc.JoinChannel(apicontext.New(), testChannelID,
		req.JoinChannelParams{IsHidden: &isHidden}, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-012: an already active member joining again is rejected -> 7625 AlreadyJoined
// All subsequent requests after having joined are treated as errors (the earlier idempotent behaviour returned code=0).
// Assert the existing is_hidden=false is not overwritten, no new audit, and no push of any kind is sent (error path rollback).
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	// Error response data={}, channelId uses the fixed fixture (not taken from the response body).
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
	if n := len(testSpyMemberNotifier.JoinedSnapshot()); n != 0 {
		t.Fatalf("a rejected request must not send a Switchboard push, got %d", n)
	}
	if n := len(testSpyRelayPublisher.Snapshot()); n != 0 {
		t.Fatalf("a rejected request must not send a Relay push, got %d", n)
	}
}

// CASE-013: remove first then re-join (cross-API state closed loop) -> code=0; is_hidden is recomputed and overridden per the hidden rule
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-014: the response memberList after the caller joins contains self
// Verify the assembleChannel self gap-filling: when the caller is a regular member (not in the owner+admin subset),
// a self row is appended at the end of the response memberList (role=member, with the isHidden=true marker).
func TestCASE_014(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-014"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-014")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-014")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-014"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-015: name/avatar backfilled with real values via mosavi_user.user_profile
// Same member data as CASE-014 (public join) + mv profile rows: owner / caller themself have profiles -> real values returned;
// admin has no mv row -> name/avatar degrade to empty string (contract: missing identity profile returns an empty string).
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-015")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-015")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-015"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-016: in-segment AlphabeticIndex sorting. owner + 2 admins (alias_romaji 'zoe'/'ann',
// pubkey eeee<ffff) + caller joins. The assembleChannel subset must keep the role segment order owner->admin->member, and within the admin segment
// sort by alias_romaji (ann<zoe) -> admin2(ffff,Ann) is sorted before admin1(eeee,Zoe), opposite to ascending pubkey,
// proving that the precomputed romaji column is read and not a pubkey fallback.
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-016")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-016")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-016"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    util.LookupJSONString(t, resp, "data.metadata.channelId"),
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-017: re-join with a different stealth state on multiple devices is rejected -> 7625 AlreadyJoined
// Device A has already joined actively as public (is_hidden=false); device B re-joins the same channel with isHidden=true.
// Expected: returns 7625 rejection, the existing is_hidden stays false (not overwritten to true), no new audit, no push sent.
// Compared with CASE-012 (same stealth state): a different stealth state also goes to the same 7625 (no distinction on whether they match).
func TestCASE_017(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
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
	if n := len(testSpyMemberNotifier.JoinedSnapshot()); n != 0 {
		t.Fatalf("a rejected request must not send a Switchboard push, got %d", n)
	}
	if n := len(testSpyRelayPublisher.Snapshot()); n != 0 {
		t.Fatalf("a rejected request must not send a Relay push, got %d", n)
	}
}

// CASE-018: the channel is not open for joining (is_joinable = false) -> 7626; nothing written, no push sent.
// A non-searchable channel that is joinable is still joined by its ID (the apps join from QR codes and channel cards,
// which carry only the channel ID); is_joinable is the switch that closes a channel to joining by oneself.
func TestCASE_018(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-018"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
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
	if n := len(testSpyMemberNotifier.JoinedSnapshot()); n != 0 {
		t.Fatalf("a rejected request must not send a Switchboard push, got %d", n)
	}
	if n := len(testSpyRelayPublisher.Snapshot()); n != 0 {
		t.Fatalf("a rejected request must not send a Relay push, got %d", n)
	}
}
