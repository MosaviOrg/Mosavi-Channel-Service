// Package util switchboard.go provides the Switchboard channel ita test toolset:
//   - 3 Notifier interface spies (ChannelNotifierSpy / MemberNotifierSpy /
//     MemberQueryNotifierSpy), implementing each Notifier of internal/service/switchboard
//     interface, uniformly used by each ita test package to inject and observe the Notifier arguments
//   - NopSwitchboardClient transport stub (placeholder for service-mock level CASEs)
//
// Design points:
//   - each Notifier interface corresponds to one *Spy struct (implementing that interface)
//   - each method corresponds to one Call type + one internal calls slice
//   - three kinds of public methods: NotifyXxx implementing the interface (write), XxxSnapshot (read, returns a copy), Reset (clear)
//   - an internal sync.Mutex serializes read/write, safe across goroutines
//
// Usage pattern (inside the ita TestMain):
//
//	var testSpyNotifier *util.ChannelNotifierSpy
//	testSpyNotifier = &util.ChannelNotifierSpy{}
//	app := fxapp.NewServer(
//	    fx.Decorate(func(_ sbnotifier.ChannelNotifier) sbnotifier.ChannelNotifier {
//	        return testSpyNotifier
//	    }),
//	    ...
//	)
//
// At the entry of each CASE testSpyNotifier.Reset() prevents cross-CASE pollution; at the end of the CASE
// testSpyNotifier.CreatedSnapshot() fetches the call records for assertions.
package util

import (
	"context"
	"encoding/json"
	"sync"

	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
)

// ============================================================================
// NopSwitchboardClient transport stub
//
// Same shape as the internal/service/switchboard.SwitchboardClient interface
// (satisfied by duck typing), used as a placeholder argument when service-mock level CASEs (not going through fx assembly, directly creating the
// service with new) construct business services. Push is not recorded and reports no error; on normal paths it is
// silently swallowed. Integration tests (going through fx assembly) inject a custom test spy via fx.Decorate
// to replace this stub, see the ita TestMain of each API.
// ============================================================================

type NopSwitchboardClient struct{}

func (NopSwitchboardClient) Push(_ context.Context, _ []string, _ json.RawMessage, _ string) error {
	return nil
}

// NopSb is the global zero-value instance of NopSwitchboardClient, shared by multiple CASEs to avoid repeated construction.
var NopSb = NopSwitchboardClient{}

// ============================================================================
// ChannelNotifierSpy implements switchboard.ChannelNotifier
// used for the API-001 createChannel / API-002 updateChannel ita tests
//
// Note: the flags parameter type of NotifyChannelUpdated was upgraded from bool to
// the sbnotifier.ChannelUpdateFlags struct (finer-grained by changed field), this spy only satisfies
// switchboard.ChannelNotifier and **no longer** satisfies relay.ChannelNotifier
// (the flags type of the latter is relaynotifier.ChannelUpdateFlags, an independent type).
// Tests that need to spy on the relay channel ChannelNotifier interface should use RelayChannelNotifierSpy
// (defined below in this file, same shape but the flags type is relaynotifier.ChannelUpdateFlags).
// ============================================================================

// NotifyChannelCreatedCall records the arguments of one NotifyChannelCreated call.
type NotifyChannelCreatedCall struct {
	CallerPubkey string
	Channel      *res.Channel
}

// NotifyChannelUpdatedCall records the arguments of one NotifyChannelUpdated call.
//
// The Flags field type uses the one defined in the sbnotifier package; the relay package defines a same-shape ChannelUpdateFlags
// (duck typing), and when ita assertions need to compare the relay arguments they can read the Flags literal directly.
type NotifyChannelUpdatedCall struct {
	CallerPubkey string
	Channel      *res.Channel
	Flags        sbnotifier.ChannelUpdateFlags
}

// NotifyOwnerTransferredCall records the arguments of one NotifyOwnerTransferred call (API-006).
type NotifyOwnerTransferredCall struct {
	Transfer            *res.ApplyChangeOwnerResponseData
	FromPubkey          string
	MemberList          []res.ChannelMember
	ActiveMemberPubkeys []string
}

// NotifyChannelDisbandedCall records the arguments of one NotifyChannelDisbanded call (API-009).
type NotifyChannelDisbandedCall struct {
	CallerPubkey string
	ChannelID    string
	Metadata     *res.ChannelMetadata
}

// ResendPendingTransferCall records the arguments of one ResendPendingTransfer call (EVENT-001).
type ResendPendingTransferCall struct {
	Transfer     *res.ApplyChangeOwnerResponseData
	TargetPubkey string
}

type ChannelNotifierSpy struct {
	mu                 sync.Mutex
	createdCalls       []NotifyChannelCreatedCall
	updatedCalls       []NotifyChannelUpdatedCall
	ownerTransferCalls []NotifyOwnerTransferredCall
	disbandedCalls     []NotifyChannelDisbandedCall
	resendCalls        []ResendPendingTransferCall
}

func (s *ChannelNotifierSpy) NotifyChannelCreated(_ *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdCalls = append(s.createdCalls, NotifyChannelCreatedCall{
		CallerPubkey: callerPubkey,
		Channel:      channel,
	})
	return nil
}

func (s *ChannelNotifierSpy) NotifyChannelUpdated(_ *apicontext.ApiContext, callerPubkey string, channel *res.Channel, flags sbnotifier.ChannelUpdateFlags) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updatedCalls = append(s.updatedCalls, NotifyChannelUpdatedCall{
		CallerPubkey: callerPubkey,
		Channel:      channel,
		Flags:        flags,
	})
	return nil
}

func (s *ChannelNotifierSpy) CreatedSnapshot() []NotifyChannelCreatedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyChannelCreatedCall(nil), s.createdCalls...)
}

func (s *ChannelNotifierSpy) UpdatedSnapshot() []NotifyChannelUpdatedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyChannelUpdatedCall(nil), s.updatedCalls...)
}

// NotifyOwnerTransferred implements the switchboard.ChannelNotifier interface (shared by the three states of API-006).
func (s *ChannelNotifierSpy) NotifyOwnerTransferred(
	_ *apicontext.ApiContext,
	transfer *res.ApplyChangeOwnerResponseData,
	fromPubkey string,
	memberList []res.ChannelMember,
	activeMemberPubkeys []string,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ownerTransferCalls = append(s.ownerTransferCalls, NotifyOwnerTransferredCall{
		Transfer:            transfer,
		FromPubkey:          fromPubkey,
		MemberList:          memberList,
		ActiveMemberPubkeys: activeMemberPubkeys,
	})
	return nil
}

// OwnerTransferSnapshot returns an independent copy of all NotifyOwnerTransferred call records.
func (s *ChannelNotifierSpy) OwnerTransferSnapshot() []NotifyOwnerTransferredCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyOwnerTransferredCall(nil), s.ownerTransferCalls...)
}

// ResendPendingTransfer records the call and returns nil (implements sbnotifier.ChannelNotifier, EVENT-001).
func (s *ChannelNotifierSpy) ResendPendingTransfer(_ *apicontext.ApiContext, transfer *res.ApplyChangeOwnerResponseData, targetPubkey string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resendCalls = append(s.resendCalls, ResendPendingTransferCall{
		Transfer:     transfer,
		TargetPubkey: targetPubkey,
	})
	return nil
}

// ResendPendingTransferSnapshot returns an independent copy of all ResendPendingTransfer call records.
func (s *ChannelNotifierSpy) ResendPendingTransferSnapshot() []ResendPendingTransferCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ResendPendingTransferCall(nil), s.resendCalls...)
}

// NotifyChannelDisbanded records the call and returns nil (implements sbnotifier.ChannelNotifier, API-009).
func (s *ChannelNotifierSpy) NotifyChannelDisbanded(_ *apicontext.ApiContext, callerPubkey, channelID string, metadata *res.ChannelMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disbandedCalls = append(s.disbandedCalls, NotifyChannelDisbandedCall{
		CallerPubkey: callerPubkey,
		ChannelID:    channelID,
		Metadata:     metadata,
	})
	return nil
}

// DisbandedSnapshot returns an independent copy of all NotifyChannelDisbanded call records.
func (s *ChannelNotifierSpy) DisbandedSnapshot() []NotifyChannelDisbandedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyChannelDisbandedCall(nil), s.disbandedCalls...)
}

// RelayChannelNotifierSpy implements the relay.ChannelNotifier interface (same shape as
// ChannelNotifierSpy, the only difference being that the flags type of the NotifyChannelUpdated argument
// comes from the relaynotifier package).
//
// The sb / relay packages each define a same-shape ChannelUpdateFlags struct (to avoid
// circular imports), and ita needs to create one spy type for each. In production code service.Channel separately
// constructs the sb / relay instances and passes them to the two channel Notifiers; in ita they are replaced separately with fx.Decorate.
//
// Current main consumer: the API-034 service-mock CASE factory placeholder (assertions not consumed; same semantics as NopRelay
// ); and as a placeholder when service-mock CASEs do not need to observe the relay arguments.
type NotifyRelayChannelUpdatedCall struct {
	CallerPubkey string
	Channel      *res.Channel
	Flags        relaynotifier.ChannelUpdateFlags
}

type RelayChannelNotifierSpy struct {
	mu           sync.Mutex
	createdCalls []NotifyChannelCreatedCall
	updatedCalls []NotifyRelayChannelUpdatedCall
}

func (s *RelayChannelNotifierSpy) NotifyChannelCreated(_ *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdCalls = append(s.createdCalls, NotifyChannelCreatedCall{
		CallerPubkey: callerPubkey,
		Channel:      channel,
	})
	return nil
}

func (s *RelayChannelNotifierSpy) NotifyChannelUpdated(_ *apicontext.ApiContext, callerPubkey string, channel *res.Channel, flags relaynotifier.ChannelUpdateFlags) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updatedCalls = append(s.updatedCalls, NotifyRelayChannelUpdatedCall{
		CallerPubkey: callerPubkey,
		Channel:      channel,
		Flags:        flags,
	})
	return nil
}

func (s *RelayChannelNotifierSpy) CreatedSnapshot() []NotifyChannelCreatedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyChannelCreatedCall(nil), s.createdCalls...)
}

func (s *RelayChannelNotifierSpy) UpdatedSnapshot() []NotifyRelayChannelUpdatedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyRelayChannelUpdatedCall(nil), s.updatedCalls...)
}

func (s *RelayChannelNotifierSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdCalls = nil
	s.updatedCalls = nil
}

func (s *ChannelNotifierSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdCalls = nil
	s.updatedCalls = nil
	s.ownerTransferCalls = nil
	s.disbandedCalls = nil
	s.resendCalls = nil
}

// ============================================================================
// MemberNotifierSpy implements switchboard.MemberNotifier
// used for the API-011/012/013/014/015/016 ita tests
// ============================================================================

type NotifyMemberJoinedCall struct {
	CallerPubkey string
	Channel      *res.Channel
}

type NotifyMembersInvitedCall struct {
	CallerPubkey          string
	ChannelID             string
	Succeeded             []string
	EventList             []modelreq.NostrEvent
	Metadata              *res.ChannelMetadata
	MemberListByRecipient map[string][]res.ChannelMember
}

type NotifyMembersRemovedCall struct {
	CallerPubkey   string
	ChannelID      string
	Removed        []string            // sequence of removed members pubkeys (derived from RemovedMembers, convenient for existing assertions)
	RemovedMembers []res.ChannelMember // sequence of removed member objects themselves (member field of the removeMember event)
	Metadata       *res.ChannelMetadata
	MemberList     []res.ChannelMember
}

type NotifyMemberQuitCall struct {
	CallerPubkey string
	ChannelID    string
	Member       res.ChannelMember // the quitting member object itself (member field of the memberQuit event)
	Metadata     *res.ChannelMetadata
	MemberList   []res.ChannelMember
}

type NotifyAdminsAddedCall struct {
	CallerPubkey string
	ChannelID    string
	Added        []string
	Members      []res.ChannelMember
}

type NotifyAdminsRemovedCall struct {
	CallerPubkey string
	ChannelID    string
	Removed      []string
	Members      []res.ChannelMember
}

// NotifyMemberBlacklistedCall records the arguments of one NotifyMemberBlacklisted call (API-017).
type NotifyMemberBlacklistedCall struct {
	CallerPubkey string
	ChannelID    string
	Blacklisted  []string
	Metadata     *res.ChannelMetadata
	MemberList   []res.ChannelMember
}

type MemberNotifierSpy struct {
	mu                 sync.Mutex
	joinedCalls        []NotifyMemberJoinedCall
	invitedCalls       []NotifyMembersInvitedCall
	removedCalls       []NotifyMembersRemovedCall
	quitCalls          []NotifyMemberQuitCall
	adminsAddedCalls   []NotifyAdminsAddedCall
	adminsRemovedCalls []NotifyAdminsRemovedCall
	blacklistedCalls   []NotifyMemberBlacklistedCall
}

func (s *MemberNotifierSpy) NotifyMemberJoined(_ *apicontext.ApiContext, callerPubkey string, channel *res.Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.joinedCalls = append(s.joinedCalls, NotifyMemberJoinedCall{
		CallerPubkey: callerPubkey,
		Channel:      channel,
	})
	return nil
}

func (s *MemberNotifierSpy) NotifyMembersInvited(
	_ *apicontext.ApiContext,
	callerPubkey string,
	channelID string,
	succeeded []string,
	eventList []modelreq.NostrEvent,
	metadata *res.ChannelMetadata,
	memberListByRecipient map[string][]res.ChannelMember,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Deep copy the map and each slice, to prevent later rewrites by the caller from polluting the snapshot.
	byRecipient := make(map[string][]res.ChannelMember, len(memberListByRecipient))
	for pk, list := range memberListByRecipient {
		byRecipient[pk] = append([]res.ChannelMember(nil), list...)
	}
	s.invitedCalls = append(s.invitedCalls, NotifyMembersInvitedCall{
		CallerPubkey:          callerPubkey,
		ChannelID:             channelID,
		Succeeded:             append([]string(nil), succeeded...),
		EventList:             append([]modelreq.NostrEvent(nil), eventList...),
		Metadata:              metadata,
		MemberListByRecipient: byRecipient,
	})
	return nil
}

func (s *MemberNotifierSpy) NotifyMembersRemoved(_ *apicontext.ApiContext, callerPubkey string, channelID string, removed []res.ChannelMember, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removedPubkeys := make([]string, 0, len(removed))
	for _, m := range removed {
		removedPubkeys = append(removedPubkeys, m.Pubkey)
	}
	s.removedCalls = append(s.removedCalls, NotifyMembersRemovedCall{
		CallerPubkey:   callerPubkey,
		ChannelID:      channelID,
		Removed:        removedPubkeys,
		RemovedMembers: append([]res.ChannelMember(nil), removed...),
		Metadata:       metadata,
		MemberList:     append([]res.ChannelMember(nil), memberList...),
	})
	return nil
}

func (s *MemberNotifierSpy) NotifyMemberQuit(_ *apicontext.ApiContext, callerPubkey string, channelID string, member res.ChannelMember, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quitCalls = append(s.quitCalls, NotifyMemberQuitCall{
		CallerPubkey: callerPubkey,
		ChannelID:    channelID,
		Member:       member,
		Metadata:     metadata,
		MemberList:   append([]res.ChannelMember(nil), memberList...),
	})
	return nil
}

func (s *MemberNotifierSpy) NotifyAdminsAdded(_ *apicontext.ApiContext, callerPubkey string, channelID string, added []string, members []res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adminsAddedCalls = append(s.adminsAddedCalls, NotifyAdminsAddedCall{
		CallerPubkey: callerPubkey,
		ChannelID:    channelID,
		Added:        append([]string(nil), added...),
		Members:      append([]res.ChannelMember(nil), members...),
	})
	return nil
}

func (s *MemberNotifierSpy) NotifyAdminsRemoved(_ *apicontext.ApiContext, callerPubkey string, channelID string, removed []string, members []res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adminsRemovedCalls = append(s.adminsRemovedCalls, NotifyAdminsRemovedCall{
		CallerPubkey: callerPubkey,
		ChannelID:    channelID,
		Removed:      append([]string(nil), removed...),
		Members:      append([]res.ChannelMember(nil), members...),
	})
	return nil
}

func (s *MemberNotifierSpy) NotifyMemberBlacklisted(_ *apicontext.ApiContext, callerPubkey string, channelID string, blacklisted []string, metadata *res.ChannelMetadata, memberList []res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blacklistedCalls = append(s.blacklistedCalls, NotifyMemberBlacklistedCall{
		CallerPubkey: callerPubkey,
		ChannelID:    channelID,
		Blacklisted:  append([]string(nil), blacklisted...),
		Metadata:     metadata,
		MemberList:   append([]res.ChannelMember(nil), memberList...),
	})
	return nil
}

func (s *MemberNotifierSpy) JoinedSnapshot() []NotifyMemberJoinedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyMemberJoinedCall(nil), s.joinedCalls...)
}

func (s *MemberNotifierSpy) InvitedSnapshot() []NotifyMembersInvitedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyMembersInvitedCall(nil), s.invitedCalls...)
}

func (s *MemberNotifierSpy) RemovedSnapshot() []NotifyMembersRemovedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyMembersRemovedCall(nil), s.removedCalls...)
}

func (s *MemberNotifierSpy) QuitSnapshot() []NotifyMemberQuitCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyMemberQuitCall(nil), s.quitCalls...)
}

func (s *MemberNotifierSpy) AdminsAddedSnapshot() []NotifyAdminsAddedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyAdminsAddedCall(nil), s.adminsAddedCalls...)
}

func (s *MemberNotifierSpy) AdminsRemovedSnapshot() []NotifyAdminsRemovedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyAdminsRemovedCall(nil), s.adminsRemovedCalls...)
}

func (s *MemberNotifierSpy) BlacklistedSnapshot() []NotifyMemberBlacklistedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyMemberBlacklistedCall(nil), s.blacklistedCalls...)
}

func (s *MemberNotifierSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.joinedCalls = nil
	s.invitedCalls = nil
	s.removedCalls = nil
	s.quitCalls = nil
	s.adminsAddedCalls = nil
	s.adminsRemovedCalls = nil
	s.blacklistedCalls = nil
}

// ============================================================================
// MemberQueryNotifierSpy implements switchboard.MemberQueryNotifier
// used for the API-033 updateMyAlias ita tests
// ============================================================================

type NotifyAliasUpdatedCall struct {
	CallerPubkey string
	Member       *res.ChannelMember
}

// NotifyHiddenDisabledCall records the arguments of one NotifyHiddenDisabled call (API-035).
// Audience = the caller's own devices (unlike the alias update which targets all members), so only callerPubkey + member are recorded.
type NotifyHiddenDisabledCall struct {
	CallerPubkey string
	Member       *res.ChannelMember
}

type MemberQueryNotifierSpy struct {
	mu                  sync.Mutex
	aliasUpdatedCalls   []NotifyAliasUpdatedCall
	hiddenDisabledCalls []NotifyHiddenDisabledCall
}

func (s *MemberQueryNotifierSpy) NotifyAliasUpdated(_ *apicontext.ApiContext, callerPubkey string, member *res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aliasUpdatedCalls = append(s.aliasUpdatedCalls, NotifyAliasUpdatedCall{
		CallerPubkey: callerPubkey,
		Member:       member,
	})
	return nil
}

// NotifyHiddenDisabled implements switchboard.MemberQueryNotifier (API-035); records the arguments.
func (s *MemberQueryNotifierSpy) NotifyHiddenDisabled(_ *apicontext.ApiContext, callerPubkey string, member *res.ChannelMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hiddenDisabledCalls = append(s.hiddenDisabledCalls, NotifyHiddenDisabledCall{
		CallerPubkey: callerPubkey,
		Member:       member,
	})
	return nil
}

func (s *MemberQueryNotifierSpy) AliasUpdatedSnapshot() []NotifyAliasUpdatedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyAliasUpdatedCall(nil), s.aliasUpdatedCalls...)
}

// HiddenDisabledSnapshot returns an independent copy of all NotifyHiddenDisabled call records (API-035).
func (s *MemberQueryNotifierSpy) HiddenDisabledSnapshot() []NotifyHiddenDisabledCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyHiddenDisabledCall(nil), s.hiddenDisabledCalls...)
}

func (s *MemberQueryNotifierSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aliasUpdatedCalls = nil
	s.hiddenDisabledCalls = nil
}

// ============================================================================
// NotificationNotifierSpy implements switchboard.NotificationNotifier
// used for the API-021 channelNoticeList ita tests (assertion of the red-dot-cleared snapshot push)
//
// Same cut point as ChannelNotifierSpy: replaces the real NotificationNotifier via fx.Decorate,
// records the arguments of NotifyNotificationRead (callerPubkey / syncAt / latestNoticeAt),
// at the end of a CASE NotificationReadSnapshot fetches the records for literal / weak assertions (syncAt non-zero,
// latestNoticeAt is the created_at of the latest notification, or 0 in the empty-notification scenario).
// ============================================================================

// NotifyNotificationReadCall records the arguments of one NotifyNotificationRead call (API-021).
type NotifyNotificationReadCall struct {
	CallerPubkey   string
	SyncAt         int64
	LatestNoticeAt int64
}

// NotifyNoticeArrivedCall records the arguments of one NotifyNoticeArrived call (red dot snapshot).
//
// After a notification is written / its status advances, a channelNotification red dot snapshot is pushed to a single pubkey (the owner-transfer
// flow calls it once for each of the two sides, the transferee + the original owner). UnreadCount is the real-time unread count after the write.
type NotifyNoticeArrivedCall struct {
	Pubkey         string
	UnreadCount    int
	SyncAt         int64
	LatestNoticeAt int64
}

type NotificationNotifierSpy struct {
	mu           sync.Mutex
	calls        []NotifyNotificationReadCall
	arrivedCalls []NotifyNoticeArrivedCall
}

func (s *NotificationNotifierSpy) NotifyNotificationRead(_ *apicontext.ApiContext, callerPubkey string, syncAt int64, latestNoticeAt int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, NotifyNotificationReadCall{
		CallerPubkey:   callerPubkey,
		SyncAt:         syncAt,
		LatestNoticeAt: latestNoticeAt,
	})
	return nil
}

// NotifyNoticeArrived implements switchboard.NotificationNotifier; records the arguments.
func (s *NotificationNotifierSpy) NotifyNoticeArrived(_ *apicontext.ApiContext, pubkey string, unreadCount int, syncAt int64, latestNoticeAt int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.arrivedCalls = append(s.arrivedCalls, NotifyNoticeArrivedCall{
		Pubkey:         pubkey,
		UnreadCount:    unreadCount,
		SyncAt:         syncAt,
		LatestNoticeAt: latestNoticeAt,
	})
	return nil
}

// NotificationReadSnapshot returns an independent copy of all NotifyNotificationRead call records.
func (s *NotificationNotifierSpy) NotificationReadSnapshot() []NotifyNotificationReadCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyNotificationReadCall(nil), s.calls...)
}

// NoticeArrivedSnapshot returns an independent copy of all NotifyNoticeArrived call records.
func (s *NotificationNotifierSpy) NoticeArrivedSnapshot() []NotifyNoticeArrivedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]NotifyNoticeArrivedCall(nil), s.arrivedCalls...)
}

func (s *NotificationNotifierSpy) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
	s.arrivedCalls = nil
}
