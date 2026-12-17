package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
)

// Cross-instance broadcast: this instance's own echo and messages with more than 256 pubkeys are dropped, and changes from other instances are restored as is.
func TestRemoteChangeFiltersEchoAndOversize(t *testing.T) {
	encode := func(m broadcastMessage) []byte {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	change := subscription.Change{Pubkeys: []string{"pk"}, ChannelID: "c"}
	if got, ok := remoteChange(encode(broadcastMessage{Change: change, Origin: "other"}), "self"); !ok || got.ChannelID != "c" || got.Pubkeys[0] != "pk" {
		t.Fatalf("remote change lost: %+v %v", got, ok)
	}
	if _, ok := remoteChange(encode(broadcastMessage{Change: change, Origin: "self"}), "self"); ok {
		t.Fatal("self echo applied")
	}
	if _, ok := remoteChange(encode(broadcastMessage{Change: subscription.Change{Pubkeys: strings.Split(strings.Repeat("p,", 257), ",")[:257]}, Origin: "other"}), "self"); ok {
		t.Fatal("oversize broadcast applied")
	}
	if _, ok := remoteChange([]byte("{"), "self"); ok {
		t.Fatal("broken payload applied")
	}
}
