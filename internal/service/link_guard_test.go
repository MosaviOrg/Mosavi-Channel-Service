package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

var guardNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func testCtx() *apicontext.ApiContext { return &apicontext.ApiContext{Context: context.Background()} }

// fakeInviteLinks is an in-memory fake of InviteLinkRepository: stale set + records rotation calls.
type fakeInviteLinks struct {
	stale       map[string]bool
	listErr     error
	rotateCalls []string
	gotStale    time.Time
}

func (f *fakeInviteLinks) ListChannelsWithStaleLink(_ *apicontext.ApiContext, ids []string, staleBefore time.Time) ([]string, error) {
	f.gotStale = staleBefore
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []string
	for _, id := range ids {
		if f.stale[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeInviteLinks) RotateLinkIfStale(_ *apicontext.ApiContext, id, code string, _ time.Time) (bool, error) {
	f.rotateCalls = append(f.rotateCalls, id+"="+code)
	if !f.stale[id] {
		return false, nil // already rotated by a concurrent request
	}
	f.stale[id] = false
	return true, nil
}

type fixedSeed struct{ SeedGenerator }

func (fixedSeed) NewLinkCode() (string, error) { return "ch_NEWNEWNEWNEW", nil }

func newTestGuard(cfg model.LinkSecurityConfig, links repo.InviteLinkRepository) *LinkGuard {
	g := NewLinkGuard(model.Env{LinkSecurity: cfg}, links, fixedSeed{})
	g.now = func() time.Time { return guardNow }
	return g
}

func linkIssued(at time.Time) *modelgorm.ChannelInviteLink {
	return &modelgorm.ChannelInviteLink{CreatedAt: at, LastResetAt: at}
}

func TestLinkGuardExpired(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	g := newTestGuard(cfg, nil)
	if g.Expired(linkIssued(guardNow.Add(-6 * 24 * time.Hour))) {
		t.Fatal("a code issued 6 days ago should not be expired")
	}
	if !g.Expired(linkIssued(guardNow.Add(-7 * 24 * time.Hour))) {
		t.Fatal("a code at a full 7 days should be expired")
	}
	// When last_reset_at is later than created_at, timing uses last_reset_at.
	l := &modelgorm.ChannelInviteLink{CreatedAt: guardNow.Add(-30 * 24 * time.Hour), LastResetAt: guardNow.Add(-time.Hour)}
	if g.Expired(l) {
		t.Fatal("timing should use max(created_at,last_reset_at)")
	}
	// LegacyFloor: existing codes are timed from the floor.
	cfg.LegacyFloor = guardNow.Add(-24 * time.Hour)
	if newTestGuard(cfg, nil).Expired(linkIssued(guardNow.Add(-300 * 24 * time.Hour))) {
		t.Fatal("existing codes within LegacyFloor should not be expired")
	}
	// Switch off / nil guard = current behaviour (never expires).
	cfg = model.DefaultLinkSecurityConfig()
	cfg.TTL = 0
	if newTestGuard(cfg, nil).Expired(linkIssued(guardNow.Add(-300 * 24 * time.Hour))) {
		t.Fatal("should not expire when TTL=0")
	}
	var nilGuard *LinkGuard
	if nilGuard.Expired(linkIssued(time.Time{})) {
		t.Fatal("nil guard should not expire")
	}
}

func TestLinkGuardRefreshChannels(t *testing.T) {
	links := &fakeInviteLinks{stale: map[string]bool{"a": true, "b": false}}
	g := newTestGuard(model.DefaultLinkSecurityConfig(), links)
	if n := g.RefreshChannels(testCtx(), []string{"a", "b"}); n != 1 {
		t.Fatalf("expected 1 channel to be rotated, got %d", n)
	}
	// Rotate when remaining < RefreshBefore(3d): staleBefore = now - (7d-3d).
	if want := guardNow.Add(-4 * 24 * time.Hour); !links.gotStale.Equal(want) {
		t.Fatalf("staleBefore = %v, want %v", links.gotStale, want)
	}
	if len(links.rotateCalls) != 1 || links.rotateCalls[0] != "a=ch_NEWNEWNEWNEW" {
		t.Fatalf("rotate calls %v", links.rotateCalls)
	}
	// Call again: no longer stale, no rotation.
	if n := g.RefreshChannels(testCtx(), []string{"a"}); n != 0 {
		t.Fatalf("should not rotate again after rotation, got %d", n)
	}
	// Query failure is best-effort: returns 0, no panic.
	links.listErr = errors.New("db down")
	if n := g.RefreshChannels(testCtx(), []string{"a"}); n != 0 {
		t.Fatalf("a query failure should return 0, got %d", n)
	}
}

func TestLinkGuardRefreshDisabled(t *testing.T) {
	links := &fakeInviteLinks{stale: map[string]bool{"a": true}}
	cfg := model.DefaultLinkSecurityConfig()
	cfg.TTL = 0
	if n := newTestGuard(cfg, links).RefreshChannels(testCtx(), []string{"a"}); n != 0 || len(links.rotateCalls) != 0 {
		t.Fatal("should not query the DB / rotate when TTL=0")
	}
	// When LegacyFloor keeps existing codes fresh, no rotation.
	cfg = model.DefaultLinkSecurityConfig()
	cfg.LegacyFloor = guardNow.Add(-24 * time.Hour)
	if n := newTestGuard(cfg, links).RefreshChannels(testCtx(), []string{"a"}); n != 0 || len(links.rotateCalls) != 0 {
		t.Fatal("should not rotate within the LegacyFloor fresh period")
	}
	var nilGuard *LinkGuard
	if nilGuard.RefreshChannels(testCtx(), []string{"a"}) != 0 {
		t.Fatal("nil guard should not rotate")
	}
}

// withSleepRecorder records slow-down calls (without actually waiting).
func withSleepRecorder(g *LinkGuard) *[]time.Duration {
	var mu sync.Mutex
	var calls []time.Duration
	g.sleep = func(_ *apicontext.ApiContext, d time.Duration) {
		mu.Lock()
		calls = append(calls, d)
		mu.Unlock()
	}
	return &calls
}

func TestLinkGuardPreviewFailedPolicy(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 3
	g := newTestGuard(cfg, nil)
	sleeps := withSleepRecorder(g)

	// Unknown source: the first 3 are not slowed, later ones are slowed; never rejected at the entry.
	for i := 0; i < 5; i++ {
		g.PreviewFailed(testCtx(), PreviewSourceUnknown)
	}
	if len(*sleeps) != 2 || g.PreviewSourceBlocked(PreviewSourceUnknown) {
		t.Fatalf("unknown source over the limit should only be slowed, not rejected: sleeps=%d", len(*sleeps))
	}

	// Trusted source: reaching the limit rejects only that source and does not affect others; recovers after the window.
	for i := 0; i < 3; i++ {
		g.PreviewFailed(testCtx(), "ip:192.0.2.1")
	}
	if !g.PreviewSourceBlocked("ip:192.0.2.1") || g.PreviewSourceBlocked("ip:192.0.2.2") {
		t.Fatal("only the trusted source over the limit should be rejected")
	}
	g.now = func() time.Time { return guardNow.Add(time.Minute) }
	if g.PreviewSourceBlocked("ip:192.0.2.1") {
		t.Fatal("should recover after the window")
	}

	// Off (0) = current behaviour.
	cfg.PreviewMissLimit = 0
	g = newTestGuard(cfg, nil)
	sleeps = withSleepRecorder(g)
	for i := 0; i < 100; i++ {
		g.PreviewFailed(testCtx(), "ip:192.0.2.1")
	}
	if len(*sleeps) != 0 || g.PreviewSourceBlocked("ip:192.0.2.1") {
		t.Fatal("should not slow down / reject when rate limiting is off")
	}
}

// Overall cap across trusted sources: each source is under its own limit, but once the aggregate is exceeded all failures are slowed.
func TestLinkGuardAggregateCapAcrossTrustedSources(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 2
	g := newTestGuard(cfg, nil)
	sleeps := withSleepRecorder(g)
	total := cfg.PreviewMissLimit * previewAggregateFactor
	for i := 0; i < total+5; i++ {
		g.PreviewFailed(testCtx(), "ip:198.51.100."+strconv.Itoa(i)) // each source fails only once
	}
	if len(*sleeps) != 5 {
		t.Fatalf("failures after the aggregate is exceeded should be slowed, got %d times", len(*sleeps))
	}
}

// When the key table is full (no expired entries), failures of new sources are counted in the unknown-source bucket and are still limited (no fail-open); eviction only removes expired entries.
func TestLinkGuardFullTableFailsClosed(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 2
	g := newTestGuard(cfg, nil)
	sleeps := withSleepRecorder(g)
	g.PreviewFailed(testCtx(), "ip:192.0.2.1")
	g.PreviewFailed(testCtx(), "ip:192.0.2.1") // this source has reached the limit
	for i := 0; g.trackedSourcesLocked() < previewMissMaxKeys; i++ {
		g.misses["ip:live-"+strconv.Itoa(i)] = &previewMissWindow{start: guardNow, count: 1}
	}
	for i := 0; i < 4; i++ {
		g.PreviewFailed(testCtx(), "ip:203.0.113.77")
	}
	if g.PreviewSourceBlocked("ip:203.0.113.77") {
		t.Fatal("an untracked source should not be rejected at the entry (avoid false rejection)")
	}
	if w := g.misses[PreviewSourceUnknown]; w == nil || w.count != 4 {
		t.Fatalf("failures of an untracked source should be counted in the unknown-source bucket: %+v", w)
	}
	if len(*sleeps) != 2 {
		t.Fatalf("should be slowed after the unknown-source bucket is over the limit, got %d times", len(*sleeps))
	}
	if !g.PreviewSourceBlocked("ip:192.0.2.1") {
		t.Fatal("a full table should not clear unexpired trusted-source counts")
	}

	// When expired entries exist only expired entries are evicted.
	g = newTestGuard(cfg, nil)
	withSleepRecorder(g)
	g.PreviewFailed(testCtx(), "ip:192.0.2.1")
	g.PreviewFailed(testCtx(), "ip:192.0.2.1")
	for i := 0; g.trackedSourcesLocked() < previewMissMaxKeys; i++ {
		g.misses["ip:old-"+strconv.Itoa(i)] = &previewMissWindow{start: guardNow.Add(-2 * time.Minute), count: 1}
	}
	g.PreviewFailed(testCtx(), "ip:192.0.2.9")
	if _, ok := g.misses["ip:old-0"]; ok {
		t.Fatal("expired entries should be evicted when full")
	}
	if _, ok := g.misses["ip:192.0.2.9"]; !ok || !g.PreviewSourceBlocked("ip:192.0.2.1") {
		t.Fatal("the new source should be tracked after eviction, and unexpired counts kept")
	}
}

// Concurrent slow-down is limited by the semaphore: the number of requests sleeping at the same time does not exceed PreviewMaxDelayed, extra failures fail closed (rejected).
func TestLinkGuardDelayConcurrencyBounded(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 1
	cfg.PreviewMaxDelayed = 3
	g := newTestGuard(cfg, nil)
	release := make(chan struct{})
	var active, peak, slept, rejected atomic.Int64
	g.sleep = func(_ *apicontext.ApiContext, _ time.Duration) {
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		slept.Add(1)
		<-release
		active.Add(-1)
	}
	g.PreviewFailed(testCtx(), PreviewSourceUnknown) // uses up 1 of the allowed count
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if g.PreviewFailed(testCtx(), PreviewSourceUnknown) {
				rejected.Add(1)
			}
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for rejected.Load() < 17 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if peak.Load() > 3 || slept.Load() != 3 || rejected.Load() != 17 || g.delayRejected.Load() != 17 {
		t.Fatalf("concurrent slow-down should not exceed 3, the rest fail closed: peak=%d slept=%d rejected=%d", peak.Load(), slept.Load(), rejected.Load())
	}
}

// Service layer: when concurrent failures exceed the slow-down slots, the extra requests get 7605 (not a fast 7610); valid codes in the same period still succeed without delay.
func TestPreviewSlotsFullFailClosedValidCodeUnaffected(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 1
	cfg.PreviewMaxDelayed = 2
	g := newTestGuard(cfg, nil)
	release := make(chan struct{})
	var inSleep atomic.Int64
	g.sleep = func(_ *apicontext.ApiContext, _ time.Duration) {
		inSleep.Add(1)
		<-release
	}
	svc := NewLinkService(newPreviewRepo(true, guardNow), g, model.Env{})
	_, _ = svc.PreviewByLinkCode(testCtx(), "ch_notexist0001", PreviewSourceUnknown) // within the limit
	var wg sync.WaitGroup
	var got7605, got7610 atomic.Int64
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.PreviewByLinkCode(testCtx(), "ch_notexist0001", PreviewSourceUnknown)
			switch {
			case errors.Is(err, xerror.TooManyRequests):
				got7605.Add(1)
			case errors.Is(err, xerror.InviteLinkRevoked):
				got7610.Add(1)
			}
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for (inSleep.Load() < 2 || got7605.Load() < 8) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got7605.Load() != 8 || got7610.Load() != 0 {
		t.Fatalf("extra failures should get 7605 immediately when slots are full: 7605=%d 7610=%d", got7605.Load(), got7610.Load())
	}
	// While the slots are still fully occupied, valid codes succeed as usual and do not enter slow-down.
	start := time.Now()
	res, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown)
	if err != nil || res.Metadata.ChannelId != "c1" || time.Since(start) > 50*time.Millisecond || inSleep.Load() != 2 {
		t.Fatalf("a valid code should succeed without delay: %v %s inSleep=%d", err, time.Since(start), inSleep.Load())
	}
	close(release)
	wg.Wait()
	if got7610.Load() != 2 {
		t.Fatalf("the 2 failures that got a slot should return 7610 after slow-down, got %d", got7610.Load())
	}
}

// ---- preview (API-004 / S2S-003) ----

// linkFakeChannelRepo embeds ChannelRepository and only implements the methods used by preview / GET.
type linkFakeChannelRepo struct {
	repo.ChannelRepository
	link           *modelgorm.ChannelInviteLink
	channel        *modelgorm.Channel
	member         *modelgorm.ChannelMember
	linkCode       string
	getActiveCalls int
}

func (f *linkFakeChannelRepo) GetInviteLinkByCode(_ *apicontext.ApiContext, code string) (*modelgorm.ChannelInviteLink, error) {
	if f.link == nil || f.link.LinkCode != code {
		return nil, nil
	}
	return f.link, nil
}

func (f *linkFakeChannelRepo) GetActiveChannelByID(_ *apicontext.ApiContext, _ string) (*modelgorm.Channel, error) {
	f.getActiveCalls++
	return f.channel, nil
}

func (f *linkFakeChannelRepo) CountActiveMembers(_ *apicontext.ApiContext, _ string) (int, error) {
	return 5, nil
}

func (f *linkFakeChannelRepo) GetMember(_ *apicontext.ApiContext, _, _ string) (*modelgorm.ChannelMember, error) {
	return f.member, nil
}

func (f *linkFakeChannelRepo) GetLinkCodeByChannelID(_ *apicontext.ApiContext, _ string) (string, error) {
	return f.linkCode, nil
}

const testCode = "ch_abcdefABCDEF"

func testChannel(searchable bool) *modelgorm.Channel {
	return &modelgorm.Channel{ID: "c1", Name: "name", Description: "desc", AvatarURL: "av", Announcement: "notice",
		IsSearchable: searchable, CreatedAt: guardNow.Add(-time.Hour), UpdatedAt: guardNow.Add(-time.Hour)}
}

func newPreviewRepo(searchable bool, issued time.Time) *linkFakeChannelRepo {
	return &linkFakeChannelRepo{
		link:    &modelgorm.ChannelInviteLink{ChannelID: "c1", LinkCode: testCode, CreatedAt: issued, LastResetAt: issued},
		channel: testChannel(searchable),
	}
}

func TestPreviewPrivateMinimal(t *testing.T) {
	svc := NewLinkService(newPreviewRepo(false, guardNow), newTestGuard(model.DefaultLinkSecurityConfig(), nil), model.Env{})
	got, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Metadata
	if m.ChannelId != "c1" || m.Name != "name" || m.Avatar != "av" || m.MemberCount != 5 || m.LinkCode != testCode {
		t.Fatalf("minimal fields missing: %+v", m)
	}
	if m.Description != "" || m.Announcement != "" || m.CreatedAt != 0 || m.UpdatedAt != 0 || m.PublicSearchEnabled {
		t.Fatalf("a private channel should not return the other fields: %+v", m)
	}
}

func TestPreviewPublicFull(t *testing.T) {
	svc := NewLinkService(newPreviewRepo(true, guardNow), newTestGuard(model.DefaultLinkSecurityConfig(), nil), model.Env{})
	got, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown)
	if err != nil || got.Metadata.Description != "desc" || got.Metadata.Announcement != "notice" || !got.Metadata.PublicSearchEnabled {
		t.Fatalf("a public channel should keep the current behaviour: %+v %v", got, err)
	}
}

func TestPreviewGuardOffIsStatusQuo(t *testing.T) {
	// All switches off (zero-value config) and nil guard: private channels return full fields, expired codes still work.
	for name, g := range map[string]*LinkGuard{"zero": newTestGuard(model.LinkSecurityConfig{}, nil), "nil": nil} {
		svc := NewLinkService(newPreviewRepo(false, guardNow.Add(-365*24*time.Hour)), g, model.Env{})
		got, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown)
		if err != nil || got.Metadata.Description != "desc" {
			t.Fatalf("%s: should be the current behaviour: %+v %v", name, got, err)
		}
	}
}

func TestPreviewExpired(t *testing.T) {
	svc := NewLinkService(newPreviewRepo(true, guardNow.Add(-8*24*time.Hour)), newTestGuard(model.DefaultLinkSecurityConfig(), nil), model.Env{})
	if _, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown); !errors.Is(err, xerror.InviteLinkRevoked) {
		t.Fatalf("expired should return 7610, got %v", err)
	}
}

// After an attacker (unknown source) saturates failures: valid codes still return normally without slow-down; failures after slow-down are still 7610 (not 7605).
func TestPreviewUnknownSourceFloodDoesNotBlockValidCode(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 2
	g := newTestGuard(cfg, nil)
	sleeps := withSleepRecorder(g)
	svc := NewLinkService(newPreviewRepo(true, guardNow), g, model.Env{})
	for i := 0; i < 50; i++ {
		if _, err := svc.PreviewByLinkCode(testCtx(), "ch_notexist0001", PreviewSourceUnknown); !errors.Is(err, xerror.InviteLinkRevoked) {
			t.Fatalf("failures should always be 7610, got %v", err)
		}
	}
	if len(*sleeps) != 48 || (*sleeps)[0] != cfg.PreviewMissDelay {
		t.Fatalf("failures over the limit should be slowed: count=%d", len(*sleeps))
	}
	n := len(*sleeps)
	got, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown)
	if err != nil || got.Metadata.ChannelId != "c1" {
		t.Fatalf("a legitimate valid code should still succeed after failures are saturated: %+v %v", got, err)
	}
	if len(*sleeps) != n {
		t.Fatal("a valid code should not be slowed")
	}
}

// Valid codes are not delayed during an attack (timed with a real sleep).
func TestPreviewValidCodeNotDelayedDuringFlood(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 1
	cfg.PreviewMissDelay = 200 * time.Millisecond
	g := newTestGuard(cfg, nil)
	svc := NewLinkService(newPreviewRepo(true, guardNow), g, model.Env{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = svc.PreviewByLinkCode(testCtx(), "ch_notexist0001", PreviewSourceUnknown)
		}()
	}
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	if _, err := svc.PreviewByLinkCode(testCtx(), testCode, PreviewSourceUnknown); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("a valid code should not be delayed, took %s", d)
	}
	wg.Wait()
}

// A trusted source over the limit is rejected alone; valid codes of other sources are unaffected.
func TestPreviewTrustedSourceIsolated(t *testing.T) {
	cfg := model.DefaultLinkSecurityConfig()
	cfg.PreviewMissLimit = 2
	g := newTestGuard(cfg, nil)
	withSleepRecorder(g)
	svc := NewLinkService(newPreviewRepo(true, guardNow), g, model.Env{})
	for i := 0; i < 2; i++ {
		_, _ = svc.PreviewByLinkCode(testCtx(), "ch_notexist0001", "ip:198.51.100.1")
	}
	if _, err := svc.PreviewByLinkCode(testCtx(), testCode, "ip:198.51.100.1"); !errors.Is(err, xerror.TooManyRequests) {
		t.Fatalf("a trusted source over the limit should get 7605, got %v", err)
	}
	for _, other := range []string{"ip:198.51.100.2", PreviewSourceUnknown} {
		if got, err := svc.PreviewByLinkCode(testCtx(), testCode, other); err != nil || got.Metadata.ChannelId != "c1" {
			t.Fatalf("%s should not be affected: %v", other, err)
		}
	}
}

// The four kinds of 7610 (not found / revoked / expired / invalid prefix): counting and slow-down are exactly the same (eliminates the timing side channel for "the code once existed").
func TestPreviewAllInvalidBranchesSameCountAndDelay(t *testing.T) {
	revoked := newPreviewRepo(true, guardNow)
	revoked.link.IsRevoked = true
	variants := []struct {
		name string
		repo *linkFakeChannelRepo
		code string
	}{
		{"not found", newPreviewRepo(true, guardNow), "ch_notexist0001"},
		{"revoked", revoked, testCode},
		{"expired", newPreviewRepo(true, guardNow.Add(-8*24*time.Hour)), testCode},
		{"invalid prefix", newPreviewRepo(true, guardNow), "gr_wrongprefix1"},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			cfg := model.DefaultLinkSecurityConfig()
			cfg.PreviewMissLimit = 2
			g := newTestGuard(cfg, nil)
			sleeps := withSleepRecorder(g)
			svc := NewLinkService(v.repo, g, model.Env{})
			for i := 0; i < 5; i++ {
				if _, err := svc.PreviewByLinkCode(testCtx(), v.code, PreviewSourceUnknown); !errors.Is(err, xerror.InviteLinkRevoked) {
					t.Fatalf("should return 7610, got %v", err)
				}
			}
			if w := g.misses[PreviewSourceUnknown]; w == nil || w.count != 5 || len(*sleeps) != 3 {
				t.Fatalf("counting / slow-down should be consistent: count=%v sleeps=%d", w, len(*sleeps))
			}
		})
	}
}

// ---- GET /v1/channels/{id} (API-034) ----

func newGetSvc(r *linkFakeChannelRepo, g *LinkGuard) *Channel {
	c := NewChannel(r, nil, nil, nil, nil, nil, nil, nil, nil, model.Env{})
	c.linkGuard = g
	return c
}

func TestGetChannelMember(t *testing.T) {
	r := &linkFakeChannelRepo{channel: testChannel(false), member: &modelgorm.ChannelMember{}, linkCode: testCode}
	links := &fakeInviteLinks{stale: map[string]bool{"c1": true}}
	got, err := newGetSvc(r, newTestGuard(model.DefaultLinkSecurityConfig(), links)).GetChannelMetadata(testCtx(), "c1", "pk")
	if err != nil || got.Metadata.LinkCode != testCode || got.Metadata.Description != "desc" {
		t.Fatalf("a member should get full fields and linkCode: %+v %v", got, err)
	}
	if len(links.rotateCalls) != 1 || r.getActiveCalls != 2 {
		t.Fatalf("when a member pulls, a soon-to-expire code should be rotated automatically and the channel read back: calls=%v getActive=%d", links.rotateCalls, r.getActiveCalls)
	}
}

func TestGetChannelNonMemberPublic(t *testing.T) {
	left := guardNow
	r := &linkFakeChannelRepo{channel: testChannel(true), member: &modelgorm.ChannelMember{LeftAt: &left}, linkCode: testCode}
	links := &fakeInviteLinks{stale: map[string]bool{"c1": true}}
	got, err := newGetSvc(r, newTestGuard(model.DefaultLinkSecurityConfig(), links)).GetChannelMetadata(testCtx(), "c1", "pk")
	if err != nil || got.Metadata.LinkCode != "" || got.Metadata.Description != "desc" {
		t.Fatalf("a non-member (already left) viewing a public channel: the rest unchanged, linkCode empty: %+v %v", got, err)
	}
	if len(links.rotateCalls) != 0 {
		t.Fatal("a non-member pull should not trigger code rotation")
	}
}

func TestGetChannelNonMemberPrivate(t *testing.T) {
	r := &linkFakeChannelRepo{channel: testChannel(false), linkCode: testCode}
	got, err := newGetSvc(r, newTestGuard(model.DefaultLinkSecurityConfig(), nil)).GetChannelMetadata(testCtx(), "c1", "pk")
	if err != nil {
		t.Fatal(err)
	}
	m := got.Metadata
	if m.LinkCode != "" || m.Description != "" || m.Announcement != "" || m.Name != "name" || m.MemberCount != 5 {
		t.Fatalf("a non-member viewing a private channel should only get minimal fields: %+v", m)
	}
}

func TestGetChannelGuardOffIsStatusQuo(t *testing.T) {
	for name, g := range map[string]*LinkGuard{"zero": newTestGuard(model.LinkSecurityConfig{}, nil), "nil": nil} {
		r := &linkFakeChannelRepo{channel: testChannel(false), linkCode: testCode}
		got, err := newGetSvc(r, g).GetChannelMetadata(testCtx(), "c1", "pk")
		if err != nil || got.Metadata.LinkCode != testCode || got.Metadata.Description != "desc" {
			t.Fatalf("%s: with the switch off a non-member should get the same as the current behaviour: %+v %v", name, got, err)
		}
	}
}

// ---- API-032 code rotation before incremental sync ----

type prefRotateFakeRepo struct {
	repo.PreferenceRepository
	order []string
}

func (f *prefRotateFakeRepo) ListActiveChannelIDs(_ *apicontext.ApiContext, _ string) ([]string, error) {
	f.order = append(f.order, "active")
	return []string{"c1", "c2"}, nil
}

func (f *prefRotateFakeRepo) GetMyViewMaxUpdatedAt(_ *apicontext.ApiContext, _ string) (int64, error) {
	f.order = append(f.order, "watermark")
	return 0, nil
}

func (f *prefRotateFakeRepo) ListMyMembershipsSince(_ *apicontext.ApiContext, _ string, _ int64) ([]modelgorm.ChannelMember, error) {
	return nil, errors.New("stop here")
}

func TestMyChannelListRotatesBeforeWatermark(t *testing.T) {
	r := &prefRotateFakeRepo{}
	links := &fakeInviteLinks{stale: map[string]bool{"c2": true}}
	svc := NewPreferenceService(r, nil, model.Env{})
	svc.linkGuard = newTestGuard(model.DefaultLinkSecurityConfig(), links)
	_, _ = svc.MyChannelList(testCtx(), "pk", req.MyChannelListQuery{})
	if len(links.rotateCalls) != 1 || links.rotateCalls[0] != "c2=ch_NEWNEWNEWNEW" {
		t.Fatalf("codes of soon-to-expire channels should be rotated: %v", links.rotateCalls)
	}
	if len(r.order) < 2 || r.order[0] != "active" || r.order[1] != "watermark" {
		t.Fatalf("rotation must precede the cursor query: %v", r.order)
	}

	// Expiry off: no extra active query, no rotation (current behaviour).
	r2 := &prefRotateFakeRepo{}
	cfg := model.DefaultLinkSecurityConfig()
	cfg.TTL = 0
	svc2 := NewPreferenceService(r2, nil, model.Env{})
	svc2.linkGuard = newTestGuard(cfg, &fakeInviteLinks{})
	_, _ = svc2.MyChannelList(testCtx(), "pk", req.MyChannelListQuery{})
	if len(r2.order) == 0 || r2.order[0] != "watermark" {
		t.Fatalf("no extra query should be made when expiry is off: %v", r2.order)
	}
}
