package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/alphabetic"
)

// Upper limit of conflict retries for seed derivation / link_code generation (N=5).
const maxSeedRetry = 5

// Channel is the core channel business use case (createChannel).
//
// Layered responsibilities: business rules, pre-transaction steps (system_config validation + seed derivation retry),
// cross-table transaction orchestration (5 INSERTs inside DoTx), and post-commit push (split by channel:
// the Switchboard channel is handled by sbNotifier; future Relay gray text / Push notifications are handled by separate
// fields).
type Channel struct {
	subscriptions *subscription.Manager
	channelRepo   repo.ChannelRepository
	transferRepo  repo.ChannelTransferRepository // dissolve linkage: terminate pending transfers (API-009)
	notifRepo     repo.NotificationRepository    // dissolve linkage: sync notification status_info when terminating transfers
	db            *infra.ChannelClient           // used for DoTx cross-table transactions
	seedGen       SeedGenerator
	sbNotifier    sbnotifier.ChannelNotifier      // Switchboard channel Notifier
	notifNotifier sbnotifier.NotificationNotifier // red-dot snapshot push (dissolve terminates transfers)
	relayNotifier relaynotifier.ChannelNotifier   // Relay channel Notifier
	nameResolver  relaynotifier.NameResolver      // gray-text username pre-resolved outside the transaction
	linkGuard     *LinkGuard                      // hemostasis fix (injected by fx.Invoke; nil = current behavior)
	Config        model.Env
}

// NewChannel constructs the channel service (driven by fx; dependencies are all interfaces to ease test mocking).
func NewChannel(
	channelRepo repo.ChannelRepository,
	transferRepo repo.ChannelTransferRepository,
	notifRepo repo.NotificationRepository,
	db *infra.ChannelClient,
	seedGen SeedGenerator,
	sbNotifier sbnotifier.ChannelNotifier,
	notifNotifier sbnotifier.NotificationNotifier,
	relayNotifier relaynotifier.ChannelNotifier,
	nameResolver relaynotifier.NameResolver,
	cfg model.Env,
) *Channel {
	return &Channel{
		channelRepo:   channelRepo,
		transferRepo:  transferRepo,
		notifRepo:     notifRepo,
		db:            db,
		seedGen:       seedGen,
		sbNotifier:    sbNotifier,
		notifNotifier: notifNotifier,
		relayNotifier: relayNotifier,
		nameResolver:  nameResolver,
		Config:        cfg,
	}
}

// CreateChannel is the full create-channel chain (API-001).
//
// callerPubkey is extracted by the controller from the Pubkey header, validated for presence, and passed in.
// Flow: (1) parameters already parsed and validated by the controller -> (2) pre-transaction (defensive system_config validation,
// seed/channelId derivation retry, link_code generation retry) -> (3) business transaction (5 INSERTs +
// Relay gray-text delivery inside the transaction) -> (4) assemble the response (read back the persisted rows to get DB default timestamps,
// memberCount derived by COUNT) -> (5) Switchboard push after the transaction commits (best-effort).
func (s *Channel) CreateChannel(
	apiCtx *apicontext.ApiContext,
	params req.CreateChannelParams,
	callerPubkey string,
) (*res.Channel, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s CreateChannel - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== Pre-transaction step0: defensive validation of system_config(id=1) =====
	sysCfg, err := s.channelRepo.GetSystemConfig(apiCtx)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("CreateChannel - failed to read system_config: %w", err))
	}
	if sysCfg == nil || sysCfg.MemberLimit < 1 || sysCfg.AdminLimit < 1 {
		return nil, xerror.WithCause(xerror.InternalServerError, errors.New("CreateChannel - system_config is invalid or missing (defensive validation failed)"))
	}

	// ===== Pre-transaction step1: seed derivation + channelId conflict retry (limit N=5) =====
	channelID, err := s.deriveChannelID(apiCtx, callerPubkey)
	if err != nil {
		return nil, err
	}

	// ===== Pre-transaction step1b: link_code generation + table-wide uniqueness retry (limit reuses N=5) =====
	linkCode, err := s.generateLinkCode(apiCtx)
	if err != nil {
		return nil, err
	}

	// ===== Audit payload: the request body JSON after structured re-serialization (not the raw bytes) =====
	payloadBytes, err := json.Marshal(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("CreateChannel - failed to serialize audit payload: %w", err))
	}

	// ===== Business transaction: only 5 INSERTs + commit =====
	nameRomaji, nameGroup := alphabetic.Convert(params.Metadata.Name) // compute the AlphabeticIndex sort key / group at write time
	channelRow := &modelgorm.Channel{
		ID:           channelID,
		Name:         params.Metadata.Name,
		NameRomaji:   nameRomaji,
		NameGroup:    nameGroup,
		Description:  params.Metadata.Description,
		AvatarURL:    params.Metadata.Avatar,
		Announcement: "",
		OwnerPubkey:  callerPubkey,
		IsMuted:      false,
		IsSearchable: createSearchable(params.Metadata.PublicSearchEnabled), // CX-D6: not passed = true (same as before the change)
		// is_joinable / default_anonymous / created_at / updated_at rely on DB defaults and are not assigned explicitly
	}
	ownerLevel := ownerTraitLevel

	// ===== Pre-resolve the gray-text username before the transaction (only the PublishSync external IO remains inside the lock) =====
	names := s.nameResolver.ResolveNames(apiCtx, []string{callerPubkey})

	err = s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		if e := s.channelRepo.CreateChannelTx(tx, channelRow); e != nil {
			return e
		}
		memberRow := &modelgorm.ChannelMember{
			ChannelID:  channelID,
			Pubkey:     callerPubkey,
			ChannelSeq: 1,
			IsHidden:   false,
			Alias:      "",
			// joined_at / updated_at rely on DB defaults
		}
		if e := s.channelRepo.CreateMemberTx(tx, memberRow); e != nil {
			return e
		}
		traitRow := &modelgorm.ChannelMemberTrait{
			ChannelID:      channelID,
			Pubkey:         callerPubkey,
			TraitCategory:  "role",
			TraitType:      "owner",
			TraitLevel:     &ownerLevel,
			OperatorPubkey: callerPubkey,
			// created_at relies on DB default
		}
		if e := s.channelRepo.CreateMemberTraitTx(tx, traitRow); e != nil {
			return e
		}
		inviteRow := &modelgorm.ChannelInviteLink{
			ChannelID: channelID,
			LinkCode:  linkCode,
			IsRevoked: false,
			// last_reset_at / created_at rely on DB defaults
		}
		if e := s.channelRepo.CreateInviteLinkTx(tx, inviteRow); e != nil {
			return e
		}
		auditChannelID := channelID
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathCreateChannel,
			Payload:        datatypes.JSON(payloadBytes),
			// id / created_at rely on DB defaults
		}
		if e := s.channelRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}

		// ===== Relay gray text (synchronous delivery inside the transaction, rollback on failure) =====
		// After the frontend receives the Switchboard notification it pulls the gray text from the relay, so the gray text and the business write must be atomically consistent:
		// PublishSync waits for >=1 relay ACK; on failure it returns xerror.RelayPublishFailed to trigger a rollback.
		if e := s.relayNotifier.NotifyChannelCreated(apiCtx, callerPubkey, channelID, params.Metadata.Name, names); e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		// Business errors (xerror, including Relay delivery failure) are returned as is; other DB errors map to 7502 (coding 005 template)
		if xerror.IsBusiness(err) {
			return nil, err
		}
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("CreateChannel - business transaction failed: %w", err))
	}

	membershipChanged(s.subscriptions, []string{callerPubkey}, "")

	// ===== Assemble the response (read back the persisted rows to get DB default timestamps; memberCount derived by COUNT) =====
	result, err := s.assembleResponse(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, err
	}

	// ===== Switchboard push after the transaction commits (Relay gray text was already delivered synchronously inside the transaction) =====
	// Switchboard channel: creator multi-device list sync. Failure does not roll back the committed transaction.
	if pErr := s.sbNotifier.NotifyChannelCreated(apiCtx, callerPubkey, result); pErr != nil {
		logger.Debugf("%s CreateChannel - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
	}

	return result, nil
}

// deriveChannelID generates the seed and derives channelId; conflict retry limit N=5, exhausted -> 7601.
func (s *Channel) deriveChannelID(apiCtx *apicontext.ApiContext, callerPubkey string) (string, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	for i := 0; i < maxSeedRetry; i++ {
		seed, err := s.seedGen.NewSeed()
		if err != nil {
			return "", xerror.WithCause(xerror.InternalServerError, fmt.Errorf("deriveChannelID - seed generation failed: %w", err))
		}
		channelID := s.seedGen.DeriveChannelID(callerPubkey, seed)
		exists, err := s.channelRepo.ChannelIDExists(apiCtx, channelID)
		if err != nil {
			return "", xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("deriveChannelID - conflict check failed: %w", err))
		}
		if !exists {
			return channelID, nil
		}
		logger.Warnf("%s deriveChannelID - channelId conflict, retry %d/%d", constants.LogPrefixService, i+1, maxSeedRetry)
	}
	logger.Errorf("%s deriveChannelID - seed derivation conflict exceeded retry limit", constants.LogPrefixService)
	return "", xerror.ChannelSeedDeriveConflict
}

// generateLinkCode generates a link_code with table-wide uniqueness retry; the limit reuses N=5, exhausted -> 7502.
func (s *Channel) generateLinkCode(apiCtx *apicontext.ApiContext) (string, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	for i := 0; i < maxSeedRetry; i++ {
		code, err := s.seedGen.NewLinkCode()
		if err != nil {
			return "", xerror.WithCause(xerror.InternalServerError, fmt.Errorf("generateLinkCode - link_code generation failed: %w", err))
		}
		exists, err := s.channelRepo.LinkCodeExists(apiCtx, code)
		if err != nil {
			return "", xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("generateLinkCode - uniqueness check failed: %w", err))
		}
		if !exists {
			return code, nil
		}
		logger.Warnf("%s generateLinkCode - link_code conflict, retry %d/%d", constants.LogPrefixService, i+1, maxSeedRetry)
	}
	return "", xerror.WithCause(xerror.DatabaseExecutionError, errors.New("generateLinkCode - link_code conflict exceeded retry limit"))
}

// assembleResponse reads back the persisted rows to assemble the Channel response: metadata + memberList[owner].
//
// Columns that rely on DB defaults, such as createdAt / updatedAt, are obtained by reading back channels / channel_members;
// memberCount is derived by COUNT(*) WHERE channel_id=? AND left_at IS NULL;
// metadata.linkCode is read back from channel_invite_links (the latest row with is_revoked=false);
// the server does not return the full URL; the share link is assembled by the client using linkCode.
func (s *Channel) assembleResponse(
	apiCtx *apicontext.ApiContext,
	channelID, callerPubkey string,
) (*res.Channel, error) {
	ch, err := s.channelRepo.GetChannelByID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleResponse - failed to read back channel: %w", err))
	}
	if ch == nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, errors.New("assembleResponse - channel not found on read-back (abnormal)"))
	}

	ownerMember, err := s.channelRepo.GetMember(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleResponse - failed to read back owner member: %w", err))
	}
	if ownerMember == nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, errors.New("assembleResponse - owner member not found on read-back (abnormal)"))
	}

	memberCount, err := s.channelRepo.CountActiveMembers(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleResponse - memberCount derivation failed: %w", err))
	}

	linkCode, err := s.channelRepo.GetLinkCodeByChannelID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleResponse - failed to read back linkCode: %w", err))
	}

	result := &res.Channel{
		Metadata: res.ChannelMetadata{
			ChannelId:           ch.ID,
			Name:                ch.Name,
			Description:         ch.Description,
			Avatar:              ch.AvatarURL,
			Announcement:        ch.Announcement,
			MemberCount:         memberCount,
			PublicSearchEnabled: ch.IsSearchable,
			AllMuted:            ch.IsMuted,
			Disbanded:           ch.DeletedAt != nil,
			CreatedAt:           ch.CreatedAt.UnixMilli(),
			UpdatedAt:           ch.UpdatedAt.UnixMilli(),
			LinkCode:            linkCode,
		},
		MemberList: []res.ChannelMember{
			{
				ChannelId: channelID,
				Pubkey:    ownerMember.Pubkey,
				Role:      "owner",
				IsHidden:  ownerMember.IsHidden,
				JoinedAt:  ownerMember.JoinedAt.UnixMilli(),
				Alias:     ownerMember.Alias,
				UpdatedAt: ownerMember.UpdatedAt.UnixMilli(),
			},
		},
	}
	fillMemberProfiles(apiCtx, s.db, result.MemberList)
	return result, nil
}

// UpdateChannel edits channel info (API-002).
//
// Flow: (1) the controller has already done BodyParse; the service validates minProperties:1 ->
// (2) pre-transaction 0a liveness check, 0b permission (role>=admin) -> (3) business transaction (UPDATE the channels columns present +
// updated_at + INSERT channel_audit_logs + Relay gray text / announcement proxy-send delivered inside the transaction) ->
// (4) read back to assemble the response (memberList = owner + all admins, memberCount derived by COUNT) ->
// (5) Switchboard push after the transaction commits (best-effort).
//
// Channel does not exist / dissolved: maps to ChannelNotFound(7603);
// reuses the existing code 7603 (shared with the invite link "channel not found" case) instead of allocating a new code.
func (s *Channel) UpdateChannel(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.UpdateChannelParams,
	callerPubkey string,
) (*res.Channel, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s UpdateChannel - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}
	// minProperties:1: the binding tag cannot express it, so the business layer guards it.
	if params.IsEmpty() {
		logger.Debugf("%s UpdateChannel - request body is empty (minProperties=1 not satisfied)", constants.LogPrefixService)
		return nil, xerror.RequestParamsFormatError
	}
	// No field-group exclusivity: any field combination is allowed per the API contract and is not validated.

	// Conditional-required validation for announcements: when publishing/editing an announcement
	// (announcement non-nil and not ""), eventList is required and must contain exactly 1 author-signed "announcement change" event.
	// A cross-field conditional requirement cannot be expressed by the binding tag, so the business layer guards it (7400). When deleting the announcement ("") / not changing the announcement,
	// eventList is not required (if provided it is ignored and not proxy-sent).
	announcementPublished := params.Announcement != nil && *params.Announcement != ""
	if announcementPublished {
		if params.EventList == nil || len(*params.EventList) != 1 {
			logger.Debugf("%s UpdateChannel - publishing/editing an announcement requires exactly 1 author-signed event in eventList", constants.LogPrefixService)
			return nil, xerror.RequestParamsFormatError
		}
		// The event is relayed as is (NotifyAnnouncementPublished), so it must be the caller's own channel message for this
		// channel: same rule as InviteMembers' eventList. Without it an admin could relay an event someone else signed
		// (or one of another kind / for another channel) as the announcement event. The relay verifies the signature.
		if ok, reason := isOwnAnnouncementEvent((*params.EventList)[0], callerPubkey, channelID); !ok {
			suspiciousRequests.Warnf(logger, "%s UpdateChannel - announcement event rejected: %s (channel=%s)",
				constants.LogPrefixService, reason, channelID)
			return nil, xerror.RequestParamsValidateError
		}
	}

	// The audit payload is serialized before the transaction (to avoid the rollback cost of a marshal failure inside the transaction).
	payloadBytes, err := json.Marshal(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("UpdateChannel - failed to serialize audit payload: %w", err))
	}

	// Full common validation inside the business transaction: locked liveness check -> permission check -> UPDATE + audit (shared flow,
	// same definition as addAdmins / removeAdmins; the FOR UPDATE row lock eliminates TOCTOU).
	auditChannelID := channelID
	// Pre-resolve the gray-text username before the transaction (only the PublishSync external IO remains inside the lock).
	names := s.nameResolver.ResolveNames(apiCtx, []string{callerPubkey})
	// A1 (adds allMuted): 5 change flags (comparing the values before and after UPDATE inside the transaction);
	// the Switchboard / Relay channels derive the wire by flag (see the comments of sbnotifier.ChannelUpdateFlags /
	// relaynotifier.ChannelUpdateFlags).
	nameChanged := false
	descriptionChanged := false
	avatarChanged := false
	announcementChanged := false
	allMutedChanged := false
	searchableChanged := false
	err = s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Common in-transaction validation (locked liveness check + role >= admin)
		ch, _, e := LoadActiveChannelAndRequireRole(apiCtx, tx, channelID, callerPubkey, adminTraitLevel, s.channelRepo)
		if e != nil {
			logger.Debugf("%s UpdateChannel - channel liveness / permission check failed: %v", constants.LogPrefixService, e)
			// API-002 dual-flow keying: AllMuted set = mute-all flow (generic no-permission entry),
			// otherwise = edit channel info flow (the "no longer an admin" entry); 7603 is registered in neither flow, so it stays a bare instance.
			permErr := xerror.PermissionDeniedNoLongerAdmin
			if params.AllMuted != nil {
				permErr = xerror.PermissionDeniedGeneric
			}
			return RemapChannelRoleErr(e, xerror.ChannelNotFound, permErr)
		}

		// Build the partial update (only the columns present) + updated_at
		fields := map[string]any{"updated_at": time.Now()}
		if params.Name != nil {
			fields["name"] = *params.Name
			nameChanged = *params.Name != ch.Name // counts as a change only if the before/after values differ
			// renaming recomputes the AlphabeticIndex sort key / group
			nameRomaji, nameGroup := alphabetic.Convert(*params.Name)
			fields["name_romaji"] = nameRomaji
			fields["name_group"] = nameGroup
		}
		if params.Description != nil {
			fields["description"] = *params.Description
			descriptionChanged = *params.Description != ch.Description
		}
		if params.Avatar != nil {
			fields["avatar_url"] = *params.Avatar
			avatarChanged = *params.Avatar != ch.AvatarURL
		}
		if params.Announcement != nil {
			fields["announcement"] = *params.Announcement
			announcementChanged = *params.Announcement != ch.Announcement
		}
		// publicSearchEnabled -> is_searchable (public search setting merged into this endpoint); a pure toggle with no gray-text event,
		// but the change must be synced across devices via Switchboard updateMetadata.
		if params.PublicSearchEnabled != nil {
			fields["is_searchable"] = *params.PublicSearchEnabled
			searchableChanged = *params.PublicSearchEnabled != ch.IsSearchable // counts as a change only if the before/after values differ
		}
		// allMuted -> is_muted (mute-all setting entry merged into this endpoint); on change, derives the
		// channelMuteAllEnabled / channelMuteAllDisabled gray text.
		if params.AllMuted != nil {
			fields["is_muted"] = *params.AllMuted
			allMutedChanged = *params.AllMuted != ch.IsMuted
		}

		// UPDATE channels
		if e := s.channelRepo.UpdateChannelFieldsTx(tx, channelID, fields); e != nil {
			return e
		}
		// INSERT channel_audit_logs
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathUpdateChannel,
			Payload:        datatypes.JSON(payloadBytes),
		}
		if e := s.channelRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}

		// ===== Relay gray text + announcement proxy-send (synchronous delivery inside the transaction, rollback on failure) =====
		// After the frontend receives the Switchboard notification it pulls the gray text / announcement from the relay, so it must be atomically consistent with the business write.
		flagsRelay := relaynotifier.ChannelUpdateFlags{
			NameChanged:        nameChanged,
			DescriptionChanged: descriptionChanged,
			AvatarChanged:      avatarChanged,
			AllMutedChanged:    allMutedChanged,
		}
		// New-value definition: NameChanged uses the updated channel name; AllMutedChanged uses the updated mute-all state.
		newName := ch.Name
		if params.Name != nil {
			newName = *params.Name
		}
		newAllMuted := ch.IsMuted
		if params.AllMuted != nil {
			newAllMuted = *params.AllMuted
		}
		if nameChanged || descriptionChanged || avatarChanged || announcementChanged || allMutedChanged {
			if e := s.relayNotifier.NotifyChannelUpdated(apiCtx, callerPubkey, channelID, newName, newAllMuted, flagsRelay, names); e != nil {
				return e
			}
		}
		// When publishing/editing an announcement, proxy-send the author-signed event (independent of the change gate; still proxy-sent when the same text is re-sent).
		if announcementPublished {
			if e := s.relayNotifier.NotifyAnnouncementPublished(apiCtx, callerPubkey, channelID, (*params.EventList)[0]); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		if xerror.IsBusiness(err) {
			return nil, err
		}
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("UpdateChannel - business transaction failed: %w", err))
	}

	// ===== Assemble the response (memberList = owner + all admins) =====
	result, err := s.assembleChannelWithRoleMembers(apiCtx, channelID)
	if err != nil {
		return nil, err
	}

	// ===== Push after the transaction commits (triggered separately per channel; failure does not roll back the committed transaction) =====
	// The ChannelUpdateFlags structs of the two packages are literally identical (duck typing), so instances are built separately.
	flagsSb := sbnotifier.ChannelUpdateFlags{
		NameChanged:         nameChanged,
		DescriptionChanged:  descriptionChanged,
		AvatarChanged:       avatarChanged,
		AnnouncementChanged: announcementChanged,
		AllMutedChanged:     allMutedChanged,
	}
	// Switchboard push trigger gate: triggers only if any field actually changed ("any field changed" rule;
	// a same-value mute-all setting is idempotent, no push). A same-value submission (all flags false) is still persisted and refreshes
	// updated_at, but no updateMetadata is sent; the announcement proxy-send is not behind this gate (proxy-sent even if the value is the same, see above).
	// searchableChanged is included in this gate (the public search setting syncs across devices via updateMetadata);
	// but public search has no gray text, so it is not included in the Relay gray-text gate above (inlined at line 480).
	anyChanged := nameChanged || descriptionChanged || avatarChanged || announcementChanged || allMutedChanged || searchableChanged
	// Relay gray text / announcement proxy-send was already delivered synchronously inside the transaction (rollback on failure); here, only after the transaction commits,
	// a Switchboard notification is sent to make the frontend refresh (best-effort, failure does not roll back the committed transaction).
	if anyChanged {
		// Switchboard channel: a single updateMetadata event (audience = all channel members).
		if pErr := s.sbNotifier.NotifyChannelUpdated(apiCtx, callerPubkey, result, flagsSb); pErr != nil {
			logger.Debugf("%s UpdateChannel - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}
	return result, nil
}

// assembleChannelWithRoleMembers reads back and assembles a Channel: metadata + memberList (owner + all admins).
func (s *Channel) assembleChannelWithRoleMembers(
	apiCtx *apicontext.ApiContext,
	channelID string,
) (*res.Channel, error) {
	ch, err := s.channelRepo.GetChannelByID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannelWithRoleMembers - failed to read back channel: %w", err))
	}
	if ch == nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, errors.New("assembleChannelWithRoleMembers - channel not found on read-back"))
	}

	memberCount, err := s.channelRepo.CountActiveMembers(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannelWithRoleMembers - memberCount derivation failed: %w", err))
	}

	linkCode, err := s.channelRepo.GetLinkCodeByChannelID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannelWithRoleMembers - failed to read back linkCode: %w", err))
	}

	traits, err := s.channelRepo.ListOwnerAdminTraits(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannelWithRoleMembers - owner/admin trait query failed: %w", err))
	}

	buf := make([]sortableMember, 0, len(traits))
	for _, tr := range traits {
		m, e := s.channelRepo.GetMember(apiCtx, channelID, tr.Pubkey)
		if e != nil {
			return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("assembleChannelWithRoleMembers - failed to read back members: %w", e))
		}
		if m == nil {
			continue // trait exists but the member row is missing (abnormal): skip, do not block the response
		}
		buf = append(buf, sortableMember{
			member: res.ChannelMember{
				ChannelId: channelID,
				Pubkey:    m.Pubkey,
				Role:      tr.TraitType,
				IsHidden:  m.IsHidden,
				JoinedAt:  m.JoinedAt.UnixMilli(),
				Alias:     m.Alias,
				UpdatedAt: m.UpdatedAt.UnixMilli(),
			},
			aliasRomaji: m.AliasRomaji,
			aliasGroup:  m.AliasGroup,
		})
	}
	// the memberList sort definition follows API-024 - keep the role segment order + AlphabeticIndex within the segment
	// (same definition as assembleChannel; this path has only owner+admin and no caller UI lang input -> no pin layer).
	memberList := finalizeMemberList(apiCtx, s.db, buf)

	return &res.Channel{
		Metadata: res.ChannelMetadata{
			ChannelId:           ch.ID,
			Name:                ch.Name,
			Description:         ch.Description,
			Avatar:              ch.AvatarURL,
			Announcement:        ch.Announcement,
			MemberCount:         memberCount,
			PublicSearchEnabled: ch.IsSearchable,
			AllMuted:            ch.IsMuted,
			Disbanded:           ch.DeletedAt != nil,
			CreatedAt:           ch.CreatedAt.UnixMilli(),
			UpdatedAt:           ch.UpdatedAt.UnixMilli(),
			LinkCode:            linkCode,
		},
		MemberList: memberList,
	}, nil
}

// GetChannelMetadata gets channel metadata (API-034).
//
// A metadata-only endpoint: returns only metadata and no memberList, for the "refresh before joining" scenario.
// The flow is purely read-only (no transaction, no audit, no push): (1) GetActiveChannelByID liveness check
// -> not found / dissolved returns ChannelNotFound(7603) (2) CountActiveMembers derives memberCount
// (3) GetLinkCodeByChannelID gets the active linkCode (4) buildChannelMetadata assembles.
//
// Membership is not required (non-members can also query), and the blacklist is not checked (join permission is decided by API-011).
// hemostasis fix (LinkGuard switch, off = current behavior): non-members do not get linkCode; for a private channel, non-members
// get only the minimal fields; when a member pulls it, an invite code that is about to expire is automatically rotated.
func (s *Channel) GetChannelMetadata(
	apiCtx *apicontext.ApiContext,
	channelID, callerPubkey string,
) (*res.GetChannelData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s GetChannelMetadata - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	ch, err := s.channelRepo.GetActiveChannelByID(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("GetChannelMetadata - liveness query failed: %w", err))
	}
	if ch == nil {
		logger.Debugf("%s GetChannelMetadata - channel does not exist or is dissolved: %s", constants.LogPrefixService, channelID)
		return nil, xerror.ChannelNotFound
	}

	// hemostasis fix: distinguish member / non-member (skipped when linkGuard is nil or all switches are off, same behavior as current).
	isMember := true
	if s.linkGuard.hideLinkCodeForNonMember() || s.linkGuard.minimalPrivateForNonMember() || s.linkGuard.ttlEnabled() {
		m, mErr := s.channelRepo.GetMember(apiCtx, channelID, callerPubkey)
		if mErr != nil {
			return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("GetChannelMetadata - membership check failed: %w", mErr))
		}
		isMember = m != nil && m.LeftAt == nil
	}
	// A member fetching metadata = the path where a member fetches linkCode: when the code is about to expire / has expired, rotate to a new code first (bump updated_at), then read back.
	if isMember && s.linkGuard.RefreshChannels(apiCtx, []string{channelID}) > 0 {
		if fresh, e := s.channelRepo.GetActiveChannelByID(apiCtx, channelID); e == nil && fresh != nil {
			ch = fresh
		}
	}

	memberCount, err := s.channelRepo.CountActiveMembers(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("GetChannelMetadata - memberCount derivation failed: %w", err))
	}

	// Private channel + non-member: give only the minimal fields (same definition as preview; the join page entered via QR / channelId deep link can still be displayed).
	if !isMember && !ch.IsSearchable && s.linkGuard.minimalPrivateForNonMember() {
		return &res.GetChannelData{Metadata: minimalChannelMetadata(ch, memberCount)}, nil
	}

	linkCode := ""
	if isMember || !s.linkGuard.hideLinkCodeForNonMember() {
		linkCode, err = s.channelRepo.GetLinkCodeByChannelID(apiCtx, channelID)
		if err != nil {
			return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("GetChannelMetadata - failed to read back linkCode: %w", err))
		}
	}

	return &res.GetChannelData{
		Metadata: buildChannelMetadata(ch, memberCount, linkCode),
	}, nil
}

// AttachLinkGuard injects the hemostasis component into the read-path service (fx.Invoke; does not change existing constructor signatures).
func AttachLinkGuard(c *Channel, p *Preference, g *LinkGuard) {
	c.linkGuard = g
	p.linkGuard = g
}

// DisbandChannel dissolves a channel (API-009). owner-only; idempotent: a repeated request on an already-dissolved channel returns SUCCESS.
//
// callerPubkey is extracted by the controller from the Pubkey header, validated for presence, and passed in.
// All inside the business transaction (steps, 1-based):
//   - 1  extended liveness check: LoadChannelWithLockTx reads channels with a lock (**without** the
//     deleted_at IS NULL filter) -> physically nonexistent returns 7603; already dissolved (deleted_at non-empty)
//     returns idempotent SUCCESS (no writes 2/3/4/5, no push); if not dissolved, validate owner
//     (trait_level=0 strictly equal; admin/member/non-member -> 7604)
//   - 2  soft-delete channels (DisbandChannelTx, with the deleted_at IS NULL guard)
//   - 3  invalidate all active invite links (RevokeAllInviteLinksByChannelIDTx)
//   - 4  terminate in-progress transfers (ExpireAllPendingByChannelIDTx; rows=0 is not an error)
//   - 5  write audit (payload={}, DELETE has no body)
//
// After the transaction commits, push on two channels: Switchboard (updateMetadata disbanded=true to all members) + Relay
// (channelDissolved gray text, a single event p=channelID); failures are only logged and do not roll back the committed transaction.
func (s *Channel) DisbandChannel(
	apiCtx *apicontext.ApiContext,
	channelID, callerPubkey string,
) (*res.GetChannelData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s DisbandChannel - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	now := time.Now()
	// DELETE has no body: the audit payload is written as an empty JSON object placeholder (compatible with the datatypes.JSON NOT NULL constraint).
	emptyPayload := datatypes.JSON([]byte("{}"))
	// Pre-resolve the gray-text username before the transaction (only the PublishSync external IO remains inside the lock).
	names := s.nameResolver.ResolveNames(apiCtx, []string{callerPubkey})

	var alreadyDisbanded bool
	var redDots []noticeRedDot
	// Dissolved-state metadata snapshot: built inside the transaction from the ch loaded under lock in step 1 (avoiding the window of
	// querying after commit, where a failed query could no longer be rolled back; aligned with the precedent of InviteMembers computing the snapshot inside the transaction).
	var metadata res.ChannelMetadata
	err := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// ===== Step 1: extended liveness check (does not call LoadActiveChannelAndRequireRole) =====
		ch, e := s.channelRepo.LoadChannelWithLockTx(tx, channelID)
		if e != nil {
			return e
		}
		if ch == nil {
			// Physically nonexistent -> the shared ChannelNotFound(7603).
			return xerror.ChannelNotFound
		}
		if ch.DeletedAt != nil {
			// Already dissolved -> idempotent SUCCESS: do not write steps 2/3/4/5, do not send pushes.
			// Still returns the dissolved-state metadata snapshot (ch is already the dissolved row, and disbanded is derived true from DeletedAt).
			alreadyDisbanded = true
			metadata = buildChannelMetadata(ch, 0, "")
			return nil
		}
		// owner check (trait_level=0 strictly equal; admin/member/non-member -> 7604).
		role, e := s.channelRepo.GetRoleTraitTx(tx, channelID, callerPubkey)
		if e != nil {
			return e
		}
		if role == nil || role.TraitLevel == nil || *role.TraitLevel > ownerTraitLevel {
			return xerror.PermissionDeniedGeneric // dissolve is owner-only: generic no-permission error
		}

		// ===== Step 2: soft-delete channels (with the deleted_at IS NULL guard) =====
		if _, e := s.channelRepo.DisbandChannelTx(tx, channelID, now); e != nil {
			return e
		}
		// ===== Step 3: invalidate all active invite links =====
		if e := s.channelRepo.RevokeAllInviteLinksByChannelIDTx(tx, channelID); e != nil {
			return e
		}
		// ===== Step 4: terminate in-progress transfers (rows=0, i.e. no pending, is not an error) =====
		// First fetch the pending list with a lock (to get applyId for advancing notification status), then set them all to expired in batch.
		pendings, e := s.transferRepo.ListPendingByChannelForUpdateTx(tx, channelID)
		if e != nil {
			return e
		}
		if _, e := s.transferRepo.ExpireAllPendingByChannelIDTx(tx, channelID, now); e != nil {
			return e
		}
		// For pending transfers terminated by the dissolve, the notifications on both sides are advanced to expired in sync (
		// consistent with the expired status actually settled in transfer record step 4).
		nowMs := now.UnixMilli()
		seen := make(map[string]struct{}, len(pendings)*2)
		var noticePubkeys []string
		for _, p := range pendings {
			if e := updateOwnerTransferNoticeStatusTx(tx, s.notifRepo, p.TransferID,
				[]string{p.ToPubkey, p.FromPubkey}, modelgorm.TransferStatusExpired, nowMs); e != nil {
				return e
			}
			for _, pk := range []string{p.ToPubkey, p.FromPubkey} {
				if _, ok := seen[pk]; !ok {
					seen[pk] = struct{}{}
					noticePubkeys = append(noticePubkeys, pk)
				}
			}
		}
		if len(noticePubkeys) > 0 {
			dots, e := collectNoticeRedDotTx(tx, s.notifRepo, noticePubkeys)
			if e != nil {
				return e
			}
			redDots = dots
		}
		// ===== Step 5: audit (payload={}) =====
		auditChannelID := channelID
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathDisbandChannel,
			Payload:        emptyPayload,
		}
		if e := s.channelRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}
		// Build the dissolved-state metadata snapshot inside the transaction: sync the dissolve fields of ch in memory (deleted_at/updated_at
		// use the now of step 2, consistent with what is persisted in the DB); memberCount=0 / linkCode="" are the dissolved-state convention values
		// (per the API ChannelMetadata schema "should be 0 after dissolution" / "empty when dissolved", not relying on a physical COUNT).
		ch.DeletedAt = &now
		ch.UpdatedAt = now
		metadata = buildChannelMetadata(ch, 0, "")

		// ===== Relay gray text (synchronous delivery inside the transaction, rollback on failure; channelDissolved) =====
		// channelDissolved is a single event p=channelID; after the frontend receives the Switchboard notification it pulls from the relay,
		// so it must be atomically consistent with the soft delete. The alreadyDisbanded idempotent path already returned early above and does not get here.
		if e := s.relayNotifier.NotifyChannelDisbanded(apiCtx, callerPubkey, channelID, names); e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		if xerror.IsBusiness(err) {
			return nil, err
		}
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("DisbandChannel - business transaction failed: %w", err))
	}

	if !alreadyDisbanded {
		membershipChanged(s.subscriptions, nil, channelID)
	}

	// metadata was already built inside the transaction from the ch loaded under lock (metadata-only, reusing GetChannelResponseData).
	data := &res.GetChannelData{Metadata: metadata}

	// Idempotent already-dissolved path: returns the metadata snapshot, does not trigger any push.
	if alreadyDisbanded {
		return data, nil
	}

	// ===== Push after the transaction commits (triggered separately per channel; failure does not roll back the committed transaction) =====
	// The push reuses the same metadata snapshot (disbanded=true, memberCount=0), consistent with the response body definition.
	s.dispatchDisbandPush(apiCtx, channelID, callerPubkey, &metadata)
	// Red-dot snapshot push: for transfers terminated by the dissolve, the notifications on both sides are already set to expired, so push the red dot.
	pushNoticeRedDots(apiCtx, s.notifNotifier, now.UnixMilli(), redDots)
	return data, nil
}

// dispatchDisbandPush pushes the dissolve snapshot on two channels after the dissolve transaction commits.
//
// Switchboard: updateMetadata (disbanded=true, memberCount=0, to all members); Relay: channelDissolved
// gray text (per member). metadata is built by the caller (the same snapshot as the response body; dissolved-state convention memberCount=0, linkCode empty),
// push failures are only logged and do not roll back the committed transaction.
func (s *Channel) dispatchDisbandPush(apiCtx *apicontext.ApiContext, channelID, callerPubkey string, metadata *res.ChannelMetadata) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// the Relay channelDissolved gray text was already delivered synchronously inside the transaction (rollback on failure); here, only after the
	// transaction commits, a Switchboard notification is sent to make the frontend refresh (best-effort, failure does not roll back the committed transaction).
	if pErr := s.sbNotifier.NotifyChannelDisbanded(apiCtx, callerPubkey, channelID, metadata); pErr != nil {
		logger.Debugf("%s dispatchDisbandPush - Switchboard push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
	}
}

// createSearchable is the value of is_searchable when creating a channel (CX-D6).
// Not passed (nil) -> true (the default); passed -> use the passed value.
func createSearchable(p *bool) bool {
	if p == nil {
		return true
	}
	return *p
}

// announcementEventKind is the kind of the announcement change event: a channel message (kind 4001) whose first "p"
// tag is the channel ID, as the clients build it.
const announcementEventKind = 4001

// isOwnAnnouncementEvent reports whether ev is a channel message for channelID signed by the caller. reason is for the
// log only (no user content).
func isOwnAnnouncementEvent(ev req.NostrEvent, callerPubkey, channelID string) (bool, string) {
	if ev.Pubkey != callerPubkey {
		return false, "event not signed by the caller"
	}
	if ev.Kind != announcementEventKind {
		return false, fmt.Sprintf("kind %d not allowed", ev.Kind)
	}
	for _, t := range ev.Tags {
		if len(t) >= 2 && t[0] == "p" {
			if t[1] == channelID {
				return true, ""
			}
			return false, "first p tag is not this channel"
		}
	}
	return false, "missing p tag"
}
