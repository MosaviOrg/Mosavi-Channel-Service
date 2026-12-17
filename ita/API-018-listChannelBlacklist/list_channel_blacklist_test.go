package api018listchannelblacklist

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Endpoint (API-018): GET /v1/channels/{channelId}/blacklist?cursor=&limit=
const apiPathTemplate = "/v1/channels/{channelId}/blacklist"

// Fixed fixtures (64 HEX). Consistent with the literals in each CASE data.sql / response.json.
var (
	testChannelID = strings.Repeat("c", 64) // channel
	pkOwner       = strings.Repeat("a", 64) // owner
	pkAdmin       = strings.Repeat("b", 64) // admin
	pkMember      = strings.Repeat("d", 64) // regular member (member)
	pkOutsider    = strings.Repeat("e", 64) // non-channel member (no role trait)
	// Blacklist pubkeys (ascending by pubkey: 1 < 2 < 3)
	pkB1 = strings.Repeat("1", 64)
	pkB2 = strings.Repeat("2", 64)
	pkB3 = strings.Repeat("3", 64)
)

// Read-only query: no writes (no audit, no business transaction). The table list is only for isolating precondition seeds between CASEs.
// In reverse order of the foreign key dependencies: child tables (channel_blacklist / channel_member_traits) first, parent table (channels) last.
var truncateTables = []string{
	"channel_blacklist",
	"channel_member_traits",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
	"channels",
}

// Weak assertion: msg with the [XX] short-code prefix stripped is fully equal to the short message (error CASEs go through AssertResponseBody).
// channelId is not in the response structure (ChannelBlacklistEntry has only pubkey/name/avatar), no path to expand.
// nextCursor is null in every CASE, compared by full equality; the non-null base64 pagination assertions go through CASE-003 bespoke.
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
}

var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
	t0         time.Time
)

// fakeProfiles presets the Nostr kind:0 profile (name/picture) of blacklist pubkeys,
// injected via fx.Decorate to replace the production relayProfileFetcher - the integration test has no real relay,
// a fixed fake is used to assert the real name/avatar values. Consistent with the literals in each CASE response.json.
var fakeProfiles = map[string]relaynotifier.NostrProfile{
	pkB1: {Name: "Blacklisted User 1", Avatar: "https://avatar.mosavi.test/1.png"},
	pkB2: {Name: "Blacklisted User 2", Avatar: "https://avatar.mosavi.test/2.png"},
	pkB3: {Name: "Blacklisted User 3", Avatar: "https://avatar.mosavi.test/3.png"},
}

func TestMain(m *testing.M) {
	t0 = time.Now()
	util.RequireTestEnv()

	app := fxapp.NewServer(
		fx.Populate(&testEngine, &testDB),
		// Inject a fake ProfileFetcher to replace the production relay fetch, asserting the real name/avatar.
		fx.Decorate(func(relaynotifier.ProfileFetcher) relaynotifier.ProfileFetcher {
			return util.FakeProfileFetcher{Profiles: fakeProfiles}
		}),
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

// runQuery: truncate → seed → GET → response weak assertion (read-only, no result.sql write assertions).
func runQuery(t *testing.T, id, query, caller string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath(query), headers(caller), nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// runQueryEncrypted: same flow as runQuery, but goes through the encrypted channel (GET encrypts only the response).
func runQueryEncrypted(t *testing.T, id, query, caller string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPIEncrypted(t, testEngine, "GET", reqPath(query), headers(caller), nil, caller)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// CASE-001: owner queries the first page of the blacklist (list ascending by pubkey, hasMore=false, nextCursor=null)
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", "", pkOwner) }

// CASE-002: admin queries the blacklist (admin has the same permission as owner and sees everything)
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "", pkAdmin) }

// CASE-003: cursor pagination is stable (bespoke two calls; cursor anchored on pubkey)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	// First page limit=2 → [B1, B2], hasMore=true
	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?limit=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page1 status=%d body=%s", status, string(resp))
	}
	if hm := util.LookupJSONValue(t, resp, "data.hasMore"); hm != true {
		t.Fatalf("page1 expected hasMore=true, got %v", hm)
	}
	if p := util.LookupJSONString(t, resp, "data.list.0.pubkey"); p != pkB1 {
		t.Fatalf("page1[0] expected B1, got %s", p)
	}
	if p := util.LookupJSONString(t, resp, "data.list.1.pubkey"); p != pkB2 {
		t.Fatalf("page1[1] expected B2, got %s", p)
	}
	cursor := util.LookupJSONString(t, resp, "data.nextCursor")
	if cursor == "" {
		t.Fatalf("page1 nextCursor should not be empty")
	}

	// Second page cursor → [B3], hasMore=false, nextCursor=null (no duplicates / no omissions across the two pages)
	status, resp2 := util.CallAPI(t, testEngine, "GET",
		reqPath("?limit=2&cursor="+cursor), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page2 status=%d body=%s", status, string(resp2))
	}
	if p := util.LookupJSONString(t, resp2, "data.list.0.pubkey"); p != pkB3 {
		t.Fatalf("page2[0] expected B3, got %s", p)
	}
	if hm := util.LookupJSONValue(t, resp2, "data.hasMore"); hm != false {
		t.Fatalf("page2 expected hasMore=false, got %v", hm)
	}
	if nc := util.LookupJSONValue(t, resp2, "data.nextCursor"); nc != nil {
		t.Fatalf("page2 expected nextCursor=null, got %v", nc)
	}
}

// CASE-004: empty blacklist (list=[], hasMore=false, nextCursor=null)
func TestCASE_004(t *testing.T) { runQuery(t, "CASE-004", "", pkOwner) }

// CASE-005: limit out of range (>max) → 7400 (short-circuit before DB)
func TestCASE_005(t *testing.T) { runQuery(t, "CASE-005", "?limit=1001", pkOwner) }

// CASE-006: invalid cursor (decode failure) → 7400 ('!' is not a base64url character; '-'/'_' are valid in URL-safe encoding)
func TestCASE_006(t *testing.T) { runQuery(t, "CASE-006", "?cursor=not!base64", pkOwner) }

// CASE-007: missing Pubkey header -> 7404
func TestCASE_007(t *testing.T) { runQuery(t, "CASE-007", "", "") }

// CASE-008: regular member queries without permission → 7604 (only owner/admin can call)
func TestCASE_008(t *testing.T) { runQuery(t, "CASE-008", "", pkMember) }

// CASE-009: non-channel member queries (no role trait) → 7604 (uniformly 7604, 7640 not distinguished)
func TestCASE_009(t *testing.T) { runQuery(t, "CASE-009", "", pkOutsider) }

// CASE-010: encrypted channel round trip (NIP-44) - same data as CASE-001; GET encrypts only the response, verify decryption is transparent.
func TestCASE_010(t *testing.T) { runQueryEncrypted(t, "CASE-010", "", pkOwner) }

// CASE-011: E2E list query (the sibling API-017 has not landed, seed channel_blacklist directly in place of the AddBlacklist precondition)
// Assert: the ?limit=1000 query response list length = DB channel_blacklist row count, ascending by pubkey.
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	// DB blacklist row count (authoritative source)
	var dbCount int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_blacklist WHERE channel_id=$1`, testChannelID).Scan(&dbCount); err != nil {
		t.Fatalf("countBlacklist: %v", err)
	}

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?limit=1000"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("query status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.list").([]any)
	if len(list) != dbCount {
		t.Fatalf("expected list length = DB row count %d, got %d", dbCount, len(list))
	}
	// Ascending by pubkey: B1 < B2 < B3
	if p := util.LookupJSONString(t, resp, "data.list.0.pubkey"); p != pkB1 {
		t.Fatalf("list[0] expected B1, got %s", p)
	}
	if p := util.LookupJSONString(t, resp, "data.list.2.pubkey"); p != pkB3 {
		t.Fatalf("list[2] expected B3, got %s", p)
	}
}

// CASE-012: disbanded channel (channels.deleted_at non-null) → 7603 (liveness check: query channels and reject disbanded ones; the owner role trait is still there but the channel is invalid)
func TestCASE_012(t *testing.T) { runQuery(t, "CASE-012", "", pkOwner) }
