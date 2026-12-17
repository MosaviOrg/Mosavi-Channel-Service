package push

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// InviteCardPushNotifier is the push interface for the channel card private-chat Push.
//
// When the invitee has enabled "require my approval before being pulled into a channel", after the server sends the channel card DM event on their behalf it additionally sends the invitee
// a private-chat Push. It goes through the push server DM endpoint /pushMessage (handleDM): the recipient (the invitee) is routed by
// body.ChatID; username / the sender header pubkey are the inviter. The conversation peer finally shown by the client
// (= the inviter) is rebuilt by the push server from senderPubkey.
//
// Failure semantics are the same as TransferPushNotifier: asynchronous fire-and-forget after the transaction commits (goroutine + independent
// timeout), failures are only log.Warn and do not roll back the committed transaction.
type InviteCardPushNotifier interface {
	// NotifyInviteCard sends the channel-card DM push (private chat) after sending the channel card DM event on their behalf.
	//   recipientPubkey the invitee (the single p tag of the DM event, Push target / chatId routing)
	//   inviterPubkey   the inviter (header senderPubkey)
	//   inviterName     the inviter's name (username)
	//   eventID         the channel card DM event id reported by the client (eventId)
	//   eventJSON       the serialized JSON of the channel card DM event reported by the client (event)
	NotifyInviteCard(apiCtx *apicontext.ApiContext, recipientPubkey, inviterPubkey, inviterName, eventID, eventJSON string)
}
