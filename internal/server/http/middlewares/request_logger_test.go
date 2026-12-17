package middlewares

import (
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

func TestAccessLogLevel(t *testing.T) {
	cases := []struct {
		status  int
		elapsed time.Duration
		want    log.Level
	}{
		{200, 10 * time.Millisecond, log.LevelDebug},
		{404, 10 * time.Millisecond, log.LevelDebug},
		{200, 2 * time.Second, log.LevelInfo},
		{500, time.Millisecond, log.LevelInfo},
		{503, time.Millisecond, log.LevelInfo},
	}
	for _, c := range cases {
		if got := accessLogLevel(c.status, c.elapsed); got != c.want {
			t.Errorf("accessLogLevel(%d, %s) = %v, want %v", c.status, c.elapsed, got, c.want)
		}
	}
}
