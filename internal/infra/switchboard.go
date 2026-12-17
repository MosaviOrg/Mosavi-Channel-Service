package infra

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MosaviOrg/Mosavi-Go-Common/switchboard"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
)

// NewSwitchboardClient builds an SDK Client from the env.toml [switchboard] section.
//
// This function only maps the business env to the SDK Config + calls switchboard.New, and does not inject a Handler.
// The Handler is provided by the service layer via fx.Provide (internal/service/switchboard.NewHandler
// returns the SDK switchboard.Handler value directly) to RegisterSwitchboardRuntime in this file,
// and is injected when the Run loop starts - keeping the infra -> service dependency direction monotonic (no reverse
// import of service).
//
// The SDK uses cfg.Switchboard.InstanceID as this instance's consumer name in the service stream (auto-detects container metadata / HOSTNAME / UUID when empty),
// and registers the category cfg.Switchboard.Category (the Mosavi apps expect "channel-chat").
//
// The Logger goes through the business-side commonlog adapter - SDK library logs (stream consumer / handler / push errors, etc.)
// are translated by switchboardLogAdapter into commonlog Infof / Warnf / Errorf, flowing through
// the same OTel / stdout pipeline as business logs, preventing the SDK from using a noop and making production errors vanish.
func NewSwitchboardClient(cfg model.Env) (*switchboard.Client, error) {
	sb := cfg.Switchboard
	return switchboard.New(switchboard.Config{
		Category:   sb.Category,
		InstanceID: sb.InstanceID,
		Redis: switchboard.RedisConfig{
			Addr:     sb.Redis.Addr,
			Password: sb.Redis.Password,
			DB:       sb.Redis.DB,
			TLS:      sb.Redis.TLS,
		},
		// Sharded stream push follows SB's application-layer encryption for channel-chat: the same service private key;
		// every recipient receives the encrypted frame, whatever client version it runs.
		StreamServiceNsec: cfg.Basic.MosaviServiceNsec,
		Logger:            switchboardLogAdapter{},
	})
}

// switchboardSDKWarnings rate-limits the WARN lines the Switchboard SDK writes per message: one WARN per minute with
// the count held back, the rest at DEBUG.
var switchboardSDKWarnings = log.NewLimiter(time.Minute)

// switchboardLogAdapter adapts the SDK's slog-style Logger interface (msg string, attrs ...any)
// to the business-side commonlog (Debugf / Infof / Warnf / Errorf).
//
// attrs are expanded as alternating key/value pairs: ("key1", v1, "key2", v2) -> " key1=v1 key2=v2"
// appended after msg; with an odd number of attrs the last one is printed as is (compatible with usage that only wants to add trailing detail).
type switchboardLogAdapter struct{}

func (switchboardLogAdapter) Debug(msg string, attrs ...any) {
	log.Debugf("%s %s%s", constants.LogPrefixSwitchboardSDK, msg, fmtSwitchboardAttrs(attrs))
}
func (switchboardLogAdapter) Info(msg string, attrs ...any) {
	log.Infof("%s %s%s", constants.LogPrefixSwitchboardSDK, msg, fmtSwitchboardAttrs(attrs))
}
func (switchboardLogAdapter) Warn(msg string, attrs ...any) {
	// The SDK warns per stream message (invalid payload, handler error, failed send): rate-limited.
	switchboardSDKWarnings.Warnf(nil, "%s %s%s", constants.LogPrefixSwitchboardSDK, msg, fmtSwitchboardAttrs(attrs))
}
func (switchboardLogAdapter) Error(msg string, attrs ...any) {
	log.Errorf("%s %s%s", constants.LogPrefixSwitchboardSDK, msg, fmtSwitchboardAttrs(attrs))
}

func fmtSwitchboardAttrs(attrs []any) string {
	if len(attrs) == 0 {
		return ""
	}
	var sb strings.Builder
	i := 0
	for ; i+1 < len(attrs); i += 2 {
		val := attrs[i+1]
		// The SDK logs user public keys under "pubkey" attrs; only the shortened form may be written.
		if k, ok := attrs[i].(string); ok && strings.Contains(strings.ToLower(k), "pubkey") {
			if s, ok := val.(string); ok {
				val = logmask.Pubkey(s)
			}
		}
		// Error values can carry driver / network text (addresses): sanitised like every logged error.
		if e, ok := val.(error); ok && e != nil {
			val = log.SafeErr(e)
		}
		_, err := fmt.Fprintf(&sb, " %v=%v", attrs[i], val)
		if err != nil {
			return ""
		}
	}
	if i < len(attrs) {
		// Odd number of attrs, the last one is printed on its own
		_, err := fmt.Fprintf(&sb, " %v", attrs[i])
		if err != nil {
			return ""
		}
	}
	return sb.String()
}

// RegisterSwitchboardRuntime hooks the Run / Stop of the SDK Client into fx.Lifecycle.
//
// Flow:
//   - OnStart: run client.Run(ctx, handler) in a separate goroutine without blocking the main thread;
//     Run registers the category for the service stream in Redis + starts consuming it.
//   - OnStop: client.Stop(ctx) drains in-flight + closes Redis, waiting up to 30s.
//
// The handler parameter is the SDK's Handler struct (not a concrete struct of the service layer), injected by the
// service layer via fx.Provide; thus the infra -> service dependency direction stays monotonic (not reversed).
//
// The cfg parameter is only used to print a configuration snapshot log in OnStart (it takes no part in Client construction, the Client has already been
// assembled by NewSwitchboardClient): for production troubleshooting, use it to confirm which category
// this instance registered with, and whether InstanceID was auto-detected as expected.
func RegisterSwitchboardRuntime(
	lc fx.Lifecycle,
	cfg model.Env,
	client *switchboard.Client,
	handler switchboard.Handler,
) {
	// Run uses an independent background context, so that the short ctx timeout of fx OnStart does not
	// cancel Run immediately; the Stop phase exits gracefully via cancel.
	runCtx, cancel := context.WithCancel(context.Background())

	lc.Append(fx.Hook{
		OnStart: func(_ context.Context) error {
			go func() {
				err := client.Run(runCtx, handler)
				if err != nil && !errors.Is(err, context.Canceled) {
					log.Errorf("%s run loop exited: %v", constants.LogPrefixSwitchboard, err)
					return
				}
				// Normal convergence (Stop triggering cancel) is also logged: otherwise the Run goroutine would vanish silently,
				// indistinguishable from the abnormal state of "process still alive but Run has exited".
				log.Infof("%s run loop exited normally", constants.LogPrefixSwitchboard)
			}()

			sb := cfg.Switchboard
			instanceID := sb.InstanceID
			if instanceID == "" {
				// The SDK auto-detects via container metadata -> HOSTNAME -> UUID, so the final value is not available here.
				instanceID = "(auto)"
			}
			log.Infof("%s runtime started category=%s instance_id=%s redis_addr=%s redis_db=%d redis_tls=%t",
				constants.LogPrefixSwitchboard, sb.Category, instanceID,
				log.Scrub(sb.Redis.Addr), sb.Redis.DB, sb.Redis.TLS)
			return nil
		},
		OnStop: func(ctx context.Context) error {
			log.Infof("%s runtime stopping (drain in-flight + close Redis, up to 30s)",
				constants.LogPrefixSwitchboard)
			cancel()
			stopCtx, stopCancel := context.WithTimeout(ctx, 30*time.Second)
			defer stopCancel()
			start := time.Now()
			if err := client.Stop(stopCtx); err != nil {
				log.Warnf("%s stop returned err (cost_ms=%d): %v",
					constants.LogPrefixSwitchboard, time.Since(start).Milliseconds(), err)
				return err
			}
			log.Infof("%s runtime stopped cost_ms=%d", constants.LogPrefixSwitchboard, time.Since(start).Milliseconds())
			return nil
		},
	})
}

// SwitchboardRuntimeModule is wired in server mode only; not wired in cron mode (a cron task does not consume
// the service stream, so it never competes with the server instances for upstream messages).
func SwitchboardRuntimeModule() fx.Option {
	return fx.Invoke(RegisterSwitchboardRuntime)
}
