// Package s2s008triggercronjob E2E: S2S-008 manual trigger of background jobs.
//
// Endpoint: POST /internal/v1/tasks/:jobName, generic jobName dispatch, the allowlist currently only has
// sweep-transfer-expiry. Uses the real DB of app.NewServer (testcontainers); the push channels
// are intercepted with spy decorators (avoiding real Switchboard/Push transport; the correctness of the expiry push itself is covered by
// the ita/cron sweep E2E, this suite only verifies the HTTP trigger + allowlist + affected count).
package s2s008triggercronjob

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
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

const (
	tasksPath    = "/internal/v1/tasks/"
	sweepJob     = "sweep-transfer-expiry"
	e2eChannelID = "6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2"
	e2eFromOwner = "2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51"
)

var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
)

func TestMain(m *testing.M) {
	util.RequireTestEnv()
	app := fxapp.NewServer(
		// Intercept the three expiry push channels to avoid real transport (no assertions, only a no-op intercept).
		fx.Decorate(func(_ sbnotifier.ChannelNotifier) sbnotifier.ChannelNotifier { return &util.ChannelNotifierSpy{} }),
		fx.Decorate(func(_ sbnotifier.NotificationNotifier) sbnotifier.NotificationNotifier {
			return &util.NotificationNotifierSpy{}
		}),
		fx.Decorate(func(_ pushnotifier.PushSender) pushnotifier.PushSender { return &util.PushSenderSpy{} }),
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

func cleanTransfers(t *testing.T) {
	t.Helper()
	if err := testDB.DB.Exec("DELETE FROM channel_transfers").Error; err != nil {
		t.Fatalf("failed to clear channel_transfers: %v", err)
	}
}

// seedExpiredPending directly inserts one timed-out pending transfer (to_pubkey uniquely distinguishes multiple rows).
func seedExpiredPending(t *testing.T, toPubkey string) {
	t.Helper()
	tr := &modelgorm.ChannelTransfer{
		TransferID: toPubkey, // just needs to be unique
		ChannelID:  e2eChannelID,
		FromPubkey: e2eFromOwner,
		ToPubkey:   toPubkey,
		Status:     modelgorm.TransferStatusPending,
		ExpiresAt:  time.Now().Add(-time.Hour),
	}
	if err := testDB.DB.Create(tr).Error; err != nil {
		t.Fatalf("failed to seed channel_transfers: %v", err)
	}
}

func intField(t *testing.T, body []byte, path string) int {
	t.Helper()
	v := util.LookupJSONValue(t, body, path)
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("field %s is not a number: %v", path, v)
	}
	return int(f)
}

func codeOf(t *testing.T, body []byte) int {
	t.Helper()
	f, _ := util.LookupJSONValue(t, body, "code").(float64)
	return int(f)
}

func trigger(t *testing.T, jobName string) (int, []byte) {
	t.Helper()
	return util.CallAPI(t, testEngine, "POST", tasksPath+jobName, map[string]string{}, nil)
}

// CASE-001: no candidates -> affected=0.
func TestCASE_001_NoCandidate(t *testing.T) {
	cleanTransfers(t)
	status, resp := trigger(t, sweepJob)
	if status != 200 || codeOf(t, resp) != 0 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	if got := intField(t, resp, "data.affected"); got != 0 {
		t.Fatalf("affected=%d, expected 0", got)
	}
	if job := util.LookupJSONValue(t, resp, "data.job"); job != sweepJob {
		t.Errorf("data.job=%v, expected %s", job, sweepJob)
	}
}

// CASE-002/003: N timed-out pending records -> affected=N, rows flip to expired; idempotent second trigger -> 0.
func TestCASE_002_ExpiredAndIdempotent(t *testing.T) {
	cleanTransfers(t)
	t.Cleanup(func() { cleanTransfers(t) })
	seedExpiredPending(t, strings.Repeat("a", 64))
	seedExpiredPending(t, strings.Repeat("b", 64))

	status, resp := trigger(t, sweepJob)
	if status != 200 || codeOf(t, resp) != 0 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	if got := intField(t, resp, "data.affected"); got != 2 {
		t.Fatalf("affected=%d, expected 2", got)
	}

	var pendingLeft int64
	if err := testDB.DB.Model(&modelgorm.ChannelTransfer{}).
		Where("status = ?", modelgorm.TransferStatusPending).Count(&pendingLeft).Error; err != nil {
		t.Fatalf("failed to count pending: %v", err)
	}
	if pendingLeft != 0 {
		t.Errorf("%d pending rows remain, expected 0 (all flipped to expired)", pendingLeft)
	}

	// Idempotent: the second trigger no longer hits.
	_, resp2 := trigger(t, sweepJob)
	if got := intField(t, resp2, "data.affected"); got != 0 {
		t.Errorf("second trigger affected=%d, expected 0 (idempotent)", got)
	}
}

// CASE-005: job outside the allowlist (alphabetic-backfill) -> 7400.
func TestCASE_005_NotAllowed(t *testing.T) {
	status, resp := trigger(t, "alphabetic-backfill")
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if c := codeOf(t, resp); c != 7400 {
		t.Fatalf("code=%d, expected 7400 body=%s", c, string(resp))
	}
}

// CASE-006: unknown job -> 7400.
func TestCASE_006_Unknown(t *testing.T) {
	status, resp := trigger(t, "not-a-job")
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if c := codeOf(t, resp); c != 7400 {
		t.Fatalf("code=%d, expected 7400 body=%s", c, string(resp))
	}
}
