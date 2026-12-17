package controller

import (
	"net"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
)

// Link is the HTTP entry of the cross-service interface (previewByLinkCode / API-004).
//
// the public /v1/links/preview moved to Mosavi-Api-Service (the public handler has been removed); the channel service keeps only the internal
// data-fetch interface, called by Mosavi-Api-Service front.
type Link struct {
	fx.In

	LinkService   *service.Link
	InternalRoute *gin.RouterGroup `name:"internal-api-v1"`
	Config        model.Env
}

// RegisterLink registers the link internal routes (/internal/v1).
func RegisterLink(c Link) {
	// Internal service-to-service interface (/internal/v1, private network only, unencrypted, no Pubkey auth):
	// Mosavi-Api-Service front /v1/links/preview calls this service to fetch channel data (API-004 migration).
	c.InternalRoute.GET(constants.RouteInternalLinkPreview, c.InternalPreviewByLinkCode)
}

// InternalPreviewByLinkCode internal service-to-service interface: fetches channel metadata by linkCode (API-004 migration).
//
// Used by Mosavi-Api-Service front /v1/links/preview to fetch channel data. Mounted on /internal/v1 (private network only, unencrypted, no
// Pubkey auth - the caller has already authenticated on the Mosavi-Api-Service side); linkCode is taken from the query and reuses the PreviewByLinkCode
// service; the response body is the same as the public interface.
func (c *Link) InternalPreviewByLinkCode(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	query, err := request.QueryParser[req.PreviewByLinkCodeQuery](ctx)
	if err != nil {
		logger.Debugf("%s InternalPreviewByLinkCode - query parameter validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	result, err := c.LinkService.PreviewByLinkCode(apiCtx, query.LinkCode, previewSource(ctx, c.Config.LinkSecurity.PreviewSourceHeader))
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s InternalPreviewByLinkCode - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	response.Success(ctx, result)
}

// previewSource is the source key for preview miss rate limiting.
//
// This interface is only called by Mosavi-Api-Service over the internal network, so the TCP peer is always Mosavi-Api-Service and cannot represent the client; the raw values of X-Forwarded-For /
// X-Real-IP can be forged by the client (the gin of Mosavi-Api-Service has no trusted proxy set, and ClientIP takes the forgeable leftmost value),
// so they are never used. Only a header explicitly configured by ops (CHANNEL_LINK_PREVIEW_SOURCE_HEADER) is trusted, provided Mosavi-Api-Service overwrites that header with the client IP
// that it itself judges trustworthy (without passing through a same-named header sent by the client); when not configured / missing / not a valid IP
// the request falls into the unknown source (this only slows down misses and does not reject valid codes). As of this change Mosavi-Api-Service sets no such header.
func previewSource(ctx *gin.Context, trustedHeader string) string {
	if trustedHeader == "" {
		return service.PreviewSourceUnknown
	}
	v := strings.TrimSpace(ctx.GetHeader(trustedHeader))
	ip := net.ParseIP(v)
	if ip == nil {
		return service.PreviewSourceUnknown
	}
	if v4 := ip.To4(); v4 != nil {
		return "ip:" + v4.String()
	}
	// IPv6 is merged by /64 prefix: the same user / network segment can easily rotate addresses within a /64.
	return "ip6:" + ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}
