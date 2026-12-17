package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"time"

	"go.uber.org/fx"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
)

// broadcastMessage is a cross-instance invalidation hint; Origin is used to skip this instance's own echo (it was already marked dirty locally).
type broadcastMessage struct {
	subscription.Change
	Origin string `json:"origin"`
}

// NewSubscriptionManager assembles the server-side business and a standalone broadcast adapter.
func NewSubscriptionManager(lc fx.Lifecycle, source *repo.ChannelSubscription, bus *infra.SubscriptionBus, cfg model.Env) *subscription.Manager {
	m := subscription.New(source, subscription.Config{MaxUsers: cfg.Subscription.MaxUsers, MaxObservers: cfg.Subscription.MaxObservers, MaxQueries: cfg.Subscription.MaxQueries})
	if cfg.Subscription.Disabled {
		// Rollback switch: the new subscription stream returns 503, cross-instance broadcast is not started and its Redis client is closed; business triggers are skipped in AttachSubscriptionChanges.
		StopSubscriptions(m)
		bus.Stop()
		log.Warnf("%s subscription capability disabled (Subscription.Disabled)", constants.LogPrefixSubscription)
		return m
	}
	origin := rand.Text()
	publish := func(change subscription.Change) {
		data, err := json.Marshal(broadcastMessage{Change: change, Origin: origin})
		if err != nil {
			log.Errorf("%s broadcast encoding failed: %v", constants.LogPrefixSubscription, err)
			return
		}
		bus.Publish(data)
	}
	m.Broadcast = func(change subscription.Change) {
		// Batch operations are sharded, to limit broadcast packet and queue memory.
		for len(change.Pubkeys) > 256 {
			publish(subscription.Change{Pubkeys: change.Pubkeys[:256]})
			change.Pubkeys = change.Pubkeys[256:]
		}
		publish(change)
	}
	metricsCtx, stopMetrics := context.WithCancel(context.Background())
	metricsDone := make(chan struct{})
	lc.Append(fx.Hook{OnStart: func(context.Context) error {
		go func() {
			defer close(metricsDone)
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-metricsCtx.Done():
					return
				case <-ticker.C:
					log.Infof("%s %s %s", constants.LogPrefixSubscription, m.Stats(), bus.Stats())
				}
			}
		}()
		bus.Start(func(data []byte) {
			if change, ok := remoteChange(data, origin); ok {
				m.Invalidate(change)
			}
		}, m.ReconcileAll)
		return nil
	}, OnStop: func(ctx context.Context) error { stopMetrics(); <-metricsDone; bus.Stop(); return m.Stop(ctx) }})
	return m
}

// remoteChange parses a cross-instance broadcast: this instance's own echo (already marked dirty locally) and oversized messages are dropped.
func remoteChange(data []byte, origin string) (subscription.Change, bool) {
	var msg broadcastMessage
	if json.Unmarshal(data, &msg) != nil || msg.Origin == origin || len(msg.Pubkeys) > 256 {
		return subscription.Change{}, false
	}
	return msg.Change, true
}

// AttachSubscriptionChanges is bound only during assembly; old unit tests that construct directly need not start background components. When disabled it is not bound, and nothing is triggered after business commits.
func AttachSubscriptionChanges(c *Channel, m *Member, subscriptions *subscription.Manager, cfg model.Env) {
	if cfg.Subscription.Disabled {
		return
	}
	c.subscriptions = subscriptions
	m.subscriptions = subscriptions
}

// membershipChanged is called only after a successful commit, unaffected by request cancellation and post-processing failures.
func membershipChanged(m *subscription.Manager, pubkeys []string, channelID string) {
	if m != nil {
		m.AfterCommit(subscription.Change{Pubkeys: pubkeys, ChannelID: channelID})
	}
}

// StopSubscriptions closes long responses before HTTP Shutdown.
func StopSubscriptions(m *subscription.Manager) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		log.Warnf("%s shutdown: %v", constants.LogPrefixSubscription, err)
	}
}
