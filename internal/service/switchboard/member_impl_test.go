package switchboard

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// recordingSb records the audience and payload of every Push, for per-recipient dispatch assertions.
type recordingSb struct {
	pushes []sbPush
}

type sbPush struct {
	pubkeys []string
	payload json.RawMessage
}

func (s *recordingSb) Push(_ context.Context, pubkeys []string, payload json.RawMessage, _ string) error {
	s.pushes = append(s.pushes, sbPush{pubkeys: pubkeys, payload: payload})
	return nil
}

// fakeMemberRepo embeds repo.MemberRepository (the other methods stay nil and are not triggered by this test),
// overriding only ListActiveMemberPubkeys, which NotifyMembersInvited event 2 uses.
type fakeMemberRepo struct {
	repo.MemberRepository
	activePubs []string
}

func (f *fakeMemberRepo) ListActiveMemberPubkeys(_ *apicontext.ApiContext, _ string) ([]string, error) {
	return f.activePubs, nil
}

// decodeAddMember decodes the action and the memberList pubkey sequence of an addMember wire.
func decodeAddMember(t *testing.T, payload json.RawMessage) (string, []string) {
	t.Helper()
	var wm struct {
		Action string `json:"action"`
		Data   struct {
			MemberList []res.ChannelMember `json:"memberList"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &wm); err != nil {
		t.Fatalf("unmarshal wire payload: %v", err)
	}
	pubkeys := make([]string, 0, len(wm.Data.MemberList))
	for _, m := range wm.Data.MemberList {
		pubkeys = append(pubkeys, m.Pubkey)
	}
	return wm.Action, pubkeys
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestNotifyMembersInvited_DispatchesPerRecipientList verifies that the impl takes, per succeeded entry, the
// corresponding list from memberListByRecipient for a personalized Push (the audience is a single person), and event 2 updateMetadata
// broadcasts to all members. The self guarantee assembly is done in the service layer; this test only verifies correct dispatch.
func TestNotifyMembersInvited_DispatchesPerRecipientList(t *testing.T) {
	const channelID = "c"
	owner := res.ChannelMember{ChannelId: channelID, Pubkey: "owner", Role: "owner"}
	p1Self := res.ChannelMember{ChannelId: channelID, Pubkey: "p1", Role: "member"}
	p2Self := res.ChannelMember{ChannelId: channelID, Pubkey: "p2", Role: "member"}
	byRecipient := map[string][]res.ChannelMember{
		"p1": {owner, p1Self},
		"p2": {owner, p2Self},
	}
	sb := &recordingSb{}
	repoFake := &fakeMemberRepo{activePubs: []string{"owner", "p1", "p2"}}
	n := NewMemberNotifier(sb, repoFake)
	meta := &res.ChannelMetadata{ChannelId: channelID}

	if err := n.NotifyMembersInvited(apicontext.New(), "owner", channelID,
		[]string{"p1", "p2"}, nil, meta, byRecipient); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	// Expect 3 Pushes: p1 addMember, p2 addMember, all-members updateMetadata.
	if len(sb.pushes) != 3 {
		t.Fatalf("push count got=%d want=3", len(sb.pushes))
	}

	// p1: audience=[p1], memberList=[owner, p1].
	if !equalStrings(sb.pushes[0].pubkeys, []string{"p1"}) {
		t.Fatalf("push[0] audience got=%v want=[p1]", sb.pushes[0].pubkeys)
	}
	if action, ml := decodeAddMember(t, sb.pushes[0].payload); action != "addMember" || !equalStrings(ml, []string{"owner", "p1"}) {
		t.Fatalf("push[0] action=%s memberList=%v want addMember [owner p1]", action, ml)
	}

	// p2: audience=[p2], memberList=[owner, p2].
	if !equalStrings(sb.pushes[1].pubkeys, []string{"p2"}) {
		t.Fatalf("push[1] audience got=%v want=[p2]", sb.pushes[1].pubkeys)
	}
	if action, ml := decodeAddMember(t, sb.pushes[1].payload); action != "addMember" || !equalStrings(ml, []string{"owner", "p2"}) {
		t.Fatalf("push[1] action=%s memberList=%v want addMember [owner p2]", action, ml)
	}

	// Third: updateMetadata all-members broadcast.
	var third struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(sb.pushes[2].payload, &third); err != nil {
		t.Fatalf("unmarshal push[2]: %v", err)
	}
	if third.Action != "updateMetadata" {
		t.Fatalf("push[2] action got=%s want=updateMetadata", third.Action)
	}
	if !equalStrings(sb.pushes[2].pubkeys, []string{"owner", "p1", "p2"}) {
		t.Fatalf("push[2] audience got=%v want=[owner p1 p2]", sb.pushes[2].pubkeys)
	}
}

// decodeRemoveOrQuit decodes the action, channelId
// and member fields of a removeMember / memberQuit wire.
func decodeRemoveOrQuit(t *testing.T, payload json.RawMessage) (string, string, res.ChannelMember) {
	t.Helper()
	var wm struct {
		Action string `json:"action"`
		Data   struct {
			ChannelId string            `json:"channelId"`
			Member    res.ChannelMember `json:"member"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &wm); err != nil {
		t.Fatalf("unmarshal wire payload: %v", err)
	}
	return wm.Action, wm.Data.ChannelId, wm.Data.Member
}

// TestNotifyMembersRemoved_PerRecipientMember verifies that removeMember is a personalized
// Push per removed user: the audience is that user's own devices only, and the member in data={channelId, member} is their own object
// event 2 updateMetadata broadcasts to all members.
func TestNotifyMembersRemoved_PerRecipientMember(t *testing.T) {
	const channelID = "c"
	// updatedAt is set to a recognizable value, asserting it is passed through without losing fields (the service layer injects the detach time).
	r1 := res.ChannelMember{ChannelId: channelID, Pubkey: "r1", Role: "member", UpdatedAt: 1111}
	r2 := res.ChannelMember{ChannelId: channelID, Pubkey: "r2", Role: "admin", UpdatedAt: 2222}
	sb := &recordingSb{}
	repoFake := &fakeMemberRepo{activePubs: []string{"owner"}}
	n := NewMemberNotifier(sb, repoFake)
	meta := &res.ChannelMetadata{ChannelId: channelID}
	memberList := []res.ChannelMember{{ChannelId: channelID, Pubkey: "owner", Role: "owner"}}

	if err := n.NotifyMembersRemoved(apicontext.New(), "owner", channelID,
		[]res.ChannelMember{r1, r2}, meta, memberList); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	// Expect 3 Pushes: r1 removeMember, r2 removeMember, all-members updateMetadata.
	if len(sb.pushes) != 3 {
		t.Fatalf("push count got=%d want=3", len(sb.pushes))
	}

	// r1: audience=[r1], data.member=r1 itself.
	if !equalStrings(sb.pushes[0].pubkeys, []string{"r1"}) {
		t.Fatalf("push[0] audience got=%v want=[r1]", sb.pushes[0].pubkeys)
	}
	if action, cid, m := decodeRemoveOrQuit(t, sb.pushes[0].payload); action != "removeMember" || cid != channelID || m.Pubkey != "r1" || m.Role != "member" || m.UpdatedAt != 1111 {
		t.Fatalf("push[0] action=%s channelId=%s member={%s,%s,%d} want removeMember/%s/{r1,member,1111}", action, cid, m.Pubkey, m.Role, m.UpdatedAt, channelID)
	}

	// r2: audience=[r2], data.member=r2 itself (role=admin).
	if !equalStrings(sb.pushes[1].pubkeys, []string{"r2"}) {
		t.Fatalf("push[1] audience got=%v want=[r2]", sb.pushes[1].pubkeys)
	}
	if action, _, m := decodeRemoveOrQuit(t, sb.pushes[1].payload); action != "removeMember" || m.Pubkey != "r2" || m.Role != "admin" || m.UpdatedAt != 2222 {
		t.Fatalf("push[1] action=%s member={%s,%s,%d} want removeMember/{r2,admin,2222}", action, m.Pubkey, m.Role, m.UpdatedAt)
	}

	// Third: updateMetadata all-members broadcast.
	var third struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(sb.pushes[2].payload, &third); err != nil {
		t.Fatalf("unmarshal push[2]: %v", err)
	}
	if third.Action != "updateMetadata" || !equalStrings(sb.pushes[2].pubkeys, []string{"owner"}) {
		t.Fatalf("push[2] action=%s audience=%v want updateMetadata/[owner]", third.Action, sb.pushes[2].pubkeys)
	}
}

// TestNotifyMemberQuit_CarriesMember verifies that the memberQuit event audience = the leaver's own multiple devices,
// and the member in data={channelId, member} is the leaver's own object.
func TestNotifyMemberQuit_CarriesMember(t *testing.T) {
	const channelID = "c"
	// updatedAt is set to a recognizable value, asserting it is passed through without losing fields (the service layer injects the detach time).
	quitter := res.ChannelMember{ChannelId: channelID, Pubkey: "q", Role: "member", UpdatedAt: 3333}
	sb := &recordingSb{}
	repoFake := &fakeMemberRepo{activePubs: []string{"owner"}}
	n := NewMemberNotifier(sb, repoFake)
	meta := &res.ChannelMetadata{ChannelId: channelID}
	memberList := []res.ChannelMember{{ChannelId: channelID, Pubkey: "owner", Role: "owner"}}

	if err := n.NotifyMemberQuit(apicontext.New(), "q", channelID, quitter, meta, memberList); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	// Expect 2 Pushes: memberQuit (audience=[q]) + updateMetadata (all members).
	if len(sb.pushes) != 2 {
		t.Fatalf("push count got=%d want=2", len(sb.pushes))
	}
	if !equalStrings(sb.pushes[0].pubkeys, []string{"q"}) {
		t.Fatalf("push[0] audience got=%v want=[q]", sb.pushes[0].pubkeys)
	}
	if action, cid, m := decodeRemoveOrQuit(t, sb.pushes[0].payload); action != "memberQuit" || cid != channelID || m.Pubkey != "q" || m.UpdatedAt != 3333 {
		t.Fatalf("push[0] action=%s channelId=%s member={%s,%d} want memberQuit/%s/{q,3333}", action, cid, m.Pubkey, m.UpdatedAt, channelID)
	}
}

// TestNotifyMembersInvited_MissingRecipientListSkipped (defensive): when an invitee is missing from
// memberListByRecipient (a service assembly anomaly), its addMember is skipped without blocking the other pushes.
func TestNotifyMembersInvited_MissingRecipientListSkipped(t *testing.T) {
	const channelID = "c"
	owner := res.ChannelMember{ChannelId: channelID, Pubkey: "owner", Role: "owner"}
	byRecipient := map[string][]res.ChannelMember{
		"p1": {owner, {ChannelId: channelID, Pubkey: "p1", Role: "member"}},
		// p2 is deliberately missing
	}
	sb := &recordingSb{}
	repoFake := &fakeMemberRepo{activePubs: []string{"owner", "p1", "p2"}}
	n := NewMemberNotifier(sb, repoFake)
	meta := &res.ChannelMetadata{ChannelId: channelID}

	if err := n.NotifyMembersInvited(apicontext.New(), "owner", channelID,
		[]string{"p1", "p2"}, nil, meta, byRecipient); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	// p2 lacks a list and is skipped -> only p1 addMember + updateMetadata = 2 Pushes.
	if len(sb.pushes) != 2 {
		t.Fatalf("push count got=%d want=2 (p2 skipped)", len(sb.pushes))
	}
	if !equalStrings(sb.pushes[0].pubkeys, []string{"p1"}) {
		t.Fatalf("push[0] audience got=%v want=[p1]", sb.pushes[0].pubkeys)
	}
}
