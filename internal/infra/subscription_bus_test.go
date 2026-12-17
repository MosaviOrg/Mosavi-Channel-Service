package infra_test

import (
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	"github.com/redis/go-redis/v9"
)

type busSource struct{ changed atomic.Bool }

func (s *busSource) Channels(context.Context, string) ([]string, error) {
	if s.changed.Load() {
		return []string{"joined"}, nil
	}
	return nil, nil
}

// Queue overflow and publish failures are both counted; Resyncs is 0 when never subscribed successfully (degradation is observable).
func TestSubscriptionBusFailuresObservable(t *testing.T) {
	b := infra.NewSubscriptionBus(model.Env{Switchboard: model.SwitchboardConfig{Redis: model.SwitchboardRedis{Addr: "127.0.0.1:1"}}})
	for range 257 {
		b.Publish([]byte("x"))
	}
	if b.Dropped.Load() != 1 {
		t.Fatalf("dropped=%d", b.Dropped.Load())
	}
	b.Start(func([]byte) {}, func() {})
	defer b.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for b.Failures.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if b.Failures.Load() == 0 || b.Resyncs.Load() != 0 {
		t.Fatalf("failures=%d resyncs=%d", b.Failures.Load(), b.Resyncs.Load())
	}
}

// startRedis starts a one-shot redis-server (skipped if not installed), returns the address and a connected client, and closes it when the test ends.
func startRedis(t *testing.T) (string, *redis.Client) {
	t.Helper()
	path, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server is not installed")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "--bind", "127.0.0.1", "--port", strconv.Itoa(port), "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() {
		if err := rdb.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for rdb.Ping(ctx).Err() != nil {
		select {
		case <-ctx.Done():
			t.Fatal("redis failed to start")
		case <-time.After(20 * time.Millisecond):
		}
	}
	return addr, rdb
}

func TestSubscriptionBroadcastAcrossInstances(t *testing.T) {
	addr, rdb := startRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := model.Env{Basic: model.Basic{Env: "test"}, DBConfig: model.DBConfig{Schema: "broadcast-test"}, Switchboard: model.SwitchboardConfig{Redis: model.SwitchboardRedis{Addr: addr}}}
	a, b := infra.NewSubscriptionBus(cfg), infra.NewSubscriptionBus(cfg)
	source := &busSource{}
	m := subscription.New(source, subscription.Config{Reconcile: time.Hour})
	defer func() {
		if err := m.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	readyA, readyB := make(chan struct{}, 4), make(chan struct{}, 4)
	a.Start(func([]byte) {}, func() {
		select {
		case readyA <- struct{}{}:
		default:
		}
	})
	defer a.Stop()
	b.Start(func(data []byte) {
		var ch subscription.Change
		if err := json.Unmarshal(data, &ch); err != nil {
			t.Error(err)
			return
		}
		m.Invalidate(ch)
	}, func() {
		m.ReconcileAll()
		select {
		case readyB <- struct{}{}:
		default:
		}
	})
	defer b.Stop()
	for _, ready := range []chan struct{}{readyA, readyB} {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("subscription not ready")
		}
	}
	o, err := m.Subscribe("remote")
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	select {
	case <-o.Updates:
	case <-ctx.Done():
		t.Fatal("initial read")
	}
	source.changed.Store(true)
	data, err := json.Marshal(subscription.Change{Pubkeys: []string{"remote"}})
	if err != nil {
		t.Fatal(err)
	}
	a.Publish(data)
	select {
	case got := <-o.Updates:
		if len(got.Channels) != 1 {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("cross instance invalidation lost")
	}
	// With no subsequent publish, the subscription reconnect itself must trigger a correction.
	source.changed.Store(false)
	if err := rdb.ClientKillByFilter(ctx, "TYPE", "pubsub").Err(); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case got := <-o.Updates:
			if len(got.Channels) == 0 {
				return
			}
		case <-ctx.Done():
			t.Fatal("reconnect did not reconcile")
		}
	}
}
