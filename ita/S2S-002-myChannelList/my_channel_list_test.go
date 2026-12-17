package s2s002mychannellist

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Endpoint (S2S-002): GET /internal/v1/me/channels?pubkey=<hex>&since=&page=&pageSize=
// Unencrypted S2S entry, reuses the API-032 MyChannelList service; the caller pubkey goes in the query (no Pubkey header).
// The hit fixture is reused from API-032 CASE-001 (same response).
const apiPath = "/internal/v1/me/channels"

const testCallerPubkey = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"

// Table cleanup (same as API-032: includes mosavi_user.user_profile to get member name/avatar).
var truncateTables = []string{
	"channel_member_traits",
	"channel_blacklist",
	"channel_invite_links",
	"channel_members",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
	"channels",
}

// metadataList elements become pure ChannelMetadata (channelId is directly on the entry,
// there is no .metadata wrapper any more); memberList elements contain state.
var weakRules = util.WeakRules{
	"data.memberList.*.channelId":   "regex:^[0-9a-f]{64}$",
	"data.metadataList.*.channelId": "regex:^[0-9a-f]{64}$",
	"msg":                           "strip-bracket-eq",
}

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

// runQuery: truncate -> seed -> GET (no header, pubkey + other parameters go in the query) -> weak assertion.
func runQuery(t *testing.T, id, query string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	path := apiPath
	if query != "" {
		path += "?" + query
	}
	status, resp := util.CallAPI(t, testEngine, "GET", path, map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// CASE-001: first full sync (pubkey in the query, since not passed) -> all channels of the user (same as API-032).
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", "pubkey="+testCallerPubkey) }

// CASE-002: missing pubkey query -> 7404 (controller entry validation, DB is not queried).
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "") }

// CASE-003 (core): self is a regular member (no alias) of an active channel -> still appears in
// memberList, state=joined (the old logic would miss the current user because of no alias).
func TestCASE_003(t *testing.T) { runQuery(t, "CASE-003", "pubkey="+testCallerPubkey) }

// CASE-004 (first-sync filter): the first sync (since=0) returns only channels where self state=joined and
// disbanded=false -- ch5 validly joined -> returned (metadata + owner/self joined);
// ch1 left / ch2 removed / ch3 blocked / ch6 disbanded but self not left (MQ-4) -> none returned.
func TestCASE_004(t *testing.T) { runQuery(t, "CASE-004", "pubkey="+testCallerPubkey) }

// CASE-005 (L2 core): delta sync (since), self row unchanged but in the channel others admin role changed /
// member with alias changed -> delivered; unchanged owner/self -> not delivered; channels unchanged -> metadataList empty.
// Member V without alias (existing member, updated_at>since) -> deliver role=member (corrects the original assertion that a member without alias is not delivered).
func TestCASE_005(t *testing.T) {
	runQuery(t, "CASE-005", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-010 (core): delta sync (since), existing members in the channel (joined_at<=since) that dropped out of the deliverable set this time
// -> deliver role=member changed rows: B admin revoked (admin->member) / F alias cleared / G transfer demotion (former owner->member);
// Contrast: newly joined member C without alias (joined_at>since) is not delivered, steady-state admin D (updated_at<=since, unchanged) is not delivered.
// channels unchanged -> metadataList empty. Verifies: transitions of existing members that dropped out of the set are delivered, new joins are still covered by memberCount.
func TestCASE_010(t *testing.T) {
	runQuery(t, "CASE-010", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-011 (delivery of others leaving the channel): delta sync (since), others who left the channel (left_at non-null, updated_at>since)
// are filtered by having once been a deliverable object, and state is distinguished by left_reason (same convention as self) -- B was admin and removed -> role=admin,state=removed;
// C had alias and quit voluntarily -> role=member,state=left; K was admin and blacklisted -> role=admin,state=blocked; D was a regular member without alias -> not delivered.
// channels unchanged -> metadataList empty.
func TestCASE_011(t *testing.T) {
	runQuery(t, "CASE-011", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-006 (MQ-3/MQ-4): incremental sync (since>0), channel disbanded but self has not left
// (left_at NULL) -> metadataList disbanded=true (channels.updated_at>since); memberList contains only
// self (state=joined, self row >since), others (owner, MQ-3) are not sent. Disband history is delivered only when since>0
// (the first sync since=0 does not return disbanded channels, see ch6 in CASE-004).
func TestCASE_006(t *testing.T) {
	runQuery(t, "CASE-006", "pubkey="+testCallerPubkey+"&since=1718400000000")
}

// CASE-007 (core): delta sync (since), the channel has no attribute change and the self row is unchanged, only a regular member
// joining changes memberCount -> the write side already bumped channels.updated_at (seed > since) -> metadataList
// still delivers to refresh memberCount (=3); the newly joined member without alias does not enter memberList. Forms a contrast pair with CASE-005.
func TestCASE_007(t *testing.T) {
	runQuery(t, "CASE-007", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-008 (boundary consistency): since = the millisecond value of some row updatedAt, and the row updated_at contains a microsecond remainder.
// The API contract says both updatedAt are 13-digit millisecond cursors -> the delta filters by the returned millisecond value > since. Before the fix the member-side
// microsecond comparison falsely hit when since=the millisecond value (metadataList empty but memberList non-empty, no convergence) -> after the fix both are empty.
func TestCASE_008(t *testing.T) {
	runQuery(t, "CASE-008", "pubkey="+testCallerPubkey+"&since=1781860536134")
}

// CASE-009 (incremental states): incremental sync (since>0) delivers each state of self leaving the channel -- quit voluntarily (left) /
// removed (removed) / blacklisted (blocked) / old detachment defaults to left. Inherits the state computation coverage of the old CASE-004
// (this leave history is delivered only when since>0, the first sync since=0 does not return it, see CASE-004).
// the left_info of all 4 channels has no valid metadata snapshot (channelId missing) -> metadata falls back to the live row,
// this case still verifies that the self left-state computation is not affected by the snapshot branch (the snapshot branch is in CASE-012).
func TestCASE_009(t *testing.T) {
	runQuery(t, "CASE-009", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-012 (metadata departure snapshot of a channel self has left): incremental sync (since>0), for channels self has left
// metadata returns the left_info departure snapshot instead -- A has a full snapshot (after rename / member additions it still returns the departure state A old name/memberCount=3/
// linkCode=""/updatedAt=left_at) / B disbanded after departure (disband takes priority, the live row with disbanded=true is still delivered) /
// C snapshot missing (only left_reason, no channelId -> fall back to the live row C new name). The self-only path does not send the owner entry.
func TestCASE_012(t *testing.T) {
	runQuery(t, "CASE-012", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-013: first full sync (since=0 passed explicitly) -> equivalent to not passing since, response same as CASE-001.
func TestCASE_013(t *testing.T) {
	runQuery(t, "CASE-013", "pubkey="+testCallerPubkey+"&since=0")
}

// CASE-014: basic form of delta sync -- of two active channels only one changed (channels + member rows >since),
// the unchanged channel (channels and all member rows <=since) is not returned at all.
func TestCASE_014(t *testing.T) {
	runQuery(t, "CASE-014", "pubkey="+testCallerPubkey+"&since=1720000000000")
}

// CASE-015: merge-sort pagination split (pagination example) -- merged result set of 6 entries, pageSize=5/page=1 current page
// [meta,meta,mem,mem,meta] -> 3 in metadataList + 2 in memberList, hasMore=true.
func TestCASE_015(t *testing.T) {
	runQuery(t, "CASE-015", "pubkey="+testCallerPubkey+"&since=1720000000000&page=1&pageSize=5")
}

// CASE-016: multi-page turning -- same since, page=2/pageSize=2 hits the 3rd and 4th entries in merge order (both member entries),
// not overlapping page=1 (two metadata); the fixture reuses CASE-015.
func TestCASE_016(t *testing.T) {
	runQuery(t, "CASE-016", "pubkey="+testCallerPubkey+"&since=1720000000000&page=2&pageSize=2")
}

// CASE-017: negative since -> 7400 (binding min=0, controller entry validation, DB is not queried).
func TestCASE_017(t *testing.T) {
	runQuery(t, "CASE-017", "pubkey="+testCallerPubkey+"&since=-1")
}

// CASE-018: page=0 -> 7400 (*int pointer binding min=1, passing 0 triggers validation, DB is not queried).
func TestCASE_018(t *testing.T) {
	runQuery(t, "CASE-018", "pubkey="+testCallerPubkey+"&page=0")
}

// CASE-019: pageSize out of range (1001 > max 1000) -> 7400 (controller entry validation, DB is not queried).
func TestCASE_019(t *testing.T) {
	runQuery(t, "CASE-019", "pubkey="+testCallerPubkey+"&pageSize=1001")
}

// CASE-021 (cursor regression): the fixture reuses CASE-004, since = the maxUpdatedAt returned by the
// CASE-004 first sync (full-set maximum, including left/disbanded rows that were not delivered) -> empty delta: stale
// left/disbanded entries are no longer delivered as corrections; the original maxUpdatedAt stays stable without regression. CASE-020 is a service
// layer mock unit test (internal/service/preference_test.go), with no ita directory.
func TestCASE_021(t *testing.T) {
	runQuery(t, "CASE-021", "pubkey="+testCallerPubkey+"&since=1720000030000")
}

// CASE-022 (empty-delta early return cursor): the fixture reuses CASE-009 (all of self
// has left, no active channel), since = the maximum updatedAt of self member rows -> selfChanged/activeIDs
// are both empty and take the early return; maxUpdatedAt still returns the full-set maximum (channel row updated after departure, not in the delta)
// -- in the empty-delta branch the cursor does not regress and moves forward.
func TestCASE_022(t *testing.T) {
	runQuery(t, "CASE-022", "pubkey="+testCallerPubkey+"&since=1720000004000")
}
