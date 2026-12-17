// encrypt_test.go unit tests of EncryptMiddleware / SkipGzipForEncrypt.
//
// Following the same-named tests in Mosavi-Group-Service: a fixed test key pair + real go-common encryption/decryption,
// driving the middleware directly with httptest; this repo additionally covers SkipGzipForEncrypt (Group has no such function).
package middlewares

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
	"github.com/gin-gonic/gin"
)

const (
	testServerPrivKey = "a5b1d2df64283004310a8a29e50057bb2794603bfc5df418b2183752c365ae08"
	testClientPubkey  = "2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7"
	testUserAgent     = "Version/1.8.2 Build/944 OS/ios OSVersion/26.3.1 Device/iPhone13,2 Resolution/1170*2532 Env/187 Language/zh-Hans AppName/MosaviTest BuildConfig/testFlight TimeZoneID/Asia/Tokyo TimeZone/UTC+09:00"
	testOldUA         = "Version/1.0.0 Build/900 OS/ios OSVersion/18.0 Device/iPhone13,2"
)

// anyVersionUAs are User-Agents that report an old, garbage or no client version. The encryption middlewares must
// treat all of them exactly like the current client.
var anyVersionUAs = map[string]string{
	"old version":     testOldUA,
	"zero version":    "Version/0.0.1 Build/1 OS/android",
	"garbage version": "Version/not-a-version Build/x OS/ios",
	"no version":      "Build/1 OS/ios AppName/MosaviTest",
	"browser":         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Version/17.1 Safari/605.1.15",
	"empty":           "",
}

// setupRouter builds a test Gin Engine with EncryptMiddleware.
func setupRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(EncryptMiddleware(testServerPrivKey))

	// Simulated handler: echoes the request body
	r.POST("/test", func(c *gin.Context) {
		var body map[string]any
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 7400, "msg": err.Error(), "data": gin.H{}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "data": body})
	})

	// Simulated handler: required field validation (triggers an error response)
	type strictBody struct {
		Name string `json:"name" binding:"required"`
	}
	r.POST("/test-strict", func(c *gin.Context) {
		var body strictBody
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusOK, gin.H{"code": 7400, "msg": err.Error(), "data": gin.H{}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "data": body})
	})

	// Simulated GET handler
	r.GET("/test", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "data": gin.H{"items": []string{"a", "b"}, "total": 2}})
	})

	return r
}

// decryptResponse decrypts the response body.
func decryptResponse(t *testing.T, w *httptest.ResponseRecorder) []byte {
	t.Helper()
	respEK := w.Header().Get(constants.HeaderContentEK)
	if respEK == "" {
		t.Fatalf("response is missing the %s header, body: %s", constants.HeaderContentEK, w.Body.String())
	}
	plaintext, err := commonEncrypt.HybridDecryptAES(respEK, w.Body.String(), testClientPubkey, testServerPrivKey)
	if err != nil {
		t.Fatalf("response decryption failed: %v", err)
	}
	return plaintext
}

// TestEncryptMiddleware_POST_Decrypt verifies POST request decryption + response encryption.
func TestEncryptMiddleware_POST_Decrypt(t *testing.T) {
	r := setupRouter()

	plainJSON := `{"name":"test","value":123}`
	wire, err := commonEncrypt.HybridEncryptAES([]byte(plainJSON), testClientPubkey, testServerPrivKey)
	if err != nil {
		t.Fatalf("failed to encrypt request body: %v", err)
	}

	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(wire.Body.CT))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	plaintext := decryptResponse(t, w)

	var resp map[string]any
	if err := json.Unmarshal(plaintext, &resp); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if resp["code"].(float64) != 0 {
		t.Fatalf("expected code=0, got: %v, msg: %v", resp["code"], resp["msg"])
	}

	data := resp["data"].(map[string]any)
	if data["name"] != "test" || data["value"].(float64) != 123 {
		t.Errorf("decrypted data does not match: %+v", data)
	}
}

// TestEncryptMiddleware_RoundTrip verifies the two-way encryption/decryption closed loop of a business-shaped request body
// (equivalent to Group's RealData regression, generating the ciphertext on the spot from a sample of this repo's request shape).
func TestEncryptMiddleware_RoundTrip(t *testing.T) {
	r := setupRouter()

	plainJSON := `{"channelId":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","pubkeys":["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]}`
	wire, err := commonEncrypt.HybridEncryptAES([]byte(plainJSON), testClientPubkey, testServerPrivKey)
	if err != nil {
		t.Fatalf("failed to encrypt request body: %v", err)
	}

	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(wire.Body.CT))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	plaintext := decryptResponse(t, w)
	if !bytes.Contains(plaintext, []byte(`"code":0`)) {
		t.Errorf("response does not contain code:0, got: %s", string(plaintext))
	}
	if !bytes.Contains(plaintext, []byte(`"channelId"`)) {
		t.Errorf("echo data is missing channelId: %s", string(plaintext))
	}
}

// TestEncryptMiddleware_GET_Encrypt verifies GET request response encryption (no request body decryption).
func TestEncryptMiddleware_GET_Encrypt(t *testing.T) {
	r := setupRouter()

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, "dummy-ek-for-get")
	req.Header.Set("User-Agent", testUserAgent)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	plaintext := decryptResponse(t, w)
	if !bytes.Contains(plaintext, []byte(`"total"`)) {
		t.Error("GET response does not contain total after decryption")
	}
}

// TestEncryptMiddleware_NoEK_PlainResponse verifies plaintext passes straight through when there is no x-content-ek.
func TestEncryptMiddleware_NoEK_PlainResponse(t *testing.T) {
	r := setupRouter()

	body := `{"name":"plain","value":1}`
	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(body))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set("User-Agent", testOldUA)
	req.Header.Set("Content-Type", "application/json")
	// Do not set x-content-ek

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Header().Get(constants.HeaderContentEK) != "" {
		t.Error("response should not have the x-content-ek header when there is no ek")
	}
	respBody := w.Body.String()
	if respBody[0] != '{' {
		t.Errorf("response should be plaintext JSON, got: %s...", respBody[:min(50, len(respBody))])
	}
}

// TestEncryptMiddleware_AnyVersion_Encrypted verifies that the reported client version makes no difference: with an
// x-content-ek, an old, garbage or missing version is decrypted and answered encrypted like the current client.
func TestEncryptMiddleware_AnyVersion_Encrypted(t *testing.T) {
	r := setupRouter()
	for name, ua := range anyVersionUAs {
		t.Run(name, func(t *testing.T) {
			wire, err := commonEncrypt.HybridEncryptAES([]byte(`{"name":"any","value":2}`), testClientPubkey, testServerPrivKey)
			if err != nil {
				t.Fatalf("failed to encrypt request body: %v", err)
			}
			req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(wire.Body.CT))
			req.Header.Set(constants.HeaderPubkey, testClientPubkey)
			req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
			req.Header.Set("User-Agent", ua)
			req.Header.Set("Content-Type", "text/plain")

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			plaintext := decryptResponse(t, w)
			if !bytes.Contains(plaintext, []byte(`"name":"any"`)) {
				t.Errorf("echo data is missing after decryption: %s", plaintext)
			}
		})
	}
}

// TestEncryptMiddleware_AnyVersion_PlaintextBodyRejected verifies that a plaintext body sent with an x-content-ek is
// rejected with 6409 whatever version the client reports (an old version is no longer a way around decryption).
func TestEncryptMiddleware_AnyVersion_PlaintextBodyRejected(t *testing.T) {
	r := setupRouter()
	for name, ua := range anyVersionUAs {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/test", bytes.NewBufferString(`{"name":"plain","value":2}`))
			req.Header.Set(constants.HeaderPubkey, testClientPubkey)
			req.Header.Set(constants.HeaderContentEK, "some-ek")
			req.Header.Set("User-Agent", ua)
			req.Header.Set("Content-Type", "application/json")

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("json.Unmarshal failed: %v (body %q)", err, w.Body.String())
			}
			if resp["code"].(float64) != 6409 {
				t.Errorf("expected code=6409 (DecryptRequestFailed), got: %v", resp["code"])
			}
		})
	}
}

// TestEncryptMiddleware_DecryptFailure verifies a decryption failure returns 6409 in plaintext + Abort.
func TestEncryptMiddleware_DecryptFailure(t *testing.T) {
	r := setupRouter()

	req := httptest.NewRequest("POST", "/test", bytes.NewBufferString("invalid-ct"))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, "invalid-ek")
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// A decryption failure happens before the writer is replaced, so the response is plaintext
	if w.Header().Get(constants.HeaderContentEK) != "" {
		t.Error("response should not have x-content-ek on decryption failure")
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if resp["code"].(float64) != 6409 {
		t.Errorf("expected code=6409 (DecryptRequestFailed), got: %v", resp["code"])
	}
}

// TestEncryptMiddleware_ErrorResponse_Encrypted verifies business error responses are also returned encrypted.
func TestEncryptMiddleware_ErrorResponse_Encrypted(t *testing.T) {
	r := setupRouter()

	// Missing required field name -> the handler returns a 7400 error
	plainJSON := `{"invalid": true}`
	wire, err := commonEncrypt.HybridEncryptAES([]byte(plainJSON), testClientPubkey, testServerPrivKey)
	if err != nil {
		t.Fatalf("failed to encrypt request body: %v", err)
	}

	req := httptest.NewRequest("POST", "/test-strict", bytes.NewBufferString(wire.Body.CT))
	req.Header.Set(constants.HeaderPubkey, testClientPubkey)
	req.Header.Set(constants.HeaderContentEK, wire.Header.EK)
	req.Header.Set("User-Agent", testUserAgent)
	req.Header.Set("Content-Type", "text/plain")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	plaintext := decryptResponse(t, w)

	var resp map[string]any
	if err := json.Unmarshal(plaintext, &resp); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if resp["code"].(float64) != 7400 {
		t.Errorf("expected code=7400, got: %v", resp["code"])
	}
}

// TestSkipGzipForEncrypt verifies that encrypted requests (with an EK, whatever version the client reports) have
// Accept-Encoding removed, while plaintext requests keep it (a middleware specific to this repo, with no counterpart in Group).
func TestSkipGzipForEncrypt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SkipGzipForEncrypt())
	r.POST("/test", func(c *gin.Context) {
		c.String(http.StatusOK, c.GetHeader("Accept-Encoding"))
	})

	cases := []struct {
		name       string
		ek         string
		ua         string
		wantHeader string // the Accept-Encoding observed by the handler
	}{
		{"encrypted request removes AE", "some-ek", testUserAgent, ""},
		{"no EK keeps AE", "", testUserAgent, "gzip"},
	}
	for name, ua := range anyVersionUAs {
		cases = append(cases, struct {
			name       string
			ek         string
			ua         string
			wantHeader string
		}{"encrypted request with " + name + " removes AE", "some-ek", ua, ""})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/test", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("User-Agent", tc.ua)
			if tc.ek != "" {
				req.Header.Set(constants.HeaderContentEK, tc.ek)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if got := w.Body.String(); got != tc.wantHeader {
				t.Errorf("Accept-Encoding expected %q, got %q", tc.wantHeader, got)
			}
		})
	}
}

// When the response cannot be encrypted (here: a Pubkey header that is not a curve point), the handler's body is never
// sent in plaintext: the client gets a plaintext error envelope (7501) without the data instead.
func TestEncryptMiddleware_ResponseEncryptionFailure_Withheld(t *testing.T) {
	r := setupRouter()

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set(constants.HeaderPubkey, strings.Repeat("f", 64))
	req.Header.Set(constants.HeaderContentEK, "dummy-ek-for-get")
	req.Header.Set("User-Agent", testUserAgent)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Header().Get(constants.HeaderContentEK) != "" {
		t.Fatal("no encrypted response can exist when encryption failed")
	}
	if strings.Contains(w.Body.String(), `"total"`) {
		t.Fatalf("the handler's response leaked in plaintext: %s", w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("want a plaintext error envelope: %v (%q)", err, w.Body.String())
	}
	if resp["code"].(float64) != 7501 {
		t.Fatalf("expected code=7501, got %v", resp["code"])
	}
}
