package service

import (
	"errors"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
)

// fakeTxRunner is a transferTxRunner for tests: runs fn directly with a nil tx (the mock repo ignores tx),
// avoiding a real DB connection. The error returned by fn is passed through as is, simulating a transaction rollback.
type fakeTxRunner struct{}

func (fakeTxRunner) DoTx(_ *apicontext.ApiContext, fn func(tx *gorm.DB) error) error {
	return fn(nil)
}

// fakeTransferRepo is a hand-written ChannelTransferRepository stub (avoids a gomock dependency; same style as
// common_test.go). Only ListExpiredPending / ExpireIfPendingTx are called
// in sweep; the other methods are empty shells that satisfy the interface.
type fakeTransferRepo struct {
	listRows []*modelgorm.ChannelTransfer
	listErr  error

	// expireRows returns the affected row count by transfer.ID (1 = this instance won, 0 = already taken first).
	expireRows map[int64]int64
	expireErr  map[int64]error

	// expireCalls records the order of ids for which ExpireIfPendingTx was actually called, for assertions.
	expireCalls []int64
}

func (f *fakeTransferRepo) ListExpiredPending(_ *apicontext.ApiContext, _ time.Time, _ int) ([]*modelgorm.ChannelTransfer, error) {
	return f.listRows, f.listErr
}

func (f *fakeTransferRepo) ExpireIfPendingTx(_ *gorm.DB, id int64) (int64, error) {
	f.expireCalls = append(f.expireCalls, id)
	if f.expireErr != nil {
		if e := f.expireErr[id]; e != nil {
			return 0, e
		}
	}
	return f.expireRows[id], nil
}

// The following methods are not reached by sweep; empty implementations satisfy the interface.
func (f *fakeTransferRepo) GetByTransferIDForUpdateTx(_ *gorm.DB, _, _ string) (*modelgorm.ChannelTransfer, error) {
	return nil, nil
}
func (f *fakeTransferRepo) UpdateStatusFromPendingTx(_ *gorm.DB, _ int64, _ string) (int64, error) {
	return 0, nil
}
func (f *fakeTransferRepo) ListPendingByChannelForUpdateTx(_ *gorm.DB, _ string) ([]*modelgorm.ChannelTransfer, error) {
	return nil, nil
}
func (f *fakeTransferRepo) CreateTx(_ *gorm.DB, _ *modelgorm.ChannelTransfer) error { return nil }
func (f *fakeTransferRepo) ExpireAllPendingByChannelIDTx(_ *gorm.DB, _ string, _ time.Time) (int64, error) {
	return 0, nil
}
func (f *fakeTransferRepo) ListActivePendingByPubkey(_ *apicontext.ApiContext, _ string, _ time.Time) ([]*modelgorm.ChannelTransfer, error) {
	return nil, nil
}

// fakeNotifRepo is a side-effect-free NotificationRepository stub: notice status advance /
// red-dot collection only need to "not fail" in sweep unit tests; the real SQL is covered by the smoke E2E.
type fakeNotifRepo struct{}

func (fakeNotifRepo) ListByPubkeyTx(_ *gorm.DB, _ string) ([]modelgorm.ChannelNotification, error) {
	return nil, nil
}
func (fakeNotifRepo) GetReadStatusByPubkeyTx(_ *gorm.DB, _ string) (*modelgorm.ChannelNotificationReadStatus, error) {
	return nil, nil
}
func (fakeNotifRepo) CountUnreadByPubkeyTx(_ *gorm.DB, _ string, _ int64) (int64, error) {
	return 0, nil
}
func (fakeNotifRepo) UpsertReadStatusTx(_ *gorm.DB, _ string, _ *string, _ int64) error { return nil }
func (fakeNotifRepo) ListActiveAliases(_ *apicontext.ApiContext, _ []repo.ChannelPubkeyPair) (map[repo.ChannelPubkeyPair]string, error) {
	return map[repo.ChannelPubkeyPair]string{}, nil
}
func (fakeNotifRepo) SoftDeleteNoticesTx(_ *gorm.DB, _ string, _ []string, _ int64) (int64, error) {
	return 0, nil
}
func (fakeNotifRepo) CreateAuditLogTx(_ *gorm.DB, _ *modelgorm.ChannelAuditLog) error { return nil }
func (fakeNotifRepo) CreateNotificationTx(_ *gorm.DB, _ *modelgorm.ChannelNotification) error {
	return nil
}
func (fakeNotifRepo) UpdateStatusByApplyIDTx(_ *gorm.DB, _ string, _ []string, _ datatypes.JSON) (int64, error) {
	return 0, nil
}
func (fakeNotifRepo) TrimOver100Tx(_ *gorm.DB, _ string) error { return nil }

// fakeNotifNotifier is a side-effect-free NotificationNotifier stub (red-dot snapshot push).
type fakeNotifNotifier struct{}

func (fakeNotifNotifier) NotifyNotificationRead(_ *apicontext.ApiContext, _ string, _ int64, _ int64) error {
	return nil
}
func (fakeNotifNotifier) NotifyNoticeArrived(_ *apicontext.ApiContext, _ string, _ int, _ int64, _ int64) error {
	return nil
}

// fakePushNotifier records "expired" push (NotifyTransferExpired) calls for assertions; the rest are empty shells.
type fakePushNotifier struct {
	expiredCalls []pushExpiredCall
}

type pushExpiredCall struct {
	channelID, channelName, recipient, sender string
}

func (f *fakePushNotifier) NotifyTransferExpired(_ *apicontext.ApiContext, channelID, channelName, recipient, sender string) {
	f.expiredCalls = append(f.expiredCalls, pushExpiredCall{channelID, channelName, recipient, sender})
}
func (f *fakePushNotifier) NotifyTransferPending(_ *apicontext.ApiContext, _, _, _, _ string) {
}
func (f *fakePushNotifier) NotifyTransferAccepted(_ *apicontext.ApiContext, _, _, _, _ string) {
}
func (f *fakePushNotifier) NotifyTransferRejected(_ *apicontext.ApiContext, _, _, _, _ string) {
}

// spyChannelNotifier is a hand-written sbnotifier.ChannelNotifier that only records the arguments of NotifyOwnerTransferred
// for assertions; the other methods are empty shells.
type spyChannelNotifier struct {
	calls   []spyTransferCall
	pushErr error
}

type spyTransferCall struct {
	channelID  string
	applyID    string
	status     string
	toPubkey   string
	fromPubkey string
}

func (s *spyChannelNotifier) NotifyOwnerTransferred(
	_ *apicontext.ApiContext,
	transfer *res.ApplyChangeOwnerResponseData,
	fromPubkey string,
	_ []res.ChannelMember,
	_ []string,
) error {
	s.calls = append(s.calls, spyTransferCall{
		channelID:  transfer.ChannelId,
		applyID:    transfer.ApplyId,
		status:     transfer.Status,
		toPubkey:   transfer.TargetPubkey,
		fromPubkey: fromPubkey,
	})
	return s.pushErr
}

func (s *spyChannelNotifier) NotifyChannelCreated(_ *apicontext.ApiContext, _ string, _ *res.Channel) error {
	return nil
}
func (s *spyChannelNotifier) NotifyChannelUpdated(_ *apicontext.ApiContext, _ string, _ *res.Channel, _ sbnotifier.ChannelUpdateFlags) error {
	return nil
}
func (s *spyChannelNotifier) ResendPendingTransfer(_ *apicontext.ApiContext, _ *res.ApplyChangeOwnerResponseData, _ string) error {
	return nil
}
func (s *spyChannelNotifier) NotifyChannelDisbanded(_ *apicontext.ApiContext, _, _ string, _ *res.ChannelMetadata) error {
	return nil
}

// fakeChannelRepo provides channel name lookup for the expired push title. When names==nil it derives a deterministic channel name
// as "<id>-name" (to verify channelName really flows to the push); when names is non-empty it looks up the table, and a miss
// returns (nil, nil) to simulate a deleted channel (the degraded empty channelName branch).
type fakeChannelRepo struct {
	names map[string]string
}

func (f fakeChannelRepo) GetChannelByID(_ *apicontext.ApiContext, id string) (*modelgorm.Channel, error) {
	if f.names == nil {
		return &modelgorm.Channel{ID: id, Name: id + "-name"}, nil
	}
	name, ok := f.names[id]
	if !ok {
		return nil, nil
	}
	return &modelgorm.Channel{ID: id, Name: name}, nil
}

// newSweepCron assembles a Cron for sweep unit tests: transferRepo / sbNotifier / pushNotifier
// are injected by the caller (including spies); notice-related dependencies use side-effect-free fakes.
func newSweepCron(tr *fakeTransferRepo, sb sbnotifier.ChannelNotifier, push *fakePushNotifier) *Cron {
	return &Cron{
		transferRepo:  tr,
		channelRepo:   fakeChannelRepo{},
		notifRepo:     fakeNotifRepo{},
		db:            fakeTxRunner{},
		sbNotifier:    sb,
		notifNotifier: fakeNotifNotifier{},
		pushNotifier:  push,
	}
}

func transferRow(id int64, channelID, applyID, from, to string) *modelgorm.ChannelTransfer {
	return &modelgorm.ChannelTransfer{
		ID:         id,
		TransferID: applyID,
		ChannelID:  channelID,
		FromPubkey: from,
		ToPubkey:   to,
		Status:     modelgorm.TransferStatusPending,
		ExpiresAt:  time.Unix(1000, 0),
	}
}

// TestSweepExpiredTransfers covers the branches of the sweep main flow:
//  1. no candidates -> 0, no push
//  2. all candidates won (rows=1) -> all expired + each sends Switchboard transferOwner(expired) + expired push
//  3. some taken first (rows=0) -> only the ones won expire + push, rows=0 skipped without push
//  4. a single row's expiry fails -> that row is skipped without blocking the others
//  5. reading candidates fails -> returns error, no push
func TestSweepExpiredTransfers(t *testing.T) {
	apiCtx := apicontext.New()

	t.Run("1. no candidates -> 0, no push", func(t *testing.T) {
		repo := &fakeTransferRepo{listRows: nil}
		spy := &spyChannelNotifier{}
		push := &fakePushNotifier{}
		s := newSweepCron(repo, spy, push)

		n, err := s.SweepExpiredTransfers(apiCtx)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if n != 0 {
			t.Errorf("expired = %d, want 0", n)
		}
		if len(spy.calls) != 0 || len(push.expiredCalls) != 0 {
			t.Errorf("push counts sb=%d push=%d, want 0/0", len(spy.calls), len(push.expiredCalls))
		}
	})

	t.Run("2. all won -> all expired + one Switchboard + one expired push each (audience/status correct)", func(t *testing.T) {
		rows := []*modelgorm.ChannelTransfer{
			transferRow(1, "ch1", "uuid-1", "ownerA", "recvA"),
			transferRow(2, "ch2", "uuid-2", "ownerB", "recvB"),
		}
		repo := &fakeTransferRepo{listRows: rows, expireRows: map[int64]int64{1: 1, 2: 1}}
		spy := &spyChannelNotifier{}
		push := &fakePushNotifier{}
		s := newSweepCron(repo, spy, push)

		n, err := s.SweepExpiredTransfers(apiCtx)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if n != 2 {
			t.Fatalf("expired = %d, want 2", n)
		}
		if len(spy.calls) != 2 || len(push.expiredCalls) != 2 {
			t.Fatalf("push counts sb=%d push=%d, want 2/2", len(spy.calls), len(push.expiredCalls))
		}
		// Switchboard: status=expired, audience = transferee + original owner.
		c0 := spy.calls[0]
		if c0.status != modelgorm.TransferStatusExpired {
			t.Errorf("status = %q, want expired", c0.status)
		}
		if c0.toPubkey != "recvA" || c0.fromPubkey != "ownerA" {
			t.Errorf("Switchboard audience to=%q from=%q, want recvA/ownerA", c0.toPubkey, c0.fromPubkey)
		}
		// Expired push: the original owner receives it (recipient), the transferee is the sender.
		p0 := push.expiredCalls[0]
		if p0.recipient != "ownerA" || p0.sender != "recvA" || p0.channelID != "ch1" {
			t.Errorf("expired push recipient=%q sender=%q channel=%q, want ownerA/recvA/ch1", p0.recipient, p0.sender, p0.channelID)
		}
		// channelName flows into the expired push title after the channelRepo read-back.
		if p0.channelName != "ch1-name" {
			t.Errorf("expired push channelName = %q, want ch1-name", p0.channelName)
		}
	})

	t.Run("3. some rows=0 taken first -> only the ones won are pushed", func(t *testing.T) {
		rows := []*modelgorm.ChannelTransfer{
			transferRow(1, "ch1", "uuid-1", "ownerA", "recvA"),
			transferRow(2, "ch2", "uuid-2", "ownerB", "recvB"), // taken first by the lazy path / concurrency
			transferRow(3, "ch3", "uuid-3", "ownerC", "recvC"),
		}
		repo := &fakeTransferRepo{listRows: rows, expireRows: map[int64]int64{1: 1, 2: 0, 3: 1}}
		spy := &spyChannelNotifier{}
		push := &fakePushNotifier{}
		s := newSweepCron(repo, spy, push)

		n, err := s.SweepExpiredTransfers(apiCtx)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if n != 2 {
			t.Fatalf("expired = %d, want 2", n)
		}
		if len(spy.calls) != 2 || len(push.expiredCalls) != 2 {
			t.Fatalf("push counts sb=%d push=%d, want 2/2 (id=2 taken first, no push)", len(spy.calls), len(push.expiredCalls))
		}
		for _, c := range spy.calls {
			if c.applyID == "uuid-2" {
				t.Errorf("id=2 was taken first (rows=0) but was pushed")
			}
		}
	})

	t.Run("4. a single row's expiry fails -> skipped without blocking the others", func(t *testing.T) {
		rows := []*modelgorm.ChannelTransfer{
			transferRow(1, "ch1", "uuid-1", "ownerA", "recvA"),
			transferRow(2, "ch2", "uuid-2", "ownerB", "recvB"), // expiry fails
			transferRow(3, "ch3", "uuid-3", "ownerC", "recvC"),
		}
		repo := &fakeTransferRepo{
			listRows:   rows,
			expireRows: map[int64]int64{1: 1, 3: 1},
			expireErr:  map[int64]error{2: errors.New("db error")},
		}
		spy := &spyChannelNotifier{}
		push := &fakePushNotifier{}
		s := newSweepCron(repo, spy, push)

		n, err := s.SweepExpiredTransfers(apiCtx)
		if err != nil {
			t.Fatalf("err = %v, want nil (a single row failure should not make the whole call fail)", err)
		}
		if n != 2 {
			t.Fatalf("expired = %d, want 2", n)
		}
		if len(repo.expireCalls) != 3 {
			t.Errorf("ExpireIfPendingTx called %d times, want 3 (the failed row does not block the following ones)", len(repo.expireCalls))
		}
	})

	t.Run("5. reading candidates fails -> returns error, no push", func(t *testing.T) {
		repo := &fakeTransferRepo{listErr: errors.New("db error")}
		spy := &spyChannelNotifier{}
		push := &fakePushNotifier{}
		s := newSweepCron(repo, spy, push)

		n, err := s.SweepExpiredTransfers(apiCtx)
		if err == nil {
			t.Fatalf("err = nil, want non-nil")
		}
		if n != 0 {
			t.Errorf("expired = %d, want 0", n)
		}
		if len(spy.calls) != 0 || len(push.expiredCalls) != 0 {
			t.Errorf("push counts sb=%d push=%d, want 0/0", len(spy.calls), len(push.expiredCalls))
		}
	})
}
