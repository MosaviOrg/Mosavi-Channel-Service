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

// Channel is the collection of channel-related HTTP entry points.
//
// createChannel is implemented; the rest will be added following the business domain convention in 0module.go.
type Channel struct {
	fx.In

	ChannelService         *service.Channel
	ChannelTransferService *service.ChannelTransfer
	Route                  *gin.RouterGroup `name:"api-v1"`
	InternalRoute          *gin.RouterGroup `name:"internal-api-v1"`
	Config                 model.Env
}

// RegisterChannel registers the channel routes (no auth middleware in this phase; G1 only checks that Pubkey exists).
func RegisterChannel(c Channel) {
	c.Route.POST(constants.RouteChannels, c.CreateChannel)
	c.Route.GET(constants.RouteChannelByID, c.GetChannel)
	c.Route.PUT(constants.RouteChannelByID, c.UpdateChannel)
	c.Route.POST(constants.RouteApplyChangeOwner, c.ApplyChangeOwner)
	c.Route.POST(constants.RouteActionChangeOwner, c.ActionChangeOwner)
	// Fallback: when applyId is empty (`/owner/change/`) the gin path parameter is empty and the handler returns 7400
	// (otherwise gin returns 404 by default). ApplyId minLength:1 is guaranteed by this route + the handler together.
	c.Route.POST(constants.RouteActionChangeOwnerEmptyApplyID, c.ActionChangeOwner)
	// Disband channel (disbandChannel): DELETE /v1/channels/:channelId (reuses the RouteChannelByID path).
	c.Route.DELETE(constants.RouteChannelByID, c.DisbandChannel)
}

// CreateChannel godoc
// @Summary Create channel
// @Description Creates a new channel; the caller becomes the owner. metadata.publicSearchEnabled is optional: omitted = public search allowed (the default), false = does not appear in public search.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param body body req.CreateChannelParams true "Create channel request body"
// @Success 200 {object} res.Result[res.Channel] "Success"
// @Failure 200 {object} xerror.Error "Business error (codes see xerror: 7400/7404/7501/7502/7601)"
// @Router /v1/channels [post]
func (c *Channel) CreateChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// G1: only checks that Pubkey exists; does not verify Sign / Timestamp (the gateway verifies signatures).
	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s CreateChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	params, err := request.BodyParse[req.CreateChannelParams](ctx)
	if err != nil {
		logger.Debugf("%s CreateChannel - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.ChannelService.CreateChannel(apiCtx, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s CreateChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// UpdateChannel godoc
// @Summary Update channel info
// @Description Owner/admin edits channel name/description/avatar/announcement/publicSearchEnabled/allMuted (partial update; allMuted is the entry for the mute-all setting).
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.UpdateChannelParams true "Update channel request body (at least 1 field)"
// @Success 200 {object} res.Result[res.Channel] "Success"
// @Failure 200 {object} xerror.Error "Business error (codes see xerror: 7400/7404/7501/7502/7603/7604)"
// @Router /v1/channels/{channelId} [put]
func (c *Channel) UpdateChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s UpdateChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s UpdateChannel - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsFormatError)
		return
	}

	params, err := request.BodyParse[req.UpdateChannelParams](ctx)
	if err != nil {
		logger.Debugf("%s UpdateChannel - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.ChannelService.UpdateChannel(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s UpdateChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// GetChannel godoc
// @Summary Get channel info
// @Description Gets channel metadata (join page refresh scenario, API-034). Metadata-only, does not return memberList; membership is not required.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Success 200 {object} res.Result[res.GetChannelData] "Success"
// @Failure 200 {object} xerror.Error "Business error (codes see xerror: 7400/7404/7501/7502/7603)"
// @Router /v1/channels/{channelId} [get]
func (c *Channel) GetChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s GetChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.GetChannelPath](ctx)
	if err != nil {
		logger.Debugf("%s GetChannel - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.ChannelService.GetChannelMetadata(apiCtx, path.ChannelID, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s GetChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// ApplyChangeOwner godoc
// @Summary Initiate a channel transfer request
// @Description The owner requests to transfer the channel to the specified transferee (API-005); the request is valid for 72h.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.ApplyChangeOwnerParams true "Transfer request body"
// @Success 200 {object} res.Result[res.ApplyChangeOwnerResponseData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7604/7609/7611)"
// @Router /v1/channels/{channelId}/owner/change [post]
func (c *Channel) ApplyChangeOwner(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s ApplyChangeOwner - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s ApplyChangeOwner - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}

	params, err := request.BodyParse[req.ApplyChangeOwnerParams](ctx)
	if err != nil {
		logger.Debugf("%s ApplyChangeOwner - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.ChannelTransferService.ApplyChangeOwner(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s ApplyChangeOwner - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// ActionChangeOwner godoc
// @Summary Handle channel transfer action (three-in-one)
// @Description Handles the accept / reject / cancel actions of a channel ownership transfer (API-006);
// @Description a single endpoint + operationId routes permission branches and state machine progression by body.action.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param applyId path string true "Transfer request ID (generated by the server in API-005, echoed back by the client as is)"
// @Param body body req.ChangeOwnerActionParams true "Transfer action request body"
// @Success 200 {object} res.Result[res.ApplyChangeOwnerResponseData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7604/7607/7608)"
// @Router /v1/channels/{channelId}/owner/change/{applyId} [post]
func (c *Channel) ActionChangeOwner(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s ActionChangeOwner - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s ActionChangeOwner - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}

	// applyId non-empty check (ApplyId minLength:1); parsing to int64 / business validation is left to the service.
	applyID := ctx.Param(constants.PathParamApplyID)
	if applyID == "" {
		logger.Debugf("%s ActionChangeOwner - applyId is empty", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}

	params, err := request.BodyParse[req.ChangeOwnerActionParams](ctx)
	if err != nil {
		logger.Debugf("%s ActionChangeOwner - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.ChannelTransferService.ActionChangeOwner(apiCtx, channelID, applyID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s ActionChangeOwner - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// DisbandChannel godoc
// @Summary Disband channel
// @Description The owner disbands the channel (API-009); soft-deletes channels + invalidates invite links + terminates pending transfers + audit.
// @Description Idempotent: calling again when the channel is already disbanded returns SUCCESS. No request body; on success returns data.metadata (latest channel metadata snapshot, disbanded state: disbanded=true, memberCount=0).
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Success 200 {object} res.Result[res.GetChannelData] "Success (returns data.metadata, disbanded state: disbanded=true, memberCount=0)"
// @Failure 200 {object} xerror.Error "Business error (codes see xerror: 7400/7404/7501/7502/7603/7604)"
// @Router /v1/channels/{channelId} [delete]
func (c *Channel) DisbandChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s DisbandChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s DisbandChannel - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}

	data, err := c.ChannelService.DisbandChannel(apiCtx, channelID, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s DisbandChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	// On success returns data.metadata (disbanded state: disbanded=true, memberCount=0, as in the DisbandChannelResponse schema).
	response.Success(ctx, data)
}
