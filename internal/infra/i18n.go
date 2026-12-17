// internal/infra/i18n.go: fx wiring of the go-common i18n multilingual text client.
//
// Direction: this service -> i18n bundle server interface (outbound fetch, snapshot cache + periodic refresh).
// When InternalConfig.I18nBaseUrl is not configured, fetching is not started and the response choke point always falls back
// (to the original static Msg), consistent with the behavior before integration.
package infra

import (
	"context"
	"time"

	gci18n "github.com/MosaviOrg/Mosavi-Go-Common/i18n"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/response"
)

// NewI18nClient builds the go-common i18n Client from env.InternalConfig.I18n*.
// Construction makes no network request; fetching happens in the OnStart phase of RegisterI18nRuntime.
func NewI18nClient(env model.Env) *gci18n.Client {
	opts := []gci18n.Option{
		gci18n.WithSource(env.InternalConfig.I18nBaseUrl),
		gci18n.WithLogger(i18nLogAdapter{}),
	}
	if env.InternalConfig.I18nCacheFile != "" {
		opts = append(opts, gci18n.WithCacheFile(env.InternalConfig.I18nCacheFile))
	}
	if env.InternalConfig.I18nRefreshInterval != "" {
		d, err := time.ParseDuration(env.InternalConfig.I18nRefreshInterval)
		if err != nil {
			log.Warnf("[i18n] invalid RefreshInterval %q, using default: %v", env.InternalConfig.I18nRefreshInterval, err)
		} else {
			opts = append(opts, gci18n.WithRefreshInterval(d))
		}
	}
	return gci18n.New(opts...)
}

// RegisterI18nRuntime hooks the i18n Client into fx.Lifecycle and injects the response choke point.
//
// A failed first refresh in OnStart only warns and does not fail fast: a CacheFile preload serves as a fallback, and LocalizeError
// misses always fall back to the original static Msg, so an unavailable i18n does not affect business (consistent with the "degrade without blocking" convention of RegisterRelayRuntime).
// When BaseUrl is not configured the whole thing is skipped (no fetching, no injection,
// response keeps a nil localizer and passes straight through to the fallback).
func RegisterI18nRuntime(lc fx.Lifecycle, client *gci18n.Client, env model.Env) {
	if env.InternalConfig.I18nBaseUrl == "" {
		log.Infof("[i18n] BaseUrl is not configured, multilingual rendering is not enabled (response uses the static Msg)")
		return
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			if err := client.Start(ctx); err != nil {
				log.Warnf("[i18n] first refresh failed (fallback to cache/static msg): %v", err)
			}
			response.SetLocalizer(client)
			log.Infof("[i18n] client started (source=%s)", log.Scrub(env.InternalConfig.I18nBaseUrl))
			return nil
		},
		OnStop: func(ctx context.Context) error {
			stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := client.Close(stopCtx); err != nil {
				log.Warnf("[i18n] close returned err: %v", err)
				return err
			}
			log.Infof("[i18n] client closed")
			return nil
		},
	})
}

// I18nRuntimeModule wires the i18n Client lifecycle + response choke point injection.
// Wired in HTTP server mode; not wired for one-shot cron jobs (no HTTP response, no multilingual rendering needed).
func I18nRuntimeModule() fx.Option {
	return fx.Invoke(RegisterI18nRuntime)
}

// i18nLogAdapter adapts the go-common i18n.Logger interface to the channel-service business-side commonlog.
type i18nLogAdapter struct{}

func (i18nLogAdapter) Debugf(template string, args ...any) {
	log.Debugf("[i18n sdk] "+template, args...)
}
func (i18nLogAdapter) Warnf(template string, args ...any) {
	log.Warnf("[i18n sdk] "+template, args...)
}
func (i18nLogAdapter) Errorf(template string, args ...any) {
	log.Errorf("[i18n sdk] "+template, args...)
}
