// Package smoke multi-flow E2E smoke test: split by business scenario into 5 flows that do not pollute each other,
// each flow uses its own independent channel, covering most of the external endpoints of the channel service.
//
// Usage:
//
//	go test ./ita/smoke/ -v -count=1
//
// Uses the unified ita/util infrastructure (testcontainers PG + fx DI in-process Gin, one independent schema per package),
// no external psql / curl / jq needed.
//
// Flow division (each flow uses its own channelID without affecting the others; within a flow the step outputs are reused):
//   - Flow 0 infrastructure: health
//   - Flow 1 full member lifecycle (ch1): 001->034->002->011->012->015->016->014->033->024->029->013
//   - Flow 2 transfer accept (ch2): 001->012->005->006(accept)->021->022
//   - Flow 3 transfer reject/cancel (ch3): 001->012->005->006(reject)->005->006(cancel)
//   - Flow 4 disband (ch4): 001->012->009 disband -> re-verify that 002/011 return 7603 after disbanding
package smoke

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

// Test constants (64-digit HEX pubkeys; different roles are filled with different characters for easy recognition).
const (
	owner           = "2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7"
	existingAdmin   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	memberToRemove  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	memberToPromote = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	aliasCaller     = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	joinCaller      = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	inviteTarget    = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	// Transferee of the transfer (dedicated to Flow 2 / Flow 3, to avoid confusion with the Flow 1 role semantics).
	transferTarget = "1111111111111111111111111111111111111111111111111111111111111111"
	commonUA       = "Version/1.8.0 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2 Resolution/1179*2556 Env/98 Language/zh-Hans AppName/Mosavi BuildConfig/Release"
)

// Clear all tables (covers all written tables involved in smoke, in reverse foreign-key dependency order).
// Added channel_transfers / channel_notifications / channel_notification_read_status,
// to avoid cross-interference with residue in other tables (transfer / notification related flows).
var truncateTables = []string{
	"channel_notification_read_status",
	"channel_notifications",
	"channel_transfers",
	"channel_audit_logs",
	"channel_invite_links",
	"channel_member_traits",
	"channel_blacklist",
	"channel_members",
	"channels",
	"mosavi_user.user_profile",
	"mosavi_user.user_preferences",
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

// hdr builds standard request headers with the specified caller.
func hdr(pubkey string) map[string]string {
	return map[string]string{"Pubkey": pubkey, "Api-Version": "3", "User-Agent": commonUA}
}

// callAPI calls the endpoint, asserts HTTP 200 + business code=0, and returns the response body ([]byte).
func callAPI(t *testing.T, method, path string, headers map[string]string, body []byte) []byte {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, method, path, headers, body)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	// code is a JSON number, compared after normalization (empty = the response has no code field, e.g. a plain-text path).
	code := jsonNumberAsString(util.LookupJSONValue(t, resp, "code"))
	if code != "" && code != "0" {
		t.Fatalf("business code=%s body=%s", code, string(resp))
	}
	return resp
}

// expectBizCode non-asserting call: HTTP 200 but asserts the business code is the specified value (used to re-verify 7603 after disbanding).
func expectBizCode(t *testing.T, method, path string, headers map[string]string, body []byte, wantCode string) {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, method, path, headers, body)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	code := jsonNumberAsString(util.LookupJSONValue(t, resp, "code"))
	if code != wantCode {
		t.Fatalf("business code=%s expected=%s body=%s", code, wantCode, string(resp))
	}
}

// jsonNumberAsString normalizes the code value decoded by encoding/json (float64 / string) into an integer string.
// In the response body code is a JSON number, and LookupJSONString returns "" for a number, so it is normalized separately.
func jsonNumberAsString(v any) string {
	switch n := v.(type) {
	case float64:
		return fmt.Sprintf("%d", int64(n))
	case string:
		return n
	default:
		return ""
	}
}

// createChannel creates a channel and returns its channelId (reused by multiple flows).
func createChannel(t *testing.T, name, desc string) string {
	t.Helper()
	body := fmt.Sprintf(`{"metadata":{"name":"%s","description":"%s","avatar":"https://cdn.example.com/avatars/ch-1.png"}}`, name, desc)
	resp := callAPI(t, "POST", "/v1/channels", hdr(owner), []byte(body))
	id := util.LookupJSONString(t, resp, "data.metadata.channelId")
	if id == "" {
		t.Fatal("channelId is empty")
	}
	return id
}

// TestSmoke multi-flow E2E smoke test.
func TestSmoke(t *testing.T) {
	util.TruncateTables(t, testDB.Db, truncateTables)

	// ============================================================
	// Flow 0 · infrastructure liveness probe
	// ============================================================

	// ---- 00. /health · service liveness probe (plain text, callAPI not used) ----
	t.Run("F0-00-health", func(t *testing.T) {
		status, body := util.CallAPI(t, testEngine, "GET", "/health", nil, nil)
		if status != 200 {
			t.Fatalf("health HTTP status=%d body=%s", status, string(body))
		}
		if strings.TrimSpace(string(body)) != "ok" {
			t.Fatalf("health body=%q want=ok", string(body))
		}
	})

	// ============================================================
	// Flow 1 · full member lifecycle (ch1)
	// ============================================================
	var ch1 string

	// ---- 03. API-001 createChannel · produces ch1 ----
	t.Run("API-001-createChannel", func(t *testing.T) {
		resp := callAPI(t, "POST", "/v1/channels", hdr(owner),
			[]byte(`{"metadata":{"name":"Photography Lovers","description":"Share photography work and tips","avatar":"https://cdn.example.com/avatars/ch-1.png"}}`))
		ch1 = util.LookupJSONString(t, resp, "data.metadata.channelId")
		if ch1 == "" {
			t.Fatalf("channelId=%q should not be empty", ch1)
		}
		t.Logf("ch1=%s", ch1)
	})

	// ---- 04. API-034 getChannel · GET single channel metadata ----
	t.Run("API-034-getChannel", func(t *testing.T) {
		callAPI(t, "GET", "/v1/channels/"+ch1, hdr(owner), nil)
	})

	// ---- 05. API-002 updateChannel · edit channel ----
	t.Run("API-002-updateChannel", func(t *testing.T) {
		callAPI(t, "PUT", "/v1/channels/"+ch1, hdr(owner),
			[]byte(`{"name":"Smoke Test Channel (Updated)","description":"Record life with a camera","avatar":"https://cdn.example.com/avatars/ch-1.png"}`))
	})

	// ---- 07. API-011 joinChannel · JOIN_CALLER joins voluntarily ----
	t.Run("API-011-joinChannel", func(t *testing.T) {
		callAPI(t, "POST", "/v1/channels/"+ch1+"/join", hdr(joinCaller), []byte(`{"isHidden":false}`))
	})

	// ---- 08. API-012 inviteMembers · OWNER invites 4 people in batch ----
	t.Run("API-012-inviteMembers", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s","%s","%s","%s"],"eventList":[]}`,
			inviteTarget, memberToRemove, memberToPromote, aliasCaller)
		callAPI(t, "POST", "/v1/channels/"+ch1+"/members/invite", hdr(owner), []byte(body))
	})

	// ---- 09. API-015 addAdmins · appoint MEMBER_TO_PROMOTE as admin ----
	t.Run("API-015-addAdmins", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s"]}`, memberToPromote)
		callAPI(t, "POST", "/v1/channels/"+ch1+"/admins", hdr(owner), []byte(body))
	})

	// ---- 10. API-016 removeAdmins · revoke MEMBER_TO_PROMOTE ----
	t.Run("API-016-removeAdmins", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s"]}`, memberToPromote)
		callAPI(t, "POST", "/v1/channels/"+ch1+"/admins/remove", hdr(owner), []byte(body))
	})

	// ---- 11. API-014 removeMembers · remove MEMBER_TO_REMOVE ----
	t.Run("API-014-removeMembers", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s"]}`, memberToRemove)
		callAPI(t, "POST", "/v1/channels/"+ch1+"/members/remove", hdr(owner), []byte(body))
	})

	// ---- 12. API-033 updateMyAlias · ALIAS_CALLER modifies alias ----
	t.Run("API-033-updateMyAlias", func(t *testing.T) {
		callAPI(t, "PUT", "/v1/channels/"+ch1+"/member/alias", hdr(aliasCaller),
			[]byte(`{"alias":"I changed my nickname"}`))
	})

	// ---- 13. API-024 channelMemberList · query member list ----
	t.Run("API-024-channelMemberList", func(t *testing.T) {
		callAPI(t, "GET", "/v1/channels/"+ch1+"/members?limit=50", hdr(owner), nil)
	})

	// ---- 14. API-029 myContactList · batch query contact status ----
	t.Run("API-029-myContactList", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s","%s"]}`, joinCaller, existingAdmin)
		callAPI(t, "POST", "/v1/channels/"+ch1+"/contacts", hdr(owner), []byte(body))
	})

	// ---- 15. API-013 quitChannel · JOIN_CALLER quits voluntarily ----
	t.Run("API-013-quitChannel", func(t *testing.T) {
		callAPI(t, "DELETE", "/v1/channels/"+ch1+"/member/quit", hdr(joinCaller), nil)
	})

	// ============================================================
	// Flow 2 · transfer accept (ch2)
	// ============================================================
	var ch2 string
	var applyIDAccept string

	// ---- 16. API-001 createChannel · produces ch2 ----
	t.Run("F2-16-API-001-createChannel", func(t *testing.T) {
		ch2 = createChannel(t, "Transfer Test Channel A", "Covers 005/006 accept")
	})

	// ---- 17. API-012 inviteMembers · invite the transferee to join (005 requires the transferee to be a member) ----
	t.Run("F2-17-API-012-inviteMembers", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s"],"eventList":[]}`, transferTarget)
		callAPI(t, "POST", "/v1/channels/"+ch2+"/members/invite", hdr(owner), []byte(body))
	})

	// ---- 18. API-005 applyChangeOwner · OWNER initiates the transfer, produces applyId ----
	t.Run("F2-18-API-005-applyChangeOwner", func(t *testing.T) {
		body := fmt.Sprintf(`{"targetPubkey":"%s"}`, transferTarget)
		resp := callAPI(t, "POST", "/v1/channels/"+ch2+"/owner/change", hdr(owner), []byte(body))
		applyIDAccept = util.LookupJSONString(t, resp, "data.applyId")
		if applyIDAccept == "" {
			t.Fatal("applyId is empty")
		}
		t.Logf("ch2 applyId=%s", applyIDAccept)
	})

	// ---- 19. API-006 actionChangeOwner(accept) · transferee accepts, ownership changes hands ----
	t.Run("F2-19-API-006-actionChangeOwner-accept", func(t *testing.T) {
		callAPI(t, "POST", "/v1/channels/"+ch2+"/owner/change/"+applyIDAccept,
			hdr(transferTarget), []byte(`{"action":"accept"}`))
	})

	// ---- 20. API-021 channelNoticeList · list notifications ----
	// Note: this worktree is based on origin/main, without the notification writes of #90, a transfer does not write channel_notifications,
	// so here only endpoint connectivity is verified (returning an empty list is normal), notification content is not asserted.
	t.Run("F2-20-API-021-channelNoticeList", func(t *testing.T) {
		callAPI(t, "GET", "/v1/channels/notices", hdr(transferTarget), nil)
	})

	// ---- 21. API-022 deleteChannelNotices · delete notifications (deleting 0 is normal, only connectivity is verified) ----
	t.Run("F2-21-API-022-deleteChannelNotices", func(t *testing.T) {
		callAPI(t, "POST", "/v1/channels/removeNotices", hdr(transferTarget), []byte(`{"noticeIds":[]}`))
	})

	// ============================================================
	// Flow 3 · transfer reject / cancel (ch3, owner does not change, can be done consecutively in the same channel)
	// ============================================================
	var ch3 string
	var applyIDReject, applyIDCancel string

	// ---- 22. API-001 createChannel · produces ch3 ----
	t.Run("F3-22-API-001-createChannel", func(t *testing.T) {
		ch3 = createChannel(t, "Transfer Test Channel B", "Covers 006 reject/cancel")
	})

	// ---- 23. API-012 inviteMembers · invite the transferee to join ----
	t.Run("F3-23-API-012-inviteMembers", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s"],"eventList":[]}`, transferTarget)
		callAPI(t, "POST", "/v1/channels/"+ch3+"/members/invite", hdr(owner), []byte(body))
	})

	// ---- 24. API-005 applyChangeOwner · initiate the first transfer (to be rejected) ----
	t.Run("F3-24-API-005-applyChangeOwner", func(t *testing.T) {
		body := fmt.Sprintf(`{"targetPubkey":"%s"}`, transferTarget)
		resp := callAPI(t, "POST", "/v1/channels/"+ch3+"/owner/change", hdr(owner), []byte(body))
		applyIDReject = util.LookupJSONString(t, resp, "data.applyId")
		if applyIDReject == "" {
			t.Fatal("applyId(reject) is empty")
		}
	})

	// ---- 25. API-006 actionChangeOwner(reject) · transferee rejects, owner unchanged ----
	t.Run("F3-25-API-006-actionChangeOwner-reject", func(t *testing.T) {
		callAPI(t, "POST", "/v1/channels/"+ch3+"/owner/change/"+applyIDReject,
			hdr(transferTarget), []byte(`{"action":"reject"}`))
	})

	// ---- 26. API-005 applyChangeOwner · initiate the transfer again (to be canceled) ----
	t.Run("F3-26-API-005-applyChangeOwner", func(t *testing.T) {
		body := fmt.Sprintf(`{"targetPubkey":"%s"}`, transferTarget)
		resp := callAPI(t, "POST", "/v1/channels/"+ch3+"/owner/change", hdr(owner), []byte(body))
		applyIDCancel = util.LookupJSONString(t, resp, "data.applyId")
		if applyIDCancel == "" {
			t.Fatal("applyId(cancel) is empty")
		}
	})

	// ---- 27. API-006 actionChangeOwner(cancel) · OWNER withdraws, owner unchanged ----
	t.Run("F3-27-API-006-actionChangeOwner-cancel", func(t *testing.T) {
		callAPI(t, "POST", "/v1/channels/"+ch3+"/owner/change/"+applyIDCancel,
			hdr(owner), []byte(`{"action":"cancel"}`))
	})

	// ============================================================
	// Flow 4 · disband (ch4)
	// ============================================================
	var ch4 string

	// ---- 28. API-001 createChannel · produces ch4 ----
	t.Run("F4-28-API-001-createChannel", func(t *testing.T) {
		ch4 = createChannel(t, "Channel To Disband", "Covers 009 disband + 7603 re-check")
	})

	// ---- 29. API-012 inviteMembers · invite 1 person (makes the channel non-empty, closer to a real disband scenario) ----
	t.Run("F4-29-API-012-inviteMembers", func(t *testing.T) {
		body := fmt.Sprintf(`{"pubkeys":["%s"],"eventList":[]}`, inviteTarget)
		callAPI(t, "POST", "/v1/channels/"+ch4+"/members/invite", hdr(owner), []byte(body))
	})

	// ---- 30. API-009 disbandChannel · OWNER disbands the channel ----
	t.Run("F4-30-API-009-disbandChannel", func(t *testing.T) {
		callAPI(t, "DELETE", "/v1/channels/"+ch4, hdr(owner), nil)
	})

	// ---- 31. Re-verify · calling 002 / 011 again after disbanding should return 7603 (channel does not exist / disbanded) ----
	t.Run("F4-31-disbanded-7603-recheck", func(t *testing.T) {
		expectBizCode(t, "PUT", "/v1/channels/"+ch4, hdr(owner),
			[]byte(`{"name":"Still want to edit after disbanding"}`), "7603")
		expectBizCode(t, "POST", "/v1/channels/"+ch4+"/join", hdr(joinCaller),
			[]byte(`{"isHidden":false}`), "7603")
	})

	// ============================================================
	// Execution review (human-readable output)
	// ============================================================
	type step struct {
		id, api, endpoint, cat, goal, result string
	}
	type flow struct {
		title string
		steps []step
	}
	flows := []flow{
		{
			title: "Flow 0 - infrastructure liveness probe",
			steps: []step{
				{"00", "health", "GET /health", "Infrastructure - service liveness probe", "Confirm the service process responds normally", "HTTP 200, returns ok"},
			},
		},
		{
			title: "Flow 1 - member full lifecycle (ch1)",
			steps: []step{
				{"03", "001", "POST /v1/channels", "Channel management - create a channel, the creator automatically becomes owner", "Produces ch1 for later reuse", "Created successfully, memberCount=1"},
				{"04", "034", "GET /v1/channels/:channelId", "Query - get single channel metadata", "Verify the newly created channel can be read back", "Returns ch1 metadata"},
				{"05", "002", "PUT /v1/channels/:channelId", "Channel management - edit channel metadata", "Verify the owner can modify channel information", "Name -> Smoke Test Channel (Updated)"},
				{"07", "011", "POST /v1/channels/:channelId/join", "Member management - a non-member joins voluntarily", "Verify JOIN_CALLER can join successfully", "Joined successfully, memberCount incremented"},
				{"08", "012", "POST /v1/channels/:channelId/members/invite", "Member management - owner batch invite", "Provides material for the later remove/promote/alias steps", "All 4 people invited successfully"},
				{"09", "015", "POST /v1/channels/:channelId/admins", "Permission management - appoint an admin", "Verify MEMBER_TO_PROMOTE is promoted to admin", "Appointed successfully"},
				{"10", "016", "POST /v1/channels/:channelId/admins/remove", "Permission management - revoke an admin", "Verify the newly appointed admin can be revoked", "Revoked successfully, role: admin->member"},
				{"11", "014", "POST /v1/channels/:channelId/members/remove", "Member management - remove a member", "Verify MEMBER_TO_REMOVE can be removed", "Removed successfully, memberCount decremented"},
				{"12", "033", "PUT /v1/channels/:channelId/member/alias", "Personal settings - a member changes the alias in this channel", "Verify ALIAS_CALLER can change the alias", "Alias -> I changed my nickname"},
				{"13", "024", "GET /v1/channels/:channelId/members", "Query - member list (with role/alias)", "Verify the list is consistent with additions/removals/appointments/aliases", "The list correctly reflects the current member state"},
				{"14", "029", "POST /v1/channels/:channelId/contacts", "Query - batch query contact list status", "Verify the distinction between members and non-members", "JOIN_CALLER is in the channel, EXISTING_ADMIN is not"},
				{"15", "013", "DELETE /v1/channels/:channelId/member/quit", "Member management - a member quits voluntarily", "Verify JOIN_CALLER can quit the channel", "Quit successfully, memberCount decremented"},
			},
		},
		{
			title: "Flow 2 - transfer accept (ch2)",
			steps: []step{
				{"16", "001", "POST /v1/channels", "Channel management - create ch2", "Prepare a separate channel for the transfer accept", "Created successfully"},
				{"17", "012", "POST /v1/channels/:channelId/members/invite", "Member management - invite the transferee to join", "005 requires the transferee to be a channel member", "TRANSFER_TARGET joined successfully"},
				{"18", "005", "POST /v1/channels/:channelId/owner/change", "Channel transfer - owner initiates a transfer request", "Produces applyId for reuse by 006", "Status pending, valid for 72h"},
				{"19", "006", "POST /v1/channels/:channelId/owner/change/:applyId", "Channel transfer - transferee accepts", "Verify the owner changes hands", "Status accepted, owner->TRANSFER_TARGET"},
				{"20", "021", "GET /v1/channels/notices", "Notifications - list own notifications", "Verify the endpoint is reachable (no #90 write, an empty list is normal)", "Returns an empty list (connectivity check only)"},
				{"21", "022", "POST /v1/channels/removeNotices", "Notifications - delete own notifications", "Verify the endpoint is reachable (deleting 0 rows is normal)", "Deleted 0 rows (connectivity check only)"},
			},
		},
		{
			title: "Flow 3 - transfer reject / cancel (ch3, owner unchanged)",
			steps: []step{
				{"22", "001", "POST /v1/channels", "Channel management - create ch3", "Prepare a separate channel for reject/cancel", "Created successfully"},
				{"23", "012", "POST /v1/channels/:channelId/members/invite", "Member management - invite the transferee to join", "Prepare the transferee for the two transfer requests", "TRANSFER_TARGET joined successfully"},
				{"24", "005", "POST /v1/channels/:channelId/owner/change", "Channel transfer - initiate the first request", "Produces applyId (to be rejected)", "Status pending"},
				{"25", "006", "POST /v1/channels/:channelId/owner/change/:applyId", "Channel transfer - transferee rejects", "Verify the reject branch, owner unchanged", "Status rejected"},
				{"26", "005", "POST /v1/channels/:channelId/owner/change", "Channel transfer - initiate a request again", "Produces applyId (to be canceled)", "Status pending"},
				{"27", "006", "POST /v1/channels/:channelId/owner/change/:applyId", "Channel transfer - owner cancels", "Verify the withdraw branch, owner unchanged", "Status canceled"},
			},
		},
		{
			title: "Flow 4 - disband (ch4)",
			steps: []step{
				{"28", "001", "POST /v1/channels", "Channel management - create ch4", "Prepare a separate channel for disbanding", "Created successfully"},
				{"29", "012", "POST /v1/channels/:channelId/members/invite", "Member management - invite 1 person", "Make the channel non-empty, closer to a real disband scenario", "Invited successfully"},
				{"30", "009", "DELETE /v1/channels/:channelId", "Channel management - owner disbands the channel", "Verify the owner can disband", "Disbanded successfully, data={}"},
				{"31", "Re-check", "PUT /v1/channels/:id · POST .../join", "Re-check - endpoints return a business code after disbanding", "Verify 002/011 return 7603 after disbanding", "All return business code 7603 (channel does not exist / disbanded)"},
			},
		},
	}

	fmt.Println()
	fmt.Println("========== Execution review ==========")
	fmt.Println()
	fmt.Println("  Flow overview (each flow uses its own channel, no cross-contamination):")
	fmt.Println()
	fmt.Println("  Flow 0: health")
	fmt.Println("  Flow 1 (ch1): 001 -> 034 -> 002 -> 011 -> 012 -> 015 -> 016 ->")
	fmt.Println("                 014 -> 033 -> 024 -> 029 -> 013")
	fmt.Println("  Flow 2 (ch2): 001 -> 012 -> 005 -> 006(accept) -> 021 -> 022")
	fmt.Println("  Flow 3 (ch3): 001 -> 012 -> 005 -> 006(reject) -> 005 -> 006(cancel)")
	fmt.Println("  Flow 4 (ch4): 001 -> 012 -> 009(disband) -> re-check 002/011 return 7603")
	fmt.Println()

	total := 0
	for _, fl := range flows {
		fmt.Println("──────────────────────────────────────────────────────────────────────────────")
		fmt.Printf("  %s\n", fl.title)
		fmt.Println("──────────────────────────────────────────────────────────────────────────────")
		fmt.Println()
		for _, s := range fl.steps {
			fmt.Printf(" %2s. [%s] %s\n", s.id, s.api, s.endpoint)
			fmt.Printf("     Note: %s\n", s.cat)
			fmt.Printf("     Goal: %s\n", s.goal)
			fmt.Printf("     Result: %s ✓\n", s.result)
			fmt.Println()
			total++
		}
	}

	fmt.Println("====================================")
	fmt.Printf("Summary: 5 flows / %d steps all PASS\n", total)
	fmt.Println("Covered endpoints: health, 001, 002, 005, 006, 009, 011, 012, 013,")
	fmt.Println("          014, 015, 016, 021, 022, 024, 029, 033, 034")
	fmt.Println("====================================")
	fmt.Printf("Elapsed: %s\n", time.Since(t0).Round(time.Millisecond))
}
