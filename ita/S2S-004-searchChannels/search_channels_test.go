package s2s004searchchannels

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

// Endpoint (S2S-004): GET /internal/v1/search?pubkey=<hex>&keyword=&page=1&pageSize=
// Unencrypted S2S entry, reuses the API-025 SearchChannels service; the caller pubkey goes in the query (no Pubkey header).
// The hit fixture is reused from API-025 CASE-001 (same response).
const apiPath = "/internal/v1/search"

var testCallerPubkey = strings.Repeat("f", 64)

var truncateTables = []string{
	"channel_blacklist",
	"channel_members",
	"channels",
}

var weakRules = util.WeakRules{
	"data.unjoinedChannelList.0.channelId": "regex:^[0-9a-f]{64}$",
	"data.unjoinedChannelList.1.channelId": "regex:^[0-9a-f]{64}$",
	"data.unjoinedChannelList.2.channelId": "regex:^[0-9a-f]{64}$",
	"msg":                                  "strip-bracket-eq",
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

// CASE-001: hit the first screen of unjoined public channels (pubkey in the query) -> unjoinedChannelList (same as API-025).
func TestCASE_001(t *testing.T) {
	runQuery(t, "CASE-001", "pubkey="+testCallerPubkey+"&keyword=mos&page=1&pageSize=20")
}

// CASE-002: missing pubkey query -> 7404 (controller entry validation, DB is not queried).
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", "keyword=mos") }
