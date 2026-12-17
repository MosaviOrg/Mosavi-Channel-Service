package controller

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
)

// Search is the entry point of the aggregated search internal service-to-service interface (API-025 searchChannels / API-038 searchUnjoinedChannels).
//
// the public /v1/search(/channels) moved to Mosavi-Api-Service (the public handlers have been removed; the generic aggregation entry belongs to Mosavi-Api-Service),
// and the channel service keeps only the internal data-fetch interface for "search unjoined channels", called by Mosavi-Api-Service front.
type Search struct {
	fx.In

	SearchService *service.Search
	InternalRoute *gin.RouterGroup `name:"internal-api-v1"`
	Config        model.Env
}

// RegisterSearch registers the aggregated search internal routes (/internal/v1).
func RegisterSearch(c Search) {
	// Internal service-to-service interface (/internal/v1, private network only, unencrypted, no Pubkey auth):
	// Mosavi-Api-Service front /v1/search(/channels) calls this service to fetch channel search data (API-025/038 migration;
	// the generic aggregation entry belongs to Mosavi-Api-Service, and the channel service only serves the "search unjoined channels" component).
	c.InternalRoute.GET(constants.RouteInternalSearch, c.InternalSearchChannels)
	c.InternalRoute.GET(constants.RouteInternalSearchChannels, c.InternalSearchUnjoinedChannels)
}

// InternalSearchChannels internal service-to-service interface: first screen of searching unjoined channels (API-025 migration).
//
// Used by Mosavi-Api-Service front /v1/search to fetch the data of the "search unjoined channels" component. Mounted on /internal/v1 (private network only,
// unencrypted, no Pubkey auth - the caller has already authenticated on the Mosavi-Api-Service side); the caller pubkey is taken from the query,
// and the rest reuses SearchChannelsRequest and the SearchChannels service.
func (c *Search) InternalSearchChannels(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := ctx.Query("pubkey")
	if callerPubkey == "" {
		logger.Debugf("%s InternalSearchChannels - missing pubkey parameter", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	params, err := request.QueryParser[req.SearchChannelsRequest](ctx)
	if err != nil {
		logger.Debugf("%s InternalSearchChannels - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	data, err := c.SearchService.SearchChannels(apiCtx, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s InternalSearchChannels - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, data)
}

// InternalSearchUnjoinedChannels internal service-to-service interface: continues pulling the search of unjoined channels (API-038 migration).
//
// Used by Mosavi-Api-Service front /v1/search/channels to fetch continuation data. Mounted on /internal/v1 (same convention as above); the caller pubkey
// is taken from the query, and the rest reuses SearchUnjoinedChannelsRequest and the SearchUnjoinedChannels service.
func (c *Search) InternalSearchUnjoinedChannels(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := ctx.Query("pubkey")
	if callerPubkey == "" {
		logger.Debugf("%s InternalSearchUnjoinedChannels - missing pubkey parameter", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	params, err := request.QueryParser[req.SearchUnjoinedChannelsRequest](ctx)
	if err != nil {
		logger.Debugf("%s InternalSearchUnjoinedChannels - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	data, err := c.SearchService.SearchUnjoinedChannels(apiCtx, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s InternalSearchUnjoinedChannels - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, data)
}
