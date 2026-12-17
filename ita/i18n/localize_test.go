// Package i18n verifies that the error Msg at the response closing point is rendered in the user language.
//
// Structure (aligned with the ita/smoke self-assembly pattern, does not depend on dev-test-gen contract artifacts):
//   - TestMain starts an httptest fake of the i18n bundle server (bundle version can be switched atomically),
//     after viper injects i18n.baseurl the fx App is brought up (I18nRuntimeModule fetches from the fake service on its first refresh)
//   - Trigger path: after API-001 creates a channel, call API-033 updateMyAlias with a non-member pubkey
//     to trigger 7640 (the keyed instance in this phase -> channel_action_unavailable_after_exit_toast)
//
// Coverage: rendering hit for different UA languages / language fallback chain / entry miss after snapshot refresh falls back to static Msg /
// instance without key (6409, cross-service unified range) still returns the static Msg when the bundle is available / generic entry rendering
// (7400 closing batch).
package i18n

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	gci18n "github.com/MosaviOrg/Mosavi-Go-Common/i18n"
	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
	"go.uber.org/fx"

	fxapp "github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
)

const (
	// The entry key mounted by keyedEntry: 7640 NotChannelMember.
	keyedEntry = "channel_action_unavailable_after_exit_toast"

	ownerPubkey    = "a188faa0e91cd21e774101adc6ff9748b961f4d0cd1ab9532f51a4ad88fcf58b"
	strangerPubkey = "b170a22de56dfc640a1354ca8f45af1695827b2a024740c1790cf2d0cf47df4d"

	msgEN = "This action is unavailable in a channel you have left. [EN]"
	msgZH = "无法在已退出的频道里执行此操作。[ZH]"

	// The entry mounted by plainKey 7606 (no placeholders = plain text rendering; the literal `\n` is normalized to a real newline).
	plainKey  = "group_member_not_in_group_or_channel_toast"
	plainZH   = `该成员已不在本群或本频道中[TEST]\n错误码：`
	plainWant = "该成员已不在本群或本频道中[TEST]\n错误码：" // entry as is (newline normalized), no concatenation

	// The entry mounted by argsKey 7622 (the two %s are supplied by WithArgs: limit / addable).
	argsKey  = "channel_invite_check_member_limit_remaining_popup_content"
	argsZH   = `频道成员上限为 %s 人，目前仅可添加 %s 人[TEST]`
	argsWant = "频道成员上限为 1 人，目前仅可添加 0 人[TEST]"

	// Scenario instance entries (item 4, per-flow key split): 7604 Generic / 7603 MemberOp.
	genericKey  = "group_error_no_permission_toast"
	genericZH   = "您无权限发起此操作[TEST]"
	memberOpKey = "channel_error_channel_not_found_toast"
	memberOpZH  = "频道不存在[TEST]"

	// The entry mounted by 7625 AlreadyJoined (key mounted as a wrap-up).
	alreadyJoinedKey = "channel_error_user_already_in_channel_toast"
	alreadyJoinedZH  = "您已加入该频道[TEST]"

	// The entry mounted by the universalKey 7400 and other generic instances (closing batch).
	universalKey = "universal_service_error_retry_later_toast"
	universalZH  = "服务异常，请稍后再试[TEST]"
	universalEN  = "Service error, please try again later. [EN]"

	staticMsg7640 = "Not a channel member"      // internal/model/xerror 7640 static Msg
	staticMsg6409 = "request decryption failed" // internal/model/xerror 6409 static Msg (cross-service unified range, instance without key)
)

// bundleV1 contains the 7640 entry (en/zh/source), bundleV2 has empty entries (used for the miss fallback).
var (
	bundleV1 = fmt.Sprintf(`{
		"version": "v1-test",
		"languages": [
			{"code": "en", "name": "English", "enabled": true},
			{"code": "zh", "name": "简体中文", "enabled": true}
		],
		"entries": {
			%q: {"en": %q, "zh": %q, "source": %q},
			%q: {"zh": %q, "source": %q},
			%q: {"zh": %q, "source": %q},
			%q: {"zh": %q, "source": %q},
			%q: {"zh": %q, "source": %q},
			%q: {"zh": %q, "source": %q},
			%q: {"en": %q, "zh": %q, "source": %q}
		}
	}`, keyedEntry, msgEN, msgZH, msgEN, plainKey, plainZH, plainZH, argsKey, argsZH, argsZH,
		genericKey, genericZH, genericZH, memberOpKey, memberOpZH, memberOpZH,
		alreadyJoinedKey, alreadyJoinedZH, alreadyJoinedZH,
		universalKey, universalEN, universalZH, universalEN)

	bundleV2 = `{"version": "v2-test", "languages": [], "entries": {}}`
)

var (
	testEngine *gin.Engine
	testDB     *infra.ChannelClient
	i18nClient *gci18n.Client
	curBundle  atomic.Pointer[string]
	channelID  string
)

func TestMain(m *testing.M) {
	util.RequireTestEnv()

	curBundle.Store(&bundleV1)
	bundleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(*curBundle.Load()))
	}))
	defer bundleSrv.Close()

	viper.Set("internalConfig.I18nBaseUrl", bundleSrv.URL)

	app := fxapp.NewServer(
		fx.Populate(&testEngine, &testDB, &i18nClient),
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

// hdr builds the standard request headers; lang fills the Language field of the UA (e.g. zh-Hans / en / th).
func hdr(pubkey, lang string) map[string]string {
	ua := fmt.Sprintf("Version/1.8.0 Build/264 OS/ios OSVersion/18.4 Device/iPhone15,2 "+
		"Resolution/1179*2556 Env/98 Language/%s AppName/Mosavi BuildConfig/Release", lang)
	return map[string]string{"Pubkey": pubkey, "Api-Version": "3", "User-Agent": ua}
}

type result struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func callJSON(t *testing.T, method, path string, headers map[string]string, body []byte) result {
	t.Helper()
	status, resp := util.CallAPI(t, testEngine, method, path, headers, body)
	if status != 200 {
		t.Fatalf("HTTP status=%d body=%s", status, string(resp))
	}
	var r result
	if err := json.Unmarshal(resp, &r); err != nil {
		t.Fatalf("unmarshal resp: %v body=%s", err, string(resp))
	}
	return r
}

// ensureChannel creates a test channel once (owner=ownerPubkey) and returns the channelId.
func ensureChannel(t *testing.T) string {
	t.Helper()
	if channelID != "" {
		return channelID
	}
	r := callJSON(t, "POST", "/v1/channels", hdr(ownerPubkey, "en"),
		[]byte(`{"metadata":{"name":"i18n-ita-channel","description":"multilingual rendering suite"}}`))
	if r.Code != 0 {
		t.Fatalf("create channel code=%d msg=%s", r.Code, r.Msg)
	}
	var data struct {
		Metadata struct {
			ChannelId string `json:"channelId"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(r.Data, &data); err != nil || data.Metadata.ChannelId == "" {
		t.Fatalf("parse channelId: %v data=%s", err, string(r.Data))
	}
	channelID = data.Metadata.ChannelId
	return channelID
}

// call7640 calls updateMyAlias with a non-member pubkey to trigger 7640 and returns the msg.
func call7640(t *testing.T, lang string) string {
	t.Helper()
	id := ensureChannel(t)
	r := callJSON(t, "PUT", "/v1/channels/"+id+"/member/alias",
		hdr(strangerPubkey, lang), []byte(`{"alias":"stranger"}`))
	if r.Code != 7640 {
		t.Fatalf("code=%d want 7640 msg=%s", r.Code, r.Msg)
	}
	return r.Msg
}

// CASE-001: UA Language/zh-Hans (normalized to zh) -> hits the zh text
func TestCASE_001_ZhHans(t *testing.T) {
	if got := call7640(t, "zh-Hans"); got != msgZH {
		t.Fatalf("msg=%q want %q", got, msgZH)
	}
}

// CASE-002: UA Language/en -> hits the en text
func TestCASE_002_En(t *testing.T) {
	if got := call7640(t, "en"); got != msgEN {
		t.Fatalf("msg=%q want %q", got, msgEN)
	}
}

// CASE-003: UA Language/th (the entry has no th translation) -> the fallback chain lands on en
func TestCASE_003_FallbackChain(t *testing.T) {
	if got := call7640(t, "th"); got != msgEN {
		t.Fatalf("msg=%q want %q (fallback to en)", got, msgEN)
	}
}

// CASE-004: snapshot refreshed to a bundle with empty entries -> entry miss, falls back to the xerror static Msg
func TestCASE_004_MissFallbackStaticMsg(t *testing.T) {
	curBundle.Store(&bundleV2)
	if err := i18nClient.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh to v2: %v", err)
	}
	t.Cleanup(func() { // restore v1, to avoid affecting later cases
		curBundle.Store(&bundleV1)
		if err := i18nClient.Refresh(context.Background()); err != nil {
			t.Fatalf("refresh back to v1: %v", err)
		}
	})
	if got := call7640(t, "zh-Hans"); got != staticMsg7640 {
		t.Fatalf("msg=%q want %q (fallback to static)", got, staticMsg7640)
	}
}

// CASE-005: an instance without key (6409 request decryption failure, cross-service unified range is not localized) when the bundle is available
// still returns the static Msg. The sample used 7400 earlier; after the closing batch mounted a generic entry on 7400 the premise no longer holds,
// so 6409 is used instead -- an invalid x-content-ek triggers an EncryptMiddleware decryption failure (whatever the
// client version), still going through the response.Error closing point (empty key short-circuits to the fallback).
func TestCASE_005_NoKeyInstanceStaticMsg(t *testing.T) {
	h := hdr(ownerPubkey, "zh-Hans")
	h["x-content-ek"] = "invalid-ek-for-6409"
	r := callJSON(t, "POST", "/v1/channels", h, []byte(`{"cipher":"not-really-encrypted"}`))
	if r.Code != 6409 {
		t.Fatalf("code=%d want 6409 msg=%s", r.Code, r.Msg)
	}
	if r.Msg != staticMsg6409 {
		t.Fatalf("msg=%q want %q (no-key instance keeps static msg)", r.Msg, staticMsg6409)
	}
}

// CASE-011: generic entry rendering (7400 closing batch) -- after the original NA instance mounted
// universal_service_error_retry_later_toast it hits zh / en by UA language.
func TestCASE_011_UniversalKeyRendered(t *testing.T) {
	r := callJSON(t, "POST", "/v1/channels", hdr(ownerPubkey, "zh-Hans"), []byte(`{}`))
	if r.Code != 7400 || r.Msg != universalZH {
		t.Fatalf("zh: code=%d msg=%q want 7400/%q", r.Code, r.Msg, universalZH)
	}
	r = callJSON(t, "POST", "/v1/channels", hdr(ownerPubkey, "en"), []byte(`{}`))
	if r.Code != 7400 || r.Msg != universalEN {
		t.Fatalf("en: code=%d msg=%q want 7400/%q", r.Code, r.Msg, universalEN)
	}
}

// CASE-006: entry without placeholders = plain text rendering (7606) -- the entry is returned as is, only `\n` is normalized to a real newline
func TestCASE_006_PlainEntryAsIs(t *testing.T) {
	id := ensureChannel(t)
	// owner removes a non-member -> all targets invalid (AllRemoveTargetsInvalid 7606)
	r := callJSON(t, "POST", "/v1/channels/"+id+"/members/remove",
		hdr(ownerPubkey, "zh-Hans"), []byte(`{"pubkeys":["`+strangerPubkey+`"]}`))
	if r.Code != 7606 {
		t.Fatalf("code=%d want 7606 msg=%s", r.Code, r.Msg)
	}
	if r.Msg != plainWant {
		t.Fatalf("msg=%q want %q (plain entry as-is)", r.Msg, plainWant)
	}
}

// CASE-008: scenario instance 7604 Generic (disband channel, triggered by a non-owner) -> generic no-permission entry
func TestCASE_008_PermissionDeniedGeneric(t *testing.T) {
	id := ensureChannel(t)
	r := callJSON(t, "DELETE", "/v1/channels/"+id, hdr(strangerPubkey, "zh-Hans"), nil)
	if r.Code != 7604 {
		t.Fatalf("code=%d want 7604 msg=%s", r.Code, r.Msg)
	}
	if r.Msg != genericZH {
		t.Fatalf("msg=%q want %q (generic scenario instance)", r.Msg, genericZH)
	}
}

// CASE-009: scenario instance 7603 MemberOp (addAdmins channel does not exist) -> the channel-does-not-exist entry
func TestCASE_009_ChannelNotFoundMemberOp(t *testing.T) {
	fakeChannel := "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	r := callJSON(t, "POST", "/v1/channels/"+fakeChannel+"/admins",
		hdr(ownerPubkey, "zh-Hans"), []byte(`{"pubkeys":["`+strangerPubkey+`"]}`))
	if r.Code != 7603 {
		t.Fatalf("code=%d want 7603 msg=%s", r.Code, r.Msg)
	}
	if r.Msg != memberOpZH {
		t.Fatalf("msg=%q want %q (member-op scenario instance)", r.Msg, memberOpZH)
	}
}

// CASE-010: scenario instance 7625 AlreadyJoined (an active member joins again) -> the already-joined-channel entry.
// After creating a channel the owner is an active member, joining its own channel again -> 0c alreadyActive hits 7625 (no linkCode dependency).
func TestCASE_010_AlreadyJoined(t *testing.T) {
	id := ensureChannel(t)
	r := callJSON(t, "POST", "/v1/channels/"+id+"/join",
		hdr(ownerPubkey, "zh-Hans"), []byte(`{"isHidden":false}`))
	if r.Code != 7625 {
		t.Fatalf("code=%d want 7625 msg=%s", r.Code, r.Msg)
	}
	if r.Msg != alreadyJoinedZH {
		t.Fatalf("msg=%q want %q (already-joined scenario instance)", r.Msg, alreadyJoinedZH)
	}
}

// CASE-007: entry containing %s rendered with arguments (7622) -- after system-config lowers the limit an invite exceeds the quota, WithArgs supplies the arguments
func TestCASE_007_ArgsRendered(t *testing.T) {
	id := ensureChannel(t)
	// member_limit lowered to 1 (only the owner takes a place) -> inviting 1 person necessarily exceeds the quota; the baseline is restored after the case
	set := func(limit int) {
		r := callJSON(t, "PUT", "/internal/v1/system-config", map[string]string{},
			[]byte(fmt.Sprintf(`{"memberLimit":%d,"adminLimit":10}`, limit)))
		if r.Code != 0 {
			t.Fatalf("update system-config code=%d msg=%s", r.Code, r.Msg)
		}
	}
	set(1)
	t.Cleanup(func() { set(19999) })

	r := callJSON(t, "POST", "/v1/channels/"+id+"/members/invite",
		hdr(ownerPubkey, "zh-Hans"), []byte(`{"pubkeys":["`+strangerPubkey+`"],"eventList":[]}`))
	if r.Code != 7622 {
		t.Fatalf("code=%d want 7622 msg=%s", r.Code, r.Msg)
	}
	if r.Msg != argsWant {
		t.Fatalf("msg=%q want %q (args rendered)", r.Msg, argsWant)
	}
}
