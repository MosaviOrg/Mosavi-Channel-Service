package switchboard

import (
	"context"
	"errors"
	"testing"
	"time"

	gosb "github.com/MosaviOrg/Mosavi-Go-Common/switchboard"
	"gorm.io/gorm"

	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// fakeTransferRepoForPresence is a hand-written ChannelTransferRepository stub (EVENT-001 unit test;
// only ListActivePendingByPubkey is reached by OnPresence; the rest are empty shells satisfying the interface).
type fakeTransferRepoForPresence struct {
	rows []*modelgorm.ChannelTransfer
	err  error

	gotPubkey string
	callCount int
}

func (f *fakeTransferRepoForPresence) ListActivePendingByPubkey(_ *apicontext.ApiContext, pubkey string, _ time.Time) ([]*modelgorm.ChannelTransfer, error) {
	f.callCount++
	f.gotPubkey = pubkey
	return f.rows, f.err
}

func (f *fakeTransferRepoForPresence) GetByTransferIDForUpdateTx(_ *gorm.DB, _, _ string) (*modelgorm.ChannelTransfer, error) {
	return nil, nil
}
func (f *fakeTransferRepoForPresence) UpdateStatusFromPendingTx(_ *gorm.DB, _ int64, _ string) (int64, error) {
	return 0, nil
}
func (f *fakeTransferRepoForPresence) ExpireIfPendingTx(_ *gorm.DB, _ int64) (int64, error) {
	return 0, nil
}
func (f *fakeTransferRepoForPresence) ListPendingByChannelForUpdateTx(_ *gorm.DB, _ string) ([]*modelgorm.ChannelTransfer, error) {
	return nil, nil
}
func (f *fakeTransferRepoForPresence) CreateTx(_ *gorm.DB, _ *modelgorm.ChannelTransfer) error {
	return nil
}
func (f *fakeTransferRepoForPresence) ExpireAllPendingByChannelIDTx(_ *gorm.DB, _ string, _ time.Time) (int64, error) {
	return 0, nil
}
func (f *fakeTransferRepoForPresence) ListExpiredPending(_ *apicontext.ApiContext, _ time.Time, _ int) ([]*modelgorm.ChannelTransfer, error) {
	return nil, nil
}

var _ repo.ChannelTransferRepository = (*fakeTransferRepoForPresence)(nil)

// spyResendNotifier records ResendPendingTransfer calls; the other ChannelNotifier methods are empty shells.
type spyResendNotifier struct {
	calls []resendCall
}

type resendCall struct {
	transfer     *res.ApplyChangeOwnerResponseData
	targetPubkey string
}

func (s *spyResendNotifier) ResendPendingTransfer(_ *apicontext.ApiContext, transfer *res.ApplyChangeOwnerResponseData, targetPubkey string) error {
	s.calls = append(s.calls, resendCall{transfer: transfer, targetPubkey: targetPubkey})
	return nil
}
func (s *spyResendNotifier) NotifyChannelCreated(_ *apicontext.ApiContext, _ string, _ *res.Channel) error {
	return nil
}
func (s *spyResendNotifier) NotifyChannelUpdated(_ *apicontext.ApiContext, _ string, _ *res.Channel, _ ChannelUpdateFlags) error {
	return nil
}
func (s *spyResendNotifier) NotifyOwnerTransferred(_ *apicontext.ApiContext, _ *res.ApplyChangeOwnerResponseData, _ string, _ []res.ChannelMember, _ []string) error {
	return nil
}
func (s *spyResendNotifier) NotifyChannelDisbanded(_ *apicontext.ApiContext, _, _ string, _ *res.ChannelMetadata) error {
	return nil
}

var _ ChannelNotifier = (*spyResendNotifier)(nil)

func pendingRow(id int64, transferID, channelID, from, to string, expiresAt time.Time) *modelgorm.ChannelTransfer {
	return &modelgorm.ChannelTransfer{
		ID:         id,
		TransferID: transferID,
		ChannelID:  channelID,
		FromPubkey: from,
		ToPubkey:   to,
		Status:     modelgorm.TransferStatusPending,
		ExpiresAt:  expiresAt,
	}
}

func newPresenceCallbacks(rows []*modelgorm.ChannelTransfer, err error) (*callbacks, *fakeTransferRepoForPresence, *spyResendNotifier) {
	tr := &fakeTransferRepoForPresence{rows: rows, err: err}
	spy := &spyResendNotifier{}
	return &callbacks{transferRepo: tr, channelNotifier: spy}, tr, spy
}

// online hits multiple rows -> ResendPendingTransfer one by one, the audience is always ev.Pubkey, payload=pending.
func TestOnPresence_Online_ResendsAllPendingToConnectingPubkey(t *testing.T) {
	const receiver = "receiverpubkey"
	exp := time.Now().Add(48 * time.Hour)
	rows := []*modelgorm.ChannelTransfer{
		pendingRow(1, "apply-1", "chan-1", "ownerA", receiver, exp),
		pendingRow(2, "apply-2", "chan-2", "ownerB", receiver, exp),
	}
	cb, tr, spy := newPresenceCallbacks(rows, nil)

	if err := cb.OnPresence(context.Background(), gosb.PresenceEvent{Event: "online", Pubkey: receiver}); err != nil {
		t.Fatalf("OnPresence returned error: %v", err)
	}

	if tr.callCount != 1 || tr.gotPubkey != receiver {
		t.Fatalf("expected queried pubkey (%d,%q), got (%d,%q)", 1, receiver, tr.callCount, tr.gotPubkey)
	}
	if len(spy.calls) != 2 {
		t.Fatalf("expected 2 resends, got %d", len(spy.calls))
	}
	for i, c := range spy.calls {
		if c.targetPubkey != receiver {
			t.Errorf("entry %d: expected audience %q, got %q (must only push to the user coming online)", i, receiver, c.targetPubkey)
		}
		if c.transfer.Status != modelgorm.TransferStatusPending {
			t.Errorf("expected status pending for entry %d, got %q", i, c.transfer.Status)
		}
		if c.transfer.ExpiredAt != exp.UnixMilli() {
			t.Errorf("entry %d: expected expiredAt %d, got %d", i, exp.UnixMilli(), c.transfer.ExpiredAt)
		}
	}
	if spy.calls[0].transfer.ApplyId != "apply-1" || spy.calls[1].transfer.ApplyId != "apply-2" {
		t.Errorf("applyId mapping is wrong: %q / %q", spy.calls[0].transfer.ApplyId, spy.calls[1].transfer.ApplyId)
	}
}

// An offline event does not trigger a query/resend.
func TestOnPresence_Offline_NoOp(t *testing.T) {
	cb, tr, spy := newPresenceCallbacks(nil, nil)
	if err := cb.OnPresence(context.Background(), gosb.PresenceEvent{Event: "offline", Pubkey: "x"}); err != nil {
		t.Fatalf("OnPresence returned error: %v", err)
	}
	if tr.callCount != 0 || len(spy.calls) != 0 {
		t.Fatalf("offline should not trigger a query/resend, got query=%d resend=%d", tr.callCount, len(spy.calls))
	}
}

// An empty pubkey does not trigger.
func TestOnPresence_EmptyPubkey_NoOp(t *testing.T) {
	cb, tr, spy := newPresenceCallbacks(nil, nil)
	if err := cb.OnPresence(context.Background(), gosb.PresenceEvent{Event: "online", Pubkey: ""}); err != nil {
		t.Fatalf("OnPresence returned error: %v", err)
	}
	if tr.callCount != 0 || len(spy.calls) != 0 {
		t.Fatalf("an empty pubkey should not trigger, got query=%d resend=%d", tr.callCount, len(spy.calls))
	}
}

// Query failure: returns nil (not RetryableError), no resend, no panic.
func TestOnPresence_QueryError_ReturnsNilNoResend(t *testing.T) {
	cb, _, spy := newPresenceCallbacks(nil, errors.New("db down"))
	if err := cb.OnPresence(context.Background(), gosb.PresenceEvent{Event: "online", Pubkey: "receiver"}); err != nil {
		t.Fatalf("a query failure should return nil (avoid retry pile-up), got %v", err)
	}
	if len(spy.calls) != 0 {
		t.Fatalf("a query failure should not resend, got %d", len(spy.calls))
	}
}

// No candidates: no resend.
func TestOnPresence_NoCandidates_NoResend(t *testing.T) {
	cb, tr, spy := newPresenceCallbacks(nil, nil)
	if err := cb.OnPresence(context.Background(), gosb.PresenceEvent{Event: "online", Pubkey: "receiver"}); err != nil {
		t.Fatalf("OnPresence returned error: %v", err)
	}
	if tr.callCount != 1 {
		t.Fatalf("expected exactly one query, got %d", tr.callCount)
	}
	if len(spy.calls) != 0 {
		t.Fatalf("no candidates should not resend, got %d", len(spy.calls))
	}
}
