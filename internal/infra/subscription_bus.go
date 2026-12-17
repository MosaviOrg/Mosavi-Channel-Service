package infra

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// Rate limiters of the bus WARN lines: each can repeat per message or per second while Redis is unavailable.
var (
	busQueueFull       = log.NewLimiter(time.Minute)
	busPublishFailures = log.NewLimiter(time.Minute)
	busReconnects      = log.NewLimiter(time.Minute)
)

// SubscriptionBus only carries internal invalidation hints of the channel service and does not use the Switchboard notification channel.
type SubscriptionBus struct {
	client   *redis.Client
	mu       sync.Mutex
	active   *redis.PubSub
	topic    string
	queue    chan []byte
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	Dropped  atomic.Uint64
	Failures atomic.Uint64
	// Resyncs is the number of subscription (re)confirmations; 0 means never subscribed successfully, and cross-instance real-time updates are degraded.
	Resyncs atomic.Uint64
}

// NewSubscriptionBus reuses the Redis infrastructure. Only instances sharing the same DB and schema need to invalidate each other,
// and topics are isolated by their hash; Basic.Env is the run mode and the Redis DB number does not isolate Pub/Sub, so neither can distinguish stage/prod.
func NewSubscriptionBus(cfg model.Env) *SubscriptionBus {
	db := cfg.DBConfig
	sum := sha256.Sum256([]byte(db.Host + "|" + db.Port + "|" + db.Database + "|" + db.Schema))
	b := &SubscriptionBus{topic: "mosavi:channel-service:" + hex.EncodeToString(sum[:6]) + ":membership-changed:v1", queue: make(chan []byte, 256)}
	if cfg.Switchboard.Redis.Addr == "" {
		return b
	}
	opts := &redis.Options{Addr: cfg.Switchboard.Redis.Addr, Password: cfg.Switchboard.Redis.Password, DB: cfg.Switchboard.Redis.DB, DialTimeout: time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: time.Second}
	if cfg.Switchboard.Redis.TLS {
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	b.client = redis.NewClient(opts)
	return b
}

// Publish enqueues with a bound; a failure does not roll back the already committed business.
func (b *SubscriptionBus) Publish(data []byte) {
	if b.client == nil || len(data) > 65536 {
		b.Dropped.Add(1)
		return
	}
	select {
	case b.queue <- append([]byte(nil), data...):
	default:
		dropped := b.Dropped.Add(1)
		// Under backpressure this runs at publish rate: one WARN per minute (the count since the last one is in the
		// line), the rest at DEBUG. The periodic stats line also reports broadcast_dropped.
		busQueueFull.Warnf(nil, "%s broadcast queue full, message dropped (broadcast_dropped=%d)", constants.LogPrefixSubscription, dropped)
	}
}

// Stats returns a monitoring log fragment.
func (b *SubscriptionBus) Stats() string {
	return fmt.Sprintf("broadcast_dropped=%d broadcast_failures=%d redis_subscriptions=%d", b.Dropped.Load(), b.Failures.Load(), b.Resyncs.Load())
}

// Start: the receiving side only invalidates locally, and corrects all observers after reconnecting.
func (b *SubscriptionBus) Start(receive func([]byte), resync func()) {
	if b.client == nil {
		log.Warnf("%s Redis is not configured, cross-instance real-time updates degrade to periodic correction", constants.LogPrefixSubscription)
		return
	}
	log.Infof("%s cross-instance broadcast topic %s", constants.LogPrefixSubscription, b.topic)
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.wg.Add(2)
	go func() {
		defer b.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case data := <-b.queue:
				for attempt := 0; attempt < 3; attempt++ {
					callCtx, stop := context.WithTimeout(ctx, time.Second)
					err := b.client.Publish(callCtx, b.topic, data).Err()
					stop()
					if err == nil {
						break
					}
					b.Failures.Add(1)
					if attempt == 2 {
						busPublishFailures.Warnf(nil, "%s broadcast failed after 3 attempts: %v", constants.LogPrefixSubscription, err)
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
					}
				}
			}
		}
	}()
	go func() {
		defer b.wg.Done()
		for ctx.Err() == nil {
			pub := b.client.Subscribe(ctx, b.topic)
			b.mu.Lock()
			b.active = pub
			b.mu.Unlock()
			messages := pub.ChannelWithSubscriptions(redis.WithChannelSize(256), redis.WithChannelHealthCheckInterval(5*time.Second), redis.WithChannelSendTimeout(time.Second))
			receiving := true
			for receiving {
				select {
				case <-ctx.Done():
					receiving = false
				case msg, ok := <-messages:
					if !ok {
						receiving = false
						continue
					}
					switch v := msg.(type) {
					case *redis.Subscription:
						b.Resyncs.Add(1)
						resync()
					case *redis.Message:
						if len(v.Payload) <= 65536 {
							receive([]byte(v.Payload))
						}
					}
				}
			}

			if err := pub.Close(); err != nil {
				busReconnects.Warnf(nil, "%s Redis subscriber close: %v", constants.LogPrefixSubscription, err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
}

// Stop cancels background publishing and subscription, and waits for resources to be released.
func (b *SubscriptionBus) Stop() {
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Lock()
	if b.active != nil {
		if err := b.active.Close(); err != nil {
			log.Warnf("%s subscriber shutdown: %v", constants.LogPrefixSubscription, err)
		}
	}
	b.mu.Unlock()
	if b.client != nil {
		if err := b.client.Close(); err != nil {
			log.Warnf("%s Redis close: %v", constants.LogPrefixSubscription, err)
		}
	}
	b.wg.Wait()
}
