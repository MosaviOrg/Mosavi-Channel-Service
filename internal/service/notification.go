package service

import (
	"encoding/json"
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
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
)

// Notification is the N-domain (notification) business use cases.
//
// Covers two use cases:
//   - channelNoticeList (API-021): a composite GET of query + watermark advance + red-dot-clearing snapshot push;
//     notifications are held per caller pubkey (user inbox), no channel membership check,
//     no audit written.
//   - deleteChannelNotices (API-022): inside DoTx soft-delete channel_notifications +
//     INSERT channel_audit_logs, a global operation; the watermark is neither read nor written.
type Notification struct {
	notificationRepo repo.NotificationRepository
	db               *infra.ChannelClient // used for DoTx cross-table transactions
	sbNotifier       sbnotifier.NotificationNotifier
	Config           model.Env
}

// NewNotificationService constructs the Notification service (fx driven; dependencies are all interfaces to ease test mocking).
func NewNotificationService(
	notificationRepo repo.NotificationRepository,
	db *infra.ChannelClient,
	sbNotifier sbnotifier.NotificationNotifier,
	cfg model.Env,
) *Notification {
	return &Notification{
		notificationRepo: notificationRepo,
		db:               db,
		sbNotifier:       sbNotifier,
		Config:           cfg,
	}
}

// notificationStatusInfo corresponds to the channel_notifications.status_info JSONB
// (content + status_info split protocol): written by UPDATE on the status-advance side,
// the read side uses status to override content.status.
type notificationStatusInfo struct {
	Status     string `json:"status"`
	ResolvedAt int64  `json:"resolvedAt"`
}

// ListChannelNotices queries the caller's notification list and advances the read watermark (API-021).
//
// Flow (API-021 channelNoticeList, steps 1-based):
//   - same transaction: 1 list SELECT (pubkey + not deleted, created_at DESC) -> 2 take the newest 1 row for the
//     watermark / push latestNoticeAt (directly take rows[0]) -> 3 compute unreadCount_pre
//     (for monitoring, not in the response) -> 4 watermark upsert (an empty notification list still upserts)
//   - after the transaction commits: push the channelNotification cleared snapshot to the caller's multiple devices (failures only Warn)
//
// The response unreadCount is fixed to 0 (post-advance semantics); notices is [] when empty.
func (s *Notification) ListChannelNotices(apiCtx *apicontext.ApiContext, callerPubkey string) (*res.ListChannelNoticesResponseData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		return nil, xerror.InvalidPubKey
	}

	nowMS := time.Now().UnixMilli()
	var (
		rawRows        []modelgorm.ChannelNotification
		latestNoticeAt int64 // stays 0 for an empty notification list
		unreadPre      int64 // unread count before the advance, for monitoring / logs, not in the response
	)

	txErr := s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Step 1: list query (newest first).
		rows, e := s.notificationRepo.ListByPubkeyTx(tx, callerPubkey)
		if e != nil {
			return e
		}

		// Step 2: take the newest 1 row (rows[0]) for the watermark last_read_notice_id + push latestNoticeAt.
		var latestNoticeID *string
		if len(rows) > 0 {
			id := rows[0].NoticeID
			latestNoticeID = &id
			latestNoticeAt = rows[0].CreatedAt
		}

		// Step 3: compute unreadCount_pre (before the advance; for monitoring). Needs the old last_read_at (no watermark row is treated as 0).
		var oldReadAt int64
		rs, e := s.notificationRepo.GetReadStatusByPubkeyTx(tx, callerPubkey)
		if e != nil {
			return e
		}
		if rs != nil {
			oldReadAt = rs.LastReadAt
		}
		cnt, e := s.notificationRepo.CountUnreadByPubkeyTx(tx, callerPubkey, oldReadAt)
		if e != nil {
			return e
		}
		unreadPre = cnt

		// Step 4: watermark upsert (for an empty list latestNoticeID=nil -> write NULL, the time anchor is still recorded).
		if e := s.notificationRepo.UpsertReadStatusTx(tx, callerPubkey, latestNoticeID, nowMS); e != nil {
			return e
		}

		rawRows = rows
		return nil
	})
	if txErr != nil {
		return nil, classifyDBError(txErr)
	}

	// Merge content + status_info into the external ChannelNotice (pure conversion outside the transaction; parse failures are classified as 7501).
	notices := make([]res.ChannelNotice, 0, len(rawRows))
	for _, row := range rawRows {
		notice, e := buildChannelNotice(row)
		if e != nil {
			logger.Warnf("%s ListChannelNotices - notification content parse failed (notice_id=%s, type=%s): %v",
				constants.LogPrefixService, row.NoticeID, row.NoticeType, e)
			return nil, xerror.InternalServerError
		}
		notices = append(notices, notice)
	}

	// owner_transfer notifications get fromName/toName filled in batch (dynamically on the read side,
	// not part of the persisted content snapshot; best-effort, left as an empty string on failure).
	s.fillTransferNoticeNames(apiCtx, notices)

	logger.Debugf("%s ListChannelNotices - caller=%s notices=%d unreadCount_pre=%d syncAt=%d latestNoticeAt=%d",
		constants.LogPrefixService, logmask.Pubkey(callerPubkey), len(notices), unreadPre, nowMS, latestNoticeAt)

	data := &res.ListChannelNoticesResponseData{
		UnreadCount: 0, // fixed to 0 after advancing the watermark
		Notices:     notices,
	}

	// After the transaction commits, push the red-dot cleared snapshot (including the empty-list case, latestNoticeAt=0; failures only Warn and do not block).
	if err := s.sbNotifier.NotifyNotificationRead(apiCtx, callerPubkey, nowMS, latestNoticeAt); err != nil {
		logger.Debugf("%s ListChannelNotices - Switchboard NotifyNotificationRead failed (caller=%s): %v",
			constants.LogPrefixService, logmask.Pubkey(callerPubkey), err)
	}

	return data, nil
}

// buildChannelNotice converts a channel_notifications row to the external ChannelNotice,
// merging status_info.status to override content.status (split protocol).
//
// In phase one the noticeType enum is only owner_transfer; an unknown type passes the raw content through as a fallback
// (when announcement / report are added later, add a branch by type).
func buildChannelNotice(row modelgorm.ChannelNotification) (res.ChannelNotice, error) {
	notice := res.ChannelNotice{
		NoticeId:   row.NoticeID,
		NoticeType: row.NoticeType,
	}

	switch row.NoticeType {
	case modelgorm.NoticeTypeOwnerTransfer:
		var content res.ChannelOwnerTransferNoticeContent
		if err := json.Unmarshal(row.Content, &content); err != nil {
			return res.ChannelNotice{}, err
		}
		// status_info.status takes priority over content.status (the latest state after status advances).
		if len(row.StatusInfo) > 0 {
			var si notificationStatusInfo
			if err := json.Unmarshal(row.StatusInfo, &si); err != nil {
				return res.ChannelNotice{}, err
			}
			if si.Status != "" {
				content.Status = si.Status
			}
		}
		notice.Content = content
	default:
		// Unreachable in phase one (the enum is unique); defensively pass the raw JSON through, to avoid swallowing new types later.
		notice.Content = json.RawMessage(row.Content)
	}
	return notice, nil
}

// fillTransferNoticeNames fills in fromName/toName of owner_transfer notifications in batch.
//
// Fallback chain (ChannelOwnerTransferNoticeContent contract):
// present and alias set -> user_profile.name -> empty string; members who left have no in-channel nickname and fall back directly to their real name.
// Best-effort: a query failure is only a Warn and the field stays an empty string, not blocking the main response (same contract as fillMemberProfiles,
// the contract allows missing profile data to return an empty string).
func (s *Notification) fillTransferNoticeNames(apiCtx *apicontext.ApiContext, notices []res.ChannelNotice) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	pairSet := make(map[repo.ChannelPubkeyPair]struct{})
	pubkeySet := make(map[string]struct{})
	for i := range notices {
		c, ok := notices[i].Content.(res.ChannelOwnerTransferNoticeContent)
		if !ok {
			continue
		}
		pairSet[repo.ChannelPubkeyPair{ChannelID: c.ChannelId, Pubkey: c.FromOwnerPubkey}] = struct{}{}
		pairSet[repo.ChannelPubkeyPair{ChannelID: c.ChannelId, Pubkey: c.ToOwnerPubkey}] = struct{}{}
		pubkeySet[c.FromOwnerPubkey] = struct{}{}
		pubkeySet[c.ToOwnerPubkey] = struct{}{}
	}
	if len(pairSet) == 0 {
		return
	}

	pairs := make([]repo.ChannelPubkeyPair, 0, len(pairSet))
	for p := range pairSet {
		pairs = append(pairs, p)
	}
	aliases, err := s.notificationRepo.ListActiveAliases(apiCtx, pairs)
	if err != nil {
		// Best-effort: an alias query failure is treated as a miss and still falls back to the real name.
		logger.Warnf("%s fillTransferNoticeNames - alias batch query failed (treated as a miss, falling back to the real name): %v",
			constants.LogPrefixService, err)
		aliases = map[repo.ChannelPubkeyPair]string{}
	}

	pubkeys := make([]string, 0, len(pubkeySet))
	for pk := range pubkeySet {
		pubkeys = append(pubkeys, pk)
	}
	profiles, err := repo.GetUserProfilesByPubkeys(apiCtx, s.db, pubkeys)
	if err != nil {
		// Best-effort: a profile query failure -> those without alias are left as an empty string (allowed by the contract).
		logger.Warnf("%s fillTransferNoticeNames - mosavi_user.user_profile query failed (name left empty): %v",
			constants.LogPrefixService, err)
		profiles = map[string]repo.UserProfileView{}
	}

	nameOf := func(channelID, pubkey string) string {
		if a, ok := aliases[repo.ChannelPubkeyPair{ChannelID: channelID, Pubkey: pubkey}]; ok {
			return a
		}
		if p, ok := profiles[pubkey]; ok {
			return p.Name
		}
		return ""
	}
	for i := range notices {
		c, ok := notices[i].Content.(res.ChannelOwnerTransferNoticeContent)
		if !ok {
			continue
		}
		c.FromName = nameOf(c.ChannelId, c.FromOwnerPubkey)
		c.ToName = nameOf(c.ChannelId, c.ToOwnerPubkey)
		notices[i].Content = c
	}
}

// DeleteChannelNotices deletes channel notifications (API-022).
//
// Mode routing: len(noticeIds)==0 clears all of the caller's undeleted notifications (mode B),
// otherwise soft-deletes the specified notifications matched (mode A). Unmatched notice_ids (someone else's / already soft-deleted / non-existent)
// are silently skipped uniformly, and deletedCount=0 also counts as success.
//
// Business transaction: UPDATE soft delete + INSERT channel_audit_logs (channel_id=NULL global operation,
// api_path="POST /v1/channels/removeNotices", payload=request body) + commit.
func (s *Notification) DeleteChannelNotices(
	apiCtx *apicontext.ApiContext,
	params req.DeleteChannelNoticesParams,
	callerPubkey string,
) (*res.DeleteChannelNoticesData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s DeleteChannelNotices - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}
	// noticeIds is a required *[]string; if missing it is intercepted by the controller parameter parsing layer (7400).
	// Defensive fallback here to avoid a nil pointer.
	if params.NoticeIds == nil {
		logger.Debugf("%s DeleteChannelNotices - noticeIds missing (defensive)", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}
	// Normalize to a non-nil slice: when the client passes [], *NoticeIds may be a nil slice; fall back uniformly to
	// an empty slice, so the audit payload serializes as [] rather than null, and takes the clear mode (mode B).
	noticeIDs := *params.NoticeIds
	if noticeIDs == nil {
		noticeIDs = []string{}
	}

	// Audit payload: the request body JSON re-serialized by DTO ({ "noticeIds": [...] }).
	payloadBytes, err := json.Marshal(map[string]any{"noticeIds": noticeIDs})
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("DeleteChannelNotices - audit payload serialization failed: %w", err))
	}

	// now_ms: server wall clock 13-digit millisecond timestamp (used as the deleted_at soft-delete timestamp).
	nowMs := time.Now().UnixMilli()

	var deletedCount int64
	err = s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		n, e := s.notificationRepo.SoftDeleteNoticesTx(tx, callerPubkey, noticeIDs, nowMs)
		if e != nil {
			return e
		}
		deletedCount = n

		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      nil, // cross-channel global operation, channel_id=NULL (as documented on the column)
			APIPath:        constants.AuditPathRemoveNotices,
			Payload:        datatypes.JSON(payloadBytes),
			// id / created_at rely on DB defaults
		}
		if e := s.notificationRepo.CreateAuditLogTx(tx, auditRow); e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		if xerror.IsBusiness(err) {
			return nil, err
		}
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("DeleteChannelNotices - business transaction failed: %w", err))
	}

	// TODO: the transaction is already committed; when deletedCount>0, push the updated red-dot
	// snapshot (unreadCount / hasUnread) to callerPubkey's multiple devices via Switchboard; the push wire format is not finalized,
	// this phase leaves it as a stub, to be implemented later. Relay is not used.

	return &res.DeleteChannelNoticesData{DeletedCount: deletedCount}, nil
}
