package constants

// push_constants.go -- constants for mobile push (delivered via the push server).
//
// Fixed push server request values + notification content keys for the channel transfer pushes.
// One push per transfer outcome: invitation, accepted, declined, expired (see the content keys below).

// ===== Fixed push server request values (channel owner transfer push) =====
//
// Channel transfer Push uses chatType=13 (channel notification; tapping jumps to the channel notification page), msgType=0 (channel
// notification-type system Push; the client does not parse it by chat message type).
//
// Note: chatType=12 is reserved for channel message reminders; transfer notifications use 13, do not mix them up.
const (
	ChannelTransferPushChatType = 13
	ChannelTransferPushMsgType  = 0
)

// ===== Fixed values for the channel card DM push =====
//
// When the invitee has enabled "my permission is required before being pulled into a channel", the DM Push sent after the channel card DM event is sent on their behalf:
// msgType=18 (channel card message), chatType=1 (DM). Distinct from the 13/0 of transfers, do not mix them up.
const (
	ChannelInviteCardPushMsgType  = 18
	ChannelInviteCardPushChatType = 1
)

// ===== Channel owner transfer push notification content keys =====
//
// The content field delivers the key directly, and the push server renders plain text in the recipient's device language (the channel service
// has no source for the recipient's language; multilingual copy is maintained by the push server / app i18n).
const (
	// ChannelTransferPendingPushKey: the transferee receives a transfer invitation.
	ChannelTransferPendingPushKey = "channel_transfer_ownership_pending_push_content"
	// ChannelTransferSuccessPushKey: transfer succeeded (original owner side).
	ChannelTransferSuccessPushKey = "channel_transfer_ownership_success_push_content"
	// ChannelTransferDeclinedPushKey: the transferee declined (original owner side).
	ChannelTransferDeclinedPushKey = "channel_transfer_ownership_invitation_declined_push_content"
	// ChannelTransferExpiredPushKey: transfer invalidated/expired (original owner side).
	ChannelTransferExpiredPushKey = "channel_transfer_ownership_invitation_expired_push_content"
)
