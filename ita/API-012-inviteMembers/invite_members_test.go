// Package api012invitemembers API-012 inviteMembers ita test thin shell.
//
// Mechanically generated. CASE-001~013/016/017 integration; CASE-014/015 service-mock.
package api012invitemembers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-012 endpoint + audit api_path template).
// path contains the {channelId} placeholder: the HTTP call replaces it in place with strings.Replace with the actual channel ID;
// channel_audit_logs.api_path is written with the original curly-brace template (not replaced).
const (
	apiMethod       = "POST"
	apiPathTemplate = "/v1/channels/{channelId}/members/invite"
)

// Fixed pubkey / channelId fixtures (64-digit HEX). Consistent with the literals of data.sql in each CASE.
//
// Invitee role variables take the literal HEX of the API example:
//   - p1 = a1c9...7983 (the first example pubkey; a permission-free invitee who is not enrolled and not blacklisted)
//   - p2 = b1b2...b1b2 (the second example pubkey; an invitee requiring permission)
//
// The API example provides only 2 pubkeys; when the test cases introduce more roles in each CASE (p3/pm/pr/pb/pb1/pb2/pb3)
// they are business test stubs named after the API derived naming pattern (keep the semantic prefix of the first 4 characters + pad with 0 up to 64 HEX),
// a valid pubkey is needed when persisting for the integration tests to run through.
var (
	testChannelID    = strings.Repeat("c", 64)
	testCallerPubkey = strings.Repeat("a", 64)

	pubkeyP1 = "a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983"
	pubkeyP2 = "b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b"
	// The following pubkeys are referenced directly as literal HEX by the fixtures of each CASE (request.json / data.sql / result.sql),
	// there are no symbol references on the Go side, hence an unused false positive - the declarations are kept here as a role name -> HEX lookup table, do not delete.
	pubkeyP3  = "c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5" //nolint:unused // referenced by the CASE-007 fixture
	pubkeyPM  = "cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc" //nolint:unused // referenced by the CASE-005 fixture
	pubkeyPR  = "dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe" //nolint:unused // referenced by the CASE-008 fixture
	pubkeyPB  = "efa3a5c3547bfa4d292857ba816b1bab30ad472952e44a30d4575a111ce9c932" //nolint:unused // referenced by the CASE-004 fixture
	pubkeyPB1 = "f22d37052e1f2c99f8df24ec3d36206894e23f86a72658065b420dcc4253afba" //nolint:unused // referenced by the CASE-006 / CASE-016 fixtures
	pubkeyPB2 = "f2fdc4184cc9d1b5ea38e7687278afc4cd38351e7100450ff2c140cac3829d18" //nolint:unused // referenced by the CASE-006 / CASE-016 fixtures
	pubkeyPB3 = "f433c53fda0e2e9adea17e808ac6f086164b38c1f2e5e8d0802a58a8deb1132b" //nolint:unused // referenced by the CASE-016 fixture
)

// Table cleanup list (business tables written, in reverse order: audit_logs <- traits <- members <- blacklist <- invite_links <- channels).
// system_config is a globally resident row: not cleared (baseline loaded by the migration seed + UPSERTed on demand by each CASE data.sql).
// channel_invite_links: CASE-018 seeds the invite link, metadata.linkCode takes this value; if not cleared, it remains across CASEs and pollutes them.
var truncateTables = []string{
	"channel_audit_logs",
	"channel_member_traits",
	"channel_members",
	"channel_blacklist",
	"channel_invite_links",
	"channels",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
}

// Weak assertion rules (weak-assertion fields + leaf field names expanded per the actual indexes of response.json).
//
// "msg" uses strip-bracket-eq - the server returns xerror.Msg with the [XX] prefix, fixtures write the short message text,
// exact equality after the prefix is removed (same convention as API-011 / API-015).
//
// "data.metadata.createdAt" / "updatedAt" use timestamp:near -
// fixture seed uses DB DEFAULT NOW(), the runtime timestamp with t0 ± range is OK;
// placeholder 0 in the fixture response.json.
//
// succeeded / failed are specified as compared by set equality; the service implementation consistently outputs in dedupPreserveOrder
// input order, so exact comparison can actually be used, and weakRules does not add set-eq entries.
//   - TODO_RULE: `succeeded` - pubkey sets compared by set equality (order irrelevant), needs an extended set-eq DSL
//   - TODO_RULE: `failed[].pubkey/reason` - same as above
var weakRules = util.WeakRules{
	"data.metadata.createdAt": "timestamp:near",
	"data.metadata.updatedAt": "timestamp:near",
	"msg":                     "strip-bracket-eq",
}

// switchboardMetadataRules weak assertion rules for the metadata of the addMember/updateMetadata event.
// Compared against fixture CASE-NNN/output/switchboard-data.json (only {metadata}).
//
// memberList does not use the fixture: under the invitation self guarantee, memberList differs for each invitee
// (owner+admin subset + own entry), so it is instead asserted programmatically per invitee by assertInvitedSelfGuarantee.
var switchboardMetadataRules = util.WeakRules{
	"metadata.channelId": "regex:^[0-9a-f]{64}$",
	"metadata.linkCode":  "regex:^(.{10,})?$",
	"metadata.createdAt": "timestamp:near",
	"metadata.updatedAt": "timestamp:near",
}

// assertInvitedSelfGuarantee asserts the invitation self guarantee: the addMember memberList
// received by each invitee = owner subset prefix + own entry at the end (role=member).
// In CASE-001/002 the subset is only owner, so each memberList is always [owner, self].
func assertInvitedSelfGuarantee(t *testing.T, call util.NotifyMembersInvitedCall, owner string, recipients []string) {
	t.Helper()
	if len(call.MemberListByRecipient) != len(recipients) {
		t.Fatalf("memberListByRecipient size got=%d want=%d", len(call.MemberListByRecipient), len(recipients))
	}
	for _, pk := range recipients {
		list, ok := call.MemberListByRecipient[pk]
		if !ok {
			t.Fatalf("memberListByRecipient is missing invitee %s", pk)
		}
		if len(list) != 2 {
			t.Fatalf("invitee %s memberList length got=%d want=2 (owner+self): %+v", pk, len(list), list)
		}
		if list[0].Pubkey != owner {
			t.Fatalf("invitee %s memberList[0] got=%s want owner=%s", pk, list[0].Pubkey, owner)
		}
		if list[1].Pubkey != pk {
			t.Fatalf("invitee %s memberList tail got=%s want self=%s (self is guaranteed to be unsatisfied)", pk, list[1].Pubkey, pk)
		}
		if list[1].Role != "member" {
			t.Fatalf("invitee %s self role got=%s want member", pk, list[1].Role)
		}
	}
}

// eventDataRules Relay channelInviteesJoined gray text event weak assertion rules.
// Same convention as API-011 eventDataRules: the spy is placed at the RelayPublisher transport layer,
// the intercepted event is **unsigned** (pubkey/id/sig empty strings); the fixture also writes empty strings
// for exact comparison; the dynamic created_at uses the nonzero weak assertion.
var eventDataRules = util.WeakRules{
	"created_at": "nonzero",
	// the nonce tag (10 random digits, differs on every test run) uses the regex weak assertion.
	"tags.2.1": "regex:^[0-9]{10}$",
}

// Package-level shared - injected after fx assembly.
var (
	testEngine          *gin.Engine
	testDB              *infra.ChannelClient
	subscriptionManager *subscription.Manager
	// lastChange captures the content of the most recent cross-instance broadcast (subscription change scope).
	lastChange atomic.Pointer[subscription.Change]
	t0         time.Time
	// testSpyMemberNotifier test-time Switchboard channel MemberNotifier
	// spy instance. fx.Decorate replaces the injected sbnotifier.MemberNotifier with this spy,
	// intercepting the arguments of service.Member.InviteMembers calling sbNotifier.NotifyMembersInvited
	// (callerPubkey / channelID / succeeded / eventList / metadata / memberList).
	testSpyMemberNotifier *util.MemberNotifierSpy
	// testSpyRelayPublisher test-time Relay channel RelayPublisher spy
	// instance. The interception point is at the transport layer (PublishAsync argument nostr.Event), used to verify that
	// the channelInviteesJoined gray text event wire structure built by memberNotifier_impl
	// conforms to the gray-text message Event contract; it also intercepts the eventList passthrough publish.
	testSpyRelayPublisher *util.RelayPublisherSpy
	// testSpyPush test-time mobile Push transport spy (PushSender layer interception point,
	// lets the real inviteCardPushNotifier produce the real MessageBody). fx.Decorate replaces the injected
	// pushnotifier.PushSender with this spy, asserting the channel-card push template wire.
	testSpyPush *util.PushSenderSpy
)

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	testSpyMemberNotifier = &util.MemberNotifierSpy{}
	testSpyRelayPublisher = &util.RelayPublisherSpy{}
	testSpyPush = &util.PushSenderSpy{}
	app := fxapp.NewServer(
		// replace the injected Switchboard channel MemberNotifier with a spy
		// (business object layer interception point, gets callerPubkey + succeeded + metadata + memberList).
		fx.Decorate(func(_ sbnotifier.MemberNotifier) sbnotifier.MemberNotifier {
			return testSpyMemberNotifier
		}),
		// replace the injected Relay channel RelayPublisher transport with a spy
		// (wire layer interception point, gets the complete nostr.Event structure). memberNotifier_impl still runs
		// the real implementation: after it builds the gray text event + the eventList passthrough event, both call this spy
		// PublishAsync and are recorded.
		fx.Decorate(func(_ relaynotifier.RelayPublisher) relaynotifier.RelayPublisher {
			return testSpyRelayPublisher
		}),
		// replace the injected NameResolver with a deterministic derived-name stub, so that the username/operatorUsername
		// of the gray text event content can be asserted predictably.
		fx.Decorate(func(_ relaynotifier.NameResolver) relaynotifier.NameResolver {
			return util.NameStub
		}),
		// replace the injected Push channel PushSender transport with a spy, so that the real
		// inviteCardPushNotifier builds the channel-card DM push MessageBody and the delivery is intercepted and recorded.
		fx.Decorate(func(_ pushnotifier.PushSender) pushnotifier.PushSender {
			return testSpyPush
		}),
		fx.Populate(&testEngine, &testDB, &subscriptionManager),
		fx.NopLogger,
	)
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}
	forward := subscriptionManager.Broadcast
	subscriptionManager.Broadcast = func(c subscription.Change) { lastChange.Store(&c); forward(c) }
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

// CASE-001: all permission-free (join directly)
//
// Asserts both channels together:
//   - Switchboard channel: sbNotifier.NotifyMembersInvited -> testSpyMemberNotifier
//     intercepts, asserts callerPubkey + succeeded + metadata + memberList (compared with the
//     switchboard-data.json fixture).
//   - Relay channel: transport layer interception point, the gray text built by memberNotifier_impl
//     channelInviteesJoined event is intercepted by testSpyRelayPublisher, asserts the wire
//     structure (kind=4001 / tags / content.type=channelInviteesJoined).
//     Audience = the whole channel (owner caller + p1 + p2, 3 events in total; compared one by one, same content,
//     different p tags).
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyPush.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	before := nostr.Now()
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

	// Verify Switchboard channel data: business object layer interception point, the spy gets callerPubkey /
	// succeeded / metadata / memberList, compared with the switchboard-data.json fixture.
	invitedCalls := testSpyMemberNotifier.InvitedSnapshot()
	if len(invitedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMembersInvited call, got %d", len(invitedCalls))
	}
	call := invitedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if call.Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	// metadata compared with the fixture (updateMetadata event convention).
	sbWire := struct {
		Metadata any `json:"metadata"`
	}{Metadata: *call.Metadata}
	gotJSON, err := json.Marshal(sbWire)
	if err != nil {
		t.Fatalf("marshal sbWire: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-001"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardMetadataRules, t0)

	// Invitation self guarantee: invitees a1b2 / b1b2 each have memberList=[owner, self].
	assertInvitedSelfGuarantee(t, call, testCallerPubkey, []string{pubkeyP1, pubkeyP2})

	// Verify Relay channel data: transport layer interception point, the spy gets what memberNotifier_impl
	// the built gray text channelInviteesJoined event; a single event with p=channelID,
	// CASE-001 eventList=[], so only 1 gray text event is sent.
	relayCalls := testSpyRelayPublisher.Snapshot()
	// Expect 1 channelInviteesJoined (single p=channelID), eventList passthrough 0 events.
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call (channelInviteesJoined), got %d", len(relayCalls))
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

	// all permission-free, no DM event for those with permission enabled -> the channel card push is not triggered.
	assertNoInviteCardPush(t)
}

// CASE-002: mixed permission (1 not enabled + 1 enabled)
//
// routing assertion (mixed permission: p1 permission-free / p2 requires permission):
//   - Switchboard channel: spy intercepts NotifyMembersInvited -> succeeded=[p1] (1 person);
//     EventList passed through to the spy (1 p2 DM, the business object layer confirms the service did not consume it).
//   - Relay channel: the spy intercepts 2 PublishAsync calls in total - 1 gray text channelInviteesJoined
//     (content.info.number=1 / hasPending=true, p2 requires permission and awaits consent) + 1 eventList
//     passthrough event (field mapping ID/PubKey/CreatedAt/Kind/Tags/Content/Sig complete,
//     exactly equal to the event-passthrough.json fixture).
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyPush.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	util.AssertCommits(t, subscriptionManager, commits, 1)
	// A batch with partial success notifies only those who actually joined (those requiring permission did not enter the channel).
	if c := lastChange.Load(); c == nil || !slices.Equal(c.Pubkeys, []string{pubkeyP1}) {
		t.Fatalf("subscription change=%+v, want only %s", c, pubkeyP1)
	}
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// Verify Switchboard channel data: 1 NotifyMembersInvited call, succeeded=[a1b2, b1b2],
	// eventList passed through 1 entry (the business object layer spy gets modelreq.NostrEvent, not consumed by the sb channel).
	invitedCalls := testSpyMemberNotifier.InvitedSnapshot()
	if len(invitedCalls) != 1 {
		t.Fatalf("expected 1 NotifyMembersInvited call, got %d", len(invitedCalls))
	}
	call := invitedCalls[0]
	if call.CallerPubkey != testCallerPubkey {
		t.Fatalf("callerPubkey got=%s want=%s", call.CallerPubkey, testCallerPubkey)
	}
	if call.ChannelID != testChannelID {
		t.Fatalf("channelID got=%s want=%s", call.ChannelID, testChannelID)
	}
	if len(call.Succeeded) != 1 {
		t.Fatalf("succeeded length got=%d want=1 (only a1b2 written without permission)", len(call.Succeeded))
	}
	if len(call.EventList) != 1 {
		t.Fatalf("eventList length got=%d want=1 (b1b2 DM event)", len(call.EventList))
	}
	if call.Metadata == nil {
		t.Fatalf("expected non-nil metadata")
	}
	sbWire := struct {
		Metadata any `json:"metadata"`
	}{Metadata: *call.Metadata}
	gotJSON, err := json.Marshal(sbWire)
	if err != nil {
		t.Fatalf("marshal sbWire: %v", err)
	}
	expectedJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-002"), "output", "switchboard-data.json"))
	if err != nil {
		t.Fatalf("read switchboard-data.json: %v", err)
	}
	util.AssertResponseBody(t, gotJSON, expectedJSON, switchboardMetadataRules, t0)

	// Invitation self guarantee: only permission-free a1b2 enters succeeded -> memberList=[owner, self].
	assertInvitedSelfGuarantee(t, call, testCallerPubkey, []string{pubkeyP1})

	// Verify Relay channel data: single gray text + 1 passthrough = 2 PublishAsync calls.
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 2 {
		t.Fatalf("expected 2 Relay PublishAsync calls (1 gray text + 1 passthrough), got %d", len(relayCalls))
	}
	// Gray text event (the first, single p=channelID).
	gotEventJSON, err := json.Marshal(relayCalls[0].Event)
	if err != nil {
		t.Fatalf("marshal nostr.Event[0]: %v", err)
	}
	expectedEventJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-002"), "output", "event.json"))
	if err != nil {
		t.Fatalf("read event.json: %v", err)
	}
	util.AssertResponseBody(t, gotEventJSON, expectedEventJSON, eventDataRules, t0)

	// Passthrough event (field mapping verification; position = last, the 2nd one after the single gray text event).
	// The passthrough event is already signed by the inviter private key (pubkey/id/sig non-empty), the service neither re-signs /
	// nor parses it; the nostr.Event fields the spy gets should be literally identical to the request body eventList[0].
	gotPassthroughJSON, err := json.Marshal(relayCalls[1].Event)
	if err != nil {
		t.Fatalf("marshal nostr.Event[1] (passthrough): %v", err)
	}
	expectedPassthroughJSON, err := os.ReadFile(filepath.Join(caseDir("CASE-002"), "output", "event-passthrough.json"))
	if err != nil {
		t.Fatalf("read event-passthrough.json: %v", err)
	}
	// All fields of the passthrough event are mapped literally (including created_at), no nonzero weak assertion.
	util.AssertResponseBody(t, gotPassthroughJSON, expectedPassthroughJSON, util.WeakRules{}, t0)

	// only p2, who has permission enabled, triggers the channel card push; target = the only p tag of the DM event = p2,
	// chatId / header = inviter caller, username = NameStub(caller), eventId = DM event id.
	assertInviteCardPush(t, pubkeyP2, testCallerPubkey, "u_"+testCallerPubkey[:8], strings.Repeat("1", 64))
}

// CASE-003: all require permission (eventList non-empty, no writes)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyPush.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	commits := subscriptionManager.Commits.Load()
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	util.AssertCommits(t, subscriptionManager, commits, 0) // all require permission, nobody actually joined
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})

	// all require permission -> nobody joins immediately. Switchboard does not push addMember (invited is empty);
	// Relay does not send the channelInviteesJoined gray text, only passes through 1 p2 DM event.
	if got := len(testSpyMemberNotifier.InvitedSnapshot()); got != 0 {
		t.Fatalf("expected 0 Switchboard NotifyMembersInvited call, got %d", got)
	}
	relayCalls := testSpyRelayPublisher.Snapshot()
	if len(relayCalls) != 1 {
		t.Fatalf("expected 1 Relay PublishAsync call (only eventList passthrough, no gray text), got %d", len(relayCalls))
	}

	// the only p2 with permission enabled triggers the channel card push, eventId = DM event id.
	assertInviteCardPush(t, pubkeyP2, testCallerPubkey, "u_"+testCallerPubkey[:8], strings.Repeat("2", 64))
}

// CASE-004: partially blacklisted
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-005: partially already enrolled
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-006: all invitees blacklisted -> 7623
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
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

// CASE-007: insufficient number of people that can be added -> 7622
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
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

// CASE-008: reactivation (the invitee quit before)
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

// CASE-009: pubkeys exceeds 100 -> 7400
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
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-010: pubkeys is empty -> 7400
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-011: eventList exceeds 50 -> 7400
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-012: eventList element structure is invalid -> 7400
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
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-013: missing Pubkey header -> 7404
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	// Deliberately do not pass the pubkey header (header validation precondition)
	headers := map[string]string{}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path,
		headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-014: channel does not exist / disbanded -> 7603 BE ChannelNotFound
// service-mock: mock GetActiveChannelByIDWithLockTx returns (nil, nil) -> ChannelNotFound.
// Table C note column returns empty / deleted_at non-empty: generated with the leftmost, returns empty.
func TestCASE_014(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	// 0a locked liveness check returns (nil, nil): not found / disbanded
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), testChannelID).
		Return(nil, nil)

	// DoTx seam: inject the real testDB, the mock only hits the repo interface layer
	svc := service.NewMemberService(mockRepo, nil, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, nil, nil, nil, nil, nil, nil, model.Env{})
	_, err := svc.InviteMembers(apicontext.New(), testChannelID,
		req.InviteMembersParams{Pubkeys: []string{pubkeyP1}, EventList: &[]req.NostrEvent{}},
		testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.ChannelNotFound.Code {
		t.Fatalf("expected code=%d, got %d", xerror.ChannelNotFound.Code, xerr.Code)
	}
}

// CASE-015: DB write failure (transaction rollback) -> 7502
// service-mock: mock channel_members batch UPSERT throws an error, verify classifyDBError -> 7502.
// Table C note column: mock `channel_members` batch UPSERT throws an error -> 7502.
func TestCASE_015(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockMemberRepository(ctrl)

	// 0a/0b/0c reads in the same transaction all pass (minimal valid return values; MemberLimit takes the minimum valid business value 1)
	mockRepo.EXPECT().GetActiveChannelByIDWithLockTx(gomock.Any(), testChannelID).
		Return(&modelgorm.Channel{ID: testChannelID}, nil)
	// the caller is an active owner and not blacklisted
	ownerLevel := 0
	mockRepo.EXPECT().GetRoleTraitTx(gomock.Any(), testChannelID, testCallerPubkey).
		Return(&modelgorm.ChannelMemberTrait{TraitType: "owner", TraitLevel: &ownerLevel}, nil)
	mockRepo.EXPECT().GetMemberTx(gomock.Any(), testChannelID, testCallerPubkey).
		Return(&modelgorm.ChannelMember{ChannelID: testChannelID, Pubkey: testCallerPubkey}, nil)
	mockRepo.EXPECT().IsBlacklistedTx(gomock.Any(), testChannelID, testCallerPubkey).Return(false, nil)
	mockRepo.EXPECT().GetSystemConfigTx(gomock.Any()).
		Return(&modelgorm.SystemConfig{MemberLimit: 1}, nil)
	mockRepo.EXPECT().CountActiveMembersTx(gomock.Any(), testChannelID).Return(0, nil)
	mockRepo.EXPECT().ListBlacklistedTx(gomock.Any(), testChannelID, []string{pubkeyP1}).
		Return(map[string]struct{}{}, nil)
	mockRepo.EXPECT().ListActivePubkeysTx(gomock.Any(), testChannelID, []string{pubkeyP1}).
		Return(map[string]struct{}{}, nil)
	mockRepo.EXPECT().MaxChannelSeqTx(gomock.Any(), testChannelID).Return(0, nil)
	// Step 1 batch UPSERT throws an error (original text of the table C note column)
	mockRepo.EXPECT().UpsertMemberTx(gomock.Any(), gomock.Any()).
		Return(errors.New("channel_members batch UPSERT error"))
	// routing: valid=[p1] queried via GetRequireApprovals, permission-free (empty map) -> noApproval=[p1] enters UPSERT
	mockQueryRepo := mocks.NewMockMemberQueryRepository(ctrl)
	mockQueryRepo.EXPECT().GetRequireApprovals(gomock.Any(), []string{pubkeyP1}).
		Return(map[string]bool{}, nil)

	svc := service.NewMemberService(mockRepo, mockQueryRepo, testDB, sbnotifier.NewMemberNotifier(util.NopSb, mockRepo), relaynotifier.NewMemberNotifier(util.NopRelay, util.NopDeleter), util.NopNames, nil, nil, nil, nil, nil, nil, model.Env{})
	_, err := svc.InviteMembers(apicontext.New(), testChannelID,
		req.InviteMembersParams{Pubkeys: []string{pubkeyP1}, EventList: &[]req.NostrEvent{}},
		testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-016: error classification order: valid=0 and capacity is also insufficient -> 7623
// Verify the classification order "first valid=0 -> 7623, then capacity -> 7622".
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
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// CASE-018: metadata.memberCount post-invite convention
// Normal path + extra assertion: active count before 3 + len(succeeded)=2 = 5; linkCode='testlinkcode-c018'.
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
}

// CASE-017: eventList field omitted (JSON key missing) -> 7400
// Note: the DTO is to change to `*[]NostrEvent + required`; the current implementation is still `[]NostrEvent` (lacking required),
// CASE-017 will **not** return 7400 before the DTO rework (it returns code=0). This test writes the designed expectations,
// after the impl phase changes the DTO, the case passes naturally; before the rework the main session can temporarily t.Skip when promoting.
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
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// assertInviteCardPush asserts the channel card private chat Push (channel-card push template): exactly 1,
// goes through the DM endpoint (/pushMessage, chatId routing). wantTarget is the invitee (the only p tag of the DM event) =
// transport layer chatId (handleDM recipient); wantInviter is the inviter (header senderPubkey);
// wantInviterName is the inviter name (username).
func assertInviteCardPush(t *testing.T, wantTarget, wantInviter, wantInviterName, wantEventID string) {
	t.Helper()
	if !testSpyPush.WaitForPushes(1, 2*time.Second) {
		t.Fatalf("expected 1 channel card push, timed out (got=%d)", len(testSpyPush.PushSenderSnapshot()))
	}
	pushes := testSpyPush.PushSenderSnapshot()
	if len(pushes) != 1 {
		t.Fatalf("expected 1 channel card push, got %d", len(pushes))
	}
	c := pushes[0]
	if !c.ViaDM {
		t.Fatalf("channel-card push should use the DM endpoint (/pushMessage), but SendMessage was used")
	}
	if c.Body.MsgType != 18 {
		t.Fatalf("channel-card push MsgType got=%d want=18", c.Body.MsgType)
	}
	if c.Body.ChatType != 1 {
		t.Fatalf("channel-card push ChatType got=%d want=1", c.Body.ChatType)
	}
	if c.Body.ChatID != wantTarget {
		t.Fatalf("channel-card push transport-layer ChatID (invitee) got=%q want=%q", c.Body.ChatID, wantTarget)
	}
	if c.Body.Username != wantInviterName {
		t.Fatalf("channel-card push Username (inviter name) got=%q want=%q", c.Body.Username, wantInviterName)
	}
	if c.Body.Content != "" {
		t.Fatalf("channel-card push Content got=%q want=empty", c.Body.Content)
	}
	if c.Body.EventID != wantEventID {
		t.Fatalf("channel-card push EventID got=%q want=%q", c.Body.EventID, wantEventID)
	}
	if !strings.Contains(c.Body.Event, wantEventID) {
		t.Fatalf("channel-card push Event should carry the DM event (with id=%s), got=%q", wantEventID, c.Body.Event)
	}
	if c.SenderPubkey != wantInviter {
		t.Fatalf("header senderPubkey (inviter) got=%q want=%q", c.SenderPubkey, wantInviter)
	}
	if c.Body.Extra != "" {
		t.Fatalf("channel-card push does not route by extra, Extra should be empty got=%q", c.Body.Extra)
	}
}

// assertNoInviteCardPush asserts no channel card push (CASE-001 all permission-free, no DM event for those with permission enabled).
func assertNoInviteCardPush(t *testing.T) {
	t.Helper()
	if testSpyPush.WaitForPushes(1, 300*time.Millisecond) {
		t.Fatalf("expected 0 channel card pushes, got %d", len(testSpyPush.PushSenderSnapshot()))
	}
}

// =============================================================================
// Caller check (CASE-019 to CASE-024) and eventList signer check (CASE-025)
// =============================================================================

// runInviteCase runs one invitation from a CASE directory: truncate -> seed -> call the API -> compare the response and result.sql.
func runInviteCase(t *testing.T, id string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))
	testSpyMemberNotifier.Reset()
	testSpyRelayPublisher.Reset()
	testSpyPush.Reset()

	path := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, path, headers, util.LoadRequest(t, caseDir(id)))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir(id), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPathTemplate,
	})
}

// assertNothingSent: a rejected invitation publishes nothing to the relay (gray text / eventList), sends no Switchboard
// event and no push.
func assertNothingSent(t *testing.T) {
	t.Helper()
	if n := len(testSpyRelayPublisher.Snapshot()); n != 0 {
		t.Fatalf("want 0 relay publishes, got %d", n)
	}
	if n := len(testSpyMemberNotifier.InvitedSnapshot()); n != 0 {
		t.Fatalf("want 0 Switchboard NotifyMembersInvited calls, got %d", n)
	}
	assertNoInviteCardPush(t)
}

// CASE-019: the caller is not a member of the channel -> 7640
func TestCASE_019(t *testing.T) {
	runInviteCase(t, "CASE-019")
	assertNothingSent(t)
}

// CASE-020: the caller has left -> 7640
func TestCASE_020(t *testing.T) {
	runInviteCase(t, "CASE-020")
	assertNothingSent(t)
}

// CASE-021: the caller is blacklisted (the normal state after blacklisting) -> 7640
func TestCASE_021(t *testing.T) {
	runInviteCase(t, "CASE-021")
	assertNothingSent(t)
}

// CASE-022: the caller is on the blacklist but the member row and role still exist (inconsistent data) -> 7640
func TestCASE_022(t *testing.T) {
	runInviteCase(t, "CASE-022")
	assertNothingSent(t)
}

// CASE-023: a regular member may invite
func TestCASE_023(t *testing.T) {
	runInviteCase(t, "CASE-023")
	if n := len(testSpyMemberNotifier.InvitedSnapshot()); n != 1 {
		t.Fatalf("want 1 Switchboard NotifyMembersInvited call, got %d", n)
	}
}

// CASE-024: an admin may invite
func TestCASE_024(t *testing.T) {
	runInviteCase(t, "CASE-024")
	if n := len(testSpyMemberNotifier.InvitedSnapshot()); n != 1 {
		t.Fatalf("want 1 Switchboard NotifyMembersInvited call, got %d", n)
	}
}

// CASE-025: an eventList event is not signed by the caller -> 7400, no transaction, nothing published
func TestCASE_025(t *testing.T) {
	runInviteCase(t, "CASE-025")
	assertNothingSent(t)
}
