package switchboard

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// NotificationNotifier is the N-domain (notification) Switchboard path push interface (API-021 channelNoticeList).
//
// It only handles the Switchboard path: notifications are a user-private inbox behaviour ("I read my notifications"),
// not an all-channel-members event, so nothing is broadcast to Relay and there is no mobile push.
// See notification_impl.go for the implementation.
//
// Failure semantics: called after the transaction commits; a failure does not roll back the committed transaction (same convention as API-001);
// the caller only does log.Warn and does not return the error to the user.
type NotificationNotifier interface {
	// NotifyNotificationRead pushes the red-dot reset after an API-021 list query
	// (channelNotification event).
	//
	// Audience: the caller's multiple devices (the SDK routes naturally by pubkey).
	// The business side produces the payload: { action="channelNotification", data:{ unreadCount:0,
	// hasUnread:false, syncAt, latestNoticeAt } } (the outer { category, data }
	// envelope is wrapped automatically by the SDK's SendForward; the business side does not wrap it again).
	//
	// syncAt = the 13-digit millisecond timestamp at the moment of the call; latestNoticeAt = the created_at of the latest notification (13-digit
	// milliseconds), fixed at 0 when there are no notifications.
	NotifyNotificationRead(apiCtx *apicontext.ApiContext, callerPubkey string, syncAt int64, latestNoticeAt int64) error

	// NotifyNoticeArrived pushes a red-dot snapshot to a single pubkey after a notification is written / its state advances (
	// channelNotification event). Same wire as NotifyNotificationRead (action
	// channelNotification); the only difference is that unreadCount is the real-time unread count after the write (hasUnread = >0).
	//
	// Audience: that pubkey's multiple devices. The owner-transfer flow calls it once for each side (transferee + original owner).
	NotifyNoticeArrived(apiCtx *apicontext.ApiContext, pubkey string, unreadCount int, syncAt int64, latestNoticeAt int64) error
}
