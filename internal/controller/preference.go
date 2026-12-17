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

// Preference is the entry point of the domain B internal service-to-service interface.
//
// the public API-030/031/032 moved to Mosavi-Api-Service (the public handlers have been removed); the channel service keeps only the internal data-fetch interface
// of myChannelList (API-032), called by Mosavi-Api-Service front.
type Preference struct {
	fx.In

	PreferenceService *service.Preference
	InternalRoute     *gin.RouterGroup `name:"internal-api-v1"`
	Config            model.Env
}

// RegisterPreference registers the domain B internal routes (/internal/v1).
func RegisterPreference(c Preference) {
	// Internal service-to-service interface (/internal/v1, private network only, unencrypted, no Pubkey auth):
	// Mosavi-Api-Service front /v1/me/channels calls this service to fetch channel data (API-032 migration).
	c.InternalRoute.GET(constants.RouteInternalMyChannels, c.InternalMyChannelList)
}

// InternalMyChannelList internal service-to-service interface: pulls the channel list delta package of the specified user (API-032 migration).
//
// Used by Mosavi-Api-Service front /v1/me/channels to fetch channel data. Mounted on /internal/v1 (private network only, unencrypted, no Pubkey
// auth - the caller has already authenticated on the Mosavi-Api-Service side); the caller pubkey is taken from the query (the internal surface has no encryption header),
// since/page/pageSize reuse MyChannelListQuery, and the MyChannelList service is reused.
func (c *Preference) InternalMyChannelList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := ctx.Query("pubkey")
	if callerPubkey == "" {
		logger.Debugf("%s InternalMyChannelList - missing pubkey parameter", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	query, err := request.QueryParser[req.MyChannelListQuery](ctx)
	if err != nil {
		logger.Debugf("%s InternalMyChannelList - query parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.PreferenceService.MyChannelList(apiCtx, callerPubkey, query)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s InternalMyChannelList - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}
