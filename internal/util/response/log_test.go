package response

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

func TestLogLevel(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want log.Level
	}{
		{"nil", nil, log.LevelDebug},
		{"canceled", context.Canceled, log.LevelDebug},
		{"canceled cause", xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("query: %w", context.Canceled)), log.LevelDebug},
		{"7400", xerror.RequestParamsFormatError, log.LevelDebug},
		{"7404", xerror.InvalidPubKey, log.LevelDebug},
		{"6409", xerror.DecryptRequestFailed, log.LevelDebug},
		{"7603", xerror.ChannelNotFound, log.LevelInfo},
		{"7640", xerror.NotChannelMember, log.LevelInfo},
		{"7622 with args", xerror.InviteCapacityInsufficient.WithArgs(1, 2), log.LevelInfo},
		{"7605", xerror.TooManyRequests, log.LevelInfo},
		{"7501", xerror.InternalServerError, log.LevelError},
		{"7502 with cause", xerror.WithCause(xerror.DatabaseExecutionError, errors.New("deadlock")), log.LevelError},
		{"7503", xerror.RelayPublishFailed, log.LevelError},
		{"wrapped business", fmt.Errorf("step: %w", xerror.NotChannelMember), log.LevelInfo},
		{"raw error", errors.New("connection reset"), log.LevelError},
	}
	for _, c := range cases {
		if got := LogLevel(c.err); got != c.want {
			t.Errorf("%s: LogLevel = %v, want %v", c.name, got, c.want)
		}
	}
}
