package api037searchchannelblacklist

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

// Endpoint (API-037): GET /v1/channels/{channelId}/blacklist/search?keyword=&page=&pageSize=
const apiPathTemplate = "/v1/channels/{channelId}/blacklist/search"

// Fixed fixtures (64 HEX). Consistent with the literals in each CASE data.sql / response.json.
var (
	testChannelID = strings.Repeat("c", 64) // channel
	pkOwner       = strings.Repeat("a", 64) // owner (member + role)
	pkAdmin       = strings.Repeat("b", 64) // admin (member + role)
	pkMember      = strings.Repeat("2", 64) // regular member (for the unauthorized case)
	pkOutsider    = strings.Repeat("e", 64) // non-member (for the unauthorized case)
	pkB1          = strings.Repeat("d", 64) // blacklisted user
	pkB2          = strings.Repeat("f", 64) //nolint:unused // blacklisted user; referenced as a literal by the CASE-001~004 / 016 fixtures
)

// Read-only query: no writes. truncate includes the mosavi_user.user_profile test stand-in table (in production it is the same-named cross-schema real table of Mosavi-Api-Service, see TestMain).
var truncateTables = []string{
	"channel_blacklist",
	"channel_member_traits",
	"channel_members",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
	"channels",
}

// Weak assertion: msg with the [XX] prefix removed; blockedAt is NOW() at seed time, compared with timestamp:near.
var weakRules = util.WeakRules{
	"msg":                   "strip-bracket-eq",
	"data.list.0.blockedAt": "timestamp:near",
	"data.list.1.blockedAt": "timestamp:near",
	"data.list.2.blockedAt": "timestamp:near",
}

// Minimum throttle interval (service searchThrottleInterval=700ms). Same as API-036: runQuery waits before every request,
// to avoid a false hit of 7605 when the same caller+channelId is used across cases within <700ms. The CASE-015 throttle case is bespoke.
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

// CASE-001: name hit (owner calls, field=name)
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", "?keyword=tom", pkOwner) }

// CASE-002: admin calls
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "?keyword=tom", pkAdmin) }

// CASE-003: exact pubkey hit (64hex), matchedHighlights=[]
func TestCASE_003(t *testing.T) { runQuery(t, "CASE-003", "?keyword="+pkB1, pkOwner) }

// CASE-005: pubkey format but not blacklisted -> empty result
func TestCASE_005(t *testing.T) { runQuery(t, "CASE-005", "?keyword="+pkOutsider, pkOwner) }

// CASE-007: empty result
func TestCASE_007(t *testing.T) { runQuery(t, "CASE-007", "?keyword=zzz", pkOwner) }

// CASE-008: profile not yet in mosavi_user.user_profile -> exact pubkey hit, name/avatar degrade to empty strings
func TestCASE_008(t *testing.T) { runQuery(t, "CASE-008", "?keyword="+pkB1, pkOwner) }

// CASE-009: keyword all whitespace -> 7400
func TestCASE_009(t *testing.T) { runQuery(t, "CASE-009", "?keyword=%20%20", pkOwner) }

// CASE-010: pageSize out of range (>100) -> 7400
func TestCASE_010(t *testing.T) { runQuery(t, "CASE-010", "?keyword=tom&pageSize=101", pkOwner) }

// CASE-011: missing Pubkey header -> 7404
func TestCASE_011(t *testing.T) { runQuery(t, "CASE-011", "?keyword=tom", "") }

// CASE-012: channel disbanded -> 7603 (liveness precondition)
func TestCASE_012(t *testing.T) { runQuery(t, "CASE-012", "?keyword=tom", pkOwner) }

// CASE-013: regular member exceeds authority -> 7604
func TestCASE_013(t *testing.T) { runQuery(t, "CASE-013", "?keyword=tom", pkMember) }

// CASE-014: non-member exceeds authority -> 7604
func TestCASE_014(t *testing.T) { runQuery(t, "CASE-014", "?keyword=tom", pkOutsider) }

// CASE-016: keyword contains the LIKE wildcard `_` -> literal match via ESCAPE (name 'a_c' hits, 'axc' does not)
func TestCASE_016(t *testing.T) { runQuery(t, "CASE-016", "?keyword=a_c", pkOwner) }

// CASE-004: exact pubkey hit (npub) -- bespoke.
func TestCASE_004(t *testing.T) {
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	npub, err := nip19.EncodePublicKey(pkB1)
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
	if p := util.LookupJSONString(t, resp, "data.list.0.pubkey"); p != pkB1 {
		t.Fatalf("expected to hit pkB1, got %s", p)
	}
	if hl, _ := util.LookupJSONValue(t, resp, "data.list.0.matchedHighlights").([]any); len(hl) != 0 {
		t.Fatalf("matchedHighlights should be empty for an exact pubkey match, got %v", hl)
	}
}

// CASE-006: pagination page 2 (ascending by pubkey, no duplicates or omissions) -- bespoke.
func TestCASE_006(t *testing.T) {
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	// Three blacklisted users P1/P2/P3 (name all contain "u"), pageSize=2. pubkey ascending 1<2<3.
	p1 := strings.Repeat("1", 64)
	p2 := strings.Repeat("2", 64)
	p3 := strings.Repeat("3", 64)

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=u&page=1&pageSize=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page1 status=%d body=%s", status, string(resp))
	}
	if hm := util.LookupJSONValue(t, resp, "data.hasMore"); hm != true {
		t.Fatalf("page1 expected hasMore=true, got %v", hm)
	}
	if p := util.LookupJSONString(t, resp, "data.list.0.pubkey"); p != p1 {
		t.Fatalf("page1[0] expected P1, got %s", p)
	}
	if p := util.LookupJSONString(t, resp, "data.list.1.pubkey"); p != p2 {
		t.Fatalf("page1[1] expected P2, got %s", p)
	}

	time.Sleep(throttleGap) // page turns skip the throttle window (the key does not distinguish page numbers)
	status, resp2 := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=u&page=2&pageSize=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page2 status=%d body=%s", status, string(resp2))
	}
	list2, _ := util.LookupJSONValue(t, resp2, "data.list").([]any)
	if len(list2) != 1 {
		t.Fatalf("page2 expected 1 row, got %d", len(list2))
	}
	if p := util.LookupJSONString(t, resp2, "data.list.0.pubkey"); p != p3 {
		t.Fatalf("page2[0] expected P3, got %s", p)
	}
	if hm := util.LookupJSONValue(t, resp2, "data.hasMore"); hm != false {
		t.Fatalf("page2 expected hasMore=false, got %v", hm)
	}
}

// CASE-015: throttle hit -- bespoke. Two requests with the same caller+channelId within 700ms, the 2nd gets 7605.
func TestCASE_015(t *testing.T) {
	time.Sleep(throttleGap)
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-015"))

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=tom"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("first status=%d body=%s", status, string(resp))
	}
	if code := util.LookupJSONValue(t, resp, "code"); code != float64(0) {
		t.Fatalf("first expected code=0, got %v", code)
	}

	_, resp2 := util.CallAPI(t, testEngine, "GET", reqPath("?keyword=tom"), headers(pkOwner), nil)
	if code := util.LookupJSONValue(t, resp2, "code"); code != float64(7605) {
		t.Fatalf("second expected code=7605, got %v (body=%s)", code, string(resp2))
	}
}
