package controller

import (
	"errors"
	"strings"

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

// MemberQuery is the collection of member query HTTP entry points: channelMemberList / myContactList /
// updateMyAlias.
//
// No auth middleware in this phase; G1 only checks that Pubkey exists (does not verify Sign / Timestamp).
type MemberQuery struct {
	fx.In

	MemberQueryService *service.MemberQuery
	Route              *gin.RouterGroup `name:"api-v1"`
	InternalRoute      *gin.RouterGroup `name:"internal-api-v1"`
	Config             model.Env
}

// RegisterMemberQuery registers the domain F routes.
func RegisterMemberQuery(c MemberQuery) {
	c.Route.GET(constants.RouteChannelMembers, c.ChannelMemberList)
	c.Route.GET(constants.RouteChannelMembersSearch, c.SearchChannelMembers)
	c.Route.GET(constants.RouteChannelBlacklist, c.BlacklistList)
	c.Route.GET(constants.RouteChannelBlacklistSearch, c.SearchChannelBlacklist)
	c.Route.POST(constants.RouteChannelContacts, c.MyContactList)
	c.Route.PUT(constants.RouteChannelMemberAlias, c.UpdateMyAlias)
	c.Route.PUT(constants.RouteChannelMemberHidden, c.DisableMyHiddenInChannel)

	// Internal service-to-service interface (/internal/v1, private network only, unencrypted, no Pubkey auth):
	// the push server backfills active channel members.
	c.InternalRoute.GET(constants.RouteInternalChannelMembers, c.InternalChannelMembers)
}

// InternalChannelMembers internal service-to-service interface: returns the pubkeys of all active channel members.
//
// Used by the push server to backfill offline channel members for message push fanout. Mounted on /internal/v1 (private network only),
// no Pubkey auth / membership check; response {code:0,data:{channelMembers:[...]}}, aligned with
// Group-Service /internal/v1/groups/:groupId/members.
func (c *MemberQuery) InternalChannelMembers(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	path, err := request.UriParser[req.ChannelMemberListPath](ctx)
	if err != nil {
		logger.Debugf("%s InternalChannelMembers - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	pubkeys, err := c.MemberQueryService.ListActiveMemberPubkeys(apiCtx, path.ChannelID)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s InternalChannelMembers - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, res.InternalChannelMembersData{ChannelMembers: pubkeys})
}

// ChannelMemberList godoc
// @Summary List channel members
// @Description Lists the active members of the specified channel, with role/mode/keyword filters and cursor pagination.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param role query string false "Role filter owner/admin/member/all"
// @Param mode query string false "Stealth dimension filter hidden_only/non_hidden"
// @Param keyword query string false "Keyword search (fuzzy match by nickname, highest priority)"
// @Param cursor query string false "Opaque base64 cursor (omit on the first request)"
// @Param limit query int false "Maximum number of items per response, default 20, range [1,1000]"
// @Success 200 {object} res.Result[res.ChannelMemberListData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7640)"
// @Router /v1/channels/{channelId}/members [get]
func (c *MemberQuery) ChannelMemberList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s ChannelMemberList - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.ChannelMemberListPath](ctx)
	if err != nil {
		logger.Debugf("%s ChannelMemberList - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	query, err := request.QueryParser[req.ChannelMemberListQuery](ctx)
	if err != nil {
		logger.Debugf("%s ChannelMemberList - query parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.MemberQueryService.ChannelMemberList(apiCtx, path.ChannelID, query, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s ChannelMemberList - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// BlacklistList godoc
// @Summary List channel blacklist
// @Description Lists the blacklisted members of the specified channel, owner/admin only, with cursor pagination (API-018). name/avatar are fetched via the Relay as Nostr kind:0 metadata (degrade to an empty string on failure).
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param cursor query string false "Opaque base64 cursor (omit on the first request, anchored on pubkey)"
// @Param limit query int false "Maximum number of items per response, default 20, range [1,1000]"
// @Success 200 {object} res.Result[res.ChannelBlacklistListData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400 parameter validation failed / 7404 missing pubkey / 7501 internal error / 7502 database error / 7603 channel does not exist or is disbanded / 7604 not owner/admin, insufficient permission)"
// @Router /v1/channels/{channelId}/blacklist [get]
func (c *MemberQuery) BlacklistList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s BlacklistList - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.BlacklistListPath](ctx)
	if err != nil {
		logger.Debugf("%s BlacklistList - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	query, err := request.QueryParser[req.BlacklistListQuery](ctx)
	if err != nil {
		logger.Debugf("%s BlacklistList - query parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.MemberQueryService.BlacklistList(apiCtx, path.ChannelID, query, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s BlacklistList - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// SearchChannelMembers godoc
// @Summary Search channel members
// @Description Searches by keyword among active channel members (pubkey exact / alias / name substring), returns a flat list + highlights hits (API-036, page-based). name/avatar come from mosavi_user.user_profile (the Mosavi-Api-Service user profile table).
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param keyword query string true "Keyword (pubkey exact npub/64hex / alias / name substring), non-empty after trim, rune <= 80"
// @Param page query int false "Page number (starts from 1, default 1)"
// @Param pageSize query int false "Items per page, default 20, range [1,100]"
// @Param mode query string false "isHidden dimension filter: hidden_only (owner/admin stealth tab only) / non_hidden (required for the @ mention list, non-stealth only); if omitted, defaults by caller identity, combined with keyword"
// @Success 200 {object} res.Result[res.SearchChannelMembersData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400 parameter validation failed / 7404 missing pubkey / 7501 internal error / 7502 database error / 7604 unauthorized (regular member requested hidden_only) / 7605 too many requests / 7640 not a channel member)"
// @Router /v1/channels/{channelId}/members/search [get]
func (c *MemberQuery) SearchChannelMembers(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s SearchChannelMembers - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.SearchChannelMembersPath](ctx)
	if err != nil {
		logger.Debugf("%s SearchChannelMembers - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	query, err := request.QueryParser[req.SearchChannelMembersQuery](ctx)
	if err != nil {
		logger.Debugf("%s SearchChannelMembers - query parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.MemberQueryService.SearchChannelMembers(apiCtx, path.ChannelID, query, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s SearchChannelMembers - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// SearchChannelBlacklist godoc
// @Summary Search channel blacklist
// @Description Searches by keyword within the channel blacklist (pubkey exact / name substring, alias is not searched), returns a flat list + highlights hits (API-037, page-based). Owner/admin only. name/avatar come from mosavi_user.user_profile.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param keyword query string true "Keyword (pubkey exact npub/64hex / name substring), non-empty after trim, rune <= 80"
// @Param page query int false "Page number (starts from 1, default 1)"
// @Param pageSize query int false "Items per page, default 20, range [1,100]"
// @Success 200 {object} res.Result[res.SearchChannelBlacklistData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400 parameter validation failed / 7404 missing pubkey / 7501 internal error / 7502 database error / 7603 channel does not exist or is disbanded / 7604 not owner/admin, insufficient permission / 7605 too many requests)"
// @Router /v1/channels/{channelId}/blacklist/search [get]
func (c *MemberQuery) SearchChannelBlacklist(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s SearchChannelBlacklist - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.SearchChannelBlacklistPath](ctx)
	if err != nil {
		logger.Debugf("%s SearchChannelBlacklist - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	query, err := request.QueryParser[req.SearchChannelBlacklistQuery](ctx)
	if err != nil {
		logger.Debugf("%s SearchChannelBlacklist - query parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.MemberQueryService.SearchChannelBlacklist(apiCtx, path.ChannelID, query, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s SearchChannelBlacklist - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, blacklistSearchScenarioErr(err))
		return
	}

	response.Success(ctx, result)
}

// blacklistSearchScenarioErr API-037 exit replacement: in the blacklist search scenario,
// 7501/7502 are keyed separately from the global section (universal_please_try_again_later_toast); the shared instance is
// replaced with the scenario instance at this exit before responding, and other errors pass through as is. A single interception point, without touching the repo-wide classifyDBError.
// The matching rule is strictly aligned with response.Error (errors.As unwrapping + non-business error downgrade), so the defensive path
// (non-xerror / %w wrapped) also keeps the scenario key; 7501/7502 have no placeholders and do not go through a WithArgs copy,
// so the unwrapped result is the sentinel pointer.
func blacklistSearchScenarioErr(err error) error {
	var xe *xerror.Error
	if !errors.As(err, &xe) {
		// response.Error downgrades non-business errors to the shared 7501; here the scenario instance is applied first.
		return xerror.InternalServerErrorBlacklistSearch
	}
	switch xe {
	case xerror.InternalServerError:
		return xerror.InternalServerErrorBlacklistSearch
	case xerror.DatabaseExecutionError:
		return xerror.DatabaseExecutionErrorBlacklistSearch
	}
	return err
}

// MyContactList godoc
// @Summary Query channel-level traits of contacts
// @Description Batch-queries the blacklist/member/permission status of the contact pubkeys in the specified channel; returns only non-default entries. Uses POST because of the body size.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.MyContactListParams true "Contact pubkeys list"
// @Success 200 {object} res.Result[res.MyContactListData] "Success"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7640)"
// @Router /v1/channels/{channelId}/contacts [post]
func (c *MemberQuery) MyContactList(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s MyContactList - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.MyContactListPath](ctx)
	if err != nil {
		logger.Debugf("%s MyContactList - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	params, err := request.BodyParse[req.MyContactListParams](ctx)
	if err != nil {
		logger.Debugf("%s MyContactList - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	// 64-char HEX elements are normalized to lowercase;
	// The Go validator hexadecimal is case-insensitive by default and binding already lets them through; here they are uniformly lowercased before being passed to the service.
	pubkeys := make([]string, len(*params.Pubkeys))
	for i, p := range *params.Pubkeys {
		pubkeys[i] = strings.ToLower(p)
	}

	result, err := c.MemberQueryService.MyContactList(apiCtx, path.ChannelID, pubkeys, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s MyContactList - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// UpdateMyAlias godoc
// @Summary Update my alias in this channel
// @Description Updates the caller's alias in the specified channel; an empty string = clear.
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.UpdateMyAliasParams true "Alias request body (alias is required; empty string = clear)"
// @Success 200 {object} res.Result[object] "Success (data is an empty object)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7640)"
// @Router /v1/channels/{channelId}/member/alias [put]
func (c *MemberQuery) UpdateMyAlias(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s UpdateMyAlias - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.UpdateMyAliasPath](ctx)
	if err != nil {
		logger.Debugf("%s UpdateMyAlias - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	params, err := request.BodyParse[req.UpdateMyAliasParams](ctx)
	if err != nil {
		logger.Debugf("%s UpdateMyAlias - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.MemberQueryService.UpdateMyAlias(apiCtx, path.ChannelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s UpdateMyAlias - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// DisableMyHiddenInChannel godoc
// @Summary Disable my stealth state in this channel
// @Description An active regular channel member voluntarily disables their own stealth state in this channel (isHidden fixed to false).
// @Tags channel
// @Accept json
// @Produce json
// @Param Pubkey header string true "Caller public key"
// @Param channelId path string true "Channel ID (64-char HEX)"
// @Param body body req.DisableMyHiddenParams true "Disable stealth request body (isHidden fixed to false)"
// @Success 200 {object} res.Result[object] "Success (data is an empty object)"
// @Failure 200 {object} xerror.Error "Business error (7400/7404/7501/7502/7603/7604/7640)"
// @Router /v1/channels/{channelId}/member/hidden [put]
func (c *MemberQuery) DisableMyHiddenInChannel(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	callerPubkey := apiCtx.GetPubkey()
	if callerPubkey == "" {
		logger.Debugf("%s DisableMyHiddenInChannel - missing Pubkey header", constants.LogPrefixController)
		response.Error(ctx, xerror.InvalidPubKey)
		return
	}

	path, err := request.UriParser[req.DisableMyHiddenPath](ctx)
	if err != nil {
		logger.Debugf("%s DisableMyHiddenInChannel - path parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	params, err := request.BodyParse[req.DisableMyHiddenParams](ctx)
	if err != nil {
		logger.Debugf("%s DisableMyHiddenInChannel - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.MemberQueryService.DisableMyHiddenInChannel(apiCtx, path.ChannelID, params, callerPubkey)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s DisableMyHiddenInChannel - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}
