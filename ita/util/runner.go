package util

// runner.go: test execution driver -- fixture loading, SQL execution, HTTP calls.

import (
	"bytes"
	"database/sql"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// --------------------------------------------------------------------
// Fixture loading
// --------------------------------------------------------------------

// LoadRequest reads the raw text of <caseDir>/input/request.json.
func LoadRequest(t *testing.T, caseDir string) []byte {
	t.Helper()
	return mustReadFile(t, filepath.Join(caseDir, "input", "request.json"))
}

// LoadResponse reads the raw text of <caseDir>/output/response.json.
func LoadResponse(t *testing.T, caseDir string) []byte {
	t.Helper()
	return mustReadFile(t, filepath.Join(caseDir, "output", "response.json"))
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("testutil: read %s: %v", p, err)
	}
	return b
}

// --------------------------------------------------------------------
// SQL execution
// --------------------------------------------------------------------

// RunSeedSQL executes <caseDir>/input/data.sql; a first line `-- no seed` is treated as a no-op.
func RunSeedSQL(t *testing.T, db *sql.DB, caseDir string) {
	t.Helper()
	p := filepath.Join(caseDir, "input", "data.sql")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("util.RunSeedSQL: read %s: %v", p, err)
	}
	content := strings.TrimSpace(string(b))
	if content == "" || strings.HasPrefix(content, "-- no seed") {
		return
	}
	if _, err := db.Exec(content); err != nil {
		t.Fatalf("util.RunSeedSQL: exec %s: %v", p, err)
	}
}

// TruncateTables TRUNCATEs tables in the given order (RESTART IDENTITY CASCADE), and resets
// the system_config singleton row to the baseline values.
// The tables order should be the reverse of the INSERT steps (foreign-key dependent side cleared first).
//
// system_config is a globally resident singleton row, not within the range of business table clearing; if not reset, after the data.sql of some case
// lowers member_limit / admin_limit with ON CONFLICT DO UPDATE the values would persist
// and leak across cases / packages (for example polluting the 19999 capacity assumption of API-024 CASE-015 into 100).
// So at the start of every case it is reset to the baseline together with truncate; this call precedes RunSeedSQL, and cases that need custom
// thresholds can still override them in their data.sql.
func TruncateTables(t *testing.T, db *sql.DB, tables []string) {
	t.Helper()
	for _, tbl := range tables {
		if _, err := db.Exec("TRUNCATE TABLE " + tbl + " RESTART IDENTITY CASCADE"); err != nil {
			t.Fatalf("util.TruncateTables: truncate %s: %v", tbl, err)
		}
	}
	ResetSystemConfig(t, db)
}

// ResetSystemConfig resets the system_config singleton row (id=1) to the baseline values
// (member_limit 19999 / admin_limit 10 / search_member_threshold 100 /
// search_created_days 7 / transfer_expire_minutes 4320, same convention as seedSystemConfig in internal/infra/db.go
// + the table column defaults).
// UPSERT is idempotent: insert if the row is missing, overwrite back to the baseline if it exists (including the search threshold + transfer validity period, to avoid a suite
// lowering a value and polluting other suites, e.g. S2S-007 changing transfer_expire_minutes to 10 which leaks into API-005).
func ResetSystemConfig(t *testing.T, db *sql.DB) {
	t.Helper()
	const q = `INSERT INTO system_config (id, member_limit, admin_limit, search_member_threshold, search_created_days, transfer_expire_minutes) VALUES (1, 19999, 10, 100, 7, 4320)
		ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit, admin_limit = EXCLUDED.admin_limit, search_member_threshold = EXCLUDED.search_member_threshold, search_created_days = EXCLUDED.search_created_days, transfer_expire_minutes = EXCLUDED.transfer_expire_minutes`
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("util.ResetSystemConfig: %v", err)
	}
}

// --------------------------------------------------------------------
// HTTP calls (in-process, no port listening)
// --------------------------------------------------------------------

// CallAPI issues a request on the in-process gin engine.
// The key/value in headers are set as is; Content-Type defaults to application/json (headers can override it).
func CallAPI(t *testing.T, engine *gin.Engine, method, path string, headers map[string]string, body []byte) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	respBody, _ := io.ReadAll(rec.Body)
	return rec.Code, respBody
}
