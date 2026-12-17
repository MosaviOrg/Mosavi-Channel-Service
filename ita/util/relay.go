// Package util relay.go provides the ita test toolset for the Relay channel:
//   - RelayPublisherSpy (implements internal/service/relay.RelayPublisher): intercepts
//     the nostr.Event constructed inside channelNotifier_impl / memberNotifier_impl,
//     for ita to verify that the wire structure (kind / tags / content) conforms to the gray-text
//     Event contract
//   - NopRelayPublisher transport stub: placeholder for service-mock level CASEs
//
// Contrast with the cut point of the Switchboard channel (switchboard.go):
//   - Switchboard: the spy cuts at the ChannelNotifier business-object layer, obtains *res.Channel
//   - Relay: the spy cuts at the RelayPublisher transport layer, obtains nostr.Event
//
// The two channels pick cut points at different layers because the contract each cares about most differs (Switchboard cares about business object
// completeness, Relay cares about the wire envelope structure).
package util

import (
	"context"
	"sync"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

// ============================================================================
// NopRelayPublisher transport stub
//
// Same shape as the internal/service/relay.RelayPublisher interface (satisfied by duck typing
// ), used as a placeholder argument when service-mock level CASEs construct business services.
// PublishAsync does not enqueue and returns true directly (treated as enqueued successfully); PublishSync
// returns true directly (treated as synchronous delivery succeeded); neither actually sends.
// ============================================================================

type NopRelayPublisher struct{}

func (NopRelayPublisher) PublishAsync(_ context.Context, _ nostr.Event) bool {
	return true
}

// PublishSync: synchronous delivery stub, returns true directly (treated as already stored in the relay).
func (NopRelayPublisher) PublishSync(_ context.Context, _ nostr.Event) bool {
	return true
}

// NopRelay is the global zero-value instance of NopRelayPublisher.
var NopRelay = NopRelayPublisher{}

// ============================================================================
// NopMemberEventDeleter transport stub (blacklisting also clears messages)
//
// Same shape as the internal/service/relay.MemberEventDeleter interface, used as a
// placeholder argument when service-mock level CASEs construct memberNotifier.
// DeleteMemberEvents returns nil directly (treated as Mosavi-Api-Service message deletion + kind5 all succeeding, or
// silently skipped when not configured); it does not actually issue HTTP, so the main blacklisting flow is not affected.
// CASEs that need to assert the delegation behavior of also clearing messages use MemberEventDeleterSpy instead.
// ============================================================================

type NopMemberEventDeleter struct{}

func (NopMemberEventDeleter) DeleteMemberEvents(_ context.Context, _ string, _ []string) error {
	return nil
}

// NopDeleter is the global zero-value instance of NopMemberEventDeleter.
var NopDeleter = NopMemberEventDeleter{}

// ============================================================================
// MemberEventDeleterSpy implements internal/service/relay.MemberEventDeleter
//
// after the responsibility of also clearing messages was moved to Mosavi-Api-Service (`POST /internal/v1/events/deletions`), memberNotifier only makes a single
// delegated call. This spy intercepts the delegation of NotifyMessagesDeleted and verifies:
//   - DeleteMemberEvents arguments (channelID + pubkeys, asserting that multiple blacklisted users are merged into one call)
//   - Err preset to non-nil simulates a Mosavi-Api-Service failure (DB deletion / kind5), and the code under test should return
//     xerror.RelayPublishFailed (strong-consistency gate; the transaction is already committed and is not rolled back)
//
// The kind5 wire structure / ordering / splitting / degradation when there are no messages etc. have moved to Mosavi-Api-Service and are covered by its unit tests,
// not in the scope of channel service ita.
// ============================================================================

// DeleteMemberEventsCall records the arguments of one DeleteMemberEvents call.
type DeleteMemberEventsCall struct {
	ChannelID string
	Pubkeys   []string
}

type MemberEventDeleterSpy struct {
	mu sync.Mutex
	// Err preset return value: non-nil simulates a Mosavi-Api-Service failure to also clear messages.
	Err error
	// Call records
	calls []DeleteMemberEventsCall
}

func (s *MemberEventDeleterSpy) DeleteMemberEvents(_ context.Context, channelID string, pubkeys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, DeleteMemberEventsCall{
		ChannelID: channelID,
		Pubkeys:   append([]string(nil), pubkeys...),
	})
	return s.Err
}

// Snapshot returns an independent copy of the DeleteMemberEvents call records.
func (s *MemberEventDeleterSpy) Snapshot() []DeleteMemberEventsCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]DeleteMemberEventsCall(nil), s.calls...)
}

// ============================================================================
// NameResolver test doubles (implement internal/service/relay.NameResolver)
//
//   - NopNameResolver: returns an empty map (every username is empty), used as a placeholder argument in service-mock level CASEs
//     or in tests that do not care about username.
//   - NameResolverStub: returns a deterministically derived name "u_"+first 8 characters of pubkey, injected via fx.Decorate into ita CASEs that need to assert username
//     so that the gray text event content username/operatorUsername
//     can be asserted predictably.
// ============================================================================

type NopNameResolver struct{}

func (NopNameResolver) ResolveNames(_ context.Context, _ []string) map[string]string {
	return map[string]string{}
}

// NopNames is the global zero-value instance of NopNameResolver.
var NopNames = NopNameResolver{}

type NameResolverStub struct{}

// ResolveNames returns "u_"+first 8 characters of pubkey for every non-empty pubkey (the full value if shorter than 8);
// empty pubkeys are not included. Deterministic derivation, for ita to assert username.
func (NameResolverStub) ResolveNames(_ context.Context, pubkeys []string) map[string]string {
	out := make(map[string]string, len(pubkeys))
	for _, p := range pubkeys {
		if p == "" {
			continue
		}
		short := p
		if len(short) > 8 {
			short = short[:8]
		}
		out[p] = "u_" + short
	}
	return out
}

// NameStub is the global zero-value instance of NameResolverStub.
var NameStub = NameResolverStub{}

// ============================================================================
// RelayPublisherSpy implements internal/service/relay.RelayPublisher
//
// transport-layer spy: intercepts the nostr.Event already constructed inside channelNotifier_impl / memberNotifier_impl
// (**unsigned**: pubkey/id/sig are empty strings). Used to verify
// the full structure (kind / tags / content) of the event constructed by the service-layer Notifier implementation
// conforms to the gray-text message Event contract.
//
// Mutually exclusive with ChannelNotifierSpy (once fx.Decorate replaces ChannelNotifier with the spy,
// channelNotifier_impl does not run, PublishAsync is not called, and RelayPublisherSpy cannot get
// the event); ita picks the cut point per channel: the Switchboard channel uses ChannelNotifierSpy to verify the business
// object, the Relay channel uses RelayPublisherSpy to verify the event wire structure.
// ============================================================================

// PublishAsyncCall records one RelayPublisher delivery call (PublishAsync or PublishSync).
// Gray text goes through PublishSync while eventList passthrough still goes through PublishAsync; both are recorded here,
// so the Snapshot() gray text assertions (compared with event.json) keep working without distinguishing the delivery method.
type PublishAsyncCall struct {
	Event nostr.Event
}

type RelayPublisherSpy struct {
	mu    sync.Mutex
	calls []PublishAsyncCall
	// when failSync is true PublishSync returns false (simulating all relay deliveries failing ->
	// triggers a business transaction rollback); PublishAsync is not affected. Set it with SetFailSync (locked, to avoid
	// racing with the PublishSync read inside the HTTP handler goroutine).
	failSync bool
}

func (s *RelayPublisherSpy) PublishAsync(_ context.Context, event nostr.Event) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, PublishAsyncCall{Event: event})
	return true
}

// PublishSync gray text synchronous delivery. Records the event (into the same calls, for Snapshot() comparison);
// returns true by default (treated as already stored in the relay, >=1 relay ACK). When failSync=true it returns false to simulate a delivery failure
// (the caller triggers a transaction rollback accordingly).
func (s *RelayPublisherSpy) PublishSync(_ context.Context, event nostr.Event) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, PublishAsyncCall{Event: event})
	return !s.failSync
}

// SetFailSync sets the failure switch of PublishSync (used by the rollback case).
func (s *RelayPublisherSpy) SetFailSync(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failSync = v
}

// Snapshot returns an independent copy of all call records.
func (s *RelayPublisherSpy) Snapshot() []PublishAsyncCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]PublishAsyncCall(nil), s.calls...)
}

// Reset clears the accumulated calls and resets the failure switch.
func (s *RelayPublisherSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
	s.failSync = false
}

// AssertGrayEventCreatedAt asserts that the createdAt of the gray text event has been +1s.
//
// before / after = nostr.Now() taken before and after the call that triggers the API. The server gray text createdAt =
// nostr.Now()+1, so the expectation falls in [before+1, after+1]. The old implementation (without +1) within the same second
// has createdAt==before, failing the lower bound -- the behavior change is distinguishable.
func AssertGrayEventCreatedAt(t *testing.T, ev nostr.Event, before, after nostr.Timestamp) {
	t.Helper()
	if ev.CreatedAt < before+1 || ev.CreatedAt > after+1 {
		t.Fatalf("gray event createdAt=%d, want in [%d, %d]", ev.CreatedAt, before+1, after+1)
	}
}
