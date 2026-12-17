package controller

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
)

// Member is the collection of domain M member management HTTP entry points (API-011/012/014/015/016/019).
type Member struct {
	fx.In

	MemberService *service.Member
	Route         *gin.RouterGroup `name:"api-v1"`
	InternalRoute *gin.RouterGroup `name:"internal-api-v1"`
	Config        model.Env
}

// RegisterMember registers the domain M routes (no auth middleware in this phase; G1 only checks that Pubkey exists).
func RegisterMember(m Member) {
	m.Route.POST(constants.RouteJoinChannel, m.JoinChannel)
	m.Route.POST(constants.RouteInviteMembers, m.InviteMembers)
	m.Route.DELETE(constants.RouteQuitChannel, m.QuitChannel)
	m.Route.POST(constants.RouteRemoveMembers, m.RemoveMembers)
	m.Route.POST(constants.RouteAddAdmins, m.AddAdmins)
	m.Route.POST(constants.RouteRemoveAdmins, m.RemoveAdmins)
	m.Route.POST(constants.RouteAddBlacklist, m.AddBlacklist)
	m.Route.POST(constants.RouteRemoveBlacklist, m.RemoveBlacklist)
}

// validatedChannelID extracts and validates the channelId path parameter (64-char lowercase HEX).
func validatedChannelID(ctx *gin.Context) (string, bool) {
	id := ctx.Param(constants.PathParamChannelID)
	if len(id) != 64 || !isLowerHex(id) {
		return "", false
	}
	return id, true
}

// isLowerHex checks that all characters are [0-9a-f] (aligned with the API ChannelId pattern ^[0-9a-f]{64}$).
func isLowerHex(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// JoinChannel godoc
// @Summary Join channel
// @Description Join a channel in-app (API-011); final stealth state = channel default OR user choice.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.JoinChannelParams true "Join channel request body"
// @Success 200 {object} res.Result[res.Channel] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7502/7603/7620/7621/7625/7626)"
// @Router /v1/channels/{channelId}/join [post]
func (m *Member) JoinChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s JoinChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s JoinChannel - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.JoinChannelParams](ctx)
	if err != nil {
		logger.Debugf("%s JoinChannel - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	result, err := m.MemberService.JoinChannel(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s JoinChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// InviteMembers godoc
// @Summary Invite members
// @Description Invite members to join the channel (API-012); the caller must be an active, not blacklisted member
// @Description (7640 otherwise), every eventList event must be signed by the caller (7400 otherwise); the whole eventList
// @Description is passed through to the Relay.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.InviteMembersParams true "Invite members request body"
// @Success 200 {object} res.Result[res.BatchMemberResult] "Success (overall success even with some failed)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7503/7603/7622/7623/7640)"
// @Router /v1/channels/{channelId}/members/invite [post]
func (m *Member) InviteMembers(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s InviteMembers - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s InviteMembers - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.InviteMembersParams](ctx)
	if err != nil {
		logger.Debugf("%s InviteMembers - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	result, err := m.MemberService.InviteMembers(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s InviteMembers - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// QuitChannel godoc
// @Summary Quit channel
// @Description A member voluntarily quits the channel (API-013); the owner is refused (must transfer first), and a non-member succeeds idempotently.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Success 200 {object} res.Result[res.QuitChannelResult] "Success (includes the post-operation metadata snapshot)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7624)"
// @Router /v1/channels/{channelId}/member/quit [delete]
func (m *Member) QuitChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s QuitChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s QuitChannel - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	result, err := m.MemberService.QuitChannel(apiCtx, channelID, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s QuitChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// RemoveMembers godoc
// @Summary Remove members
// @Description Remove channel members (API-014); not a blacklist, removed users can join again.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.RemoveMembersParams true "Remove members request body"
// @Success 200 {object} res.Result[res.BatchMemberResult] "Success (overall success even with some failed)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7604/7606)"
// @Router /v1/channels/{channelId}/members/remove [post]
func (m *Member) RemoveMembers(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s RemoveMembers - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s RemoveMembers - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.RemoveMembersParams](ctx)
	if err != nil {
		logger.Debugf("%s RemoveMembers - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	result, err := m.MemberService.RemoveMembers(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s RemoveMembers - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// AddAdmins godoc
// @Summary Appoint admins
// @Description Appoint channel admins (API-015); only the owner can call it.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.AddAdminsParams true "Appoint admins request body"
// @Success 200 {object} res.Result[res.BatchMemberResult] "Success (overall success even with some failed)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7604/7606/7630/7631)"
// @Router /v1/channels/{channelId}/admins [post]
func (m *Member) AddAdmins(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s AddAdmins - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s AddAdmins - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.AddAdminsParams](ctx)
	if err != nil {
		logger.Debugf("%s AddAdmins - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	result, err := m.MemberService.AddAdmins(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s AddAdmins - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// RemoveAdmins godoc
// @Summary Revoke admins
// @Description Revoke channel admins (API-016); only the owner can call it.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.RemoveAdminsParams true "Revoke admins request body"
// @Success 200 {object} res.Result[res.BatchMemberResult] "Success (overall success even with some failed)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7604/7606)"
// @Router /v1/channels/{channelId}/admins/remove [post]
func (m *Member) RemoveAdmins(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s RemoveAdmins - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s RemoveAdmins - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.RemoveAdminsParams](ctx)
	if err != nil {
		logger.Debugf("%s RemoveAdmins - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	result, err := m.MemberService.RemoveAdmins(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s RemoveAdmins - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// AddBlacklist godoc
// @Summary Add to blacklist (ban)
// @Description Add users to the channel blacklist (API-017); callable by owner / admin, and members are unlinked as well.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.AddBlacklistParams true "Add to blacklist request body"
// @Success 200 {object} res.Result[res.BatchMemberResult] "Success (overall success even with some failed, or even all failed)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7604)"
// @Router /v1/channels/{channelId}/blacklist [post]
func (m *Member) AddBlacklist(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s AddBlacklist - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s AddBlacklist - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.AddBlacklistParams](ctx)
	if err != nil {
		logger.Debugf("%s AddBlacklist - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	result, err := m.MemberService.AddBlacklist(apiCtx, channelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s AddBlacklist - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, result)
}

// RemoveBlacklist godoc
// @Summary Remove from blacklist
// @Description Remove from the channel blacklist (API-019); owner/admin only, blacklisted -> non-member; removing a pubkey that is not blacklisted succeeds idempotently and triggers no push.
// @Tags member
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.RemoveBlacklistParams true "Remove from blacklist request body"
// @Success 200 {object} res.Result[res.EmptyData] "Success (data is an empty object)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7604)"
// @Router /v1/channels/{channelId}/blacklist/remove [post]
func (m *Member) RemoveBlacklist(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s RemoveBlacklist - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}
	channelID, ok := validatedChannelID(ctx)
	if !ok {
		logger.Debugf("%s RemoveBlacklist - invalid channelId", constants.LogPrefixController)
		response.Error(ctx, xerror.RequestParamsValidateError)
		return
	}
	params, err := request.BodyParse[req.RemoveBlacklistParams](ctx)
	if err != nil {
		logger.Debugf("%s RemoveBlacklist - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	if err := m.MemberService.RemoveBlacklist(apiCtx, channelID, params, callerPubkey); err != nil {
		logger.Logf(response.LogLevel(err), "%s RemoveBlacklist - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	// On success data is an empty object {} (RemoveBlacklistResponse: returns only SUCCESS, data is an empty object).
	response.Success(ctx, res.EmptyData{})
}
