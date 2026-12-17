// Package util profile_fetcher.go provides test doubles in ita for ProfileFetcher (relay kind:0 fetch):
// (the test doubles are listed below):
//   - NopProfileFetcher: FetchProfiles always returns an empty map, used as a placeholder argument in service-mock level CASEs
//     (which do not trigger a relay fetch, such as API-033).
//   - FakeProfileFetcher: returns according to a preset map, injected by integration tests via fx.Decorate, used to assert
//     the real name/avatar (such as the API-018 blacklist list).
package util

import (
	"context"

	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
)

// NopProfileFetcher is the empty implementation of ProfileFetcher: FetchProfiles always returns an empty map
// (equivalent to a relay miss -> name/avatar degrade to empty strings).
type NopProfileFetcher struct{}

// FetchProfiles always returns an empty map.
func (NopProfileFetcher) FetchProfiles(_ context.Context, _ []string) map[string]relaynotifier.NostrProfile {
	return map[string]relaynotifier.NostrProfile{}
}

// NopProfile is the global zero-value instance of NopProfileFetcher, shared by multiple CASEs to avoid repeated construction.
var NopProfile = NopProfileFetcher{}

// FakeProfileFetcher returns according to the preset Profiles (pubkey -> NostrProfile): on a hit returns
// the corresponding profile, on a miss it is not put into the result (the service side fills empty strings for missing ones). Integration tests inject it via
// fx.Decorate, preset by fixed fixture pubkeys, asserting the real name/avatar.
type FakeProfileFetcher struct {
	Profiles map[string]relaynotifier.NostrProfile
}

// FetchProfiles returns only the entries of pubkeys that hit in Profiles.
func (f FakeProfileFetcher) FetchProfiles(_ context.Context, pubkeys []string) map[string]relaynotifier.NostrProfile {
	out := make(map[string]relaynotifier.NostrProfile, len(pubkeys))
	for _, pk := range pubkeys {
		if p, ok := f.Profiles[pk]; ok {
			out[pk] = p
		}
	}
	return out
}
