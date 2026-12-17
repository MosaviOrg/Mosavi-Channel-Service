// Package push is the service-layer Notifier for the channel domain's mobile Push path (sent via the push server).
// service layer Notifier.
//
// Same structure as internal/service/switchboard and internal/service/relay: the service holds
// this package's Notifier interface and calls it per business event; the transport (HTTP delivery) is handled by *Client in internal/pkg/push,
// injected through the PushSender interface via duck typing (production wiring is in
// internal/service/0module.go). During ita tests a spy can be injected at the Notifier interface layer for assertions.
package push

import (
	"context"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
)

// PushSender is the minimal transport interface of the service-layer push path.
//
// Business Notifier implementations hold this interface to deliver pushes. In production fx injects *internal/pkg/push.Client
// (which implements the methods below naturally, i.e. duck typing). The interface is not defined in pkg/push, to avoid a reverse dependency.
//
//   - SendMessage: sends to PushServerPath (extra.pubkey routes to the recipient); used for transfer push.
//   - SendDMMessage: sends to the DM endpoint /pushMessage (handleDM, chatId routes to the recipient);
//     used for channel card private-chat push.
type PushSender interface {
	SendMessage(ctx context.Context, senderPubkey string, body pkgpush.MessageBody) error
	SendDMMessage(ctx context.Context, senderPubkey string, body pkgpush.MessageBody) error
}

// TransferPushNotifier is the channel transfer mobile Push notification interface (pending / accepted / rejected / expired).
//
// The audience is always a single pubkey (transferee / original owner); the recipient is routed by the pubkey inside body.Extra,
// and the sender by the HTTP header pubkey (senderPubkey = the counterpart, used by the client to show who triggered it).
// channelName is a separate field so that the Push title can display it.
//
// eventId is left empty, as in Mosavi-Group-Service: the push server does not deduplicate by eventId (it only passes it through for client locating/recall,
// per the transfer result push semantics); transfer push does not need it; exactly-once is guaranteed by the cron DB guard.
//
// Failure semantics: called after the transaction commits; implementations deliver asynchronously (goroutine + independent timeout ctx),
// failures only log.Warn and never roll back the committed transaction. Delivery is fire-and-forget,
// so the interface returns no error (the caller neither needs to nor can observe the delivery result before responding).
type TransferPushNotifier interface {
	// NotifyTransferPending: the transferee receives a transfer invitation (initiated by API-005).
	// recipient=transferee; sender=initiator (original owner).
	NotifyTransferPending(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string)
	// NotifyTransferAccepted: transfer succeeded (API-006 accept, original owner side).
	// recipient=original owner; sender=transferee.
	NotifyTransferAccepted(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string)
	// NotifyTransferRejected: rejected (API-006 reject, original owner side).
	// recipient=original owner; sender=transferee.
	NotifyTransferRejected(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string)
	// NotifyTransferExpired: expired (API-006 transferee deactivated, forced expiry, original owner side).
	// recipient=original owner; sender=transferee.
	NotifyTransferExpired(apiCtx *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string)
}
