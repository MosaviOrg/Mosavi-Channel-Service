package infra_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Go-Common/encrypt"
	"github.com/MosaviOrg/Mosavi-Go-Common/pushstream"
	"github.com/MosaviOrg/Mosavi-Go-Common/shardlease"
)

// Pushes are written to the gateway sharded stream as the encrypted frame of SB's rules for channel-chat: encrypted with
// MosaviServiceNsec (not the outbound event signing private key). The entry carries one frame for every connection of
// the recipient; nothing in it depends on the client version.
func TestSwitchboardForwardViaStream(t *testing.T) {
	addr, rdb := startRedis(t)
	ctx := context.Background()
	// The encryption fixture is the same as go-common encrypt/hybrid_test.go.
	const nsec = "c0b97ea3dcee624a5acd39d457f294941b768305ca8ab396e741561cbcd4df9c"
	const pk = "0569bfc7a103ede7a44b78d4c97f7d6d4cb1a809c42b9929468bbed1fac71282"
	client, err := infra.NewSwitchboardClient(model.Env{
		Basic: model.Basic{MosaviServiceNsec: nsec},
		Switchboard: model.SwitchboardConfig{
			Category: "channel-chat", InstanceID: "i1",
			Redis: model.SwitchboardRedis{Addr: addr},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := shardlease.EnsureStreams(ctx, rdb, pushstream.Prefix, pushstream.Group, pushstream.Shards); err != nil {
		t.Fatal(err)
	}
	if err := rdb.HSet(ctx, pushstream.RouteKey(pk), "gw-1", "1").Err(); err != nil {
		t.Fatal(err)
	}

	if err := client.SendForward(ctx, []string{pk}, json.RawMessage(`{"n":1}`), ""); err != nil {
		t.Fatal(err)
	}
	entries, err := rdb.XRange(ctx, shardlease.StreamName(pushstream.Prefix, shardlease.ShardOf(pk, pushstream.Shards)), "-", "+").Result()
	if err != nil || len(entries) != 1 {
		t.Fatalf("XRANGE = %d entries, %v; want 1", len(entries), err)
	}
	m, err := pushstream.Decode(entries[0].Values)
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Category   string `json:"category"`
		EncryptKey string `json:"encrypt_key"`
		Data       string `json:"data"`
	}
	if err := json.Unmarshal(m.Payload, &frame); err != nil || frame.Category != "channel-chat" || frame.EncryptKey == "" {
		t.Fatalf("entry is not an encrypted channel-chat frame: %+v (%v)", m, err)
	}
	if plain, err := encrypt.HybridDecryptAES(frame.EncryptKey, frame.Data, pk, nsec); err != nil || string(plain) != `{"n":1}` {
		t.Fatalf("payload decrypts to %q, %v", plain, err)
	}
}
