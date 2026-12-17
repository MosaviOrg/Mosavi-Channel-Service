// Package subscription handles channel subscription business; the gateway does not maintain member sets.
package subscription

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Source queries the effective channel set within a single consistent snapshot.
type Source interface {
	Channels(context.Context, string) ([]string, error)
}

// Change only carries the scope actually affected by the business transaction.
type Change struct {
	Pubkeys   []string `json:"pubkeys,omitempty"`
	ChannelID string   `json:"channelId,omitempty"`
}

// Config bounds the resources and reconciliation budget of each instance.
type Config struct {
	Reconcile    time.Duration
	QueryTimeout time.Duration
	Freshness    time.Duration
	MaxUsers     int
	MaxObservers int
	MaxPerUser   int
	MaxQueries   int
}

// Defaults fills in the runtime budgets.
func (c Config) Defaults() Config {
	if c.Reconcile <= 0 {
		c.Reconcile = 30 * time.Second
	}
	if c.QueryTimeout <= 0 {
		c.QueryTimeout = 2 * time.Second
	}
	if c.Freshness <= 0 {
		c.Freshness = 45 * time.Second
	}
	if c.MaxUsers <= 0 {
		c.MaxUsers = 10000
	}
	if c.MaxObservers <= 0 {
		c.MaxObservers = 20000
	}
	if c.MaxPerUser <= 0 {
		c.MaxPerUser = 16
	}
	if c.MaxQueries <= 0 {
		c.MaxQueries = 32
	}
	return c
}

var (
	ErrCapacity = errors.New("subscription capacity exceeded")
	ErrClosed   = errors.New("subscription manager closed")
)

// Snapshot only flows inside the channel service and is not part of the gateway contract.
type Snapshot struct {
	Channels   []string
	VerifiedAt time.Time
	Err        error
}

// Observer corresponds to one HTTP response; its result queue keeps only the latest snapshot.
type Observer struct {
	Updates chan Snapshot
	Done    <-chan struct{}
	m       *Manager
	u       *userWatch
	once    sync.Once
}

// Close releases the observer; when the last reference is gone, that user's query is cancelled.
func (o *Observer) Close() { o.once.Do(func() { o.m.remove(o) }) }

type userWatch struct {
	pubkey      string
	ctx         context.Context
	cancel      context.CancelFunc
	wake        chan struct{}
	generation  uint64
	observers   map[*Observer]bool // true: has received a successful snapshot (established stream)
	channels    []string
	initialized bool
	querying    bool
	verified    time.Time
}

// Manager merges same-user queries within this instance and publishes the latest state serially.
type Manager struct {
	mu      sync.Mutex
	users   map[string]*userWatch
	count   int
	closed  bool
	source  Source
	cfg     Config
	ctx     context.Context
	cancel  context.CancelFunc
	queries chan struct{}
	wg      sync.WaitGroup
	ends    map[string]uint64
	// resyncCancel cancels the previous unfinished round of batched reconciliation.
	resyncCancel context.CancelFunc
	// Broadcast is a non-blocking, bounded publish entry point, wired before startup.
	Broadcast     func(Change)
	Commits       atomic.Uint64
	Reads         atomic.Uint64
	ReadErrors    atomic.Uint64
	Invalidations atomic.Uint64
	Periodic      atomic.Uint64
	Discards      atomic.Uint64
	Rejected      atomic.Uint64
	QueryNanos    atomic.Uint64
}

// New constructs the manager without accessing the network or the database.
func New(source Source, cfg Config) *Manager {
	cfg = cfg.Defaults()
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{source: source, cfg: cfg, ctx: ctx, cancel: cancel, users: make(map[string]*userWatch), queries: make(chan struct{}, cfg.MaxQueries), ends: make(map[string]uint64)}
}

// Subscribe forces a fresh query after registering; the first response must not be satisfied from a stale cache.
func (m *Manager) Subscribe(pubkey string) (*Observer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	u := m.users[pubkey]
	// The per-user limit prevents a single identity from occupying the whole instance capacity.
	if m.count >= m.cfg.MaxObservers || (u == nil && len(m.users) >= m.cfg.MaxUsers) || (u != nil && len(u.observers) >= m.cfg.MaxPerUser) {
		m.Rejected.Add(1)
		return nil, ErrCapacity
	}
	if u == nil {
		ctx, cancel := context.WithCancel(m.ctx)
		u = &userWatch{pubkey: pubkey, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), observers: make(map[*Observer]bool)}
		m.users[pubkey] = u
		m.wg.Add(1)
		go m.run(u)
	}
	o := &Observer{Updates: make(chan Snapshot, 1), Done: u.ctx.Done(), m: m, u: u}
	u.observers[o] = false
	m.count++
	m.dirty(u)
	return o, nil
}

func (m *Manager) dirty(u *userWatch) {
	u.generation++
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

// AfterCommit is only called by business flows after a successful commit and does not depend on the request context.
func (m *Manager) AfterCommit(change Change) {
	if len(change.Pubkeys) == 0 && change.ChannelID == "" {
		return
	}
	m.Commits.Add(1)
	cp := Change{Pubkeys: slices.Clone(change.Pubkeys), ChannelID: change.ChannelID}
	m.Invalidate(cp)
	if m.Broadcast != nil {
		m.Broadcast(cp)
	}
}

// Invalidate handles local or cross-instance hints and does not broadcast again, to avoid message loops.
func (m *Manager) Invalidate(change Change) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.Invalidations.Add(1)
	for _, pk := range change.Pubkeys {
		if u := m.users[pk]; u != nil {
			m.dirty(u)
		}
	}
	if change.ChannelID != "" {
		for _, u := range m.users {
			// An in-flight query may have already read this channel, so its result must be discarded and re-read.
			if !u.initialized || u.querying || slices.Contains(u.channels, change.ChannelID) {
				m.dirty(u)
			}
		}
	}
}

// ReconcileAll reconciles all local active users after an internal broadcast (re)subscription confirmation: marks them dirty evenly within the Reconcile/3 window,
// so that all users do not compete for query slots at once and starve the first query of newly created streams; a new round supersedes the unfinished previous one.
func (m *Manager) ReconcileAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || len(m.users) == 0 {
		return
	}
	if m.resyncCancel != nil {
		m.resyncCancel()
	}
	users := make([]*userWatch, 0, len(m.users))
	for _, u := range m.users {
		users = append(users, u)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.resyncCancel = cancel
	m.wg.Add(1)
	go m.resync(ctx, cancel, users)
}

func (m *Manager) resync(ctx context.Context, cancel context.CancelFunc, users []*userWatch) {
	defer m.wg.Done()
	defer cancel()
	tick := time.NewTicker(max(m.cfg.Reconcile/3/time.Duration(len(users)), time.Microsecond))
	defer tick.Stop()
	for i, u := range users {
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
		m.mu.Lock()
		if m.users[u.pubkey] == u {
			m.dirty(u)
		}
		m.mu.Unlock()
	}
}

func (m *Manager) remove(o *Observer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := o.u.observers[o]; !ok {
		return
	}
	delete(o.u.observers, o)
	m.count--
	if len(o.u.observers) == 0 {
		if m.users[o.u.pubkey] == o.u {
			delete(m.users, o.u.pubkey)
		}
		o.u.cancel()
	}
}

func latest(ch chan Snapshot, s Snapshot) {
	select {
	case <-ch:
	default:
	}
	ch <- s
}

func (m *Manager) run(u *userWatch) {
	defer m.wg.Done()
	// The initial phase is spread out; each later period has a clear upper bound.
	timer := time.NewTimer(time.Duration(rand.Int64N(int64(m.cfg.Reconcile))) + time.Nanosecond)
	defer timer.Stop()
	var retry time.Duration // >0: the last read failed, retry with backoff
	for {
		select {
		case <-u.ctx.Done():
			return
		case <-timer.C:
			timer.Reset(m.cfg.Reconcile)
			if retry == 0 {
				m.Periodic.Add(1)
			}
		case <-u.wake:
		}
		// Queueing is bounded only by the observation lifetime: when overloaded and unable to get a slot, the handler ends it per the freshness budget; QueryTimeout only bounds the query itself.
		select {
		case m.queries <- struct{}{}:
		case <-u.ctx.Done():
			return
		}
		m.mu.Lock()
		generation := u.generation
		u.querying = true
		m.mu.Unlock()
		started := time.Now()
		ctx, cancel := context.WithTimeout(u.ctx, m.cfg.QueryTimeout)
		ids, err := m.source.Channels(ctx, u.pubkey)
		cancel()
		<-m.queries
		m.Reads.Add(1)
		m.QueryNanos.Add(uint64(time.Since(started)))
		if u.ctx.Err() != nil {
			return
		}
		if err != nil {
			m.ReadErrors.Add(1)
		}
		ids = slices.Clone(ids)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		m.mu.Lock()
		u.querying = false
		if generation != u.generation {
			// The state changed during the query (including a new observer joining); whether it succeeded or failed, discard and re-read.
			m.Discards.Add(1)
			m.mu.Unlock()
			continue
		}
		if err != nil {
			// An established stream keeps the last state, backstopped by the handler's freshness budget; a new request that has no snapshot yet fails immediately (503).
			for o, established := range u.observers {
				if !established {
					latest(o.Updates, Snapshot{Err: err})
				}
			}
			m.mu.Unlock()
			retry = min(max(2*retry, 200*time.Millisecond), m.cfg.Reconcile/3)
			timer.Reset(retry)
			continue
		}
		if retry > 0 {
			retry = 0
			timer.Reset(m.cfg.Reconcile)
		}
		u.channels = ids
		u.initialized = true
		u.verified = started
		// Every successful validation notifies the handler to renew freshness; frame deduplication happens inside the handler.
		for o := range u.observers {
			u.observers[o] = true
			latest(o.Updates, Snapshot{Channels: ids, VerifiedAt: started})
		}
		m.mu.Unlock()
	}
}

// Stop first cancels all observation streams, then waits for queries to release; may be called repeatedly.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Counts returns resource usage for monitoring, without exposing high-cardinality user labels.
func (m *Manager) Counts() (int, int) { m.mu.Lock(); defer m.mu.Unlock(); return len(m.users), m.count }

// Ended records the reason a stream ended.
func (m *Manager) Ended(reason string) { m.mu.Lock(); defer m.mu.Unlock(); m.ends[reason]++ }

// Stats returns a monitoring log fragment, without high-cardinality user labels.
func (m *Manager) Stats() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var stalest time.Duration
	for _, u := range m.users {
		if age := time.Since(u.verified); !u.verified.IsZero() && age > stalest {
			stalest = age
		}
	}
	reads, avg := m.Reads.Load(), time.Duration(0)
	if reads > 0 {
		avg = time.Duration(m.QueryNanos.Load() / reads)
	}
	return fmt.Sprintf("users=%d observers=%d commits=%d invalidations=%d reads=%d periodic=%d discards=%d read_errors=%d avg_query=%s stalest=%s rejected=%d ends=%v",
		len(m.users), m.count, m.Commits.Load(), m.Invalidations.Load(), reads, m.Periodic.Load(), m.Discards.Load(), m.ReadErrors.Load(), avg, stalest.Round(time.Millisecond), m.Rejected.Load(), m.ends)
}

// Freshness is the maximum age of authoritative state allowed for a single observer.
func (m *Manager) Freshness() time.Duration { return m.cfg.Freshness }
