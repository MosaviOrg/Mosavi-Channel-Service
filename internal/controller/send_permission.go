package controller

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
)

// SendPermission is the internal interface entry: channel message send check (/internal/v1, service-to-service calls).
type SendPermission struct {
	fx.In

	SendPermissionService *service.SendPermission
	InternalRoute         *gin.RouterGroup `name:"internal-api-v1"`
}

// sendPermissionData is the send-permission response body.
type sendPermissionData struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// RegisterSendPermission registers the internal send check route.
func RegisterSendPermission(c SendPermission) {
	c.InternalRoute.GET(constants.RouteInternalSendPermission, c.CheckSendPermission)
}

// CheckSendPermission checks whether a pubkey may send channel messages in channelId (called by ws-gateway L1).
//
//	GET /internal/v1/channels/:channelId/send-permission?pubkey=<pubkey>
//	Response: {code:0, data:{allowed:bool, reason:string}}
//
// A business rejection is expressed as data.allowed=false + reason (HTTP 200 / code 0); query/system errors return SE.
func (c *SendPermission) CheckSendPermission(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	channelID := ctx.Param("channelId")
	pubkey := ctx.Query("pubkey")
	if channelID == "" || pubkey == "" {
		logger.Debugf("%s CheckSendPermission - missing channelId/pubkey parameter", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}

	allowed, reason, err := c.SendPermissionService.CheckSendPermission(apiCtx, channelID, pubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s CheckSendPermission - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, sendPermissionData{Allowed: allowed, Reason: reason})
}
