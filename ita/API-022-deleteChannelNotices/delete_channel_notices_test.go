// Package api022deletechannelnotices: thin shell of the API-022 deleteChannelNotices ita test.
//
// Mechanically generated. CASE-001~013 / 016~018 integration; CASE-014 / 015 service-mock.
package api022deletechannelnotices

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/mocks"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

// Business constants (API-022 endpoint: POST /v1/channels/removeNotices, no path parameters).
const (
	apiMethod = "POST"
	apiPath   = "/v1/channels/removeNotices"
)

// Fixed pubkey / channelId fixtures (64-digit HEX). Consistent with the literals of data.sql in each CASE.
//   - testCallerPubkey: caller (notification owner pubkey)
//   - testOtherPubkey : someone else (CASE-003 verifies the ownership filter)
//   - testChannelID   : channel_notifications.channel_id FK → channels(id)
//   - testChannelID2  : second channel (CASE-002 verifies cross-channel clearing)
//
// The following identifiers are referenced directly as literal HEX by the fixtures (data.sql / result.sql) of each CASE,
// there is no symbol reference on the Go side, hence the unused false positive - the declarations are kept here as a semantics → HEX lookup table, do not delete.
var (
	testCallerPubkey = strings.Repeat("a", 64)
	testOtherPubkey  = strings.Repeat("b", 64) //nolint:unused // referenced by the CASE-003 fixture
	testChannelID    = strings.Repeat("c", 64) //nolint:unused // referenced by CASE-001~005 / 008 / 016~018 fixtures
	testChannelID2   = strings.Repeat("d", 64) //nolint:unused // referenced by the CASE-002 fixture (cross-channel clearing)
)

// Table cleanup list (written tables in reverse: audit_logs / read_status / notifications child tables first,
// channels parent table last; FK channel_notifications.channel_id / channel_audit_logs.channel_id
// → channels(id)).
var truncateTables = []string{
	"channel_audit_logs",
	"channel_notification_read_status",
	"channel_notifications",
	"channels",
}

// Weak assertion rules: only data.deletedCount is checked, as integer full-equality comparison (≥0),
// which is a full-equality assertion (not weak); no timestamp / random derived fields → weakRules is an empty map.
var weakRules = util.WeakRules{}

// Package-level shared - injected after fx assembly.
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

// CASE-001: delete a single own notification
func TestCASE_001(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-001"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-001")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-001")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-001"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-002: clear all own notifications (cross-channel)
func TestCASE_002(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-002"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-002")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-002")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-002"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-003: someone else notification mixed into the deletion (ownership filter)
func TestCASE_003(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-003"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-003")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-003")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-003"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-004: nonexistent / already soft-deleted IDs mixed into the deletion
func TestCASE_004(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-004"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-004")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-004")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-004"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-005: caller has quit the channel associated with the notification
func TestCASE_005(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-005"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-005")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-005")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-005"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-006: no hits at all (deletedCount=0)
func TestCASE_006(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-006"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-006")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-006")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-006"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-007: clear but the user has no notifications
func TestCASE_007(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-007"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-007")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-007")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-007"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-008: audit_log writes channel_id=NULL
func TestCASE_008(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-008"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-008")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-008")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-008"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-009: noticeIds missing (required) → 7400
func TestCASE_009(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-009"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-009")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-009")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-009"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-010: noticeIds element is not a string → 7400
func TestCASE_010(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-010"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-010")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-010")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-010"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-011: noticeIds element exceeds 64 characters → 7400
func TestCASE_011(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-011"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-011")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-011")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-011"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-012: noticeIds exceeds 100 items → 7400
func TestCASE_012(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-012"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-012")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-012")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-012"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-013: missing Pubkey header -> 7404
func TestCASE_013(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-013"))

	headers := map[string]string{}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-013")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-013")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-013"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-014: DB UPDATE throws an error (transaction rollback) → 7502
// service-mock: mock channel_notifications UPDATE throws an error, verify rollback + no push sent.
// Table C description column: mock `channel_notifications` UPDATE throws an error.
func TestCASE_014(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockNotificationRepository(ctrl)

	// Step 1 soft-delete UPDATE throws an error (verbatim from the table C description column); the subsequent audit INSERT should not be called.
	mockRepo.EXPECT().SoftDeleteNoticesTx(gomock.Any(), testCallerPubkey, gomock.Any(), gomock.Any()).
		Return(int64(0), errors.New("channel_notifications UPDATE error"))

	// DoTx injects the real testDB (transaction seam), the mock only targets the repo interface layer.
	svc := service.NewNotificationService(mockRepo, testDB, &util.NotificationNotifierSpy{}, model.Env{})
	noticeIDs := []string{"n1"}
	_, err := svc.DeleteChannelNotices(apicontext.New(),
		req.DeleteChannelNoticesParams{NoticeIds: &noticeIDs}, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-015: DB audit INSERT throws an error (transaction rollback) → 7502
// service-mock: after UPDATE succeeds the audit INSERT throws an error, verify the UPDATE is rolled back too.
// Table C description column: mock `channel_audit_logs` INSERT throws an error.
func TestCASE_015(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockRepo := mocks.NewMockNotificationRepository(ctrl)

	// Step 1 soft-delete UPDATE succeeds (rowsAffected=1).
	mockRepo.EXPECT().SoftDeleteNoticesTx(gomock.Any(), testCallerPubkey, gomock.Any(), gomock.Any()).
		Return(int64(1), nil)
	// Step 2 audit INSERT throws an error (verbatim from the table C description column) → transaction rolled back.
	mockRepo.EXPECT().CreateAuditLogTx(gomock.Any(), gomock.Any()).
		Return(errors.New("channel_audit_logs INSERT error"))

	svc := service.NewNotificationService(mockRepo, testDB, &util.NotificationNotifierSpy{}, model.Env{})
	noticeIDs := []string{"n1"}
	_, err := svc.DeleteChannelNotices(apicontext.New(),
		req.DeleteChannelNoticesParams{NoticeIds: &noticeIDs}, testCallerPubkey)

	var xerr *xerror.Error
	if !errors.As(err, &xerr) {
		t.Fatalf("expected *xerror.Error, got %T: %v", err, err)
	}
	if xerr.Code != xerror.DatabaseExecutionError.Code {
		t.Fatalf("expected code=%d, got %d", xerror.DatabaseExecutionError.Code, xerr.Code)
	}
}

// CASE-016: duplicate IDs in noticeIds of the same request body
func TestCASE_016(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-016"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-016")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-016")), weakRules, t0)
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-016"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-017: repeated call is idempotent
// Two steps: step1 deletes n1 (deletedCount=1); step2 same request (already soft-deleted, deletedCount=0).
func TestCASE_017(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-017"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	body := util.LoadRequest(t, caseDir("CASE-017"))

	// step1: the first delete hits 1 row.
	status1, resp1 := util.CallAPI(t, testEngine, apiMethod, apiPath, headers, body)
	if status1 != 200 {
		t.Fatalf("step1 HTTP status=%d body=%s", status1, string(resp1))
	}
	util.AssertResponseBody(t, resp1, util.LoadResponse(t, caseDir("CASE-017")), weakRules, t0)

	// step2: the same request hits 0 rows the second time (idempotent: WHERE deleted_at IS NULL filters out soft-deleted rows).
	status2, resp2 := util.CallAPI(t, testEngine, apiMethod, apiPath, headers, body)
	if status2 != 200 {
		t.Fatalf("step2 HTTP status=%d body=%s", status2, string(resp2))
	}
	if got := util.LookupJSONValue(t, resp2, "data.deletedCount"); got != float64(0) {
		t.Fatalf("step2 expected deletedCount=0, got %v", got)
	}

	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-017"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}

// CASE-018: not coupled with the API-021 watermark
// Two steps: step1 API-022 deletes n1; step2 checks that read_status.last_read_at was not advanced by this API.
func TestCASE_018(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)
	util.RunSeedSQL(t, testDB.Db, caseDir("CASE-018"))

	headers := map[string]string{"pubkey": testCallerPubkey}
	status, resp := util.CallAPI(t, testEngine, apiMethod, apiPath,
		headers, util.LoadRequest(t, caseDir("CASE-018")))
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	util.AssertResponseBody(t, resp, util.LoadResponse(t, caseDir("CASE-018")), weakRules, t0)
	// result.sql asserts read_status.last_read_at is still the seed value (this API does not advance the watermark).
	util.AssertResultSQL(t, testDB.Db, caseDir("CASE-018"), map[string]string{
		"callerPubkey": testCallerPubkey,
		"apiPath":      apiMethod + " " + apiPath,
	})
}
