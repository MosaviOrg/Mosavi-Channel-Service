package response

import (
	"context"
	"errors"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// LogLevel picks the log level for an error that ends a request, from its class:
//
//   - context.Canceled (the client went away): DEBUG
//   - 74xx parameter errors and 6409 request decryption failures (client input): DEBUG
//   - 76xx business refusals (not a member, no permission, banned, capacity, rate limit): INFO
//   - 75xx system errors and any error that is not a business error (response.Error answers 7501): ERROR
//
// Use it at the top-level handler, the one place that logs the failure:
//
//	logger.Logf(response.LogLevel(err), "%s Op - failed: %v", constants.LogPrefixController, err)
func LogLevel(err error) log.Level {
	if err == nil {
		return log.LevelDebug
	}
	if errors.Is(err, context.Canceled) {
		return log.LevelDebug
	}
	var e *xerror.Error
	if !errors.As(err, &e) {
		return log.LevelError
	}
	switch {
	case e.Code == xerror.Success.Code:
		return log.LevelDebug
	case e.Code >= 7400 && e.Code < 7500, e.Code == xerror.DecryptRequestFailed.Code:
		return log.LevelDebug
	case e.Code >= 7600 && e.Code < 7700:
		return log.LevelInfo
	default:
		return log.LevelError
	}
}
