package middlewares

import (
	"bytes"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
	commonEncrypt "github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
)

// decryptFailures rate-limits the WARN line for requests that cannot be decrypted.
var decryptFailures = log.NewLimiter(time.Minute)

// SkipGzipForEncrypt skips Gzip compression for encrypted requests.
// The Gzip middleware checks the Accept-Encoding header to decide whether to compress; this middleware must run before Gzip,
// and removes Accept-Encoding under the same condition as EncryptMiddleware (x-content-ek is present).
// Note: it does not create an ApiContext (to avoid generating a different TraceId from EncryptMiddleware).
func SkipGzipForEncrypt() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader(constants.HeaderContentEK) != "" {
			c.Request.Header.Del("Accept-Encoding")
		}
		c.Next()
	}
}

// EncryptMiddleware is the encrypted transport middleware.
// POST/PUT/PATCH (write methods with a request body): request decryption + response encryption; GET etc.: response encryption only.
// Condition: x-content-ek is present. The User-Agent is not consulted: every request that carries x-content-ek is
// decrypted and answered encrypted, whatever client version it reports.
func EncryptMiddleware(serverPrivateKey string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ek := c.GetHeader(constants.HeaderContentEK)
		if ek == "" {
			c.Next()
			return
		}

		apiCtx := apicontext.NewApiContext(c)
		pubkey := apiCtx.GetPubkey()
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

		// ===== Request decryption (write methods with a request body: POST/PUT/PATCH) =====
		if m := c.Request.Method; m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch {
			bodyBytes, err := io.ReadAll(c.Request.Body)
			if err != nil {
				// The client went away or sent a broken body: a client condition.
				logger.Debugf("%s [Encrypt] failed to read request body - Path: %s, Error: %v", constants.LogPrefixMiddleware, c.Request.URL.Path, err)
				response.Error(c, xerror.DecryptRequestFailed)
				c.Abort()
				return
			}

			logger.Debugf("%s [Encrypt] encrypted request - Method: %s, Path: %s, CT: %d bytes",
				constants.LogPrefixMiddleware, c.Request.Method, c.Request.URL.Path, len(bodyBytes))

			plaintext, err := commonEncrypt.HybridDecryptAES(ek, string(bodyBytes), pubkey, serverPrivateKey)
			if err != nil {
				// The library error is not logged: its text can quote the full public key or key material.
				// A client error, but repeated failures can mean a broken client or probing: one WARN per minute, the rest at DEBUG.
				decryptFailures.Warnf(logger, "%s [Encrypt] request decryption failed - Path: %s, CT: %d bytes", constants.LogPrefixMiddleware, c.Request.URL.Path, len(bodyBytes))
				response.Error(c, xerror.DecryptRequestFailed)
				c.Abort()
				return
			}

			logger.Debugf("%s [Encrypt] decryption succeeded - Path: %s, Plaintext: %d bytes",
				constants.LogPrefixMiddleware, c.Request.URL.Path, len(plaintext))

			// Replace the body with plaintext so that ShouldBind can parse it normally
			c.Request.Body = io.NopCloser(bytes.NewReader(plaintext))
			c.Request.ContentLength = int64(len(plaintext))
			c.Request.Header.Set("Content-Type", "application/json")
		}

		// ===== Replace ResponseWriter =====
		ew := &encryptResponseWriter{
			ResponseWriter: c.Writer,
			body:           &bytes.Buffer{},
			statusCode:     http.StatusOK,
		}
		c.Writer = ew

		c.Next()

		// ===== Response encryption =====
		originalBody := ew.body.Bytes()
		if len(originalBody) == 0 {
			c.Writer = ew.ResponseWriter
			c.Writer.WriteHeader(ew.statusCode)
			return
		}

		logger.Debugf("%s [Encrypt] plaintext before encryption - Path: %s, %d bytes", constants.LogPrefixMiddleware, c.Request.URL.Path, len(originalBody))

		wire, err := commonEncrypt.HybridEncryptAES(originalBody, pubkey, serverPrivateKey)
		if err != nil {
			// The response is never sent in plaintext: the handler's body is dropped and a plaintext error envelope without
			// data is returned instead. The server key is checked at start-up, so this only happens for a public key that is
			// not a valid curve point. The library error is not logged (its text can quote key material).
			logger.Infof("%s [Encrypt] response encryption failed, response withheld - Path: %s, reason=invalid_client_pubkey", constants.LogPrefixMiddleware, c.Request.URL.Path)
			c.Writer = ew.ResponseWriter
			response.Error(c, xerror.InternalServerError)
			return
		}

		logger.Debugf("%s [Encrypt] encrypted response - Path: %s, CT: %d bytes", constants.LogPrefixMiddleware, c.Request.URL.Path, len(wire.Body.CT))

		// Write the encrypted response
		c.Writer = ew.ResponseWriter
		c.Writer.Header().Del("Content-Encoding")
		c.Header(constants.HeaderContentEK, wire.Header.EK)
		c.Header("Content-Type", "text/plain; charset=utf-8")
		c.Writer.WriteHeader(ew.statusCode)
		_, _ = c.Writer.Write([]byte(wire.Body.CT))
	}
}

// encryptResponseWriter wraps gin.ResponseWriter and captures handler output into a buffer.
// It overrides the three methods Write / WriteString / WriteHeader to intercept output.
// Note: other methods such as Flush are not overridden; if a handler calls them directly they bypass the buffer.
// Currently all handlers go through Write via c.JSON / response.*, so they are unaffected.
type encryptResponseWriter struct {
	gin.ResponseWriter
	body       *bytes.Buffer
	statusCode int
}

// Write intercepts: writes into the buffer instead of outputting directly.
func (w *encryptResponseWriter) Write(b []byte) (int, error) {
	return w.body.Write(b)
}

// WriteString intercepts: prevents c.String() / io.WriteString from bypassing the buffer.
func (w *encryptResponseWriter) WriteString(s string) (int, error) {
	return w.body.WriteString(s)
}

// WriteHeader intercepts: records the status code and does not output it yet.
func (w *encryptResponseWriter) WriteHeader(code int) {
	w.statusCode = code
}
