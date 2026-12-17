package service

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// Send validation rejection reasons (machine-readable, one per channel message send validation scenario).
// ws-gateway passes them through as ["OK", id, false, "blocked: <reason>"].
const (
	SendDenyNotMember   = "not a channel member" // scenario 1: not a channel member
	SendDenyLeft        = "left the channel"     // scenario 2: left / removed
	SendDenyBlacklisted = "blacklisted"          // scenario 3: blocked
	SendDenyDissolved   = "channel dissolved"    // scenario 4: channel dissolved
	SendDenyAllMuted    = "all members muted"    // scenario 5: all members muted (regular members)
	SendDenyMuted       = "muted"                // scenario 6: individually muted
)

// roleOwner / roleAdmin align with the channel_member_traits.trait_type values (used to decide the all-muted exemption).
const (
	roleOwner = "owner"
	roleAdmin = "admin"
)

// SendPermission is the channel message send validation use case (called by ws-gateway L1 via an internal interface).
//
// Holds no write transaction / push channel: purely read-only aggregated judgement, reusing the existing repos of the F / M / C domains.
type SendPermission struct {
	memberQueryRepo repo.MemberQueryRepository // IsMuted / GetMemberRole
	memberRepo      repo.MemberRepository      // IsBlacklisted / GetMember (includes detached rows, to judge left_at)
	channelRepo     repo.ChannelRepository     // GetActiveChannelByID (checks the channel is active + is_muted)
}

// NewSendPermissionService is the fx constructor.
func NewSendPermissionService(
	mq repo.MemberQueryRepository,
	m repo.MemberRepository,
	ch repo.ChannelRepository,
) *SendPermission {
	return &SendPermission{
		memberQueryRepo: mq,
		memberRepo:      m,
		channelRepo:     ch,
	}
}

// CheckSendPermission decides whether pubkey can send a channel message in channelID.
//
// Short-circuits item by item through the send validation scenarios (on a hit: allowed=false + reason).
// The order is designed to make the reason as precise as possible (blocked users have usually already been removed from the members, so the blacklist check comes before
// membership; GetMember includes detached rows, and left_at distinguishes "left" from "never joined"):
//
//	3 blocked              -> blacklisted          (the strongest rejection reason, reported first)
//	2 left/removed         -> left the channel     (in the member table but left_at is non-empty)
//	1 never joined         -> not a channel member (no record in the member table)
//	4 channel dissolved    -> channel dissolved
//	6 individually muted   -> muted
//	5 all muted + non-admin -> all members muted
//
// Returns (allowed, reason, err). err only indicates a query/system error (the caller handles it as SE);
// business rejections are expressed as allowed=false + reason, with err=nil.
func (s *SendPermission) CheckSendPermission(
	ctx *apicontext.ApiContext,
	channelID, pubkey string,
) (bool, string, error) {
	// Scenario 3: blocked (checked first: blocked users have usually already been removed from the members, so checking first gives a precise reason).
	blacklisted, err := s.memberRepo.IsBlacklisted(ctx, channelID, pubkey)
	if err != nil {
		return false, "", stepErr(err, "CheckSendPermission - IsBlacklisted failed")
	}
	if blacklisted {
		return false, SendDenyBlacklisted, nil
	}

	// Scenarios 1+2: membership. GetMember includes detached rows (nil=never joined; non-empty left_at=left/removed).
	member, err := s.memberRepo.GetMember(ctx, channelID, pubkey)
	if err != nil {
		return false, "", stepErr(err, "CheckSendPermission - GetMember failed")
	}
	if member == nil {
		return false, SendDenyNotMember, nil
	}
	if member.LeftAt != nil {
		return false, SendDenyLeft, nil
	}

	// Scenario 4: channel dissolved (GetActiveChannelByID filters on deleted_at IS NULL; nil=does not exist/dissolved).
	channel, err := s.channelRepo.GetActiveChannelByID(ctx, channelID)
	if err != nil {
		return false, "", stepErr(err, "CheckSendPermission - GetActiveChannelByID failed")
	}
	if channel == nil {
		return false, SendDenyDissolved, nil
	}

	// Scenario 6: individually muted (checked before all-muted; an owner/admin who is individually muted cannot send either).
	muted, err := s.memberQueryRepo.IsMuted(ctx, channelID, pubkey)
	if err != nil {
		return false, "", stepErr(err, "CheckSendPermission - IsMuted failed")
	}
	if muted {
		return false, SendDenyMuted, nil
	}

	// Scenario 5: all members muted. owner/admin are exempt; regular members are rejected.
	if channel.IsMuted {
		role, err := s.memberQueryRepo.GetMemberRole(ctx, channelID, pubkey)
		if err != nil {
			return false, "", stepErr(err, "CheckSendPermission - GetMemberRole failed")
		}
		if role != roleOwner && role != roleAdmin {
			return false, SendDenyAllMuted, nil
		}
	}

	return true, "", nil
}
