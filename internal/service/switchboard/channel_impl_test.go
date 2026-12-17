package switchboard

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// decodeTransferOwner decodes the action and data of a transferOwner wire.
func decodeTransferOwner(t *testing.T, payload json.RawMessage) (string, res.ApplyChangeOwnerResponseData) {
	t.Helper()
	var envelope struct {
		Action string                           `json:"action"`
		Data   res.ApplyChangeOwnerResponseData `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("failed to parse transferOwner wire: %v | raw=%s", err, string(payload))
	}
	return envelope.Action, envelope.Data
}

// ResendPendingTransfer pushes to a single pubkey only (excluding from); wire=transferOwner(pending); fields are mapped correctly.
func TestResendPendingTransfer_WireAndSingleAudience(t *testing.T) {
	sb := &recordingSb{}
	n := NewChannelNotifier(sb, nil) // ResendPendingTransfer does not touch channelRepo

	const receiver = "receiverpubkey0000000000000000000000000000000000000000000000000000"
	data := &res.ApplyChangeOwnerResponseData{
		ChannelId:    "chan-1",
		ApplyId:      "apply-1",
		TargetPubkey: receiver,
		ExpiredAt:    1893456000000,
		Status:       "pending",
	}

	if err := n.ResendPendingTransfer(apicontext.New(), data, receiver); err != nil {
		t.Fatalf("ResendPendingTransfer returned error: %v", err)
	}

	if len(sb.pushes) != 1 {
		t.Fatalf("expected 1 Push, got %d", len(sb.pushes))
	}
	got := sb.pushes[0]
	// The audience is exactly [receiver] -- a single person, excluding fromPubkey (unlike NotifyOwnerTransferred, which targets both sides).
	if len(got.pubkeys) != 1 || got.pubkeys[0] != receiver {
		t.Fatalf("expected audience [%q], got %v (resend only pushes to the user coming online)", receiver, got.pubkeys)
	}

	action, inner := decodeTransferOwner(t, got.payload)
	if action != "transferOwner" {
		t.Errorf("expected action transferOwner, got %q", action)
	}
	if inner.Status != "pending" {
		t.Errorf("expected status pending, got %q", inner.Status)
	}
	if inner.ChannelId != "chan-1" || inner.ApplyId != "apply-1" || inner.TargetPubkey != receiver || inner.ExpiredAt != 1893456000000 {
		t.Errorf("payload field mapping is wrong: %+v", inner)
	}
}

// A Push failure only logs and returns no error (a read-only resend outside the transaction; on failure it self-heals on the next reconnect).
func TestResendPendingTransfer_PushError_SwallowedNoError(t *testing.T) {
	sb := &recordingSbErr{}
	n := NewChannelNotifier(sb, nil)
	data := &res.ApplyChangeOwnerResponseData{ChannelId: "c", ApplyId: "a", TargetPubkey: "r", Status: "pending"}
	if err := n.ResendPendingTransfer(apicontext.New(), data, "r"); err != nil {
		t.Fatalf("a Push failure should be swallowed and return nil, got %v", err)
	}
}

// recordingSbErr always fails Push, used to verify the resend failure semantics.
type recordingSbErr struct{}

func (recordingSbErr) Push(_ context.Context, _ []string, _ json.RawMessage, _ string) error {
	return errors.New("push failed")
}
