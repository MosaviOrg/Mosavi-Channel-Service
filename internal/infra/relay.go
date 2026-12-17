// internal/infra/relay.go: fx wiring of the Nostr Relay client (outbound publish transport).
//
// Direction: this service -> Relay (Direction B outbound). SignKey is taken from
// env.Basic.MosaviEventNsec (a signing private key dedicated to outbound events, decoupled from the
// MosaviServiceNsec used for NIP-44 encryption/decryption).
package infra

import (
	"context"
	"time"

	gcrelay "github.com/MosaviOrg/Mosavi-Go-Common/relay"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// NewRelayClient builds a go-common Relay Client instance from env.RelayConfig + the server private key.
// The Logger goes through the commonlog adapter (same convention as switchboard, so SDK logs
// do not flow into a separate channel).
//
// When URLs is empty, after PublishAsync enqueues, the Client internally produces a single errEmptyRelays failure
// result, which only triggers the OnFailure hook + a log.Warn in the business channelNotifier, and does not block the main request.
func NewRelayClient(env model.Env) *gcrelay.Client {
	return gcrelay.New(
		gcrelay.WithRelays(env.Relay.URLs),
		gcrelay.WithSignKey(env.Basic.MosaviEventNsec),
		gcrelay.WithLogger(&relayLogAdapter{}),
		gcrelay.WithOnFailure(func(err error) {
			// Async publish failure hook: WARN (rate-limited with the SDK warnings), does not block business.
			relaySDKWarnings.Warnf(nil, "[relay] async publish failed: %v", err)
		}),
	)
}

// RegisterRelayRuntime hooks the Close of the Relay Client into fx.Lifecycle, shutting down gracefully
// when the process exits (drain in-flight workers or until the ctx times out at most).
//
// Unlike RegisterSwitchboardRuntime, the Relay Client has **no Run loop** (outbound only),
// and only calls Close in the OnStop phase to wait for in-flight publishes to finish.
func RegisterRelayRuntime(lc fx.Lifecycle, client *gcrelay.Client) {
	lc.Append(fx.Hook{
		OnStop: func(ctx context.Context) error {
			stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := client.Close(stopCtx); err != nil {
				log.Warnf("[relay] close returned err: %v", err)
				return err
			}
			log.Infof("[relay] client closed")
			return nil
		},
	})
}

// RelayRuntimeModule wires the Relay Client + hooks it into the lifecycle.
//
// Same convention as SwitchboardRuntimeModule: wired in HTTP server mode; one-shot cron jobs
// may wire it as needed (async publish returns right after enqueueing, so a cron exit may lose undelivered events -
// the current cron path sends no Relay events, so not wiring it there is also safe).
func RelayRuntimeModule() fx.Option {
	return fx.Invoke(RegisterRelayRuntime)
}

// relaySDKWarnings rate-limits the WARN lines of the relay SDK: one WARN per minute with the count held back, the rest
// at DEBUG.
var relaySDKWarnings = log.NewLimiter(time.Minute)

// relayLogAdapter adapts the go-common relay.Logger interface to the channel-service business-side
// commonlog. slog-style attrs (same shape as switchboardLogAdapter).
type relayLogAdapter struct{}

func (relayLogAdapter) Debug(msg string, attrs ...any) {
	log.Debugf("[relay sdk] %s%s", msg, fmtSwitchboardAttrs(attrs))
}

// Info: the SDK's only INFO line is "publish ok", once per relay per event: DEBUG.
func (relayLogAdapter) Info(msg string, attrs ...any) {
	log.Debugf("[relay sdk] %s%s", msg, fmtSwitchboardAttrs(attrs))
}

// Warn: connect / query / publish failures, once per relay per event while a relay is down: rate-limited.
func (relayLogAdapter) Warn(msg string, attrs ...any) {
	relaySDKWarnings.Warnf(nil, "[relay sdk] %s%s", msg, fmtSwitchboardAttrs(attrs))
}
func (relayLogAdapter) Error(msg string, attrs ...any) {
	log.Errorf("[relay sdk] %s%s", msg, fmtSwitchboardAttrs(attrs))
}
