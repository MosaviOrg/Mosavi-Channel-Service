package subscription

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type sourceFunc func(context.Context, string) ([]string, error)

func (f sourceFunc) Channels(ctx context.Context, pk string) ([]string, error) { return f(ctx, pk) }

func receive(t *testing.T, o *Observer) Snapshot {
	t.Helper()
	select {
	case s := <-o.Updates:
		return s
	case <-time.After(time.Second):
		t.Fatal("snapshot missing")
		return Snapshot{}
	}
}
func stop(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestInitializationCannotPublishKnownStaleRead(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m := New(sourceFunc(func(ctx context.Context, _ string) ([]string, error) {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []string{"old"}, nil
		}
		return []string{"new"}, nil
	}), Config{Reconcile: time.Hour})
	defer stop(t, m)
	o, err := m.Subscribe("pk")
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	<-entered
	m.AfterCommit(Change{Pubkeys: []string{"pk"}})
	close(release)
	got := receive(t, o)
	if len(got.Channels) != 1 || got.Channels[0] != "new" {
		t.Fatalf("stale first read: %+v", got)
	}
}

func TestNewObserverRequiresFreshReadAndSharesUser(t *testing.T) {
	var calls atomic.Int32
	m := New(sourceFunc(func(context.Context, string) ([]string, error) {
		if calls.Add(1) == 1 {
			return []string{"a"}, nil
		}
		return []string{"b"}, nil
	}), Config{Reconcile: time.Hour})
	defer stop(t, m)
	o, _ := m.Subscribe("pk")
	defer o.Close()
	receive(t, o)
	n, _ := m.Subscribe("pk")
	defer n.Close()
	if got := receive(t, n); got.Channels[0] != "b" {
		t.Fatal(got)
	}
	if u, c := m.Counts(); u != 1 || c != 2 {
		t.Fatalf("counts %d %d", u, c)
	}
}

func TestPeriodicRepairAndChannelInvalidation(t *testing.T) {
	var left atomic.Bool
	m := New(sourceFunc(func(context.Context, string) ([]string, error) {
		if left.Load() {
			return nil, nil
		}
		return []string{"channel"}, nil
	}), Config{Reconcile: 20 * time.Millisecond})
	defer stop(t, m)
	o, _ := m.Subscribe("pk")
	defer o.Close()
	receive(t, o)
	left.Store(true)
	deadline := time.After(time.Second)
	for {
		select {
		case s := <-o.Updates:
			if len(s.Channels) == 0 {
				return
			}
		case <-deadline:
			t.Fatal("lost broadcast not repaired")
		}
	}
}

func TestCancelReleasesQueriesAndAdmission(t *testing.T) {
	entered := make(chan struct{})
	m := New(sourceFunc(func(ctx context.Context, _ string) ([]string, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}), Config{MaxUsers: 1, MaxObservers: 1, Reconcile: time.Hour})
	o, _ := m.Subscribe("pk")
	<-entered
	if _, err := m.Subscribe("other"); !errors.Is(err, ErrCapacity) {
		t.Fatal(err)
	}
	o.Close()
	o.Close()
	stop(t, m)
	if u, c := m.Counts(); u != 0 || c != 0 {
		t.Fatalf("leak %d %d", u, c)
	}
	if _, err := m.Subscribe("pk"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// Waiting in the queue longer than QueryTimeout must not be treated as a read failure (when overloaded and unable to get a slot, handle per the freshness budget).
func TestQueueWaitIsNotQueryTimeout(t *testing.T) {
	m := New(sourceFunc(func(ctx context.Context, _ string) ([]string, error) {
		select {
		case <-time.After(20 * time.Millisecond):
			return []string{"c"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}), Config{MaxQueries: 1, QueryTimeout: 50 * time.Millisecond, Reconcile: time.Hour})
	defer stop(t, m)
	var observers []*Observer
	for i := range 10 {
		o, err := m.Subscribe(fmt.Sprint("pk", i))
		if err != nil {
			t.Fatal(err)
		}
		defer o.Close()
		observers = append(observers, o)
	}
	for _, o := range observers {
		if s := receive(t, o); s.Err != nil {
			t.Fatalf("queue wait surfaced as read error: %v", s.Err)
		}
	}
}

// Disband invalidation must cover users whose query is in flight: disband right after joining; the in-flight result must not publish the disbanded channel.
func TestChannelInvalidationCoversInflightQuery(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m := New(sourceFunc(func(context.Context, string) ([]string, error) {
		switch calls.Add(1) {
		case 2:
			close(entered)
			<-release
			return []string{"c"}, nil
		default:
			return nil, nil
		}
	}), Config{Reconcile: time.Hour})
	defer stop(t, m)
	o, _ := m.Subscribe("pk")
	defer o.Close()
	receive(t, o)
	m.AfterCommit(Change{Pubkeys: []string{"pk"}})
	<-entered
	m.AfterCommit(Change{ChannelID: "c"})
	close(release)
	if got := receive(t, o); len(got.Channels) != 0 {
		t.Fatalf("dissolved channel published: %v", got.Channels)
	}
}

func TestPerUserObserverCap(t *testing.T) {
	m := New(sourceFunc(func(context.Context, string) ([]string, error) { return nil, nil }), Config{MaxPerUser: 2, Reconcile: time.Hour})
	defer stop(t, m)
	for range 2 {
		o, err := m.Subscribe("pk")
		if err != nil {
			t.Fatal(err)
		}
		defer o.Close()
	}
	if _, err := m.Subscribe("pk"); !errors.Is(err, ErrCapacity) {
		t.Fatal(err)
	}
	o, err := m.Subscribe("other")
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
}

// A slow observer keeps only the latest snapshot and does not block other users.
func TestSlowObserverDoesNotBlockOthers(t *testing.T) {
	m := New(sourceFunc(func(context.Context, string) ([]string, error) { return []string{"c"}, nil }), Config{Reconcile: time.Hour})
	defer stop(t, m)
	slow, _ := m.Subscribe("slow")
	defer slow.Close()
	for range 5 {
		m.AfterCommit(Change{Pubkeys: []string{"slow"}})
	}
	fast, _ := m.Subscribe("fast")
	defer fast.Close()
	receive(t, fast)
}

func TestBroadcastWithoutLocalObserverAndNoEcho(t *testing.T) {
	m := New(sourceFunc(func(context.Context, string) ([]string, error) { return nil, nil }), Config{})
	defer stop(t, m)
	calls := 0
	m.Broadcast = func(Change) { calls++ }
	m.AfterCommit(Change{Pubkeys: []string{"remote"}})
	m.Invalidate(Change{Pubkeys: []string{"remote"}})
	m.AfterCommit(Change{})
	if calls != 1 {
		t.Fatal(calls)
	}
}

// Query failure: an established stream receives no error (keeps the old state, backstopped by the freshness budget) and receives the new state after a successful backoff retry;
// a new request that has no snapshot yet receives the error immediately.
func TestQueryFailureKeepsEstablishedStreamsAndFailsNewOnes(t *testing.T) {
	var failing atomic.Bool
	m := New(sourceFunc(func(context.Context, string) ([]string, error) {
		if failing.Load() {
			return nil, errors.New("db down")
		}
		return []string{"c"}, nil
	}), Config{Reconcile: time.Hour})
	defer stop(t, m)
	o, _ := m.Subscribe("pk")
	defer o.Close()
	receive(t, o)
	failing.Store(true)
	m.AfterCommit(Change{Pubkeys: []string{"pk"}})
	n, _ := m.Subscribe("pk")
	defer n.Close()
	if s := receive(t, n); s.Err == nil {
		t.Fatal("new observer must fail fast")
	}
	select {
	case s := <-o.Updates:
		t.Fatalf("established stream got %+v during failure", s)
	case <-time.After(300 * time.Millisecond):
	}
	failing.Store(false)
	if s := receive(t, o); s.Err != nil || len(s.Channels) != 1 {
		t.Fatalf("not recovered by retry: %+v", s)
	}
}

// A query that started before a new observer registered must not send its error to that observer even if it fails.
func TestStaleQueryErrorDiscarded(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m := New(sourceFunc(func(context.Context, string) ([]string, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return nil, errors.New("timeout")
		}
		return []string{"c"}, nil
	}), Config{Reconcile: time.Hour})
	defer stop(t, m)
	o, _ := m.Subscribe("pk")
	defer o.Close()
	<-entered
	n, _ := m.Subscribe("pk")
	defer n.Close()
	close(release)
	if s := receive(t, n); s.Err != nil {
		t.Fatalf("stale error reached new observer: %v", s.Err)
	}
}

// Full reconciliation after a Redis resubscribe runs in batches: every user is re-read, but they are not all marked dirty at the same instant.
func TestReconcileAllIsPaced(t *testing.T) {
	var reads atomic.Int32
	m := New(sourceFunc(func(context.Context, string) ([]string, error) {
		reads.Add(1)
		return nil, nil
	}), Config{Reconcile: 300 * time.Millisecond})
	defer stop(t, m)
	const users = 50
	for i := range users {
		o, _ := m.Subscribe(fmt.Sprint("pk", i))
		defer o.Close()
		receive(t, o)
	}
	before := reads.Load()
	m.ReconcileAll() // window Reconcile/3 = 100ms, one user is marked dirty every 2ms
	time.Sleep(5 * time.Millisecond)
	if got := reads.Load() - before; got >= users {
		t.Fatalf("all %d users dirtied at once", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for reads.Load()-before < users && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := reads.Load() - before; got < users {
		t.Fatalf("only %d users reconciled", got)
	}
}
