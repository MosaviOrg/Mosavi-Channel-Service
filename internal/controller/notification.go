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

// Notification is the collection of notification-related HTTP entry points (domain N).
//
// channelNoticeList (API-021, GET) + deleteChannelNotices (API-022, POST).
// No auth middleware in this phase, only a Pubkey existence check; neither has a channelId path parameter (notifications are
// addressed by the Pubkey header, and ownership is enforced by the service layer with WHERE pubkey=caller).
type Notification struct {
	fx.In

	NotificationService *service.Notification
	Route               *gin.RouterGroup `name:"api-v1"`
	InternalRoute       *gin.RouterGroup `name:"internal-api-v1"`
	Config              model.Env
}

// RegisterNotification registers the domain N routes (mounted under the api-v1 group /v1).
func RegisterNotification(c Notification) {
	c.Route.GET(constants.RouteChannelNotices, c.ListChannelNotices)
	c.Route.POST(constants.RouteRemoveNotices, c.DeleteChannelNotices)
}

// ListChannelNotices godoc
// @Summary List notifications
// @Description Queries the caller's notification list and advances the read watermark, pushing a red-dot-cleared snapshot to all devices. Notifications are held per caller pubkey (user inbox), with no path / query / body parameters and no channel membership check.
// @Tags notification
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Success 200 {object} res.Result[res.ListChannelNoticesResponseData] "Success"
// @Failure 200 {object} xerror.Error "Business error (codes see xerror: 7400/7404/7501/7502)"
// @Router /v1/channels/notices [get]
func (c *Notification) ListChannelNotices(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// Only checks that Pubkey exists; does not verify Sign / Timestamp (same convention as all GETs in the repo; the gateway verifies signatures).
	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s ListChannelNotices - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	result, err := c.NotificationService.ListChannelNotices(apiCtx, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s ListChannelNotices - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// DeleteChannelNotices godoc
// @Summary Delete channel notifications (single / clear all)
// @Description Soft-deletes the caller's own notifications (API-022): non-empty noticeIds deletes the specified ones, noticeIds=[] clears all.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param body body req.DeleteChannelNoticesParams true "Delete notifications request body (noticeIds may be an empty array)"
// @Success 200 {object} res.Result[res.DeleteChannelNoticesData] "Success"
// @Failure 200 {object} xerror.Error "Business error (codes: 7400/7404/7501/7502)"
// @Router /v1/channels/removeNotices [post]
func (c *Notification) DeleteChannelNotices(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s DeleteChannelNotices - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	params, err := request.BodyParse[req.DeleteChannelNoticesParams](ctx)
	if err != nil {
		logger.Debugf("%s DeleteChannelNotices - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.NotificationService.DeleteChannelNotices(apiCtx, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s DeleteChannelNotices - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}
