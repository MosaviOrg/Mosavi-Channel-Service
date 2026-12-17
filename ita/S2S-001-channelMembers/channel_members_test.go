package s2s001channelmembers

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

// Endpoint (service-to-service internal endpoint): GET /internal/v1/channels/{channelId}/members
// Response {code:0, data:{channelMembers:[...]}}, pubkey ASC; no Pubkey authentication, not encrypted.
const apiPathTemplate = "/internal/v1/channels/{channelId}/members"

var (
	testChannelID = strings.Repeat("c", 64)
	pkOwner       = strings.Repeat("a", 64)
	pkM2          = strings.Repeat("2", 64) //nolint:unused // referenced as a literal by the CASE-001 fixture
)

var truncateTables = []string{
	"channel_member_traits",
	"channel_members",
	"channels",
}

// The response is a deterministic pubkey list, no weak rules needed (msg uses strip-bracket-eq as a fallback for Chinese text / prefix differences).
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

func reqPath(channelID string) string {
	return strings.Replace(apiPathTemplate, "{channelId}", channelID, 1)
}

// runQuery: truncate -> seed -> GET (no header, internal endpoint) -> response weak assertion.
func runQuery(t *testing.T, id, channelID string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath(channelID), map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// CASE-001: channel has active members (owner + member2) -> channelMembers ordered by pubkey ASC ("2..." < "a...").
func TestCASE_001(t *testing.T) { runQuery(t, "CASE-001", testChannelID) }

// CASE-002: channel does not exist / has no active members -> channelMembers is an empty array (not null).
func TestCASE_002(t *testing.T) { runQuery(t, "CASE-002", testChannelID) }

// CASE-003: only active members are counted (those with non-null left_at are excluded).
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath(testChannelID), map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	list, _ := util.LookupJSONValue(t, resp, "data.channelMembers").([]any)
	if len(list) != 1 || list[0].(string) != pkOwner {
		t.Fatalf("expected only the owner (members who left are excluded), got %v", list)
	}
}
