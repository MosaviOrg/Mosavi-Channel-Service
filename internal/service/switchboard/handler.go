package switchboard

import (
	"context"
	"time"

	gosb "github.com/MosaviOrg/Mosavi-Go-Common/switchboard"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// presenceEventOnline is the online value of PresenceEvent.Event (offline is "offline").
const presenceEventOnline = "online"

// NewHandler constructs the set of SDK inbound event callbacks (Direction A).
//
// It directly returns the SDK's gosb.Handler value, which fx Provides to
// infra.RegisterSwitchboardRuntime to be attached to the Run loop.
//
// Callback dependencies (transferRepo / channelNotifier etc.) are held via closures; outbound pushes (Direction B)
// are handled by channelNotifier / memberNotifier / memberQueryNotifier in this package (each holding
// the SwitchboardClient transport to call Push).
func NewHandler(
	channelRepo repo.ChannelRepository,
	transferRepo repo.ChannelTransferRepository,
	channelNotifier ChannelNotifier,
) gosb.Handler {
	cb := &callbacks{
		channelRepo:     channelRepo,
		transferRepo:    transferRepo,
		channelNotifier: channelNotifier,
	}
	return gosb.Handler{
		OnPresence: cb.OnPresence,
		// client_message is left nil so the SDK acks and discards it automatically; this service does not subscribe to it for now.
	}
}

// callbacks holds the inbound event callbacks the service layer provides to the Switchboard SDK, together with their dependencies;
// currently the instance is only constructed and referenced by closures inside NewHandler, and is not exposed externally.
type callbacks struct {
	channelRepo     repo.ChannelRepository
	transferRepo    repo.ChannelTransferRepository
	channelNotifier ChannelNotifier
}

// presenceQueryFailures rate-limits the WARN line for failed pending-transfer lookups on presence events.
var presenceQueryFailures = log.NewLimiter(time.Minute)

// OnPresence handles client online / offline events.
//
// On online, it resends the transferOwner of all "still active" pending transfers under that pubkey
// (EVENT-001): triggered by a new WS connection after the transferee clears data / reconnects after a disconnect,
// restoring the transfer banner that relied only on a one-off WS event (the full-sync API-032 does not return it, and API-021 is a
// separate notification UI; the banner's only data source is this transferOwner WS). Offline is ignored.
//
// Design constraints (see EVENT-001):
//   - Only push to the ev.Pubkey that just came online (not both sides; triggered per connection); one transferOwner(pending) per entry
//   - Expiry is filtered only by the repo SQL with expires_at>now; this path does no lazy expiry writes and does not push expired
//     (revocation is handled by transferOwner(expired) on the cron / leave paths)
//   - Multi-device / frequent reconnects accept idempotent redundancy and are not deduplicated
//   - A DB query failure only logs + return nil (no RetryableError): avoids retrying every online
//     event and piling up; a missed resend self-heals on the next reconnect
//
// Returning nil means handled (the SDK acknowledges the stream entry).
func (c *callbacks) OnPresence(_ context.Context, ev gosb.PresenceEvent) error {
	apiCtx := apicontext.New()
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	// One line per connect / disconnect of every user: DEBUG.
	logger.Debugf("%s presence event=%s pubkey=%s device=%s env=%s",
		constants.LogPrefixSwitchboard, ev.Event, logmask.Pubkey(ev.Pubkey), logmask.Pubkey(ev.DeviceID), ev.Environment)

	if ev.Event != presenceEventOnline || ev.Pubkey == "" {
		return nil
	}

	// now is both the repo's expiry-filter baseline and the starting point for measuring the resend duration.
	now := time.Now()
	transfers, err := c.transferRepo.ListActivePendingByPubkey(apiCtx, ev.Pubkey, now)
	if err != nil {
		// A query failure only logs and is not retried (see the function comment); it self-heals on the next reconnect.
		// Rate-limited: during a database outage every online event fails the same way.
		presenceQueryFailures.Warnf(logger, "%s presence resend fail pubkey=%s reason=query_error err=%v",
			constants.LogPrefixSwitchboard, logmask.Pubkey(ev.Pubkey), err)
		return nil
	}
	if len(transfers) == 0 {
		// The vast majority of online events take this branch; it is logged explicitly to distinguish it from "found but not pushed".
		logger.Debugf("%s presence resend skip pubkey=%s reason=no_active_pending",
			constants.LogPrefixSwitchboard, logmask.Pubkey(ev.Pubkey))
		return nil
	}

	attempted := 0
	for _, tr := range transfers {
		if tr == nil {
			continue
		}
		data := &res.ApplyChangeOwnerResponseData{
			ChannelId:    tr.ChannelID,
			ApplyId:      tr.TransferID,
			TargetPubkey: tr.ToPubkey,
			ExpiredAt:    tr.ExpiresAt.UnixMilli(),
			Status:       modelgorm.TransferStatusPending,
		}
		logger.Debugf("%s presence resend transfer pubkey=%s channel=%s apply_id=%s expired_at=%d",
			constants.LogPrefixSwitchboard, logmask.Pubkey(ev.Pubkey), tr.ChannelID, tr.TransferID, data.ExpiredAt)
		// Push one by one only to the ev.Pubkey that just came online; a failure is logged inside the notifier and does not interrupt the remaining resends.
		_ = c.channelNotifier.ResendPendingTransfer(apiCtx, data, ev.Pubkey)
		attempted++
	}
	// attempted is "the number handed over to the notifier", not the number delivered: ResendPendingTransfer always returns
	// nil (failures only log); for actual delivery results see the push ok/fail logs at the Pusher layer.
	logger.Infof("%s presence resend done pubkey=%s pending=%d attempted=%d cost_ms=%d",
		constants.LogPrefixSwitchboard, logmask.Pubkey(ev.Pubkey), len(transfers), attempted, time.Since(now).Milliseconds())
	return nil
}
