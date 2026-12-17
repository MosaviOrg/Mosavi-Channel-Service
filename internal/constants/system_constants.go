package constants

// ========== HTTP Headers ==========
const (
	HeaderPubkey        = "Pubkey"
	HeaderContentEK     = "x-content-ek" // encrypted transport: AES key wrapped with NIP-44
	HeaderContentLength = "Content-Length"

	// Tracing headers: Trace-Id is per request; Root-Trace-Id is the cross-service root (= span parent).
	HeaderTraceID     = "Trace-Id"
	HeaderRootTraceID = "Root-Trace-Id"
)

// ========== Database ==========
const (
	// UserSchema is the schema holding the Mosavi-Api-Service user profile tables (user_profile / user_preferences) (used when DBConfig.UserSchema is not configured).
	UserSchema = "mosavi_user"
)

// ========== Log prefixes (uniform log search across layers) ==========
const (
	LogPrefixMiddleware = "[Middleware]"
	LogPrefixController = "[Controller]"
	LogPrefixService    = "[Service]"
	LogPrefixRepo       = "[Repo]"
	LogPrefixCron       = "[Cron]" // cmd/cron job variant entry

	// LogPrefixSwitchboard Switchboard inbound/outbound chain (runtime wiring / outbound Push / inbound callbacks).
	// LogPrefixSwitchboardSDK is the prefix for SDK-internal logs after translation by the adapter.
	// Both start with "[Switchboard", so a single log-system filter can capture the whole chain.
	LogPrefixSwitchboard    = "[Switchboard]"
	LogPrefixSwitchboardSDK = "[Switchboard SDK]"

	// LogPrefixSubscription channel subscription stream background components (observer management / cross-instance broadcast).
	LogPrefixSubscription = "[Subscription]"
)
