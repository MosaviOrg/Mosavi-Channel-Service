package service

import (
	"fmt"
	"strings"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// linkCodePrefixChannel is the linkCode type prefix on the channel service side (the startup idempotent
// migration adds this prefix to existing link_code values, and the generation side of newly created / reset invite links also carries it).
//
// Prefix guard of this endpoint: linkCode not starting with ch_ -> 7610 InviteLinkRevoked
// (the gateway already routes by prefix; this is a defensive check).
const linkCodePrefixChannel = "ch_"

// linkResponseTypeChannel is the constant value of the type field in the response of the cross-service carrier endpoint (API-004),
// distinguishing entity ownership (mutually exclusive with group-service's "group").
const linkResponseTypeChannel = "channel"

// Link is the service of the cross-service carrier endpoint (previewByLinkCode / API-004).
//
// Layering responsibility: pure read-only query (no transaction, no audit, no push); the cross-service architecture is split by the gateway according to the linkCode
// prefix (ch_ / gr_), and this service only implements the channel service side (type=channel).
//
// Does not reuse the channel.go service: the path is independent of the top-level /channels (/v1/links/preview),
// decoupled from the channel domain service; does not reuse preference.go buildChannelMetadata: in this endpoint
// linkCode reuses the input argument + memberCount goes through channelRepo (unlike preference, which goes through
// preferenceRepo).
type Link struct {
	channelRepo repo.ChannelRepository
	guard       *LinkGuard // stopgap: expiry / minimal fields for private channels / miss rate limiting; nil = current behaviour
	Config      model.Env
}

// NewLinkService constructs the Link service (fx driven; depends on interfaces to ease test mocking).
func NewLinkService(
	channelRepo repo.ChannelRepository,
	guard *LinkGuard,
	cfg model.Env,
) *Link {
	return &Link{
		channelRepo: channelRepo,
		guard:       guard,
		Config:      cfg,
	}
}

// PreviewByLinkCode invite link preview (API-004).
//
// Three serial SELECTs, no transaction:
//  1. SELECT channel_invite_links WHERE link_code=?; row missing / is_revoked=true -> 7610
//  2. SELECT channels WHERE id=? AND deleted_at IS NULL; no match -> 7603
//  3. COUNT(*) channel_members WHERE left_at IS NULL → memberCount
//
// The prefix guard intercepts directly at the service entry before step 1 without querying the DB.
//
// The response metadata.linkCode directly reuses the input argument (a matched row is valid, saves one reverse lookup).
// disbanded is always false (disbanded is intercepted in step 2 -> 7603 and never reaches metadata construction).
//
// stopgap (each item is controlled by a LinkGuard switch, off = current behaviour):
//   - all 7610 branches (invalid prefix / not found / revoked / expired) go through the same exit invalidLink: counted the same way and slowed the same way once over the limit
//     (7605 when the slow-down slots are full),
//     so response time cannot be used to tell "the code once existed"; a trusted source over the limit -> 7605 for that source (no DB query, affects only that source);
//     a matched valid code is never counted, slowed or rejected
//   - expired code (max(created_at,last_reset_at)+TTL) -> the same 7610 as revoked
//   - non-searchable (private) channels return only minimal fields (minimalChannelMetadata)
func (s *Link) PreviewByLinkCode(
	apiCtx *apicontext.ApiContext,
	linkCode string,
	source string,
) (*res.PreviewLinkResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if s.guard.PreviewSourceBlocked(source) {
		throttledRequests.Warnf(logger, "%s PreviewByLinkCode - miss count over the limit, temporarily rejecting", constants.LogPrefixService)
		return nil, xerror.TooManyRequests
	}

	// Prefix guard (service entry, before step 1; defensive).
	if !strings.HasPrefix(linkCode, linkCodePrefixChannel) {
		logger.Debugf("%s PreviewByLinkCode - linkCode prefix is not ch_", constants.LogPrefixService)
		return nil, s.invalidLink(apiCtx, source)
	}

	// Step 1: look up the invite_link row by link_code.
	inviteLink, err := s.channelRepo.GetInviteLinkByCode(apiCtx, linkCode)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("PreviewByLinkCode - GetInviteLinkByCode failed: %w", err))
	}
	// Not found / revoked are merged into 7610 (avoids client enumeration attacks).
	if inviteLink == nil || inviteLink.IsRevoked {
		logger.Debugf("%s PreviewByLinkCode - invite link is no longer valid", constants.LogPrefixService)
		return nil, s.invalidLink(apiCtx, source)
	}
	// expired and revoked codes both give 7610 (no distinction, to avoid giving probers extra information).
	if s.guard.Expired(inviteLink) {
		logger.Debugf("%s PreviewByLinkCode - invite link has expired", constants.LogPrefixService)
		return nil, s.invalidLink(apiCtx, source)
	}

	// Step 2: check the channel is alive (same contract as API-034).
	channel, err := s.channelRepo.GetActiveChannelByID(apiCtx, inviteLink.ChannelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("PreviewByLinkCode - GetActiveChannelByID failed: %w", err))
	}
	if channel == nil {
		logger.Debugf("%s PreviewByLinkCode - channel does not exist / disbanded: %s", constants.LogPrefixService, inviteLink.ChannelID)
		return nil, xerror.ChannelNotFoundLink
	}

	// Step 3: derive memberCount (same contract as API-034).
	memberCount, err := s.channelRepo.CountActiveMembers(apiCtx, channel.ID)
	if err != nil {
		// Same contract as buildChannelMetadata: a derivation failure does not block the whole response, memberCount degrades to 0 with a warning.
		logger.Warnf("%s PreviewByLinkCode - CountActiveMembers failed (degraded to 0): %v", constants.LogPrefixService, err)
		memberCount = 0
	}

	// private channels only give the minimal fields required by the landing page / app preview page. Public channels keep the current behaviour:
	// their name / avatar / member count can already be obtained via search, so trimming does not reduce exposure and would make the join page lose the description.
	if !channel.IsSearchable && s.guard.minimalPrivateForNonMember() {
		meta := minimalChannelMetadata(channel, memberCount)
		meta.LinkCode = linkCode // echo the input (the caller already holds it, no extra exposure); clients read linkCode from the metadata
		return &res.PreviewLinkResponseData{Type: linkResponseTypeChannel, Metadata: meta}, nil
	}

	return &res.PreviewLinkResponseData{
		Type: linkResponseTypeChannel,
		Metadata: res.ChannelMetadata{
			ChannelId:           channel.ID,
			Name:                channel.Name,
			Description:         channel.Description,
			Avatar:              channel.AvatarURL,
			Announcement:        channel.Announcement,
			MemberCount:         memberCount,
			PublicSearchEnabled: channel.IsSearchable,
			AllMuted:            channel.IsMuted,
			Disbanded:           false, // disbanded is intercepted in step 2 -> 7603; always false when reaching here
			CreatedAt:           channel.CreatedAt.UnixMilli(),
			UpdatedAt:           channel.UpdatedAt.UnixMilli(),
			LinkCode:            linkCode, // reuse the input directly, no reverse lookup
		},
	}, nil
}

// invalidLink is the sole exit for 7610: counts and slows down per policy (see LinkGuard.PreviewFailed), then returns 7610;
// when over the limit and the slow-down slots are full it fails closed with 7605 (try again later). The four failure reasons are handled identically.
func (s *Link) invalidLink(apiCtx *apicontext.ApiContext, source string) error {
	if s.guard.PreviewFailed(apiCtx, source) {
		logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
		throttledRequests.Warnf(logger, "%s PreviewByLinkCode - failures over the limit and slow-down slots full, rejecting", constants.LogPrefixService)
		return xerror.TooManyRequests
	}
	return xerror.InviteLinkRevoked
}
