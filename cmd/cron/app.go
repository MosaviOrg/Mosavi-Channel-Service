// Package cron is the entry point of the cron job process variant (sibling of cmd/server).
//
// Launched by an external scheduler / task runner; the process runs the specified job
// and then exits. The fx wiring uses app.NewCron: no HTTP server and no Switchboard receive loop
// (a job does not consume the service stream), but switchboard.Client +
// *pkgsw.Pusher are still constructed by infra, so a job can call Pusher.Push / PushToOne to push to peers directly.
//
// To add a job: append a case in the runJob switch and hang the business implementation on the
// matching method of internal/service.Cron, sharing repo / infra dependencies with the other service-layer use cases. Job name constants live in
// internal/constants/cron_constants.go.
//
// Execution order constraint: the job is triggered via fx.Invoke during the fx.New phase, which happens **before** a.Start's
// OnStart hooks. Currently the infra / repo / service layers have no resources that only become ready in OnStart
// (the DB pool is constructed lazily via fx.Provide, and the Switchboard SDK also connects lazily),
// so a job can work directly with the injected dependencies. If resources that finish initialization only in OnStart hooks are introduced in future
// (DB health pre-check / cache warm-up / external service handshake, etc.), jobs must not depend on them; if such
// dependencies are needed, the job should be registered via fx.Lifecycle.OnStart so that fx manages the whole lifecycle.
package cron

import (
	"context"
	"fmt"

	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
)

// Run starts the fx App in cron mode, runs the specified job and then exits.
// On failure it exits with a non-zero status code via log.Fatalf, so that the scheduler side can detect it.
//
// Flow:
//  1. The fx.New phase triggers the invoke: runJob runs wrapped in panic-recover
//  2. a.Start: cron mode has no OnStart hooks, so it succeeds immediately
//  3. a.Stop: triggers fx reverse teardown (infra-layer DB connections, graceful shutdown of the switchboard Client)
//  4. Only then check jobErr and exit - this guarantees that resources go through Stop cleanup even if the job fails
//
// cron mode does not wire infra.SwitchboardRuntimeModule, so it does not
// register for or consume the service stream; but switchboard.Client + *pkgsw.Pusher
// are still constructed by infra, so a job can call Pusher.Push / PushToOne directly
// to push to peers.
func Run(jobName string) {
	if jobName == "" {
		log.Fatalf("cron mode: --job is required")
	}

	// The outer ctx is derived for the job: once passed through to the service layer it can be observed by long DB queries and cross-service calls;
	// if graceful cancellation on SIGTERM is needed in future, replace it here with signal.NotifyContext.
	ctx := context.Background()

	var jobErr error
	a := app.NewCron(
		fx.Invoke(func(s *service.Cron) {
			jobErr = runJobRecovered(ctx, jobName, s)
		}),
	)

	if err := a.Err(); err != nil {
		log.Fatalf("cron app construction failed: %v", err)
	}

	if err := a.Start(ctx); err != nil {
		log.Fatalf("cron app start failed: %v", err)
	}
	if err := a.Stop(ctx); err != nil {
		// A Stop failure is only logged with Errorf: the job result is the primary signal and cleanup errors must not mask the job status.
		log.Errorf("cron app stop returned error: %v", err)
	}
	if jobErr != nil {
		log.Fatalf("cron job %s failed: %v", jobName, jobErr)
	}
}

// runJobRecovered runs runJob and turns a panic into an error (logged once at ERROR with the goroutine stack), so
// that Run still stops the app and exits non-zero.
func runJobRecovered(ctx context.Context, name string, s jobTarget) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Recovered("cron job "+name, r)
			err = fmt.Errorf("panic in cron job %s: %v", name, r)
		}
	}()
	return runJob(ctx, name, s)
}

// jobTarget is the set of target methods that runJob dispatches to (*service.Cron satisfies it naturally). A narrow interface makes it easy to
// unit test the "job name -> method" routing without constructing a full *service.Cron (which connects to a real DB).
type jobTarget interface {
	Heartbeat(*apicontext.ApiContext) int64
	SweepExpiredTransfers(*apicontext.ApiContext) (int, error)
	BackfillAlphabeticIndex(*apicontext.ApiContext) (int, error)
}

// runJob dispatches by name to the matching service.Cron method; to add a job, append a case in this switch
// and also update the constants in internal/constants/cron_constants.go.
//
// The input ctx is derived by the outer Run, for jobs that need long-query cancellation / cross-service timeout propagation;
// the current placeholder Heartbeat job does not need ctx, but the baseline already fixes it up front to avoid rework
// when real business tasks (trait expiry cleanup / transfer expiry / stealth rotation, etc.) are wired in.
func runJob(_ context.Context, name string, s jobTarget) error {
	apiCtx := apicontext.New()
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	logger.Infof("%s job start: %s", constants.LogPrefixCron, name)

	switch name {
	case constants.JobNameHeartbeat:
		nowMs := s.Heartbeat(apiCtx)
		logger.Infof("%s job %s done, nowMs=%d", constants.LogPrefixCron, name, nowMs)
		return nil
	case constants.JobNameSweepTransferExpiry:
		expired, err := s.SweepExpiredTransfers(apiCtx)
		if err != nil {
			return fmt.Errorf("sweep transfer expiry: %w", err)
		}
		logger.Infof("%s job %s done, expired=%d", constants.LogPrefixCron, name, expired)
		return nil
	case constants.JobNameAlphabeticBackfill:
		n, err := s.BackfillAlphabeticIndex(apiCtx)
		if err != nil {
			return fmt.Errorf("alphabetic backfill: %w", err)
		}
		logger.Infof("%s job %s done, rows=%d", constants.LogPrefixCron, name, n)
		return nil
	default:
		return fmt.Errorf("unknown job: %s", name)
	}
}
