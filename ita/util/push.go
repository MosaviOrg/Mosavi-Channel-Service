// Package util push.go provides the mobile Push channel (via the push server)
// ita test tool: TransferPushNotifierSpy implements internal/service/push.TransferPushNotifier
// interface, injected by the owner-transfer ita tests (API-005 / API-006) to observe the arguments of the transfer push calls.
//
// Design points are consistent with the Spies in switchboard.go:
//   - each interface method corresponds to one Call type + an internal calls slice
//   - publicly implements the interface NotifyXxx (write), <Kind>Snapshot (read, returns a copy), Reset (clear)
//   - an internal sync.Mutex serializes read/write, safe across goroutines (the push implementation delivers asynchronously)
//
// Usage pattern (inside the ita TestMain, replacing the real TransferPushNotifier via fx.Decorate):
//
//	var testSpyPush *util.TransferPushNotifierSpy
//	testSpyPush = &util.TransferPushNotifierSpy{}
//	app := fxapp.NewServer(
//	    fx.Decorate(func(_ pushnotifier.TransferPushNotifier) pushnotifier.TransferPushNotifier {
//	        return testSpyPush
//	    }),
//	    ...
//	)
//
// service-mock level CASEs (creating the service directly with new) can directly pass &util.TransferPushNotifierSpy{} as a placeholder / for observation.
package util

import (
	"context"
	"sync"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
	pushnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/push"
)

// TransferPushCall records the arguments of one channel transfer push call (the item number is distinguished by Kind).
type TransferPushCall struct {
	// Kind ∈ {"pending", "accepted", "rejected", "expired"}
	Kind            string
	ChannelID       string
	ChannelName     string // channelName field of the channel owner transfer push (shown in the push title)
	RecipientPubkey string
	SenderPubkey    string
}

// TransferPushNotifierSpy implements internal/service/push.TransferPushNotifier.
type TransferPushNotifierSpy struct {
	mu    sync.Mutex
	calls []TransferPushCall
}

func (s *TransferPushNotifierSpy) NotifyTransferPending(_ *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	s.record("pending", channelID, channelName, recipientPubkey, senderPubkey)
}

func (s *TransferPushNotifierSpy) NotifyTransferAccepted(_ *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	s.record("accepted", channelID, channelName, recipientPubkey, senderPubkey)
}

func (s *TransferPushNotifierSpy) NotifyTransferRejected(_ *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	s.record("rejected", channelID, channelName, recipientPubkey, senderPubkey)
}

func (s *TransferPushNotifierSpy) NotifyTransferExpired(_ *apicontext.ApiContext, channelID, channelName, recipientPubkey, senderPubkey string) {
	s.record("expired", channelID, channelName, recipientPubkey, senderPubkey)
}

func (s *TransferPushNotifierSpy) record(kind, channelID, channelName, recipientPubkey, senderPubkey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, TransferPushCall{
		Kind:            kind,
		ChannelID:       channelID,
		ChannelName:     channelName,
		RecipientPubkey: recipientPubkey,
		SenderPubkey:    senderPubkey,
	})
}

// TransferPushSnapshot returns an independent copy of all transfer push call records.
func (s *TransferPushNotifierSpy) TransferPushSnapshot() []TransferPushCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]TransferPushCall(nil), s.calls...)
}

func (s *TransferPushNotifierSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
}

// Compile-time assertion: the spy must satisfy the production interface.
var _ pushnotifier.PushSender = (*PushSenderSpy)(nil)

// PushSenderCall records one transport-layer delivery call: sender + full body + whether the DM endpoint is used.
//
// ViaDM distinguishes the transport endpoint: false=SendMessage (PushServerPath, extra.pubkey routing);
// true=SendDMMessage (/pushMessage, chatId routing). The channel card private chat Push uses the latter.
type PushSenderCall struct {
	SenderPubkey string
	Body         pkgpush.MessageBody
	ViaDM        bool
}

// PushSenderSpy implements internal/service/push.PushSender (cuts at the transport layer so that the real
// transferPushNotifier produces the real MessageBody). push.dispatch delivers asynchronously, wait with
// WaitForPushes before asserting.
type PushSenderSpy struct {
	mu    sync.Mutex
	calls []PushSenderCall
}

func (s *PushSenderSpy) SendMessage(_ context.Context, senderPubkey string, body pkgpush.MessageBody) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, PushSenderCall{SenderPubkey: senderPubkey, Body: body})
	return nil
}

// SendDMMessage records deliveries to the DM endpoint (/pushMessage, chatId routing); the channel card private chat Push goes through it.
func (s *PushSenderSpy) SendDMMessage(_ context.Context, senderPubkey string, body pkgpush.MessageBody) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, PushSenderCall{SenderPubkey: senderPubkey, Body: body, ViaDM: true})
	return nil
}

func (s *PushSenderSpy) PushSenderSnapshot() []PushSenderCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]PushSenderCall(nil), s.calls...)
}

// WaitForPushes polls until the number of captured deliveries reaches n and returns true; returns false on timeout.
func (s *PushSenderSpy) WaitForPushes(n int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		got := len(s.calls)
		s.mu.Unlock()
		if got >= n {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *PushSenderSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
}
