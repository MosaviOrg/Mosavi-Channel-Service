package model

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// LinkSecurityConfig holds the channel invite link hardening switches.
//
// Read only from process environment variables (set in the deployment environment),
// not via ENV_CONTENTS. Zero value = all off = the status quo before the change (unit tests / ita using model.Env{} directly get the status quo);
// in production NewEnv -> ApplyLinkSecurityEnv first fills the recommended defaults, then overrides by environment variables.
type LinkSecurityConfig struct {
	// HideLinkCodeForNonMember: GET /v1/channels/{id} does not return linkCode to non-members.
	HideLinkCodeForNonMember bool
	// MinimalPrivateForNonMember: a non-searchable (private) channel gives non-members only minimal fields:
	// /internal/v1/links/preview and GET /v1/channels/{id} (non-member) both return only
	// channelId / name / avatar / memberCount (the rest are zero values).
	MinimalPrivateForNonMember bool
	// TTL is the invite code validity period, judged by max(created_at, last_reset_at, LegacyFloor) + TTL; 0 = never expires (status quo).
	TTL time.Duration
	// RefreshBefore: when the remaining validity is less than this value, a new code is automatically issued when a member fetches metadata (the old code is not revoked and expires naturally).
	RefreshBefore time.Duration
	// LegacyFloor is the lower bound of the issuance time: codes issued earlier than it are timed from it (zero value = no lower bound).
	// Used to keep existing links for another TTL at launch.
	LegacyFloor time.Time
	// PreviewMissLimit is the number of "code does not exist" misses that preview allows within PreviewMissWindow (counted per source); 0 = no rate limiting (status quo).
	PreviewMissLimit int
	// PreviewMissWindow is the rate limit window.
	PreviewMissWindow time.Duration
	// PreviewMissDelay is the slow-down delay for each miss after an unknown source exceeds the limit (valid codes are unaffected); 0 = no slow-down.
	PreviewMissDelay time.Duration
	// PreviewMaxDelayed is the upper limit of requests being slowed down at the same time (semaphore); when full, no more slow-down and it returns immediately, to avoid pinning goroutines / connections.
	PreviewMaxDelayed int
	// PreviewSourceHeader is the trusted source header name (must be overwritten by Mosavi-Api-Service with the trusted client IP); empty = no header is trusted,
	// everything counts as an unknown source.
	PreviewSourceHeader string
}

// Recommended defaults.
const (
	defaultLinkTTL               = 7 * 24 * time.Hour
	defaultLinkRefreshBefore     = 3 * 24 * time.Hour
	defaultLinkPreviewMissLimit  = 30
	defaultLinkPreviewMissWindow = time.Minute
	defaultLinkPreviewMissDelay  = 500 * time.Millisecond
	defaultLinkPreviewMaxDelayed = 64
)

// Environment variable names.
const (
	EnvLinkHideCodeNonMember     = "CHANNEL_LINK_HIDE_CODE_NON_MEMBER"
	EnvLinkMinimalPrivate        = "CHANNEL_LINK_MINIMAL_PRIVATE"
	EnvLinkTTL                   = "CHANNEL_LINK_TTL"
	EnvLinkRefreshBefore         = "CHANNEL_LINK_REFRESH_BEFORE"
	EnvLinkLegacyFloor           = "CHANNEL_LINK_TTL_LEGACY_FLOOR"
	EnvLinkPreviewMissLimit      = "CHANNEL_LINK_PREVIEW_MISS_LIMIT"
	EnvLinkPreviewMissWindow     = "CHANNEL_LINK_PREVIEW_MISS_WINDOW"
	EnvLinkPreviewMissDelay      = "CHANNEL_LINK_PREVIEW_MISS_DELAY"
	EnvLinkPreviewMaxDelayed     = "CHANNEL_LINK_PREVIEW_MAX_DELAYED"
	EnvLinkPreviewSourceHeader   = "CHANNEL_LINK_PREVIEW_SOURCE_HEADER"
	linkSecurityLogInvalidFormat = "invalid %s=%q: %v"
)

// DefaultLinkSecurityConfig holds the recommended defaults: all four hardening items are on.
func DefaultLinkSecurityConfig() LinkSecurityConfig {
	return LinkSecurityConfig{
		HideLinkCodeForNonMember:   true,
		MinimalPrivateForNonMember: true,
		TTL:                        defaultLinkTTL,
		RefreshBefore:              defaultLinkRefreshBefore,
		PreviewMissLimit:           defaultLinkPreviewMissLimit,
		PreviewMissWindow:          defaultLinkPreviewMissWindow,
		PreviewMissDelay:           defaultLinkPreviewMissDelay,
		PreviewMaxDelayed:          defaultLinkPreviewMaxDelayed,
	}
}

// ApplyLinkSecurityEnv takes the recommended defaults as the base and overrides by environment variables; startup fails on an invalid value (so that a misspelled switch is not silently ignored).
func ApplyLinkSecurityEnv(dst *LinkSecurityConfig) {
	*dst = DefaultLinkSecurityConfig()
	envBool(&dst.HideLinkCodeForNonMember, EnvLinkHideCodeNonMember)
	envBool(&dst.MinimalPrivateForNonMember, EnvLinkMinimalPrivate)
	envDuration(&dst.TTL, EnvLinkTTL)
	envDuration(&dst.RefreshBefore, EnvLinkRefreshBefore)
	envDuration(&dst.PreviewMissWindow, EnvLinkPreviewMissWindow)
	envDuration(&dst.PreviewMissDelay, EnvLinkPreviewMissDelay)
	if s, ok := os.LookupEnv(EnvLinkPreviewSourceHeader); ok {
		dst.PreviewSourceHeader = strings.TrimSpace(s)
	}
	envNonNegInt(&dst.PreviewMissLimit, EnvLinkPreviewMissLimit)
	envNonNegInt(&dst.PreviewMaxDelayed, EnvLinkPreviewMaxDelayed)
	if s, ok := os.LookupEnv(EnvLinkLegacyFloor); ok && strings.TrimSpace(s) != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
		if err != nil {
			log.Errorf(linkSecurityLogInvalidFormat, EnvLinkLegacyFloor, s, err)
			panic(err)
		}
		dst.LegacyFloor = t
	}
	dst.Normalize()
	log.Infof("link security: hideLinkCodeNonMember=%t minimalPrivate=%t ttl=%s refreshBefore=%s legacyFloor=%s previewMissLimit=%d/%s missDelay=%s maxDelayed=%d sourceHeader=%q",
		dst.HideLinkCodeForNonMember, dst.MinimalPrivateForNonMember, dst.TTL, dst.RefreshBefore,
		dst.LegacyFloor.Format(time.RFC3339), dst.PreviewMissLimit, dst.PreviewMissWindow, dst.PreviewMissDelay, dst.PreviewMaxDelayed, dst.PreviewSourceHeader)
}

// Normalize fixes inconsistent combinations: negative values reset to zero; when RefreshBefore is not smaller than TTL it takes TTL/2 (otherwise every fetch would issue a new code);
// when rate limiting is on but the window is non-positive, the default window is used.
func (c *LinkSecurityConfig) Normalize() {
	if c.TTL < 0 {
		c.TTL = 0
	}
	if c.RefreshBefore < 0 {
		c.RefreshBefore = 0
	}
	if c.TTL > 0 && c.RefreshBefore >= c.TTL {
		log.Warnf("link security: refreshBefore(%s) >= ttl(%s), use ttl/2", c.RefreshBefore, c.TTL)
		c.RefreshBefore = c.TTL / 2
	}
	if c.PreviewMissDelay < 0 {
		c.PreviewMissDelay = 0
	}
	if c.PreviewMissLimit > 0 && c.PreviewMissWindow <= 0 {
		c.PreviewMissWindow = defaultLinkPreviewMissWindow
	}
}

// envDuration overrides *dst with time.ParseDuration when the environment variable name exists ("0" means off).
func envDuration(dst *time.Duration, name string) {
	s, ok := os.LookupEnv(name)
	if !ok {
		return
	}
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		log.Errorf(linkSecurityLogInvalidFormat, name, s, err)
		panic(err)
	}
	*dst = d
}

// envNonNegInt overrides *dst with a non-negative integer when the environment variable name exists; startup fails when invalid.
func envNonNegInt(dst *int, name string) {
	s, ok := os.LookupEnv(name)
	if !ok {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		log.Errorf(linkSecurityLogInvalidFormat, name, s, err)
		panic("invalid " + name)
	}
	*dst = n
}
