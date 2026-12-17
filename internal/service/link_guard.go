package service

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// previewMissMaxKeys is the upper limit of trusted-source keys in the rate-limit counter table (prevents memory from being flooded); when full only entries past the window are evicted,
// and if still full, failures of new sources are counted in the unknown-source bucket (no fail-open).
const previewMissMaxKeys = 10000

// PreviewSourceUnknown is the unified key used when no trusted source is available. All unknown sources share it, so it is only used to slow down misses
// and never rejects a request before the DB query (see PreviewSourceBlocked). As of this change Mosavi-Api-Service does not pass the client IP through, so all requests fall on this key.
const PreviewSourceUnknown = "unknown"

// LinkGuard is the channel invite link stopgap.
//
// Responsibilities: switch for trimming fields visible to non-members, invite code expiry check with automatic rotation, preview miss rate limiting.
// Zero-value config = everything off = behaviour before this change; a nil *LinkGuard is likewise treated as everything off.
type LinkGuard struct {
	cfg     model.LinkSecurityConfig
	links   repo.InviteLinkRepository
	seedGen SeedGenerator
	now     func() time.Time
	sleep   func(*apicontext.ApiContext, time.Duration)

	mu     sync.Mutex
	misses map[string]*previewMissWindow
	// delaySlots is the concurrency limit for slow-downs (semaphore); delayRejected is the number of failures rejected with 7605 because the slots were full (for observability).
	delaySlots    chan struct{}
	delayRejected atomic.Int64
}

type previewMissWindow struct {
	start time.Time
	count int
}

// NewLinkGuard constructs it (provided by fx).
func NewLinkGuard(cfg model.Env, links repo.InviteLinkRepository, seedGen SeedGenerator) *LinkGuard {
	c := cfg.LinkSecurity
	c.Normalize()
	slots := c.PreviewMaxDelayed
	if slots < 1 {
		slots = 1
	}
	return &LinkGuard{cfg: c, links: links, seedGen: seedGen, now: time.Now, sleep: sleepCtx,
		misses: map[string]*previewMissWindow{}, delaySlots: make(chan struct{}, slots)}
}

// hideLinkCodeForNonMember does not return linkCode to non-members.
func (g *LinkGuard) hideLinkCodeForNonMember() bool {
	return g != nil && g.cfg.HideLinkCodeForNonMember
}

// minimalPrivateForNonMember gives non-members only the minimal fields for private channels.
func (g *LinkGuard) minimalPrivateForNonMember() bool {
	return g != nil && g.cfg.MinimalPrivateForNonMember
}

// ttlEnabled reports whether invite code expiry is enabled.
func (g *LinkGuard) ttlEnabled() bool {
	return g != nil && g.cfg.TTL > 0
}

// issuedAt issue time = max(created_at, last_reset_at, LegacyFloor).
func (g *LinkGuard) issuedAt(link *modelgorm.ChannelInviteLink) time.Time {
	t := link.CreatedAt
	if link.LastResetAt.After(t) {
		t = link.LastResetAt
	}
	if g.cfg.LegacyFloor.After(t) {
		t = g.cfg.LegacyFloor
	}
	return t
}

// Expired reports whether the invite code has expired (always false when expiry is off).
func (g *LinkGuard) Expired(link *modelgorm.ChannelInviteLink) bool {
	if !g.ttlEnabled() || link == nil {
		return false
	}
	return !g.now().Before(g.issuedAt(link).Add(g.cfg.TTL))
}

// staleBefore: codes issued before this time are considered "about to expire" and need rotation (remaining < RefreshBefore, including already expired).
// ok=false means no code currently needs rotation (expiry off, or LegacyFloor still keeps existing codes in the fresh period).
func (g *LinkGuard) staleBefore() (time.Time, bool) {
	if !g.ttlEnabled() || g.links == nil || g.seedGen == nil {
		return time.Time{}, false
	}
	t := g.now().Add(-(g.cfg.TTL - g.cfg.RefreshBefore))
	// Effective issue time = max(issue, floor): when floor is not earlier than t, every code is still fresh.
	if !g.cfg.LegacyFloor.IsZero() && !g.cfg.LegacyFloor.Before(t) {
		return time.Time{}, false
	}
	return t, true
}

// RefreshChannels is called before members pull metadata: for channels in channelIDs whose "latest code has remaining < RefreshBefore (including already expired)",
// it appends a new code and bumps channels.updated_at. Best-effort: failures are only logged and do not block the main flow. Returns the number of channels actually rotated.
//
// Concurrency: rotation for the same channel is serialized by an advisory lock inside a DB transaction with a re-check under the lock, so only one is appended; old codes are not revoked,
// and remain valid within their own TTL, so a link just shared does not become invalid because someone else pulled.
func (g *LinkGuard) RefreshChannels(apiCtx *apicontext.ApiContext, channelIDs []string) int {
	staleBefore, ok := g.staleBefore()
	if !ok || len(channelIDs) == 0 {
		return 0
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	stale, err := g.links.ListChannelsWithStaleLink(apiCtx, channelIDs, staleBefore)
	if err != nil {
		logger.Warnf("%s LinkGuard.RefreshChannels - failed to query soon-to-expire invite codes (ignored): %v", constants.LogPrefixService, err)
		return 0
	}
	rotated := 0
	for _, id := range stale {
		code, err := g.seedGen.NewLinkCode()
		if err != nil {
			logger.Warnf("%s LinkGuard.RefreshChannels - failed to generate new code (ignored) channel=%s: %v", constants.LogPrefixService, id, err)
			continue
		}
		ok, err := g.links.RotateLinkIfStale(apiCtx, id, code, staleBefore)
		if err != nil {
			logger.Warnf("%s LinkGuard.RefreshChannels - invite code rotation failed (ignored) channel=%s: %v", constants.LogPrefixService, id, err)
			continue
		}
		if ok {
			rotated++
			logger.Infof("%s LinkGuard.RefreshChannels - invite code rotated automatically channel=%s", constants.LogPrefixService, id)
		}
	}
	return rotated
}

// PreviewSourceBlocked: a trusted source whose failure count in the current window has reached the limit -> this request returns 7605 directly without a DB query (affects only that source).
// The unknown source / aggregate bucket (shared by all callers) never rejects before the DB query: otherwise an attacker could flood failures and cause other users' valid-code previews to be rejected too
// (DoS amplification). Untracked trusted sources (key table full) are likewise not rejected here; their failures are counted in the unknown-source bucket (see PreviewFailed).
func (g *LinkGuard) PreviewSourceBlocked(key string) bool {
	if g == nil || g.cfg.PreviewMissLimit <= 0 || isSharedPreviewKey(key) {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	w, ok := g.misses[key]
	if !ok {
		return false
	}
	if g.now().Sub(w.start) >= g.cfg.PreviewMissWindow {
		delete(g.misses, key)
		return false
	}
	return w.count >= g.cfg.PreviewMissLimit
}

// PreviewFailed counts and slows down at the sole 7610 exit (invalid prefix / not found / revoked / expired are all identical, eliminating the timing side channel).
//
// Counting: a trusted source is counted under its own key; an unknown source, or a trusted source that cannot be tracked because the key table is full, is counted in the shared unknown-source bucket (fail-closed);
// all failures are additionally counted in the aggregate bucket (including the total across trusted sources).
// Slow-down: when the unknown-source bucket exceeds PreviewMissLimit, or the aggregate bucket exceeds PreviewMissLimit x previewAggregateFactor,
// this failure is delayed by PreviewMissDelay before returning. The number of concurrent delays is capped by PreviewMaxDelayed (semaphore):
// when the slots are exhausted it fails closed - returns rejected=true (the caller replies 7605 "please try again later"), neither hanging goroutines / connections
// nor letting high concurrency buy faster 7610 responses.
// A matched valid code does not pass through here: it is never counted, slowed or rejected.
func (g *LinkGuard) PreviewFailed(apiCtx *apicontext.ApiContext, key string) (rejected bool) {
	if g == nil || g.cfg.PreviewMissLimit <= 0 {
		return false
	}
	g.mu.Lock()
	bucket := key
	if isSharedPreviewKey(key) {
		bucket = PreviewSourceUnknown
	}
	w := g.addLocked(bucket)
	if w == nil { // the trusted source could not be tracked (key table full) -> count in the unknown-source bucket
		bucket = PreviewSourceUnknown
		w = g.addLocked(bucket)
	}
	agg := g.addLocked(previewAggregateKey)
	slow := (bucket == PreviewSourceUnknown && w.count > g.cfg.PreviewMissLimit) ||
		agg.count > g.cfg.PreviewMissLimit*previewAggregateFactor
	g.mu.Unlock()
	if !slow {
		return false
	}
	select {
	case g.delaySlots <- struct{}{}:
		defer func() { <-g.delaySlots }()
		if g.cfg.PreviewMissDelay > 0 {
			g.sleep(apiCtx, g.cfg.PreviewMissDelay)
		}
		return false
	default:
		g.delayRejected.Add(1) // slots full: fail closed (7605), counted for observability
		return true
	}
}

// previewAggregateKey aggregate bucket: total failures of all sources (overall cap across trusted sources).
const previewAggregateKey = "aggregate"

// previewAggregateFactor aggregate bucket limit = PreviewMissLimit x this multiplier (exceeding it only slows failures down, valid codes are not rejected).
const previewAggregateFactor = 10

func isSharedPreviewKey(key string) bool {
	return key == "" || key == PreviewSourceUnknown || key == previewAggregateKey
}

// addLocked increments the count by 1 and returns the window; shared buckets (unknown source / aggregate) are always tracked.
// When the trusted-source key table is full only entries past the window are evicted (no clearing, shared buckets and unexpired counts are untouched); if still full it returns nil (the caller falls back to the shared bucket).
func (g *LinkGuard) addLocked(key string) *previewMissWindow {
	now := g.now()
	w, ok := g.misses[key]
	if ok && now.Sub(w.start) < g.cfg.PreviewMissWindow {
		w.count++
		return w
	}
	if !ok && !isSharedPreviewKey(key) && g.trackedSourcesLocked() >= previewMissMaxKeys {
		for k, v := range g.misses {
			if !isSharedPreviewKey(k) && now.Sub(v.start) >= g.cfg.PreviewMissWindow {
				delete(g.misses, k)
			}
		}
		if g.trackedSourcesLocked() >= previewMissMaxKeys {
			return nil
		}
	}
	w = &previewMissWindow{start: now, count: 1}
	g.misses[key] = w
	return w
}

// trackedSourcesLocked is the number of trusted-source keys currently tracked (excluding shared buckets).
func (g *LinkGuard) trackedSourcesLocked() int {
	n := len(g.misses)
	for _, k := range []string{PreviewSourceUnknown, previewAggregateKey} {
		if _, ok := g.misses[k]; ok {
			n--
		}
	}
	return n
}

// sleepCtx is the default slow-down implementation: waits for d or request cancellation.
func sleepCtx(apiCtx *apicontext.ApiContext, d time.Duration) {
	var done <-chan struct{}
	if apiCtx != nil && apiCtx.Context != nil {
		done = apiCtx.Done()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-done:
	}
}

// minimalChannelMetadata is the minimal field set a private channel gives to non-members: channelId / name / avatar / memberCount
// (the fields actually used by the landing page and the app preview / join page), the rest are zero values; description / announcement /
// createdAt / updatedAt / linkCode are not sent. publicSearchEnabled is always false (truthfully).
func minimalChannelMetadata(ch *modelgorm.Channel, memberCount int) res.ChannelMetadata {
	return res.ChannelMetadata{
		ChannelId:   ch.ID,
		Name:        ch.Name,
		Avatar:      ch.AvatarURL,
		MemberCount: memberCount,
	}
}
