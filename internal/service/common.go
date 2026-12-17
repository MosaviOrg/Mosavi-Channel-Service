package service

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// suspiciousRequests rate-limits the WARN line for client input that looks forged or broken (events signed by someone
// other than the caller, and the like): one WARN per minute, the rest at DEBUG.
var suspiciousRequests = log.NewLimiter(time.Minute)

// throttledRequests rate-limits the WARN line for requests refused by a rate limit (search throttling): one WARN per
// minute with the number held back, the rest at DEBUG.
var throttledRequests = log.NewLimiter(time.Minute)

// relayProfileFailures rate-limits the WARN line when the relays cannot be queried for profiles (per request while
// the relays are down or not configured).
var relayProfileFailures = log.NewLimiter(time.Minute)

// stepErr adds the failed step to a server error, so that the single log line written where the request ends
// (the controller) says what failed. Business errors (*xerror.Error / *xerror.CausedError) pass unchanged: their
// identity and type decide the client answer (RemapChannelRoleErr, classifyDBError, xerror.IsBusiness).
func stepErr(err error, step string) error {
	if err == nil || xerror.IsBusiness(err) {
		return err
	}
	return fmt.Errorf("%s: %w", step, err)
}

// role trait_level scale (owner:0 / admin:1 / member:2, smaller value = higher privilege).
const (
	ownerTraitLevel  = 0
	adminTraitLevel  = 1
	memberTraitLevel = 2
)

// ChannelRoleResolver is the subset of repo capabilities required by the common locked liveness / role checks.
// channelRepo / memberRepo naturally implement this interface through same-named methods (duck typing).
type ChannelRoleResolver interface {
	GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error)
	GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error)
}

// LoadActiveChannelAndRequireRole is the common locked liveness / role check:
// (1) Locked liveness check of the channel inside the business transaction (FOR UPDATE);
// (2) Validate the caller's role trait_level <= traitLevel (smaller value = higher privilege).
//
// Endpoints involving the channel liveness check + role validation must call this helper; inline expansion is forbidden.
// Callers map the returned bare errors to flow-specific errors with RemapChannelRoleErr.
//
// Return value conventions:
//   - When err != nil the other return values are undefined (Go convention).
//   - channel does not exist / dissolved -> xerror.ChannelNotFound (7603).
//   - role does not exist / trait_level missing / trait_level > traitLevel -> xerror.PermissionDenied (7604).
//   - On success returns (channel, role, nil). role is also returned so the caller can judge the fine-grained role
//     (e.g. API-014 RemoveMembers needs to distinguish whether the caller is an owner or an admin).
//
// resolver is placed last in the parameters: apiCtx / tx are generic context dependencies (first), business parameters (channelID /
// operatorPubkey / traitLevel) follow, and the repo injection parameter resolver goes last to reduce visual noise for callers.
func LoadActiveChannelAndRequireRole(
	apiCtx *apicontext.ApiContext,
	tx *gorm.DB,
	channelID, operatorPubkey string,
	traitLevel int,
	resolver ChannelRoleResolver,
) (*modelgorm.Channel, *modelgorm.ChannelMemberTrait, error) {
	_ = apiCtx // the parameter is kept for a uniform helper signature; the current implementation does not use apiCtx, reserved for logging / OTel extensions
	ch, err := resolver.GetActiveChannelByIDWithLockTx(tx, channelID)
	if err != nil {
		return nil, nil, err
	}
	if ch == nil {
		return nil, nil, xerror.ChannelNotFound
	}
	role, err := resolver.GetRoleTraitTx(tx, channelID, operatorPubkey)
	if err != nil {
		return nil, nil, err
	}
	if role == nil || role.TraitLevel == nil || *role.TraitLevel > traitLevel {
		return nil, nil, xerror.PermissionDenied
	}
	return ch, role, nil
}

// RemapChannelRoleErr remaps the bare errors returned by the common checks (LoadActiveChannelAndRequireRole / RequireRoleEq) into
// scenario instances according to the caller's flow (error messages are defined per flow).
//
// Only the two bare instances ChannelNotFound / PermissionDenied are remapped, other errors pass through as is;
// when the caller's flow has no flow-specific message there is no need to call this function (a bare instance = falling back to the static Msg is the correct behavior).
// The helper signatures are not changed: the common validation stays flow-agnostic, and flow knowledge is expressed by the caller here.
func RemapChannelRoleErr(err error, notFound, permission *xerror.Error) error {
	switch err {
	case xerror.ChannelNotFound:
		return notFound
	case xerror.PermissionDenied:
		return permission
	default:
		return err
	}
}

// TransferExpirer is the subset of repo capabilities required by lazy transfer expiry.
// repo.ChannelTransferRepository naturally implements this interface through same-named methods (duck typing).
type TransferExpirer interface {
	ExpireIfPendingTx(tx *gorm.DB, id int64) (int64, error)
}

// MaybeExpireTransfer is the lazy transfer-expiry fallback:
// if tr is still pending and expires_at has passed, conditionally update in the same transaction status='expired', resolved_at=NOW().
//
// Write paths that read pending rows in channel_transfers and continue with subsequent logic (API-005 initiate /
// API-006 handle action / cron batch) must go through this helper for the lazy fallback; inline expansion is forbidden.
// Pendings that are never accessed are expired by the cron sweep (SweepExpiredTransfers).
//
// Return value conventions:
//   - didExpire=true: this call actually completed pending->expired (the caller uses this to decide whether to re-send the expired push,
//     to avoid duplicate pushes with cron); also syncs the in-memory tr state to expired so the caller can check it afterwards.
//   - didExpire=false: tr is not pending / not yet expired, or the row was already advanced by a concurrent transaction / cron (rows=0),
//     so this call does not process it again.
//   - when err != nil, didExpire is undefined (Go convention).
//
// The conditional update `WHERE id=? AND status='pending'` (see ExpireIfPendingTx) guarantees concurrency safety.
func MaybeExpireTransfer(
	tx *gorm.DB,
	tr *modelgorm.ChannelTransfer,
	now time.Time,
	expirer TransferExpirer,
) (bool, error) {
	if tr.Status != modelgorm.TransferStatusPending || !tr.ExpiresAt.Before(now) {
		return false, nil
	}
	rows, err := expirer.ExpireIfPendingTx(tx, tr.ID)
	if err != nil {
		return false, err
	}
	if rows == 0 {
		return false, nil
	}
	tr.Status = modelgorm.TransferStatusExpired
	tr.ResolvedAt = &now
	return true, nil
}

// RequireRoleEq is the common role-equality check:
// (1) Locked liveness check of the channel inside the business transaction (FOR UPDATE);
// (2) Verify that the caller's role trait_level == requireLevel (exactly the given role; owner:0 / admin:1 / member:2).
//
// For endpoints where "the caller's role must be exactly a given role" (e.g. API-035 unhide: only role=member may call,
// owner/admin are rejected).
//
// Return value conventions:
//   - when err != nil, the other return values are undefined.
//   - channel does not exist / dissolved -> xerror.ChannelNotFound (7603).
//   - role missing / trait_level missing / trait_level != requireLevel -> xerror.PermissionDenied (7604).
//   - on success returns (channel, role, nil). role is also returned for the caller to reuse.
func RequireRoleEq(
	apiCtx *apicontext.ApiContext,
	tx *gorm.DB,
	channelID, operatorPubkey string,
	requireLevel int,
	resolver ChannelRoleResolver,
) (*modelgorm.Channel, *modelgorm.ChannelMemberTrait, error) {
	_ = apiCtx // not used by the current implementation; reserved for logging / OTel etc. extensions
	ch, err := resolver.GetActiveChannelByIDWithLockTx(tx, channelID)
	if err != nil {
		return nil, nil, err
	}
	if ch == nil {
		return nil, nil, xerror.ChannelNotFound
	}
	role, err := resolver.GetRoleTraitTx(tx, channelID, operatorPubkey)
	if err != nil {
		return nil, nil, err
	}
	if role == nil || role.TraitLevel == nil || *role.TraitLevel != requireLevel {
		return nil, nil, xerror.PermissionDenied
	}
	return ch, role, nil
}
