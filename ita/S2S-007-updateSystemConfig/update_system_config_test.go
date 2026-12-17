// Package s2s007updatesystemconfig E2E: S2S-007 update system configuration.
//
// Endpoint: PUT /internal/v1/system-config, whole-row PUT, all fields optional (only the passed fields are updated).
// No Pubkey authentication, not encrypted; uses the real DB of app.NewServer (testcontainers).
package s2s007updatesystemconfig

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

// dbInt reads the system_config column value directly to verify persistence.
func dbInt(t *testing.T, col string) int {
	t.Helper()
	var n int
	if err := testDB.Db.QueryRow("SELECT " + col + " FROM system_config WHERE id = 1").Scan(&n); err != nil {
		t.Fatalf("failed to read system_config.%s: %v", col, err)
	}
	return n
}

func putConfig(t *testing.T, jsonBody string) (int, []byte) {
	t.Helper()
	return util.CallAPI(t, testEngine, "PUT", apiPath, map[string]string{}, []byte(jsonBody))
}

// CASE-001: single-field update -> that field is updated, the others unchanged.
func TestCASE_001_SingleField(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) })

	status, resp := putConfig(t, `{"transferExpireMinutes":1440}`)
	if status != 200 || codeOf(t, resp) != 0 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	if got := intField(t, resp, "transferExpireMinutes"); got != 1440 {
		t.Errorf("response transferExpireMinutes=%d, expected 1440", got)
	}
	if got := intField(t, resp, "memberLimit"); got != 19999 {
		t.Errorf("response memberLimit=%d, expected to stay 19999", got)
	}
	if got := dbInt(t, "transfer_expire_minutes"); got != 1440 {
		t.Errorf("DB transfer_expire_minutes=%d, expected 1440", got)
	}
}

// CASE-002: multi-field update -> only the passed fields are updated, the fields not passed are kept.
func TestCASE_002_MultiField(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) })

	status, resp := putConfig(t, `{"memberLimit":5000,"adminLimit":5}`)
	if status != 200 || codeOf(t, resp) != 0 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	if got := intField(t, resp, "memberLimit"); got != 5000 {
		t.Errorf("memberLimit=%d, expected 5000", got)
	}
	if got := intField(t, resp, "adminLimit"); got != 5 {
		t.Errorf("adminLimit=%d, expected 5", got)
	}
	if got := intField(t, resp, "transferExpireMinutes"); got != 4320 {
		t.Errorf("transferExpireMinutes=%d, expected to stay 4320", got)
	}
}

// CASE-003: update all fields.
func TestCASE_003_AllFields(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) })

	status, resp := putConfig(t, `{"memberLimit":100,"adminLimit":2,"searchMemberThreshold":50,"searchCreatedDays":3,"transferExpireMinutes":60}`)
	if status != 200 || codeOf(t, resp) != 0 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	wants := map[string]int{"memberLimit": 100, "adminLimit": 2, "searchMemberThreshold": 50, "searchCreatedDays": 3, "transferExpireMinutes": 60}
	for k, want := range wants {
		if got := intField(t, resp, k); got != want {
			t.Errorf("data.%s=%d, expected %d", k, got, want)
		}
	}
}

// CASE-004: empty body ({}) -> idempotent, business fields unchanged.
func TestCASE_004_EmptyBody(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) })

	status, resp := putConfig(t, `{}`)
	if status != 200 || codeOf(t, resp) != 0 {
		t.Fatalf("status=%d body=%s", status, string(resp))
	}
	if got := intField(t, resp, "transferExpireMinutes"); got != 4320 {
		t.Errorf("transferExpireMinutes=%d, expected to stay 4320", got)
	}
	if got := dbInt(t, "member_limit"); got != 19999 {
		t.Errorf("DB member_limit=%d, expected to stay 19999", got)
	}
}

// CASE-005: validity period out of range (0) -> 7400, DB unchanged.
func TestCASE_005_ExpireZero(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) })

	status, resp := putConfig(t, `{"transferExpireMinutes":0}`)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if c := codeOf(t, resp); c != 7400 {
		t.Fatalf("code=%d, expected 7400 body=%s", c, string(resp))
	}
	if got := dbInt(t, "transfer_expire_minutes"); got != 4320 {
		t.Errorf("DB transfer_expire_minutes=%d, expected to remain 4320", got)
	}
}

// CASE-006: negative value (memberLimit=-1) -> 7400.
func TestCASE_006_Negative(t *testing.T) {
	util.ResetSystemConfig(t, testDB.Db)
	t.Cleanup(func() { util.ResetSystemConfig(t, testDB.Db) })

	status, resp := putConfig(t, `{"memberLimit":-1}`)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	if c := codeOf(t, resp); c != 7400 {
		t.Fatalf("code=%d, expected 7400 body=%s", c, string(resp))
	}
}
