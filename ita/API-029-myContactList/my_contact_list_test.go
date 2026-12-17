package api029mycontactlist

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
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-029 endpoint).
// The path contains a {channelId} placeholder, the constant uses apiPathTemplate; inside the CASE function body strings.Replace replaces it in place.
const (
	apiMethod        = "POST"
	apiPathTemplate  = "/v1/channels/{channelId}/contacts"
	testCallerPubkey = "dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe"
	testChannelID    = "0000000000000000000000000000000000000000000000000000000000000001"
	// For CASE-010: a channelId with no corresponding channels row in the DB (valid 64 HEX but not seeded)
	missingChannelID = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
)

// Table cleanup list (in reverse dependency order: child tables first / parent tables last)
// Source: the steps involving channel_members / channel_blacklist; require_approval (
// after user_preferences was moved out of mosavi_user) is read via mosavi_user.user_preferences; add channel_audit_logs (verify no audit written) + channels.
var truncateTables = []string{
	"channel_audit_logs",
	"channel_blacklist",
	"channel_members",
	"channels",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
}

// Weak assertion rules (weak-assertion fields + leaf field names expanded to JSON path wildcards, in key dictionary order).
// - data.list.*.pubkey: matches the 64 lowercase HEX regex (the list element index is unknown, use the * wildcard).
// - msg: the server returns a [XX-NNN] short-code prefix, the fixture writes the plain short message; the util strip-bracket-eq rule strips the prefix before comparing.
// Note: list order has no order-dependent assertion and cannot be expressed in a single-field mini-DSL;
// that cross-field order semantics is covered by comparing the response array by pubkey set (util does not implement set-equal yet, this phase accepts order dependence; TODO_RULE).
var weakRules = util.WeakRules{
	"data.list.*.pubkey": "regex:^[0-9a-f]{64}$",
	"msg":                "strip-bracket-eq",
}

// Package-level shared - injected after fx assembly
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

// CASE-001: mixed states returned incrementally
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-002: all default
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-003: empty array
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-004: requireApproval omitted
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-005: same pubkey with multiple non-default items
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-006: pubkeys exceeds 6000
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-007: pubkeys element is not 64 HEX
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-008: missing Pubkey header
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{} // do not pass the pubkey header
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-009: non-channel member
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-010: channelId does not exist
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", missingChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    missingChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-011: channel disbanded (deleted_at non-null + caller left_at non-null)
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-012: duplicate pubkeys + case normalization
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-013: encrypted channel round trip (NIP-44) - same data as CASE-001, verify request decryption + response encryption are transparent.
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))

	apiPath := strings.Replace(apiPathTemplate, "{channelId}", testChannelID, 1)
	headers := map[string]string{"pubkey": util.TestClientPubkey}
	status, resp := util.CallAPIEncrypted(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-013")), util.TestClientPubkey)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": util.TestClientPubkey,
		"channelId":    testChannelID,
		"apiPath":      apiMethod + " " + apiPath,
	})
}
