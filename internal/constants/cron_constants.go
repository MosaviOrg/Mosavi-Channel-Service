package constants

// ========== Cron job names (shared by the cmd/cron runJob switch and the external scheduler's command) ==========
//
// When adding a cron job:
//  1. add a method to service.Cron
//  2. add a case to cmd/cron.runJob
//  3. add a constant here
//  4. the external scheduler runs the binary with ["--mode=cron", "--job=<the value here>"]
const (
	// JobNameHeartbeat is the wiring-chain liveness probe job: if it runs through, the scheduler -> process
	// -> app.NewCron -> service.Cron chain has no problems; no business side effects.
	JobNameHeartbeat = "heartbeat"

	// JobNameSweepTransferExpiry is the proactive scan job for the 72h channel transfer timeout:
	// scans rows in channel_transfers with status='pending' and an expired expires_at, and sets them in batch to
	// expired, then derives an expiry push for each (Switchboard transferOwner(expired) + mobile push
	// + red dot). Fills the gap of "transfers that timed out and were never accessed" - which the in-transaction lazy expiry cannot cover.
	// Recommended scheduler frequency: 1~5 minutes.
	JobNameSweepTransferExpiry = "sweep-transfer-expiry"

	// JobNameAlphabeticBackfill is the AlphabeticIndex precomputed-column backfill job: scans
	// existing rows in channels.name / channel_members.alias whose *_romaji is empty, converts them row by row and writes back
	// name_romaji/name_group / alias_romaji/alias_group. Writes already compute these for new/changed rows, so this
	// job backfills existing rows (first launch) + recomputes everything after a conversion rule upgrade. Triggered manually or by a low-frequency scheduler entry.
	JobNameAlphabeticBackfill = "alphabetic-backfill"
)
