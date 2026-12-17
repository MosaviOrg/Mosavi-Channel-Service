package push

import (
	"context"
	"fmt"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
)

// inviteCardPushNotifier is the HTTP implementation of InviteCardPushNotifier.
type inviteCardPushNotifier struct {
	sender PushSender
}

// NewInviteCardPushNotifier constructs the channel card private-chat Push Notifier.
//
// Production wiring injects *internal/pkg/push.Client via fx as the PushSender; in ita tests a spy is injected via
// fx.Decorate to assert at the InviteCardPushNotifier layer.
func NewInviteCardPushNotifier(sender PushSender) InviteCardPushNotifier {
	return &inviteCardPushNotifier{sender: sender}
}

// NotifyInviteCard builds the channel-card DM push body and delivers it asynchronously (goroutine + independent timeout; failures are only log.Warn).
//
// It goes through the push server DM endpoint /pushMessage (handleDM): the recipient (the invitee) is routed via body.ChatID
// (chatType=1 treats chatId as the recipient); the header senderPubkey / username are the inviter; content is fixed empty,
// the channel card content is carried by the event. The conversation peer finally shown by the client (chatId = the inviter) is rebuilt by the push server
// handleDM from senderPubkey (dm.go), consistent with the client contract of the channel-card DM push.
// asyncSendTimeout reuses the definition in transfer_impl.go of the same package.
func (n *inviteCardPushNotifier) NotifyInviteCard(apiCtx *apicontext.ApiContext, recipientPubkey, inviterPubkey, inviterName, eventID, eventJSON string) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if recipientPubkey == "" {
		logger.Warnf("%s invite push - recipientPubkey is empty, skipping push", constants.LogPrefixService)
		return
	}

	body := pkgpush.MessageBody{
		MsgType:  constants.ChannelInviteCardPushMsgType,
		ChatType: constants.ChannelInviteCardPushChatType,
		ChatID:   recipientPubkey, // transport-layer chatId = the invitee (handleDM recipient routing)
		Username: inviterName,     // name of the private-chat peer (the inviter)
		Content:  "",              // fixed empty for the channel-card DM push; the card content is carried by the event
		EventID:  eventID,
		Event:    eventJSON,
		Members:  []any{},
	}

	// Asynchronous delivery: does not block the API response; uses an independent ctx (the request ctx is canceled after the response).
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Recovered(fmt.Sprintf("%s invite push - async dispatch (to=%s, inviter=%s)",
					constants.LogPrefixService, logmask.Pubkey(recipientPubkey), logmask.Pubkey(inviterPubkey)), r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), asyncSendTimeout)
		defer cancel()
		// header senderPubkey=inviter; DM endpoint (chatId routes to the recipient).
		if err := n.sender.SendDMMessage(ctx, inviterPubkey, body); err != nil {
			pushServerFailures.Warnf(logger, "%s invite push - dispatch failed (to=%s, inviter=%s): %v",
				constants.LogPrefixService, logmask.Pubkey(recipientPubkey), logmask.Pubkey(inviterPubkey), err)
		}
	}()
}
