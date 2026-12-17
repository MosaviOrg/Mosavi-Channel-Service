package s2s003previewbylinkcode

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

// Endpoint (S2S-003): GET /internal/v1/links/preview?linkCode=ch_xxx
// Unencrypted S2S entry, reuses the API-004 PreviewByLinkCode service; no Pubkey authentication / no header.
// The response is the same as the public API-004 version (the hit fixture is reused from API-004 CASE-001).
const apiPath = "/internal/v1/links/preview"

// Table cleanup (preview reads channel_invite_links / channels / channel_members; child tables first, parent tables after).
var truncateTables = []string{
	"channel_invite_links",
	"channel_members",
	"channels",
}

// The response is deterministic; msg uses strip-bracket-eq as a fallback for short code prefix differences.
var weakRules = util.WeakRules{
	"msg": "strip-bracket-eq",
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
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

func caseDir(id string) string { return "./" + id }

// runQuery: truncate -> seed -> GET (no header, internal endpoint; linkCode in the query) -> weak assertion.
func runQuery(t *testing.T, id, linkCode string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPI(t, testEngine, "GET", apiPath+"?linkCode="+linkCode, map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// CASE-001: valid ch_ linkCode -> type=channel + ChannelMetadata (memberCount=2).
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", "ch_abc12345xyz") }

// CASE-002: linkCode misses (does not exist / revoked, merged) -> 7610.
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "ch_nonexist123") }

// CASE-003: no ch_ prefix (gr_) -> 7610 (service prefix guard, DB is not queried).
func TestCASE_003(t *testing.T) { runQuery(t, "CASE-003", "gr_abc12345xyz") }
