package switchboard

import (
	"encoding/json"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
)

// channelNotificationInner is the data.data structure of the channelNotification event
// (the ChannelNotificationInfo red-dot reset snapshot).
//
// After the watermark advances, unreadCount / hasUnread are always 0 / false; syncAt is the 13-digit millisecond timestamp at the moment of the call
// (used by the client for idempotent deduplication / order judgement); latestNoticeAt is the created_at of the latest notification, and for the empty-notification
// scenario it is fixed at 0 (the reset snapshot is still pushed to keep multi-device sync semantics, using 0 rather than omitting the field).
type channelNotificationInner struct {
	UnreadCount    int   `json:"unreadCount"`
	HasUnread      bool  `json:"hasUnread"`
	SyncAt         int64 `json:"syncAt"`
	LatestNoticeAt int64 `json:"latestNoticeAt"`
}

// notificationNotifier is the Switchboard path implementation of the NotificationNotifier interface.
//
// The audience is only the caller itself (multiple devices are routed by the SDK by pubkey); no repo is needed to fetch all channel members,
// so it holds only the SwitchboardClient.
type notificationNotifier struct {
	sb SwitchboardClient
}

// NewNotificationNotifier constructs the N-domain Switchboard path Notifier.
//
// In production, fx injects *internal/pkg/switchboard.Pusher as the SwitchboardClient;
// during ita tests fx.Decorate injects a spy that records the call arguments for assertions.
func NewNotificationNotifier(sb SwitchboardClient) NotificationNotifier {
	return &notificationNotifier{sb: sb}
}

func (n *notificationNotifier) NotifyNotificationRead(apiCtx *apicontext.ApiContext, callerPubkey string, syncAt int64, latestNoticeAt int64) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	msg := wireMessage{
		Action: "channelNotification",
		Data: channelNotificationInner{
			UnreadCount:    0,
			HasUnread:      false,
			SyncAt:         syncAt,
			LatestNoticeAt: latestNoticeAt,
		},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.notificationNotifier: marshal channelNotification wire: %w", err)
	}

	if err := n.sb.Push(apiCtx, []string{callerPubkey}, payload, ""); err != nil {
		logger.Debugf("%s NotifyNotificationRead - Switchboard Push failed (caller=%s): %v",
			constants.LogPrefixService, logmask.Pubkey(callerPubkey), err)
		return err
	}
	return nil
}

func (n *notificationNotifier) NotifyNoticeArrived(apiCtx *apicontext.ApiContext, pubkey string, unreadCount int, syncAt int64, latestNoticeAt int64) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	msg := wireMessage{
		Action: "channelNotification",
		Data: channelNotificationInner{
			UnreadCount:    unreadCount,
			HasUnread:      unreadCount > 0,
			SyncAt:         syncAt,
			LatestNoticeAt: latestNoticeAt,
		},
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("switchboard.notificationNotifier: marshal channelNotification(arrived) wire: %w", err)
	}

	if err := n.sb.Push(apiCtx, []string{pubkey}, payload, ""); err != nil {
		logger.Debugf("%s NotifyNoticeArrived - Switchboard Push failed (pubkey=%s): %v",
			constants.LogPrefixService, logmask.Pubkey(pubkey), err)
		return err
	}
	return nil
}
