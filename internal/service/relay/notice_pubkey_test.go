package relay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// Five channel gray-text kinds carry the operator's (and the removed member's) public key in info; the existing
// fields are unchanged.

type capturePublisher struct{ events []nostr.Event }

func (p *capturePublisher) PublishAsync(_ context.Context, e nostr.Event) bool {
	p.events = append(p.events, e)
	return true
}

func (p *capturePublisher) PublishSync(_ context.Context, e nostr.Event) bool {
	p.events = append(p.events, e)
	return true
}

const (
	opPk      = "334fb6a19a948b7719caab9f5ab181c5810c405cb72dc9b47b60578c5245e3d7"
	visiblePk = "eeb398ed1d3e239598df36cc27a81b987afb44c9715990fccfc0a3ceb5c87112"
	hiddenPk  = "f22ae8270bf4510d059d550a9716f317e986c6ab6cad478945ea642124641d75"
)

func infoOf(t *testing.T, e nostr.Event) (string, map[string]any) {
	t.Helper()
	var c struct {
		Type string         `json:"type"`
		Info map[string]any `json:"info"`
	}
	if err := json.Unmarshal([]byte(e.Content), &c); err != nil {
		t.Fatalf("content: %v", err)
	}
	return c.Type, c.Info
}

func TestChannelNotices_IncludeOperatorPubkey(t *testing.T) {
	ctx := apicontext.New()
	names := map[string]string{opPk: "Alice"}
	pub := &capturePublisher{}
	n := NewChannelNotifier(pub)

	if err := n.NotifyChannelCreated(ctx, opPk, "ch1", "Photography", names); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyChannelUpdated(ctx, opPk, "ch1", "New name", false,
		ChannelUpdateFlags{NameChanged: true, DescriptionChanged: true}, names); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyChannelDisbanded(ctx, opPk, "ch1", names); err != nil {
		t.Fatal(err)
	}

	want := []struct {
		typ  string
		keys map[string]any
	}{
		{"channelCreated", map[string]any{"username": "Alice", "channelName": "Photography", "pubkey": opPk}},
		{"channelNameChanged", map[string]any{"username": "Alice", "channelName": "New name", "pubkey": opPk}},
		{"channelDescChanged", map[string]any{"username": "Alice", "pubkey": opPk}},
		{"channelDissolved", map[string]any{"username": "Alice", "pubkey": opPk}},
	}
	if len(pub.events) != len(want) {
		t.Fatalf("events=%d want %d", len(pub.events), len(want))
	}
	for i, w := range want {
		typ, info := infoOf(t, pub.events[i])
		if typ != w.typ {
			t.Errorf("[%d] type=%s want %s", i, typ, w.typ)
		}
		if len(info) != len(w.keys) {
			t.Errorf("[%d] %s info=%v want exactly %v", i, typ, info, w.keys)
		}
		for k, v := range w.keys {
			if info[k] != v {
				t.Errorf("[%d] %s info.%s=%v want %v", i, typ, k, info[k], v)
			}
		}
	}
}

func TestChannelMemberRemoved_PubkeysRespectHidden(t *testing.T) {
	ctx := apicontext.New()
	names := map[string]string{visiblePk: "Bob", hiddenPk: "Hidden"}
	for _, tc := range []struct {
		name       string
		removed    []RemovedMember
		wantPubkey any // nil = omitted
		wantUser   string
		wantAnon   bool
	}{
		{"visible only", []RemovedMember{{Pubkey: visiblePk}}, visiblePk, "Bob", false},
		{"hidden first, then visible", []RemovedMember{{Pubkey: hiddenPk, IsHidden: true}, {Pubkey: visiblePk}}, visiblePk, "Bob", false},
		{"all hidden: no member pubkey", []RemovedMember{{Pubkey: hiddenPk, IsHidden: true}}, nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pub := &capturePublisher{}
			n := NewMemberNotifier(pub, nil)
			if err := n.NotifyMembersRemoved(ctx, opPk, "ch1", tc.removed, names); err != nil {
				t.Fatal(err)
			}
			if len(pub.events) != 1 {
				t.Fatalf("events=%d", len(pub.events))
			}
			typ, info := infoOf(t, pub.events[0])
			if typ != "channelMemberRemoved" {
				t.Errorf("type=%s", typ)
			}
			if info["operatorPubkey"] != opPk {
				t.Errorf("operatorPubkey=%v", info["operatorPubkey"])
			}
			got, present := info["pubkey"]
			if tc.wantPubkey == nil && present {
				t.Errorf("pubkey must be omitted when all hidden, got %v", got)
			}
			if tc.wantPubkey != nil && got != tc.wantPubkey {
				t.Errorf("pubkey=%v want %v", got, tc.wantPubkey)
			}
			if info["username"] != tc.wantUser || info["allAnonymous"] != tc.wantAnon ||
				info["number"] != float64(len(tc.removed)) {
				t.Errorf("legacy fields changed: %v", info)
			}
			if b := pub.events[0].Content; strings.Contains(b, hiddenPk) {
				t.Errorf("hidden member pubkey leaked: %s", b)
			}
		})
	}
}
