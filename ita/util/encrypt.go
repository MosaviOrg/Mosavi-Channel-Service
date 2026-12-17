package util

// encrypt.go: test call driver for encrypted transport (NIP-44 + Hybrid AES).
//
// The encrypted counterpart of CallAPI: the request body is encrypted before sending and the response is decrypted to plaintext before returning,
// so existing assertions (AssertResponseBody) need not be aware of encryption.
// EncryptMiddleware triggers on a non-empty x-content-ek alone; the User-Agent version plays no part.

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
)

// TestServerPrivKey test server private key (hex), must be identical to MosaviServiceNsec in env.toml,
// otherwise the keys used by the server for decryption / response encryption do not match the test side.
const TestServerPrivKey = "a5b1d2df64283004310a8a29e50057bb2794603bfc5df418b2183752c365ae08"

// EncryptUserAgent is the User-Agent sent with encrypted calls (any well-formed app User-Agent works the same).
const EncryptUserAgent = "Version/1.8.2 Build/944 OS/ios OSVersion/26.3.1 Device/iPhone13,2 AppName/MosaviTest"

// TestClientPubkey test client public key (hex), a valid secp256k1 point paired with TestServerPrivKey.
// The caller of an encryption case must use a valid curve point (required by NIP-44 ECDH); the arbitrary hex in some plaintext fixtures
// is not on the curve, so encryption cases uniformly use this public key and the caller in the corresponding CASE data is replaced in sync.
const TestClientPubkey = "2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7"

// CallAPIEncrypted encrypted channel call: encrypts the request body with clientPubkey + TestServerPrivKey and sends it,
// reads the x-content-ek of the response, decrypts, and returns the plaintext body. clientPubkey is taken from the caller pubkey header.
// When body is nil (GET and other requests without a body) the request is not encrypted, only a dummy ek triggers response encryption.
func CallAPIEncrypted(t *testing.T, engine *gin.Engine, method, path string, headers map[string]string, body []byte, clientPubkey string) (int, []byte) {
	t.Helper()

	reqBody := ""
	ek := "dummy-ek-for-get" // placeholder when there is no request body: the server decides to trigger only by ek != "", it does not decrypt
	if len(body) > 0 {
		wire, err := commonEncrypt.HybridEncryptAES(body, clientPubkey, TestServerPrivKey)
		if err != nil {
			t.Fatalf("util.CallAPIEncrypted: request body encryption failed: %v", err)
		}
		reqBody = wire.Body.CT
		ek = wire.Header.EK
	}

	req := httptest.NewRequest(method, path, strings.NewReader(reqBody))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("User-Agent", EncryptUserAgent)
	req.Header.Set(constants.HeaderContentEK, ek)
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	raw, _ := io.ReadAll(rec.Body)

	respEK := rec.Header().Get(constants.HeaderContentEK)
	if respEK == "" {
		t.Fatalf("util.CallAPIEncrypted: the response to the encrypted request is missing the x-content-ek header, status=%d body=%s", rec.Code, string(raw))
	}
	plain, err := commonEncrypt.HybridDecryptAES(respEK, string(raw), clientPubkey, TestServerPrivKey)
	if err != nil {
		t.Fatalf("util.CallAPIEncrypted: response decryption failed: %v, raw=%s", err, string(raw))
	}
	return rec.Code, plain
}
