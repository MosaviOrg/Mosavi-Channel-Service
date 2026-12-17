package util

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
)

// AssertCommits asserts the increment of the subscription commit trigger count (triggered only when the commit succeeds and there is an actual change).
func AssertCommits(t *testing.T, m *subscription.Manager, before, want uint64) {
	t.Helper()
	if got := m.Commits.Load() - before; got != want {
		t.Fatalf("subscription commit triggers=%d, want %d", got, want)
	}
}
