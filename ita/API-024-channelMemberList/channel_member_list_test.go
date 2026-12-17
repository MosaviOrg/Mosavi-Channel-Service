package api024channelmemberlist

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Endpoint (API-024): GET /v1/channels/{channelId}/members?role=&mode=&keyword=&cursor=&limit=
const apiPathTemplate = "/v1/channels/{channelId}/members"

// Fixed fixtures (64 HEX). Consistent with the literals in each CASE data.sql / response.json.
var (
	testChannelID = strings.Repeat("c", 64) // channel
	pkOwner       = strings.Repeat("a", 64) // owner
	pkAdmin       = strings.Repeat("b", 64) // admin
	pkM1          = strings.Repeat("1", 64) //nolint:unused // member, alias is the 2-character Chinese alias, URL-encoded as %E8%80%81%E7%8E%8B (used for keyword); referenced literally by the CASE-008 fixture
	pkM2          = strings.Repeat("2", 64) // member
	pkHidden      = strings.Repeat("4", 64) // member, stealth
	pkOutsider    = strings.Repeat("e", 64) // non-channel member
)

// Read-only query: no writes. The table list is only for isolating precondition seeds between CASEs.
var truncateTables = []string{
	"channel_member_traits",
	"channel_members",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
	"channels",
}

// Weak assertion: msg with the [XX] prefix stripped; joinedAt/updatedAt are the seed-time NOW(), use timestamp:near.
// channelId is fixed = testChannelID, compared by full equality (no rule set); nextCursor on the last page is null, full equality.
var weakRules = util.WeakRules{
	"msg":                         "strip-bracket-eq",
	"data.memberList.0.joinedAt":  "timestamp:near",
	"data.memberList.0.updatedAt": "timestamp:near",
	"data.memberList.1.joinedAt":  "timestamp:near",
	"data.memberList.1.updatedAt": "timestamp:near",
	"data.memberList.2.joinedAt":  "timestamp:near",
	"data.memberList.2.updatedAt": "timestamp:near",
	"data.memberList.3.joinedAt":  "timestamp:near",
	"data.memberList.3.updatedAt": "timestamp:near",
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
	// indexes (uniqueIndex tag + createIndexes) and the system_config baseline (id=1, member_limit 19999,
	// admin_limit 10) are all created uniformly by the AutoMigrate flow of infra/db.go, no manual creation here.
	// E2E (CASE-015 invite 1000 / CASE-016 appoint 10 admins) is within the 19999 / 10 capacity.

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

// runQuery: truncate → seed → GET → response weak assertion (read-only, no result.sql assertions).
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

// CASE-001: role=all first page (owner+admin+member flattened)
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", "?role=all", pkOwner) }

// CASE-002: single role query (member), caller=admin
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "?role=member", pkAdmin) }

// CASE-003: cursor pagination is stable (bespoke two calls)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	// First page limit=2 → [owner, admin], hasMore=true
	status, resp := util.CallAPI(t, testEngine, "GET", reqPath("?role=all&limit=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page1 status=%d body=%s", status, string(resp))
	}
	if hm := util.LookupJSONValue(t, resp, "data.hasMore"); hm != true {
		t.Fatalf("page1 expected hasMore=true, got %v", hm)
	}
	if p := util.LookupJSONString(t, resp, "data.memberList.0.pubkey"); p != pkOwner {
		t.Fatalf("page1[0] expected owner, got %s", p)
	}
	if p := util.LookupJSONString(t, resp, "data.memberList.1.pubkey"); p != pkAdmin {
		t.Fatalf("page1[1] expected admin, got %s", p)
	}
	cursor := util.LookupJSONString(t, resp, "data.nextCursor")
	if cursor == "" {
		t.Fatalf("page1 nextCursor should not be empty")
	}

	// Second page cursor → [M2], hasMore=false, nextCursor=null
	status, resp2 := util.CallAPI(t, testEngine, "GET",
		reqPath("?role=all&limit=2&cursor="+cursor), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page2 status=%d body=%s", status, string(resp2))
	}
	if p := util.LookupJSONString(t, resp2, "data.memberList.0.pubkey"); p != pkM2 {
		t.Fatalf("page2[0] expected M2, got %s", p)
	}
	if hm := util.LookupJSONValue(t, resp2, "data.hasMore"); hm != false {
		t.Fatalf("page2 expected hasMore=false, got %v", hm)
	}
	if nc := util.LookupJSONValue(t, resp2, "data.nextCursor"); nc != nil {
		t.Fatalf("page2 expected nextCursor=null, got %v", nc)
	}
}

// CASE-004: regular member view filters stealth members
func TestCASE_004(t *testing.T) { runQuery(t, "CASE-004", "?role=all", pkM2) }

// CASE-005: owner/admin view keeps stealth members
func TestCASE_005(t *testing.T) { runQuery(t, "CASE-005", "?role=all", pkOwner) }

// CASE-006: mode=hidden_only (owner view)
func TestCASE_006(t *testing.T) { runQuery(t, "CASE-006", "?role=member&mode=hidden_only", pkOwner) }

// CASE-007: mode=non_hidden
func TestCASE_007(t *testing.T) { runQuery(t, "CASE-007", "?role=all&mode=non_hidden", pkM2) }

// CASE-008: keyword search (the 2-character Chinese alias, URL-encoded as %E8%80%81%E7%8E%8B)
func TestCASE_008(t *testing.T) { runQuery(t, "CASE-008", "?keyword=%E8%80%81%E7%8E%8B", pkM2) }

// CASE-009: empty result (role=admin, no admin)
func TestCASE_009(t *testing.T) { runQuery(t, "CASE-009", "?role=admin", pkM2) }

// CASE-010: role enum out of range → 7400
func TestCASE_010(t *testing.T) { runQuery(t, "CASE-010", "?role=ghost", pkOwner) }

// CASE-011: limit out of range (>max; limit=0 takes the default due to omitempty and does not error) → 7400
func TestCASE_011(t *testing.T) { runQuery(t, "CASE-011", "?limit=1001", pkOwner) }

// CASE-012: missing Pubkey header → 7404
func TestCASE_012(t *testing.T) { runQuery(t, "CASE-012", "?role=all", "") }

// CASE-013: non-channel member → 7640
func TestCASE_013(t *testing.T) { runQuery(t, "CASE-013", "?role=all", pkOutsider) }

// CASE-014: regular member passes mode=hidden_only without permission → 7604
func TestCASE_014(t *testing.T) { runQuery(t, "CASE-014", "?role=member&mode=hidden_only", pkM2) }

// CASE-018: self exception when the caller is stealth
// caller=pkHidden (stealth member), expects memberList to contain owner + member2 + self (pkHidden, isHidden=true);
// the other stealth member pkHidden2 is still filtered (the self exception does not weaken stealth protection of others).
func TestCASE_018(t *testing.T) { runQuery(t, "CASE-018", "?role=all", pkHidden) }

// CASE-019: name/avatar backfilled with real values from mosavi_user.user_profile
// Same member data as CASE-001 + mv profile rows: owner / member2 have profiles → real values returned;
// admin has no mv row -> name/avatar degrade to empty string (contract: missing identity profile returns an empty string).
func TestCASE_019(t *testing.T) { runQuery(t, "CASE-019", "?role=all", pkOwner) }

// CASE-015: E2E create→invite 1000 people→query (scale/pagination smoke test)
func TestCASE_015(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	chID := e2eCreateChannel(t)

	all := genPubkeys(1000)
	for i := 0; i < len(all); i += 100 {
		e2eInviteMembers(t, chID, all[i:i+100])
	}
	if c := countActive(t, chID); c != 1001 { // owner + 1000
		t.Fatalf("expected active members 1001, got %d", c)
	}

	status, resp := util.CallAPI(t, testEngine, "GET",
		"/v1/channels/"+chID+"/members?role=all&limit=1000", headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("query status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.memberList").([]any)
	if len(list) != 1000 { // single page limit 1000
		t.Fatalf("expected memberList length 1000, got %d", len(list))
	}
	if hm := util.LookupJSONValue(t, resp, "data.hasMore"); hm != true { // 1001 > 1000
		t.Fatalf("expected hasMore=true, got %v", hm)
	}
}

// CASE-016: E2E create→invite 100→appoint(seq2~11)→dismiss(seq3~10)→remove members(seq12~15)→query
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	chID := e2eCreateChannel(t)

	all := genPubkeys(100) // all[i] → channel_seq i+2
	e2eInviteMembers(t, chID, all)
	e2eAddAdmins(t, chID, all[0:10])      // seq 2~11
	e2eRemoveAdmins(t, chID, all[1:9])    // seq 3~10 (the remaining seq2=all[0] and seq11=all[9] are admins)
	e2eRemoveMembers(t, chID, all[10:14]) // seq 12~15

	if c := countActive(t, chID); c != 97 { // 1 owner + 100 - 4
		t.Fatalf("expected active members 97, got %d", c)
	}
	if a := countAdmins(t, chID); a != 2 {
		t.Fatalf("expected admin 2, got %d", a)
	}
	for _, pk := range all[10:14] {
		if !isLeft(t, chID, pk) {
			t.Fatalf("expected %s to have left (left_at non-null)", pk)
		}
	}

	// role=admin query should return 2 rows (seq2, seq11)
	status, resp := util.CallAPI(t, testEngine, "GET",
		"/v1/channels/"+chID+"/members?role=admin", headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("query status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.memberList").([]any)
	if len(list) != 2 {
		t.Fatalf("expected role=admin to return 2 rows, got %d", len(list))
	}
}

// CASE-017: encrypted channel round trip (NIP-44) - same data as CASE-001; GET encrypts only the response, verify decryption is transparent.
func TestCASE_017(t *testing.T) { runQueryEncrypted(t, "CASE-017", "?role=all", pkOwner) }

// CASE-020: hidden_only pagination boundary (regression).
// Visible members (seq1~3) come before stealth members (seq4~6); owner view hidden_only&limit=2.
// Verify the is_hidden filter is pushed down to SQL and LIMIT applies to the filtered set: each page is filled with stealth members up to limit,
// pagination has no duplicates or omissions. Before the fix, "Paginate first, then filter" made the first page limit+1 fetch all visible members, and the in-memory filter left it empty.
func TestCASE_020(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-020"))

	pkHidden1 := strings.Repeat("4", 64)
	pkHidden2 := strings.Repeat("5", 64)
	pkHidden3 := strings.Repeat("6", 64)

	// First page: → [hidden1, hidden2], hasMore=true.
	status, resp := util.CallAPI(t, testEngine, "GET",
		reqPath("?role=all&mode=hidden_only&limit=2"), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page1 status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.memberList").([]any)
	if len(list) != 2 {
		t.Fatalf("page1 expected 2 stealth members, got %d", len(list))
	}
	if p := util.LookupJSONString(t, resp, "data.memberList.0.pubkey"); p != pkHidden1 {
		t.Fatalf("page1[0] expected hidden1, got %s", p)
	}
	if p := util.LookupJSONString(t, resp, "data.memberList.1.pubkey"); p != pkHidden2 {
		t.Fatalf("page1[1] expected hidden2, got %s", p)
	}
	if hm := util.LookupJSONValue(t, resp, "data.hasMore"); hm != true {
		t.Fatalf("page1 expected hasMore=true, got %v", hm)
	}
	cursor := util.LookupJSONString(t, resp, "data.nextCursor")
	if cursor == "" {
		t.Fatalf("page1 nextCursor should not be empty")
	}

	// Second page: cursor → [hidden3], hasMore=false, nextCursor=null.
	status, resp2 := util.CallAPI(t, testEngine, "GET",
		reqPath("?role=all&mode=hidden_only&limit=2&cursor="+cursor), headers(pkOwner), nil)
	if status != 200 {
		t.Fatalf("page2 status=%d body=%s", status, string(resp2))
	}
	list2, _ := util.LookupJSONValue(t, resp2, "data.memberList").([]any)
	if len(list2) != 1 {
		t.Fatalf("page2 expected 1 row, got %d", len(list2))
	}
	if p := util.LookupJSONString(t, resp2, "data.memberList.0.pubkey"); p != pkHidden3 {
		t.Fatalf("page2[0] expected hidden3, got %s", p)
	}
	if hm := util.LookupJSONValue(t, resp2, "data.hasMore"); hm != false {
		t.Fatalf("page2 expected hasMore=false, got %v", hm)
	}
	if nc := util.LookupJSONValue(t, resp2, "data.nextCursor"); nc != nil {
		t.Fatalf("page2 expected nextCursor=null, got %v", nc)
	}
}

// ---- E2E helpers (only for CASE-015/016 multi-API orchestration) ----

// genPubkeys generates n deterministic 64 HEX pubkeys (not colliding with the fixed fixture pubkeys).
func genPubkeys(n int) []string {
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = fmt.Sprintf("%064x", 0xd00000+i)
	}
	return out
}

func pubkeysBody(pubkeys []string, withEventList bool) []byte {
	m := map[string]any{"pubkeys": pubkeys}
	if withEventList {
		m["eventList"] = []any{}
	}
	b, _ := json.Marshal(m)
	return b
}

func e2eCreateChannel(t *testing.T) string {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST", "/v1/channels",
		headers(pkOwner), []byte(`{"metadata":{"name":"e2e"}}`))
	if status != 200 {
		t.Fatalf("createChannel status=%d body=%s", status, string(resp))
	}
	return util.LookupJSONString(t, resp, "data.metadata.channelId")
}

func e2ePost(t *testing.T, chID, sub string, body []byte) {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, "POST",
		"/v1/channels/"+chID+sub, headers(pkOwner), body)
	if status != 200 {
		t.Fatalf("POST %s status=%d body=%s", sub, status, string(resp))
	}
}

func e2eInviteMembers(t *testing.T, chID string, pubkeys []string) {
	e2ePost(t, chID, "/members/invite", pubkeysBody(pubkeys, true))
}
func e2eAddAdmins(t *testing.T, chID string, pubkeys []string) {
	e2ePost(t, chID, "/admins", pubkeysBody(pubkeys, false))
}
func e2eRemoveAdmins(t *testing.T, chID string, pubkeys []string) {
	e2ePost(t, chID, "/admins/remove", pubkeysBody(pubkeys, false))
}
func e2eRemoveMembers(t *testing.T, chID string, pubkeys []string) {
	e2ePost(t, chID, "/members/remove", pubkeysBody(pubkeys, false))
}

func countActive(t *testing.T, chID string) int {
	t.Helper()
	var n int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members WHERE channel_id=$1 AND left_at IS NULL`, chID).Scan(&n); err != nil {
		t.Fatalf("countActive: %v", err)
	}
	return n
}

func countAdmins(t *testing.T, chID string) int {
	t.Helper()
	var n int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_member_traits
		   WHERE channel_id=$1 AND trait_category='role' AND trait_type='admin'`, chID).Scan(&n); err != nil {
		t.Fatalf("countAdmins: %v", err)
	}
	return n
}

func isLeft(t *testing.T, chID, pubkey string) bool {
	t.Helper()
	var n int
	if err := testDB.Db.QueryRow(
		`SELECT COUNT(*) FROM channel_members WHERE channel_id=$1 AND pubkey=$2 AND left_at IS NOT NULL`,
		chID, pubkey).Scan(&n); err != nil {
		t.Fatalf("isLeft: %v", err)
	}
	return n > 0
}
