// Package switchboard is the transport-layer wrapper for the channel service's integration with Mosavi Switchboard.
//
// It is only a thin wrapper for outbound (Direction B) push: the business side holds a *Pusher
// and just calls Push / PushToOne / PushPersonalized; the underlying SDK types do not leak out.
// The inbound (Direction A) callback still lives in internal/service (which holds business dependencies such as repo),
// and the switchboard.Handler value provided by service.NewSwitchboardHandler is
// injected into the SDK Run chain by infra.RegisterSwitchboardRuntime.
//
// # Trace logging
//
// All outbound pushes are funneled through this single file, so every Push / PushPersonalized produces one
// key=value structured log line (DEBUG on success / ERROR on failure, the ERROR lines rate-limited to one per minute with
// the rest at DEBUG), and each Notifier does not need to add its own instrumentation.
// For log-system queries, see the method comment of Push.
package switchboard

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	sdk "github.com/MosaviOrg/Mosavi-Go-Common/switchboard"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
)

// Truncation parameters for the audience summary: a channel-wide broadcast can reach thousands of pubkeys, and the log keeps only the short prefixes of the first few
// for manual comparison; the full audience size is carried by the targets field.
const (
	logPubkeyPreviewMax = 3 // maximum number of pubkeys listed
	logPubkeyPrefixLen  = 8 // prefix length kept for each pubkey
)

// pushFailures rate-limits the ERROR line of failed pushes: while the push streams are unavailable every push fails the
// same way. The held-back lines are written at DEBUG and counted in the next ERROR line.
var pushFailures = log.NewLimiter(time.Minute)

// Pusher is the outbound push facade, wrapping the SDK Client's SendForward / Broadcast.
// Business code should push outbound only through Pusher and not hold *sdk.Client directly.
type Pusher struct {
	client *sdk.Client
}

// NewPusher is wired by fx; the SDK Client is Provided in the infra container.
func NewPusher(client *sdk.Client) *Pusher {
	return &Pusher{client: client}
}

// Push pushes the same payload to multiple pubkeys (broadcast of public messages).
//
// The frame received by all target clients is identical (same Data + same EncryptKey),
// suitable for scenarios such as channel announcements / system notices where all subscribers share the same ciphertext.
//
// For per-pubkey personalized encryption (e.g. end-to-end encrypted group messages), use PushPersonalized.
//
// Offline pubkeys (not in the gateway registry gwpush:route:{pubkey}) are silently skipped and do not count as failures.
// If some stream writes fail, an aggregated error description is returned, but the parts that succeeded still arrive.
//
// payload is arbitrary JSON, parsed by the frontend as ForwardMsg.Data; an empty encryptKey means plaintext.
//
// # Trace log semantics (important)
//
// On success "push ok" is logged at DEBUG (run with LogLevel = "debug" to see it), but **it does not mean delivered**: when all target pubkeys are offline
// (not in the gateway registry), the SDK's SendForward silently returns nil, and nothing is written to the streams. The
// targets in the log is the **requested audience count**, not the actual delivery count: SendForward does not return the offline pubkeys, so the business side cannot distinguish
// "delivered N messages" from "everyone offline, delivered 0". When investigating "the user did not receive the push", "push ok" can only
// prove that the server has handed the message to the SDK; you still need to check the gateway registry to confirm whether that pubkey was online at the time.
//
// Log-system query example (the logs are zap JSON with fields auto-expanded, so parse
// is applied to msg rather than @message; trace.id contains a dot and needs backticks):
//
//	fields @timestamp, msg, `trace.id`
//	| filter msg like /\[Switchboard\] push/
//	| parse msg "action=* targets=* bytes=* encrypted=* cost_ms=*" as action, targets, bytes, encrypted, cost_ms
//	| sort @timestamp desc
//
// Trace one push for a single user (the pubkeys field is a digest of the first 8 characters, so use prefix matching):
//
//	filter msg like /\[Switchboard\]/ and msg like /aaaaaaaa/
func (p *Pusher) Push(
	ctx context.Context,
	pubkeys []string,
	payload json.RawMessage,
	encryptKey string,
) error {
	if len(pubkeys) == 0 {
		return nil
	}
	if p.client == nil {
		return fmt.Errorf("switchboard pusher: client not initialized")
	}

	logger := loggerFor(ctx)
	action := actionOf(payload)
	start := time.Now()

	err := p.client.SendForward(ctx, pubkeys, payload, encryptKey)

	costMs := time.Since(start).Milliseconds()
	if err != nil {
		pushFailures.Errorf(logger, "%s push fail action=%s targets=%d bytes=%d encrypted=%t cost_ms=%d pubkeys=%v err=%v",
			constants.LogPrefixSwitchboard, action, len(pubkeys), len(payload),
			encryptKey != "", costMs, logmask.Pubkeys(pubkeys[:min(len(pubkeys), logPubkeyPreviewMax)]), err)
		return err
	}
	logger.Debugf("%s push ok action=%s targets=%d bytes=%d encrypted=%t cost_ms=%d pubkeys=%v",
		constants.LogPrefixSwitchboard, action, len(pubkeys), len(payload),
		encryptKey != "", costMs, logmask.Pubkeys(pubkeys[:min(len(pubkeys), logPubkeyPreviewMax)]))
	return nil
}

// PushToOne is the single-pubkey convenience form of Push.
//
// Equivalent to p.Push(ctx, []string{pubkey}, payload, encryptKey), used for 1:1 notifications /
// scenarios such as re-pushing on coming online that target a single user. The log is produced uniformly by Push; this method adds no instrumentation.
func (p *Pusher) PushToOne(
	ctx context.Context,
	pubkey string,
	payload json.RawMessage,
	encryptKey string,
) error {
	if pubkey == "" {
		return fmt.Errorf("switchboard pusher: pubkey is empty")
	}
	return p.Push(ctx, []string{pubkey}, payload, encryptKey)
}

// PushPersonalized computes the payload separately for each target pubkey and then pushes, suitable for
// per-pubkey end-to-end encryption (e.g. group messages with NIP-44 / Hybrid encryption, where each member has their own
// EncryptedKey).
//
// payloadFn is called in the SDK's worker pool (default 50 concurrent); the business side must ensure it is thread-safe.
// If payloadFn returns an error, that pubkey is skipped without affecting delivery to other pubkeys.
//
// An aggregated error is returned when all pubkeys fail, otherwise nil is returned - consistent with the semantics of Push.
//
// The trace log uses the verb "broadcast" to distinguish it from Push; the payload is generated per person by payloadFn,
// which Pusher cannot inspect, so there is no action field.
func (p *Pusher) PushPersonalized(
	ctx context.Context,
	pubkeys []string,
	payloadFn sdk.PayloadFn,
) error {
	if len(pubkeys) == 0 {
		return nil
	}
	if payloadFn == nil {
		return fmt.Errorf("switchboard pusher: payloadFn is required")
	}
	if p.client == nil {
		return fmt.Errorf("switchboard pusher: client not initialized")
	}

	logger := loggerFor(ctx)
	start := time.Now()

	err := p.client.Broadcast(ctx, pubkeys, payloadFn)

	costMs := time.Since(start).Milliseconds()
	if err != nil {
		pushFailures.Errorf(logger, "%s broadcast fail targets=%d cost_ms=%d pubkeys=%v err=%v",
			constants.LogPrefixSwitchboard, len(pubkeys), costMs, logmask.Pubkeys(pubkeys[:min(len(pubkeys), logPubkeyPreviewMax)]), err)
		return err
	}
	logger.Debugf("%s broadcast ok targets=%d cost_ms=%d pubkeys=%v",
		constants.LogPrefixSwitchboard, len(pubkeys), costMs, logmask.Pubkeys(pubkeys[:min(len(pubkeys), logPubkeyPreviewMax)]))
	return nil
}

// traceCarrier is naturally satisfied by *apicontext.ApiContext (duck typing).
//
// This package does not import apicontext - ApiContext stores TraceId as a field rather than in ctx.Value,
// so log.WithContext cannot extract it; a minimal interface assertion is used to avoid introducing lateral dependencies between pkg layers.
type traceCarrier interface {
	GetTraceId() string
	GetRootTraceId() string
}

// loggerFor builds a logger from the trace ID in ctx; for a ctx that is not an ApiContext (e.g. the
// context.Background passed in by cron) it falls back to log.WithContext; logs are still produced, just without trace fields.
func loggerFor(ctx context.Context) *log.ContextLogger {
	if tc, ok := ctx.(traceCarrier); ok {
		return log.WithTraceIds(tc.GetTraceId(), tc.GetRootTraceId())
	}
	return log.WithContext(ctx)
}

// actionOf takes the top-level action field from the wire payload (the {action, data} structure built by the business side).
// Returns "unknown" when parsing fails or the field is missing, and never affects the push itself.
func actionOf(payload json.RawMessage) string {
	var probe struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil || probe.Action == "" {
		return "unknown"
	}
	return probe.Action
}

// summarizePubkeys produces an audience summary: lists at most the first logPubkeyPreviewMax pubkeys, each with its first
// logPubkeyPrefixLen characters, and ends the rest with +N - to avoid a single log line bloating on a channel-wide broadcast.
func summarizePubkeys(pubkeys []string) string {
	if len(pubkeys) == 0 {
		return "-"
	}
	shown := min(len(pubkeys), logPubkeyPreviewMax)
	var sb strings.Builder
	for i := range shown {
		if i > 0 {
			sb.WriteByte(',')
		}
		pk := pubkeys[i]
		if len(pk) > logPubkeyPrefixLen {
			pk = pk[:logPubkeyPrefixLen]
		}
		sb.WriteString(pk)
	}
	if rest := len(pubkeys) - shown; rest > 0 {
		sb.WriteByte('+')
		sb.WriteString(strconv.Itoa(rest))
	}
	return sb.String()
}
