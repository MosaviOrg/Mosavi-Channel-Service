package switchboard

import (
	"context"
	"encoding/json"
)

// SwitchboardClient is the minimal transport interface of the Switchboard path.
//
// The business Notifier implementations (channelNotifier / memberNotifier / memberQueryNotifier)
// hold this interface and call Push to deliver the wired JSON payload to the Switchboard SDK.
// In production, fx injects *internal/pkg/switchboard.Pusher (which implements this interface's Push
// method naturally, i.e. duck typing); during ita tests fx.Decorate injects a spy implementation that records calls.
//
// The interface is not defined in the internal/pkg/switchboard package, to avoid reverse changes to dependencies;
// this interface only lists the methods the business Notifiers currently use (only Push).
type SwitchboardClient interface {
	Push(ctx context.Context, pubkeys []string, payload json.RawMessage, encryptKey string) error
}
