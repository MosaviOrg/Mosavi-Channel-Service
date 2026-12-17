// Package s2s006getsystemconfig E2E: S2S-006 read system configuration.
//
// Endpoint: GET /internal/v1/system-config -> {code:0,data:{...all system_config fields}}.
// No Pubkey authentication, not encrypted; uses the real DB of app.NewServer (testcontainers).
package s2s006getsystemconfig

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

const apiPath = "/internal/v1/system-config"

var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
)

func TestMain(m *testing.M) {
	util.RequireTestEnv()
	app := fxapp.NewServer(fx.Populate(&testEngine, &testDB), fx.NopLogger)
	if err := app.Start(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fx start: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = app.Stop(context.Background())
	os.Exit(code)
}

// intField takes the response data.<key> and asserts it is an integer (JSON number -> float64).
func intField(t *testing.T, body []byte, key string) int {
	t.Helper()
	v := util.LookupJSONValue(t, body, "data."+key)
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("field data.%s is not a number: %v", key, v)
	}
	return int(f)
}

func codeOf(t *testing.T, body []byte) int {
	t.Helper()
	v := util.LookupJSONValue(t, body, "code")
	f, _ := v.(float64)
	return int(f)
}

// CASE-001: baseline read -> all fields equal the seed defaults (transferExpireMinutes=4320).
func TestCASE_001_Default(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)

	status, resp := util.CallAPI(t, testEngine, "GET", apiPath, map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if c := codeOf(t, resp); c != 0 {
		t.Fatalf("code=%d body=%s", c, string(resp))
	}
	wants := map[string]int{
		"memberLimit":           19999,
		"adminLimit":            10,
		"searchMemberThreshold": 100,
		"searchCreatedDays":     7,
		"transferExpireMinutes": 4320,
	}
	for k, want := range wants {
		if got := intField(t, resp, k); got != want {
			t.Errorf("data.%s=%d, expected %d", k, got, want)
		}
	}
	if ts := util.LookupJSONValue(t, resp, "data.updatedAt"); ts == nil {
		t.Errorf("data.updatedAt is missing")
	}
}

// CASE-002: read after operations changed the value -> transferExpireMinutes reflects the new value.
func TestCASE_002_AfterUpdate(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	if _, err := testDB.Db.Exec("UPDATE system_config SET transfer_expire_minutes = 1440 WHERE id = 1"); err != nil {
		t.Fatalf("failed to change transfer_expire_minutes: %v", err)
	}

	status, resp := util.CallAPI(t, testEngine, "GET", apiPath, map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if got := intField(t, resp, "transferExpireMinutes"); got != 1440 {
		t.Fatalf("transferExpireMinutes=%d, expected 1440", got)
	}
}

// CASE-003: singleton row missing -> 7502.
func TestCASE_003_MissingRow(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	if _, err := testDB.Db.Exec("DELETE FROM system_config WHERE id = 1"); err != nil {
		t.Fatalf("failed to delete system_config: %v", err)
	}
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) }) // reset, prevents leaking into other cases/packages

	status, resp := util.CallAPI(t, testEngine, "GET", apiPath, map[string]string{}, nil)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if c := codeOf(t, resp); c != 7502 {
		t.Fatalf("code=%d, expected 7502 body=%s", c, string(resp))
	}
}
