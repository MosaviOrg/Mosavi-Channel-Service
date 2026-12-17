package relay

import (
	"context"

	"github.com/nbd-wtf/go-nostr"
)

// RelayPublisher is the minimal transport interface of the service-layer Relay path.
//
// The business Notifier implementations (channelNotifier / memberNotifier / memberQueryNotifier)
// hold this interface and call PublishAsync to deliver prebuilt Nostr events to the Relay server asynchronously.
// In production, fx injects *github.com/MosaviOrg/Mosavi-Go-Common/relay.Client
// (which implements this interface's PublishAsync method naturally, i.e. duck typing); ita tests generally do not replace
// this layer (the spy sits at the Notifier interface layer), but the interface is kept for future extension or
// to observe nostr.Event literals at the transport layer.
//
// The interface is not defined in the go-common relay package, to avoid reverse changes to dependencies; this interface only lists
// the methods the business Notifiers currently use.
type RelayPublisher interface {
	PublishAsync(ctx context.Context, event nostr.Event) (enqueued bool)
	// PublishSync delivers synchronously: blocks until delivery to all configured relays completes; an ACK from any one relay counts as
	// success. Used to "make sure the gray text has reached the relay before sending the Switchboard pull notification",
	// eliminating the timing race where the frontend receives the Switchboard notification but cannot pull the latest gray text from the relay. On failure / timeout
	// it returns false, and the caller degrades by still sending Switchboard (without blocking the main request).
	PublishSync(ctx context.Context, event nostr.Event) (delivered bool)
}

// NameResolver is the minimal interface for resolving the username of Relay-path gray-text events at the service layer.
//
// The username/operatorUsername of a gray-text event should be filled with the Nostr kind:0
// metadata.name of the corresponding pubkey; this service does not persist it (res.ChannelMember.Name is always empty); it is
// batch-resolved by *internal/pkg/profile.Client calling the Mosavi-Api-Service internal interface.
// In production, fx injects this client (which implements this interface's ResolveNames method naturally, i.e. duck
// typing); during ita tests fx.Decorate replaces it with a spy that returns deterministic names.
//
// Best-effort semantics: implementations never return an error; unconfigured / failed / not-found all return missing (missing
// pubkeys get an empty name), the gray-text event is still sent, and the main request is not blocked.
//
// The interface is not defined in pkg/profile, to avoid a reverse dependency; this interface only lists the methods the Notifiers currently
// use (only ResolveNames).
//
// Note: it is adjacent in purpose to, but independent of, ProfileFetcher below (API-018 blacklist pulling
// kind:0 via go-common relay QueryEvents) -- this interface goes through Mosavi-Api-Service HTTP and serves the gray-text username.
type NameResolver interface {
	ResolveNames(ctx context.Context, pubkeys []string) map[string]string
}

// NostrProfile is a projection of Nostr kind:0 metadata: only the name / avatar (picture) fields are taken.
// Used to render name/avatar in the API-018 blacklist. Missing fields are the empty string "".
type NostrProfile struct {
	Name   string
	Avatar string
}

// ProfileFetcher is the minimal service-layer interface for batch-fetching Nostr kind:0 metadata by pubkey.
//
// In production, fx injects an adapter over *github.com/MosaviOrg/Mosavi-Go-Common/relay.Client
// (it calls QueryEvents(Filter{Kinds:[0], Authors:pubkeys}) and parses the name /
// picture of the content JSON, taking the kind:0 with the latest created_at per pubkey). Relay failure / timeout / missing data all
// degrade to the empty string without returning an error (the caller's main response is unaffected by relay state).
// Being an interface makes it easy to mock-inject kind:0 events in ita tests.
type ProfileFetcher interface {
	FetchProfiles(ctx context.Context, pubkeys []string) map[string]NostrProfile
}

// MemberEventDeleter is the minimal capability interface used for "clearing messages along with a block"
// (deletes the blocked user's recent messages, delegated to Mosavi-Api-Service).
//
// The responsibility of deleting a blocked user's recent messages and sending kind5 now belongs to the user service (Mosavi-Api-Service, POST /internal/v1/events/deletions):
// the channel service no longer queries the Relay directly or builds kind5, but delegates to Mosavi-Api-Service with a single call to this interface
// (query relay.event for the ids to delete -> publish kind5), so that the service layer can decide the block response code
// (on failure it returns xerror.RelayPublishFailed).
//
// In production, clientAsMemberEventDeleter in internal/service/0module.go adapts
// *internal/pkg/eventdeleter.Client (outbound HTTP calls to Mosavi-Api-Service); during ita tests it can be replaced with a spy via
// fx.Decorate.
type MemberEventDeleter interface {
	// DeleteMemberEvents delegates to Mosavi-Api-Service to delete the recent messages published by pubkeys (the blocked users) in channel channelID
	// and to send kind5. Strongly consistent: returns nil only if the Mosavi-Api-Service DB deletion and all kind5 publishing succeed;
	// returns an error on failure. When not configured (local / test), the implementation silently skips and returns nil.
	DeleteMemberEvents(ctx context.Context, channelID string, pubkeys []string) error
}
