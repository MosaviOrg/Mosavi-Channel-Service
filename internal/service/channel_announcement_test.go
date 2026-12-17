package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
)

// The announcement event is relayed as is, so it must be the caller's own channel message for this channel
// (same rule as InviteMembers' eventList).
func announcementEvent(pubkey string, kind int, tags [][]string) req.NostrEvent {
	return req.NostrEvent{
		ID: strings.Repeat("a", 64), Pubkey: pubkey, CreatedAt: 1, Kind: kind,
		Tags: tags, Content: "[Announcement]\nhello", Sig: strings.Repeat("b", 128),
	}
}

func TestIsOwnAnnouncementEvent(t *testing.T) {
	caller := strings.Repeat("c", 64)
	other := strings.Repeat("d", 64)
	const ch = "channel-1"
	cases := []struct {
		name string
		ev   req.NostrEvent
		want bool
	}{
		{"caller's channel message for this channel", announcementEvent(caller, 4001, [][]string{{"p", ch}, {"nonce", "x"}}), true},
		{"signed by someone else", announcementEvent(other, 4001, [][]string{{"p", ch}}), false},
		{"wrong kind (DM)", announcementEvent(caller, 4, [][]string{{"p", ch}}), false},
		{"wrong kind (metadata)", announcementEvent(caller, 0, [][]string{{"p", ch}}), false},
		{"for another channel", announcementEvent(caller, 4001, [][]string{{"p", "channel-2"}}), false},
		{"first p tag is another channel", announcementEvent(caller, 4001, [][]string{{"p", "channel-2"}, {"p", ch}}), false},
		{"no p tag", announcementEvent(caller, 4001, [][]string{{"nonce", "x"}}), false},
		{"empty p tag", announcementEvent(caller, 4001, [][]string{{"p"}}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, reason := isOwnAnnouncementEvent(tc.ev, caller, ch); got != tc.want {
				t.Fatalf("got %v (%s), want %v", got, reason, tc.want)
			}
		})
	}
}

// UpdateChannel rejects a foreign / wrong-kind announcement event before any database or relay access.
func TestUpdateChannelRejectsForeignAnnouncementEvent(t *testing.T) {
	caller := strings.Repeat("c", 64)
	other := strings.Repeat("d", 64)
	const ch = "channel-1"
	text := `{"author":"x","content":"hello","createdAt":1}`
	for name, ev := range map[string]req.NostrEvent{
		"other author":  announcementEvent(other, 4001, [][]string{{"p", ch}}),
		"wrong kind":    announcementEvent(caller, 1, [][]string{{"p", ch}}),
		"other channel": announcementEvent(caller, 4001, [][]string{{"p", "channel-2"}}),
	} {
		t.Run(name, func(t *testing.T) {
			list := []req.NostrEvent{ev}
			s := &Channel{} // no dependencies: the check must return before touching any of them
			_, err := s.UpdateChannel(&apicontext.ApiContext{}, ch, req.UpdateChannelParams{Announcement: &text, EventList: &list}, caller)
			if !errors.Is(err, xerror.RequestParamsValidateError) {
				t.Fatalf("err = %v, want RequestParamsValidateError", err)
			}
		})
	}
}
