// Package s2ssendpermission is the API-level test (ITA) of the internal endpoint send-permission.
//
// Endpoint: GET /internal/v1/channels/{channelId}/send-permission?pubkey=<pubkey>
// Called by the ws-gateway L1 channel send check.
// The internal endpoint (/internal/v1) uses plaintext (no encryption, no external authentication), so only util.CallAPI is used.
//
// Usage: go test ./ita/S2S-send-permission/... -v -count=1
// When environment variables are missing, util.RequireTestEnv() automatically starts a testcontainers PG.
package s2ssendpermission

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

const apiPathTemplate = "/internal/v1/channels/{channelId}/send-permission"

// Fixed fixtures (64-digit HEX), literally identical to the data.sql / response.json of each CASE.
var (
	chNormal = strings.Repeat("c", 64) // normal channel (not muted, not disbanded)
	chMuted  = strings.Repeat("d", 64) // channel with all members muted
	chGone   = strings.Repeat("e", 64) // disbanded channel

	pkOwner     = strings.Repeat("a", 64) // owner
	pkAdmin     = strings.Repeat("b", 64) // admin
	pkMember    = strings.Repeat("1", 64) // regular member
	pkLeft      = strings.Repeat("2", 64) // member who has quit
	pkBlocked   = strings.Repeat("3", 64) // blacklisted
	pkOutsider  = strings.Repeat("f", 64) // never joined
	pkMutedUser = strings.Repeat("4", 64) // individually muted member
)

// The internal endpoint is read-only with no writes; the table list is used only for precondition seed isolation between CASEs.
var truncateTables = []string{
	"channel_member_traits",
	"channel_blacklist",
	"channel_members",
	"channels",
}

// Weak assertion: msg with the [XX] prefix removed (same as the external endpoints).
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

func reqPath(channelID, pubkey string) string {
	return strings.Replace(apiPathTemplate, "{channelId}", channelID, 1) + "?pubkey=" + pubkey
}

// run: truncate -> seed -> GET -> response weak assertion (internal endpoint in plaintext, no encryption, no header authentication).
func run(t *testing.T, id, channelID, pubkey string) {
	t.Helper()
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir(id))

	status, resp := util.CallAPI(t, testEngine, "GET", reqPath(channelID, pubkey), map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir(id)), weakRules, t0)
}

// CASE-001: active member of a normal channel -> allowed:true
func TestCASE_001(t *testing.T) { run(t, "CASE-001", chNormal, pkMember) }

// CASE-002: never joined -> not a channel member
func TestCASE_002(t *testing.T) { run(t, "CASE-002", chNormal, pkOutsider) }

// CASE-003: quit / removed -> left the channel
func TestCASE_003(t *testing.T) { run(t, "CASE-003", chNormal, pkLeft) }

// CASE-004: blacklisted -> blacklisted
func TestCASE_004(t *testing.T) { run(t, "CASE-004", chNormal, pkBlocked) }

// CASE-005: channel disbanded -> channel dissolved
func TestCASE_005(t *testing.T) { run(t, "CASE-005", chGone, pkMember) }

// CASE-006: all members muted + regular member -> all members muted
func TestCASE_006(t *testing.T) { run(t, "CASE-006", chMuted, pkMember) }

// CASE-007: all members muted + owner -> allowed:true (exempt)
func TestCASE_007(t *testing.T) { run(t, "CASE-007", chMuted, pkOwner) }

// CASE-008: all members muted + admin -> allowed:true (exempt)
func TestCASE_008(t *testing.T) { run(t, "CASE-008", chMuted, pkAdmin) }

// CASE-009: individual mute (not yet expired) -> muted
func TestCASE_009(t *testing.T) { run(t, "CASE-009", chNormal, pkMutedUser) }
