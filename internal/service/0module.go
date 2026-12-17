package service

import (
	"context"
	"encoding/json"
	"time"

	gcrelay "github.com/MosaviOrg/Mosavi-Go-Common/relay"
	"github.com/nbd-wtf/go-nostr"
	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	pkgeventdeleter "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/eventdeleter"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	pkgprofile "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/profile"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
	pkgsw "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/switchboard"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
)

// Module is the assembly entry of the service layer (Provide only).
//
// Business file organization convention (following Mosavi-Group-Service, grouped by business domain):
//   - Same as the comment in controller/0module.go
//
// Switchboard channel:
//   - The inbound callback (OnPresence) is implemented in internal/service/switchboard/handler.go;
//     `sbnotifier.NewHandler` directly returns the SDK's `switchboard.Handler` value, which is
//     attached to the SDK Run loop by the infra layer's `RegisterSwitchboardRuntime` - guaranteeing infra
//     does not depend back on service.
//   - The outbound push transport facade `*pkgsw.Pusher` is Provided by the infra layer (based on the SDK
//     Client); this layer adapts it through the adapter `pusherAsSwitchboardClient` to the
//     `sbnotifier.SwitchboardClient` interface, and then injects it into each domain's Switchboard Notifier.
//
// Relay channel:
//   - The outbound publish transport `*gcrelay.Client` is Provided by the infra layer
//     (`NewRelayClient`, based on go-common relay.New + env.Relay.URLs +
//     env.Basic.MosaviEventNsec); this layer adapts it through the adapter
//     `clientAsRelayPublisher` to the `relaynotifier.RelayPublisher` interface.
//   - infra.RelayRuntimeModule hooks fx OnStop for graceful Close (draining in-flight).
//
// Notifier packages are split by channel:
//   - Switchboard channel: `internal/service/switchboard`
//   - Relay channel: `internal/service/relay` (NotifyChannelCreated is implemented;
//     the other methods are to be laid out flat in later PRs)
//   - Push channel: `internal/service/notification` (future)
//
// The business services service.Channel / Member / MemberQuery hold "channel prefix + Notifier" fields
// (sbNotifier / relayNotifier / pushNotifier), and call each channel separately per business event.
func Module() fx.Option {
	return fx.Module("service",
		fx.Invoke(AttachSubscriptionChanges),
		fx.Invoke(AttachLinkGuard), // invite link hemostasis fix
		fx.Provide(
			NewSeedGenerator,
			NewSubscriptionManager,

			// Switchboard channel transport adapter + each domain's Notifier
			pusherAsSwitchboardClient,
			sbnotifier.NewChannelNotifier,
			sbnotifier.NewMemberNotifier,
			sbnotifier.NewMemberQueryNotifier,
			sbnotifier.NewNotificationNotifier,

			// Relay channel transport adapter + each domain's Notifier
			clientAsRelayPublisher,
			clientAsNameResolver,       // gray-text username resolved via Mosavi-Api-Service
			clientAsProfileFetcher,     // blacklist name/avatar pulled via relay kind:0
			clientAsMemberEventDeleter, // block cascade message deletion delegated to Mosavi-Api-Service (POST /internal/v1/events/deletions)
			relaynotifier.NewChannelNotifier,
			relaynotifier.NewMemberNotifier,

			// Push channel (mobile push via the push server) transport adapter + Notifier
			clientAsPushSender,
			pushnotifier.NewTransferPushNotifier,
			pushnotifier.NewInviteCardPushNotifier, // channel card private-chat push

			// Business services
			NewChannel,                // C domain
			NewChannelTransferService, // channel transfer: API-005 / API-006 transfer flow
			NewMemberService,          // M domain
			NewMemberQueryService,     // F domain
			NewSearchService,          // aggregate search (API-025/038)
			NewPreferenceService,      // B domain
			NewNotificationService,    // N domain: API-021 channelNoticeList + API-022 deleteChannelNotices
			NewLinkGuard,              // invite link hemostasis fix (expiry / code rotation / minimal fields / miss rate limiting)
			NewLinkService,            // cross-service link preview interface (previewByLinkCode)
			NewSendPermissionService,  // internal API: channel message send validation (ws-gateway L1)
			NewSystemConfigService,    // internal API: CMS channel config management (S2S-006/007)

			// Switchboard inbound callback (consumed by the infra Run loop)
			sbnotifier.NewHandler,

			// Cron domain (background tasks triggered by an external scheduler)
			NewCronService,
		),
	)
}

// pusherAsSwitchboardClient adapts the *pkgsw.Pusher Provided by the infra layer to the
// sbnotifier.SwitchboardClient interface (duck typing: *pkgsw.Pusher naturally
// implements the Push method). fx uses this to inject the same transport instance into each domain's Switchboard
// Notifier constructor.
func pusherAsSwitchboardClient(p *pkgsw.Pusher) sbnotifier.SwitchboardClient {
	return p
}

// relaySyncPublishTimeout is the overall timeout for synchronous gray-text delivery. In the best-effort gray-text scenario it is
// tightened: wait for the relay ACK but do not block the HTTP handler indefinitely; go-common Publish additionally has a per-relay
// cfg.Timeout internally (default 5s), and the smaller of the two applies.
const relaySyncPublishTimeout = 3 * time.Second

// relayPublisherAdapter adapts *gcrelay.Client to relaynotifier.RelayPublisher:
//   - PublishAsync: passes straight through to go-common's async enqueue;
//   - PublishSync: calls go-common's synchronous Publish, and an ACK from any relay counts as
//     landed, with a tightened timeout; used for "make sure the gray text lands on the relay before sending Switchboard".
type relayPublisherAdapter struct {
	client *gcrelay.Client
	// relayConfigured marks whether any outbound relay is configured (env.Relay.URLs is non-empty). Currently,
	// PublishSync is called inside the business transaction and rolls back on failure; when no relay is configured, go-common Publish
	// short-circuits internally and returns a "single failure result", and treating that as failure would roll back the whole write in deployments / tests without a relay.
	// So when not configured PublishSync is a no-op success (aligned with the old PublishAsync tolerance semantics): relay
	// "not enabled" != "down"; only when a relay is configured but all deliveries fail does it roll back.
	relayConfigured bool
}

func (a *relayPublisherAdapter) PublishAsync(ctx context.Context, event nostr.Event) bool {
	return a.client.PublishAsync(ctx, event)
}

func (a *relayPublisherAdapter) PublishSync(ctx context.Context, event nostr.Event) bool {
	if !a.relayConfigured {
		// No relay configured: no-op success, does not block the main request / does not trigger a rollback.
		return true
	}
	pubCtx, cancel := context.WithTimeout(ctx, relaySyncPublishTimeout)
	defer cancel()
	// Delivery succeeding on any relay counts as landed; all failed / timeout returns false (the caller rolls back the transaction accordingly).
	for _, r := range a.client.Publish(pubCtx, event) {
		if r.Success {
			return true
		}
	}
	return false
}

// clientAsRelayPublisher adapts the *gcrelay.Client Provided by the infra layer to
// the relaynotifier.RelayPublisher interface (both async PublishAsync and sync PublishSync paths).
// env is injected to decide whether a relay is configured; when not configured, PublishSync is a no-op success (see the
// relayPublisherAdapter.relayConfigured comment).
func clientAsRelayPublisher(c *gcrelay.Client, cfg model.Env) relaynotifier.RelayPublisher {
	return &relayPublisherAdapter{client: c, relayConfigured: len(cfg.Relay.URLs) > 0}
}

// clientAsProfileFetcher adapts the *gcrelay.Client Provided by the infra layer to
// the relaynotifier.ProfileFetcher interface (API-018: blacklist name/avatar pulled via
// relay kind:0). The production implementation goes through relayProfileFetcher, and ita tests can use fx.Decorate
// to replace it with a mock.
func clientAsProfileFetcher(c *gcrelay.Client) relaynotifier.ProfileFetcher {
	return &relayProfileFetcher{client: c}
}

// relayProfileFetcher implements ProfileFetcher based on *gcrelay.Client.QueryEvents.
//
// Calls QueryEvents(Filter{Kinds:[0], Authors:pubkeys}) to pull kind:0 in batch, takes by pubkey
// the event with the latest created_at, and parses the content JSON to get name / picture. Relay failure /
// timeout / missing always degrade to an empty string, with only log.Warn, without blocking the main response. No cache (simplest for this phase).
type relayProfileFetcher struct {
	client *gcrelay.Client
}

// nostrKind0Content is the JSON shape of kind:0 metadata content (NIP-01);
// only the name / picture needed by this endpoint are taken, other fields are ignored.
type nostrKind0Content struct {
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

func (f *relayProfileFetcher) FetchProfiles(ctx context.Context, pubkeys []string) map[string]relaynotifier.NostrProfile {
	out := make(map[string]relaynotifier.NostrProfile, len(pubkeys))
	if len(pubkeys) == 0 {
		return out
	}

	events, err := f.client.QueryEvents(ctx, nostr.Filter{
		Kinds:   []int{0},
		Authors: pubkeys,
	})
	if err != nil {
		// All relays failed / URLs empty: degrade, name/avatar in the main response are left as empty strings.
		relayProfileFailures.Warnf(nil, "[relay] FetchProfiles QueryEvents failed, name/avatar degraded to empty strings: %v", err)
		return out
	}

	// The same pubkey may hit multiple kind:0 events (multiple relays / historical versions); take the one with the latest created_at.
	latest := make(map[string]*nostr.Event, len(events))
	for i := range events {
		e := events[i]
		if e == nil || e.Kind != 0 {
			continue
		}
		if prev, ok := latest[e.PubKey]; !ok || e.CreatedAt > prev.CreatedAt {
			latest[e.PubKey] = e
		}
	}

	for pk, e := range latest {
		var c nostrKind0Content
		if jerr := json.Unmarshal([]byte(e.Content), &c); jerr != nil {
			// content is invalid JSON: that single pubkey degrades to an empty string without affecting others.
			log.Debugf("[relay] FetchProfiles content parse failed, pubkey=%s degraded to empty string: %v", logmask.Pubkey(pk), jerr)
			continue
		}
		out[pk] = relaynotifier.NostrProfile{Name: c.Name, Avatar: c.Picture}
	}
	return out
}

// clientAsMemberEventDeleter adapts the *pkgeventdeleter.Client Provided by the infra layer to
// the relaynotifier.MemberEventDeleter interface (duck typing: *pkgeventdeleter.Client
// naturally implements the DeleteMemberEvents method). fx uses this to inject the Mosavi-Api-Service cascade message deletion client
// into the M-domain Relay Notifier - when blocking, delegates to Mosavi-Api-Service to delete messages + issue kind5.
func clientAsMemberEventDeleter(c *pkgeventdeleter.Client) relaynotifier.MemberEventDeleter {
	return c
}

// clientAsPushSender adapts the *pkgpush.Client Provided by the infra layer to
// the pushnotifier.PushSender interface (duck typing: *pkgpush.Client naturally implements the
// SendMessage method). fx uses this to inject the push transport instance into TransferPushNotifier.
func clientAsPushSender(c *pkgpush.Client) pushnotifier.PushSender {
	return c
}

// clientAsNameResolver adapts the *pkgprofile.Client Provided by the infra layer to
// the relaynotifier.NameResolver interface (duck typing: *pkgprofile.Client naturally
// implements the ResolveNames method). fx uses this to inject the same profile client into each domain's Relay channel
// Notifier, for gray-text event username resolution.
func clientAsNameResolver(c *pkgprofile.Client) relaynotifier.NameResolver {
	return c
}
