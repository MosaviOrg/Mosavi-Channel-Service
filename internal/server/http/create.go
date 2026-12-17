package http

import (
	"net/http"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/docs"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/server/http/middlewares"
	"github.com/MosaviOrg/Mosavi-Go-Common/channelwatch"
	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/gzip"
	"github.com/gin-contrib/requestid"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// recoverPanic is the gin recovery handler: the panic value and the goroutine stack at ERROR (never the request
// headers or body), then HTTP 500. The process keeps serving.
func recoverPanic(c *gin.Context, recovered interface{}) {
	// Trace ids from the headers, as RequestLogger reads them, so that both lines carry the same ids.
	log.WithTraceIds(c.GetHeader(constants.HeaderTraceID), c.GetHeader(constants.HeaderRootTraceID)).
		Recovered(constants.LogPrefixMiddleware+" "+c.Request.Method+" "+c.FullPath(), recovered)
	c.AbortWithStatus(http.StatusInternalServerError)
}

func Create(cfg model.Env) *gin.Engine {
	corsConfig := cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Authorization", "Origin", "Content-Type", "Accept", constants.HeaderPubkey, "X-Custom-Header", constants.HeaderContentEK},
		ExposeHeaders:    []string{constants.HeaderContentLength, constants.HeaderContentEK},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	})

	gin.SetMode(getGinMode(cfg.Basic.Env))

	// Register custom binding validators (gin ShouldBind uses the binding tag + the global binding.Validator instance):
	// url_or_empty - an empty string passes (partial update passing "" = clear semantics); only a non-empty value is validated as a url.
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		_ = v.RegisterValidation("url_or_empty", func(fl validator.FieldLevel) bool {
			s := fl.Field().String()
			return s == "" || v.Var(s, "url") == nil
		})
	}

	// gin.Default() would install gin.Logger() (prints the client IP and the query string) and gin.Recovery()
	// (dumps the request headers). Use a recovery handler that logs only the panic value and the stack;
	// requests are logged by RequestLogger.
	engine := gin.New()
	engine.Use(gin.CustomRecoveryWithWriter(nil, recoverPanic))
	engine.Use(middlewares.RequestLogger())
	engine.Use(corsConfig)
	engine.Use(requestid.New())
	engine.Use(middlewares.SkipGzipForEncrypt()) // encrypted requests skip Gzip (must come before Gzip)
	engine.Use(gzip.Gzip(gzip.DefaultCompression, gzip.WithExcludedPaths([]string{channelwatch.Path})))

	engine.GET(constants.HealthCheckPath, func(c *gin.Context) {
		c.String(http.StatusOK, constants.HealthCheckOK)
	})

	// Swagger docs: only import and initialization here; handler annotations live on each controller handler.
	// Security consideration: the release environment does not expose the API docs UI.
	if !cfg.Basic.IsRelease() {
		docs.SwaggerInfo.Host = cfg.Basic.HttpAddress
		engine.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}
	return engine
}

func getGinMode(env string) string {
	switch env {
	case "release":
		return gin.ReleaseMode
	case "test":
		return gin.TestMode
	default:
		return gin.DebugMode
	}
}
