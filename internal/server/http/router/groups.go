package router

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/server/http/middlewares"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

// RouteGroups are the named route groups exposed to the controller layer.
type RouteGroups struct {
	fx.Out

	APIV1         *gin.RouterGroup `name:"api-v1"`
	InternalAPIV1 *gin.RouterGroup `name:"internal-api-v1"`
}

func CreateGroups(engine *gin.Engine, cfg model.Env) RouteGroups {
	apiV1 := engine.Group("/v1")
	// Encrypted transport: only the external /v1 is encrypted (decrypt request + encrypt response); /internal/v1 does not mount it.
	apiV1.Use(middlewares.EncryptMiddleware(cfg.Basic.MosaviServiceNsec))
	return RouteGroups{
		APIV1:         apiV1,
		InternalAPIV1: engine.Group("/internal/v1"),
	}
}
