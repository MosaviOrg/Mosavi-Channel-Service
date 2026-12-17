// Package apicontext is the ApiContext adaptation layer of Mosavi-Channel-Service.
//
// Business code accesses the go-common apicontext package uniformly through this package; this file is a thin wrapper layer
// forwarding to github.com/MosaviOrg/Mosavi-Go-Common/apicontext, preserving the blueprint API shape.
package apicontext

import (
	"context"
	"net/http"

	commonapi "github.com/MosaviOrg/Mosavi-Go-Common/apicontext"
	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// ApiContext is the general business-side context, carrying the trace ID and user identity.
type ApiContext struct {
	context.Context
	inner *commonapi.ApiContext

	TraceId      string
	RootTraceId  string
	UserAgent    commonapi.UserAgentInfo
	Pubkey       string
	DeviceID     string
	RawUserAgent string
}

func wrap(inner *commonapi.ApiContext) *ApiContext {
	return &ApiContext{
		Context:      inner.Context,
		inner:        inner,
		TraceId:      inner.TraceId,
		RootTraceId:  inner.RootTraceId,
		UserAgent:    inner.UserAgent,
		Pubkey:       inner.Pubkey,
		DeviceID:     inner.DeviceID,
		RawUserAgent: inner.UserAgent.RawUserAgent,
	}
}

// NewApiContext creates an ApiContext from an HTTP Request.
// The Trace-Id header is preferred as TraceId and Root-Trace-Id as RootTraceId.
// If absent, a new UUID is generated.
func NewApiContext(c *gin.Context) *ApiContext {
	apiCtx := wrap(commonapi.NewApiContext(c))

	if c == nil || c.Request == nil {
		log.WithTraceIds(apiCtx.TraceId, apiCtx.RootTraceId).
			Debug("[ApiContext] TraceIds generated (no request)")
		return apiCtx
	}
	traceIdHeader := c.Request.Header.Get(constants.HeaderTraceID)
	rootTraceIdHeader := c.Request.Header.Get(constants.HeaderRootTraceID)
	logger := log.WithTraceIds(apiCtx.TraceId, apiCtx.RootTraceId)
	switch {
	case traceIdHeader == "" && rootTraceIdHeader == "":
		logger.Debugf("[ApiContext] TraceIds generated (no headers) - TraceId: %s, RootTraceId: %s", apiCtx.TraceId, apiCtx.RootTraceId)
	case traceIdHeader != "" && rootTraceIdHeader == "":
		logger.Debugf("[ApiContext] Root-Trace-Id set from Trace-Id - TraceId: %s, RootTraceId: %s", apiCtx.TraceId, apiCtx.RootTraceId)
	case traceIdHeader == "" && rootTraceIdHeader != "":
		logger.Debugf("[ApiContext] Trace-Id generated, Root-Trace-Id from header - TraceId: %s, RootTraceId: %s", apiCtx.TraceId, apiCtx.RootTraceId)
	default:
		logger.Debugf("[ApiContext] TraceIds from headers - TraceId: %s, RootTraceId: %s", apiCtx.TraceId, apiCtx.RootTraceId)
	}
	return apiCtx
}

// New creates a new ApiContext, using a Background context and a newly generated UUID.
func New() *ApiContext {
	return wrap(commonapi.New())
}

// Detach creates an ApiContext copy detached from the HTTP request lifecycle (context.WithoutCancel).
func (ctx *ApiContext) Detach() *ApiContext {
	return wrap(ctx.inner.Detach())
}

// Trace creates a child ApiContext, keeping RootTraceId and generating a new TraceId.
func (ctx *ApiContext) Trace() *ApiContext {
	return wrap(ctx.inner.Trace())
}

func (ctx *ApiContext) GetTraceId() string                    { return ctx.TraceId }
func (ctx *ApiContext) GetRootTraceId() string                { return ctx.RootTraceId }
func (ctx *ApiContext) GetUserAgent() commonapi.UserAgentInfo { return ctx.UserAgent }
func (ctx *ApiContext) GetPubkey() string                     { return ctx.Pubkey }
func (ctx *ApiContext) GetDeviceID() string                   { return ctx.DeviceID }
func (ctx *ApiContext) GetRawUserAgent() string               { return ctx.RawUserAgent }

// WriteTraceIdsToRequest writes TraceId and RootTraceId into the request headers (for cross-service forwarding).
func (ctx *ApiContext) WriteTraceIdsToRequest(r *http.Request) {
	ctx.inner.WriteTraceIdsToRequest(r)
}
