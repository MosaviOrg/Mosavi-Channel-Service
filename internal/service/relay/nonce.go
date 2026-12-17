package relay

import (
	"math/rand/v2"
	"strconv"

	"github.com/nbd-wtf/go-nostr"
)

// grayEventNonce generates the nonce value for gray-text event tags.
//
// Returns a 10-digit random numeric string (first digit non-zero). Purpose: when identical gray-text messages are pushed in the same channel
// within the same second, the event ID = hash of pubkey/created_at/kind/tags/content;
// if tags/content are all identical the same ID results and the Relay drops it as a duplicate by ID; the nonce scatters the hash
// to avoid this collision.
//
// Not for security (only to scatter for deduplication); uses math/rand/v2 (auto-seeded, top-level functions are concurrency-safe).
func grayEventNonce() string {
	// [1000000000, 9999999999]: always 10 digits, first digit non-zero.
	return strconv.Itoa(1000000000 + rand.IntN(9000000000))
}

// grayEventCreatedAt returns the createdAt of a gray-text event: current time +1s.
//
// When the gray text and the write operation that triggers it occur in the same second, the client queries messages by time window after the action completes,
// and the gray-text event sits in the same second as the query boundary, so it may be missed due to a boundary timing race -- the message
// does not show up in the query. A uniform +1s pushes the gray text to the next second to avoid this.
//
// Note: passthrough events sent on behalf of others (announcement / eventList) keep their original createdAt (nostr.Timestamp(original)),
// and do not go through this helper.
func grayEventCreatedAt() nostr.Timestamp {
	return nostr.Now() + 1
}
