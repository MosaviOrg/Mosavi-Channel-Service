package controller

import (
	"errors"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/request"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
)

// SystemConfig is the internal interface entry: CMS channel configuration management + manual triggering of background jobs
// (/internal/v1, service-to-service calls; S2S-006/007/008).
type SystemConfig struct {
	fx.In

	SystemConfigService *service.SystemConfig
	CronService         *service.Cron
	InternalRoute       *gin.RouterGroup `name:"internal-api-v1"`
}

// RegisterSystemConfig registers the internal routes for system config + job triggering.
func RegisterSystemConfig(c SystemConfig) {
	c.InternalRoute.GET(constants.RouteInternalSystemConfig, c.GetSystemConfig)
	c.InternalRoute.PUT(constants.RouteInternalSystemConfig, c.UpdateSystemConfig)
	c.InternalRoute.POST(constants.RouteInternalTriggerJob, c.TriggerCronJob)
}

// GetSystemConfig reads all fields of the global system_config (S2S-006, called by CMS).
//
//	@Summary		Read system config (internal)
//	@Description	Returns all fields of the global system_config; used to load the CMS channel configuration management page (S2S-006)
//	@Tags			internal
//	@Produce		json
//	@Success		200	{object}	res.Result[res.SystemConfigData]
//	@Failure		7502	{object}	res.Result[any]	"Database error / singleton row missing"
//	@Router			/internal/v1/system-config [get]
func (c *SystemConfig) GetSystemConfig(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	data, err := c.SystemConfigService.GetSystemConfig(apiCtx)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s GetSystemConfig - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, data)
}

// UpdateSystemConfig updates the whole system_config row, all fields optional (S2S-007, called by CMS).
//
//	@Summary		Update system config (internal)
//	@Description	Whole-row PUT, updates only the fields passed in; all fields optional (S2S-007)
//	@Tags			internal
//	@Accept			json
//	@Produce		json
//	@Param			body	body		req.UpdateSystemConfigParams	true	"System config (all fields optional)"
//	@Success		200		{object}	res.Result[res.SystemConfigData]
//	@Failure		7400	{object}	res.Result[any]	"Parameter validation failed"
//	@Failure		7502	{object}	res.Result[any]	"Database error"
//	@Router			/internal/v1/system-config [put]
func (c *SystemConfig) UpdateSystemConfig(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	params, err := request.BodyParse[req.UpdateSystemConfigParams](ctx)
	if err != nil {
		logger.Debugf("%s UpdateSystemConfig - parameter parsing/validation failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}

	data, err := c.SystemConfigService.UpdateSystemConfig(apiCtx, params)
	if err != nil {
		logger.Logf(response.LogLevel(err), "%s UpdateSystemConfig - failed: %v", constants.LogPrefixController, err)
		response.Error(ctx, err)
		return
	}
	response.Success(ctx, data)
}

// TriggerCronJob manually triggers a background job (S2S-008, generic jobName dispatch, called by CMS).
//
// jobName is passed via the path and must be in the allow-list (currently only sweep-transfer-expiry), otherwise 7400;
// if the job returns an error -> 7502.
//
//	@Summary		Manually trigger a background job (internal)
//	@Description	Dispatches a background job by jobName (allow-list: sweep-transfer-expiry), executed synchronously (S2S-008)
//	@Tags			internal
//	@Produce		json
//	@Param			jobName	path		string	true	"Job name (currently only sweep-transfer-expiry)"
//	@Success		200		{object}	res.Result[res.TriggerJobData]
//	@Failure		7400	{object}	res.Result[any]	"jobName is not in the allow-list"
//	@Failure		7502	{object}	res.Result[any]	"Job execution failed"
//	@Router			/internal/v1/tasks/{jobName} [post]
func (c *SystemConfig) TriggerCronJob(ctx *gin.Context) {
	apiCtx := apicontext.NewApiContext(ctx)
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	jobName := ctx.Param("jobName")
	result, err := c.CronService.RunJob(apiCtx, jobName)
	if err != nil {
		if errors.Is(err, service.ErrJobNotAllowed) {
			logger.Debugf("%s TriggerCronJob - jobName is not in the allow-list: %q", constants.LogPrefixController, jobName)
			response.Error(ctx, xerror.RequestParamsValidateError)
			return
		}
		logger.Errorf("%s TriggerCronJob - job execution failed (job=%s): %v", constants.LogPrefixController, jobName, err)
		response.Error(ctx, xerror.DatabaseExecutionError)
		return
	}

	response.Success(ctx, res.TriggerJobData{Job: result.Job, Affected: result.Affected})
}
