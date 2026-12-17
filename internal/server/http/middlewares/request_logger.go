package middlewares

import (
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/gin-gonic/gin"
)

// slowRequest: requests slower than this are logged at INFO.
const slowRequest = time.Second

// accessLogLevel: one line per request at DEBUG; INFO for slow requests and HTTP 5xx answers (business errors are
// answered with HTTP 200 and logged by the handler).
func accessLogLevel(status int, elapsed time.Duration) log.Level {
	if status >= 500 || elapsed > slowRequest {
		return log.LevelInfo
	}
	return log.LevelDebug
}

// RequestLogger outputs HTTP access logs in a unified format, and also attaches trace.id / root.trace.id.
//
// The trace fields are taken from the request headers (apicontext reads the same headers). It does not depend on apicontext here
// so that the middleware can still produce logs even when placed before access_control.
func RequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		traceId := c.GetHeader(constants.HeaderTraceID)
		rootTraceId := c.GetHeader(constants.HeaderRootTraceID)
		logger := log.WithTraceIds(traceId, rootTraceId)

		elapsed := time.Since(start)
		status := c.Writer.Status()
		logger.Logf(accessLogLevel(status, elapsed), "%s %s %s status=%d bytes=%d elapsed=%s errors=%q",
			constants.LogPrefixMiddleware,
			c.Request.Method,
			c.Request.URL.Path,
			status,
			c.Request.ContentLength,
			elapsed,
			c.Errors.ByType(gin.ErrorTypePrivate).String(),
		)
	}
}
