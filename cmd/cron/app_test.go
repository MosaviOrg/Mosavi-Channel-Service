package cron

import (
	"context"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// spyJobTarget records which method runJob actually routed to, verifying the dispatch of "job name -> service.Cron method"
// It is injected via the narrow jobTarget interface, so no real *service.Cron needs to be constructed.
type spyJobTarget struct {
	heartbeat bool
	sweep     bool
	backfill  bool
}

func (s *spyJobTarget) Heartbeat(*apicontext.ApiContext) int64 { s.heartbeat = true; return 0 }
func (s *spyJobTarget) SweepExpiredTransfers(*apicontext.ApiContext) (int, error) {
	s.sweep = true
	return 0, nil
}
func (s *spyJobTarget) BackfillAlphabeticIndex(*apicontext.ApiContext) (int, error) {
	s.backfill = true
	return 0, nil
}

// TestRunJobDispatch verifies that cron job names are dispatched to the correct method (scope 3):
//   - sweep-transfer-expiry → SweepExpiredTransfers
//   - heartbeat → Heartbeat
//   - an unknown job name -> returns an error and triggers no method by mistake
func TestRunJobDispatch(t *testing.T) {
	t.Run("sweep-transfer-expiry routes to SweepExpiredTransfers", func(t *testing.T) {
		spy := &spyJobTarget{}
		if err := runJob(context.Background(), constants.JobNameSweepTransferExpiry, spy); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if !spy.sweep {
			t.Error("sweep-transfer-expiry was not routed to SweepExpiredTransfers")
		}
		if spy.heartbeat {
			t.Error("Heartbeat should not be called")
		}
	})

	t.Run("heartbeat routes to Heartbeat", func(t *testing.T) {
		spy := &spyJobTarget{}
		if err := runJob(context.Background(), constants.JobNameHeartbeat, spy); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if !spy.heartbeat {
			t.Error("heartbeat was not routed to Heartbeat")
		}
	})

	t.Run("alphabetic-backfill routes to BackfillAlphabeticIndex", func(t *testing.T) {
		spy := &spyJobTarget{}
		if err := runJob(context.Background(), constants.JobNameAlphabeticBackfill, spy); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if !spy.backfill {
			t.Error("alphabetic-backfill was not routed to BackfillAlphabeticIndex")
		}
		if spy.heartbeat || spy.sweep {
			t.Error("no other method should be called")
		}
	})

	t.Run("unknown job name -> returns an error and calls no method", func(t *testing.T) {
		spy := &spyJobTarget{}
		err := runJob(context.Background(), "bogus-job", spy)
		if err == nil {
			t.Fatal("an unknown job should return an error")
		}
		if spy.heartbeat || spy.sweep || spy.backfill {
			t.Error("an unknown job should not call any method")
		}
	})
}

type panickingJobTarget struct{ spyJobTarget }

func (p *panickingJobTarget) Heartbeat(*apicontext.ApiContext) int64 { panic("heartbeat exploded") }

// A panicking job becomes an error (and is logged with its stack) instead of crashing before the app is stopped.
func TestRunJobRecoveredTurnsPanicIntoError(t *testing.T) {
	err := runJobRecovered(context.Background(), constants.JobNameHeartbeat, &panickingJobTarget{})
	if err == nil || !strings.Contains(err.Error(), "panic in cron job heartbeat: heartbeat exploded") {
		t.Fatalf("err = %v", err)
	}
	if err := runJobRecovered(context.Background(), constants.JobNameHeartbeat, &spyJobTarget{}); err != nil {
		t.Fatalf("a job that does not panic: err = %v", err)
	}
}
