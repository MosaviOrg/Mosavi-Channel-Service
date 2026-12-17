package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/app"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

func Run() {
	app.NewServer(fx.Invoke(run)).Run()
}

func run(lc fx.Lifecycle, engine *gin.Engine, cfg model.Env, subscriptions *subscription.Manager) {
	srv := &http.Server{
		Addr:    cfg.Basic.HttpAddress,
		Handler: engine,
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			log.Infof("HTTP server listening (addr=%s env=%s)", cfg.Basic.HttpAddress, cfg.Basic.Env)
			go func() {
				if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Fatalf("HTTP server failed (addr=%s): %v", cfg.Basic.HttpAddress, err)
				}
			}()
			return nil
		},
		// Intentionally decoupled from the ctx passed in by fx: at shutdown it may already be close to timeout or even canceled,
		// so an independent 5s timeout is derived from Background() to guarantee a full time window for graceful shutdown.
		// staticcheck SA4009 (ctx overwritten) is expected behavior here, not an oversight.
		OnStop: func(ctx context.Context) error { //nolint:staticcheck // see above: shutdown deliberately does not inherit the upstream ctx
			service.StopSubscriptions(subscriptions)
			log.Infof("HTTP server shutting down")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) //nolint:staticcheck // see above: shutdown deliberately does not inherit the upstream ctx
			defer cancel()
			if err := srv.Shutdown(ctx); err != nil {
				log.Errorf("HTTP server graceful shutdown failed: %v", err)
				return err
			}
			log.Infof("HTTP server stopped")
			return nil
		},
	})
}
