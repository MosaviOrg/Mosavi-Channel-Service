package api036searchchannelmembers

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nbd-wtf/go-nostr/nip19"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Endpoint (API-036): GET /v1/channels/{channelId}/members/search?keyword=&page=&pageSize=
const apiPathTemplate = "/v1/channels/{channelId}/members/search"

// Fixed fixtures (64 HEX). Consistent with the literals in each CASE data.sql / response.json.
var (
	testChannelID = strings.Repeat("c", 64) // channel
	pkOwner       = strings.Repeat("a", 64) // owner
	pkM1          = strings.Repeat("1", 64) // member
	pkM2          = strings.Repeat("2", 64) // member
	pkM3          = strings.Repeat("3", 64) // member
	pkHidden      = strings.Repeat("4", 64) // member, stealth (CASE-023 data.sql additionally uses literal 5555 for a second stealth member)
	pkOutsider    = strings.Repeat("e", 64) // non-channel member
	pkThrottle    = strings.Repeat("7", 64) // caller dedicated to the throttle case (does not collide with the throttle keys of other cases)
)

// Read-only query: no writes. The table list is only for isolating precondition seeds between CASEs.
// mosavi_user.user_profile is a regular table used as a test stand-in (in production it is the same-named cross-schema real table of Mosavi-Api-Service, see TestMain).
var truncateTables = []string{
	"channel_member_traits",
	"channel_members",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
	"channels",
}

// Weak assertion: msg is compared for equality after removing the [XX] prefix. The API-036 response has no timestamp fields, everything else is compared for equality.
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

// Minimum throttle interval (service searchThrottleInterval=700ms). runQuery waits before every request,
// to avoid a false hit of 7605 when the same caller+channelId is used across cases within <700ms (the throttle key pubkey+endpoint+channelId
// is stored in the service singleton sync.Map, which truncate does not clear). The CASE-017 throttle case is bespoke and does not go through this gap.
const throttleGap = 750 * time.Millisecond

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

func reqPath(query string) string {
	return strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1) + query
}

func headers(caller string) map[string]string {
	if caller == "" {
		return map[string]string{}
	}
	return map[string]string{"pubkey": caller}
}

// runQuery: throttle gap -> truncate -> seed -> GET -> response weak assertion (read-only, no result.sql assertion).
func runQuery(t *testing.T, id, query, caller string) {
	t.Helper()
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath(query), headers(caller), nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// CASE-001: alias hit (caller=owner, hit field=alias)
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", "?keyword=tom", pkOwner) }

// CASE-002: name hit (from mosavi_user.user_profile, field=name)
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "?keyword=sato", pkOwner) }

// CASE-003: alias + name hit at the same time (two matchedHighlights)
func TestCASE_003(t *testing.T) { runQuery(t, "CASE-003", "?keyword=tom", pkOwner) }

// CASE-004: exact pubkey hit (64hex), matchedHighlights=[]
func TestCASE_004(t *testing.T) { runQuery(t, "CASE-004", "?keyword="+pkM1, pkOwner) }

// CASE-006: pubkey format but not a member of this channel -> empty result
func TestCASE_006(t *testing.T) { runQuery(t, "CASE-006", "?keyword="+pkOutsider, pkOwner) }

// CASE-007: regular member view filters out other stealth members
func TestCASE_007(t *testing.T) { runQuery(t, "CASE-007", "?keyword=mar", pkM2) }

// CASE-008: owner view keeps stealth members
func TestCASE_008(t *testing.T) { runQuery(t, "CASE-008", "?keyword=mar", pkOwner) }

// CASE-009: caller itself stealth, self exception (hits itself, the other stealth member is still filtered out)
func TestCASE_009(t *testing.T) { runQuery(t, "CASE-009", "?keyword=gho", pkHidden) }

// CASE-011: empty result
func TestCASE_011(t *testing.T) { runQuery(t, "CASE-011", "?keyword=zzz", pkOwner) }

// CASE-012: profile not yet in mosavi_user.user_profile -> alias hit is still returned, name/avatar degrade to empty strings
func TestCASE_012(t *testing.T) { runQuery(t, "CASE-012", "?keyword=tom", pkOwner) }

// CASE-013: keyword all whitespace -> empty after trim -> 7400
func TestCASE_013(t *testing.T) { runQuery(t, "CASE-013", "?keyword=%20%20", pkOwner) }

// CASE-014: pageSize out of range (>100) -> 7400
func TestCASE_014(t *testing.T) { runQuery(t, "CASE-014", "?keyword=tom&pageSize=101", pkOwner) }

// CASE-015: missing Pubkey header -> 7404
func TestCASE_015(t *testing.T) { runQuery(t, "CASE-015", "?keyword=tom", "") }

// CASE-016: not a channel member -> 7640
func TestCASE_016(t *testing.T) { runQuery(t, "CASE-016", "?keyword=tom", pkOutsider) }

// CASE-018: keyword contains the LIKE wildcard `_` -> literal match via ESCAPE (alias 'a_c' hits, 'axc' does not)
func TestCASE_018(t *testing.T) { runQuery(t, "CASE-018", "?keyword=a_c", pkOwner) }

// CASE-022: mode=non_hidden forces returning only non-stealth members even for the owner (marble the stealth member is removed, only marco)
func TestCASE_022(t *testing.T) { runQuery(t, "CASE-022", "?keyword=mar&mode=non_hidden", pkOwner) }

// CASE-023: mode=non_hidden does not return the caller itself when stealth (opposite of the default-mode CASE-009 self exception -> empty list)
func TestCASE_023(t *testing.T) { runQuery(t, "CASE-023", "?keyword=gho&mode=non_hidden", pkHidden) }

// CASE-024: owner mode=hidden_only returns only stealth members (marco the non-stealth member is removed, only marble)
func TestCASE_024(t *testing.T) { runQuery(t, "CASE-024", "?keyword=mar&mode=hidden_only", pkOwner) }

// CASE-025: regular member mode=hidden_only exceeds authority -> 7604 (service-layer precondition)
func TestCASE_025(t *testing.T) { runQuery(t, "CASE-025", "?keyword=mar&mode=hidden_only", pkM2) }

// CASE-026: mode is not an enum value -> 7400 (binding oneof)
func TestCASE_026(t *testing.T) { runQuery(t, "CASE-026", "?keyword=tom&mode=all", pkOwner) }

// CASE-005: exact pubkey hit (npub) -- bespoke, the npub is encoded from hex at runtime.
func TestCASE_005(t *testing.T) {
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	npub, err := nip19.EncodePublicKey(pkM1)
	if err != nil {
		t.Fatalf("encode npub: %v", err)
	}
	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?keyword="+npub), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.list").([]any)
	if len(list) != 1 {
		t.Fatalf("an exact npub match should hit 1 row, got %d (body=%s)", len(list), string(resp))
	}
	if p := util.LookupJSONString(t, resp, "data.list.0.pubkey"); p != pkM1 {
		t.Fatalf("expected to hit pkM1, got %s", p)
	}
	if hl, _ := util.LookupJSONValue(t, resp, "data.list.0.matchedHighlights").([]any); len(hl) != 0 {
		t.Fatalf("matchedHighlights should be empty for an exact pubkey match, got %v", hl)
	}
}

// CASE-010: pagination page 2 (ascending by pubkey, no duplicates or omissions) -- bespoke, two calls.
func TestCASE_010(t *testing.T) {
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	// Three matching members M1/M2/M3 (alias all contain "aaa"), pageSize=2.
	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=aaa&page=1&pageSize=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page1 status=%d body=%s", status, string(resp))
	}
	if hm := util.LookupJSONValue(t, resp, "data.hasMore"); hm != true {
		t.Fatalf("page1 expected hasMore=true, got %v", hm)
	}
	if p := util.LookupJSONString(t, resp, "data.list.0.pubkey"); p != pkM1 {
		t.Fatalf("page1[0] expected M1, got %s", p)
	}
	if p := util.LookupJSONString(t, resp, "data.list.1.pubkey"); p != pkM2 {
		t.Fatalf("page1[1] expected M2, got %s", p)
	}

	// Page-turn interval > 700ms: the throttle key pubkey+endpoint+channelId does not distinguish page numbers, back-to-back requests would falsely hit 7605;
	// this case verifies pagination correctness (no duplicates or omissions), not throttle timing, so the throttle window is skipped.
	time.Sleep(throttleGap)
	status, resp2 := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=aaa&page=2&pageSize=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page2 status=%d body=%s", status, string(resp2))
	}
	list2, _ := util.LookupJSONValue(t, resp2, "data.list").([]any)
	if len(list2) != 1 {
		t.Fatalf("page2 expected 1 row, got %d", len(list2))
	}
	if p := util.LookupJSONString(t, resp2, "data.list.0.pubkey"); p != pkM3 {
		t.Fatalf("page2[0] expected M3, got %s", p)
	}
	if hm := util.LookupJSONValue(t, resp2, "data.hasMore"); hm != false {
		t.Fatalf("page2 expected hasMore=false, got %v", hm)
	}
}

// CASE-017: throttle hit -- bespoke. Two requests with the same caller+channelId within 700ms, the 2nd gets 7605.
func TestCASE_017(t *testing.T) {
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))

	// 1st: the throttle key appears for the first time -> allowed -> 200.
	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=tom"), headers(pkThrottle), nil)
	if status != 200 {
		t.Fatalf("first status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("first expected code=0, got %v", code)
	}

	// 2nd: resend immediately (<700ms) -> hits the throttle -> 7605.
	_, resp2 := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=tom"), headers(pkThrottle), nil)
	if code := util.LookupJSONValue(t, resp2, "code"); code != float64(7605) {
		t.Fatalf("second expected code=7605, got %v (body=%s)", code, string(resp2))
	}
}
