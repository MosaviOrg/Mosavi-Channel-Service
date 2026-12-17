package push

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
)

// asyncSendTimeout is the independent timeout of the async delivery goroutine (the request ctx is not reused, so it is not cancelled once the request ends).
const asyncSendTimeout = 30 * time.Second

// pushServerFailures rate-limits the WARN line of failed mobile-push deliveries (one per push while the push server
// is unreachable): one WARN per minute with the count held back, the rest at DEBUG.
var pushServerFailures = log.NewLimiter(time.Minute)

// transferPushNotifier is the HTTP implementation of TransferPushNotifier.
type transferPushNotifier struct {
	sender PushSender
}

// NewTransferPushNotifier constructs the channel transfer mobile Push Notifier.
//
// In production, fx injects *internal/pkg/push.Client as the PushSender; during ita tests
// a spy is injected via fx.Decorate to assert at the TransferPushNotifier layer.
func NewTransferPushNotifier(sender PushSender) TransferPushNotifier {
	return &transferPushNotifier{sender: sender}
}

func (n *transferPushNotifier) NotifyTransferPending(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	n.dispatch(apiCtx, constants.ChannelTransferPendingPushKey, channelID, channelName, recipientPubkey, senderPubkey)
}

func (n *transferPushNotifier) NotifyTransferAccepted(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	n.dispatch(apiCtx, constants.ChannelTransferSuccessPushKey, channelID, channelName, recipientPubkey, senderPubkey)
}

func (n *transferPushNotifier) NotifyTransferRejected(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	n.dispatch(apiCtx, constants.ChannelTransferDeclinedPushKey, channelID, channelName, recipientPubkey, senderPubkey)
}

func (n *transferPushNotifier) NotifyTransferExpired(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	n.dispatch(apiCtx, constants.ChannelTransferExpiredPushKey, channelID, channelName, recipientPubkey, senderPubkey)
}

// extraPayload is the inner structure of the push server body.Extra: it only carries the recipient routing pubkey.
//
// The channel owner transfer push body has no recipient field (header.pubkey=sender); the recipient pubkey is routed via extra
// (same convention as Group pushserver). Multilingual text is no longer sent along in extra: content now carries
// a content key, which the push server renders in the receiving device's language.
type extraPayload struct {
	Pubkey string `json:"pubkey"`
}

// dispatch builds the push body and delivers it asynchronously (goroutine + independent timeout; failures only log.Warn).
//
// content sends notificationKey directly (the notification content key), from which the push server
// renders plain text in the receiving device's language; channelName is a separate field so that the Push title can display it.
func (n *transferPushNotifier) dispatch(apiCtx *apicontext.ApiContext, notificationKey, channelID, channelName, recipientPubkey, senderPubkey string) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if recipientPubkey == "" {
		logger.Warnf("%s push.dispatch - recipientPubkey is empty (key=%s), skipping push", constants.LogPrefixService, notificationKey)
		return
	}

	extraBytes, err := json.Marshal(extraPayload{Pubkey: recipientPubkey})
	if err != nil {
		logger.Warnf("%s push.dispatch - extra serialization failed (key=%s): %v", constants.LogPrefixService, notificationKey, err)
		return
	}

	body := pkgpush.MessageBody{
		MsgType:     constants.ChannelTransferPushMsgType,
		ChatType:    constants.ChannelTransferPushChatType,
		ChatID:      channelID,
		ChannelName: channelName,
		Content:     notificationKey,
		Extra:       string(extraBytes),
		// EventID is left empty, as in Mosavi-Group-Service: the push server does not deduplicate by eventId (it only passes it through to the client for
		// locating/recall, per the transfer result push semantics); transfer push does not need it; exactly-once is guaranteed by the cron DB guard.
		EventID:    "",
		Members:    []any{},
		ShouldRing: false,
	}

	// Asynchronous delivery: does not block the API response; uses an independent ctx (the request ctx is canceled after the response).
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Recovered(fmt.Sprintf("%s push.dispatch - async dispatch (key=%s, channel=%s, to=%s)",
					constants.LogPrefixService, notificationKey, channelID, logmask.Pubkey(recipientPubkey)), r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), asyncSendTimeout)
		defer cancel()
		if err := n.sender.SendMessage(ctx, senderPubkey, body); err != nil {
			pushServerFailures.Warnf(logger, "%s push.dispatch - dispatch failed (key=%s, channel=%s, to=%s): %v",
				constants.LogPrefixService, notificationKey, channelID, logmask.Pubkey(recipientPubkey), err)
		}
	}()
}
