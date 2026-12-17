package model

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/spf13/viper"
)

var EnvConfig = Env{}

// SubscriptionConfig limits the instance capacity of stream subscriptions (zero values use defaults).
type SubscriptionConfig struct {
	MaxUsers     int
	MaxObservers int
	MaxQueries   int
	// Disabled is a rollback switch: new subscription streams return 503, and after business commits it stops triggering and cross-instance broadcasting.
	Disabled bool
}

type Env struct {
	Subscription   SubscriptionConfig
	Basic          Basic
	DBConfig       DBConfig
	Switchboard    SwitchboardConfig
	Relay          RelayConfig
	InternalConfig InternalConfig
	// LinkSecurity holds the invite link hardening switches, read only from process environment variables, see env_link_security.go.
	LinkSecurity LinkSecurityConfig `mapstructure:"-"`
}

type Basic struct {
	Env         string
	HttpAddress string
	LogLevel    string // debug/info/warn/error/fatal; env LOG_LEVEL overrides it
	// MosaviServiceNsec is the server private key (hex); used for NIP-44 decryption of requests / encryption of responses in encrypted transport.
	// The platform shares the same server key pair (consistent with the group service).
	MosaviServiceNsec string
	// MosaviEventNsec is the signing private key (hex) dedicated to outbound events; on Relay publish the
	// publisher internally Signs with this key (see WithSignKey in internal/infra/relay.go).
	// Decoupled from the MosaviServiceNsec used for NIP-44 encryption/decryption, so that the event author pubkey is independent of the server key.
	MosaviEventNsec string
}

func (b *Basic) IsRelease() bool { return b.Env == "release" }
func (b *Basic) IsDebug() bool   { return b.Env == "debug" }
func (b *Basic) IsTest() bool    { return b.Env == "test" }

type DBConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	Database string
	Schema   string // schema dedicated to the channel service
	SSLMode  string
	TimeZone string
	// UserSchema is the schema holding the Mosavi-Api-Service user profile tables; when empty it is constants.UserSchema, read via UserTable()
	UserSchema string
}

// UserTable is the full name (schema.table) of the Mosavi-Api-Service user profile table: DBConfig.UserSchema in env takes precedence,
// and when not configured it is constants.UserSchema (mosavi behavior unchanged). Deployments where the user table lives in another schema specify it in env.
func (d DBConfig) UserTable(table string) string {
	schema := strings.TrimSpace(d.UserSchema)
	if schema == "" {
		schema = constants.UserSchema
	}
	return schema + "." + table
}

// Test-time DB environment variables (aligned with internal/testutil.DefaultRequiredEnvVars).
// Setting any one of the variables counts as "test time": env.toml may be missing and these variables fill DBConfig directly.
var testDBEnvVars = []string{
	"CHANNEL_TEST_DB_HOST",
	"CHANNEL_TEST_DB_PORT",
	"CHANNEL_TEST_DB_USER",
	"CHANNEL_TEST_DB_PASSWORD",
	"CHANNEL_TEST_DB_DATABASE",
	"CHANNEL_TEST_DB_SCHEMA",
}

func isTestEnvActive() bool {
	for _, k := range testDBEnvVars {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// SwitchboardConfig describes the deployment parameters for this service's integration with Switchboard.
// The field meanings correspond to mosavi-go-common/switchboard.Config; the two have similar structures
// but are mapped explicitly via internal/infra/switchboard.go, to avoid coupling the business config
// directly to SDK types, so that later config field additions/removals do not spread into env.toml.
type SwitchboardConfig struct {
	// Category is the category name registered with sw, and also the outer category field of the SDK downstream wire
	// (the routing entry of the frontend handleMessage). The Mosavi apps expect "channel-chat".
	// The business side no longer wraps the envelope by hand; the SDK wraps it exactly once.
	Category string
	// InstanceID is this instance's consumer name in the service stream's consumer group.
	// When InstanceID is empty the SDK auto-detects via container metadata -> HOSTNAME -> UUID.
	InstanceID string
	// Redis holds the service stream (upstream: client messages / online events sent by SB), the ws-gateway sharded
	// streams and the gateway registry (downstream pushes). It must be the same Redis DB that Switchboard and ws-gateway use.
	Redis SwitchboardRedis
}

type SwitchboardRedis struct {
	Addr     string
	Password string
	DB       int
	TLS      bool
}

// RelayConfig describes the parameters for this service's outbound Nostr Relay integration.
//
// SignKey is taken from Basic.MosaviEventNsec (a signing private key dedicated to outbound events, decoupled from the
// MosaviServiceNsec used for NIP-44 encryption/decryption); this struct only lists the Relay server list. When URLs is empty, the PublishAsync enqueue in the channelNotifier implementation
// is short-circuited inside the go-common relay.Client (no Relays -> a single failure result); a failure is only logged and
// does not block the main request.
type RelayConfig struct {
	// URLs is the Nostr Relay server list (wss:// or ws://).
	URLs []string
}

// InternalConfig consolidates this service's outbound HTTP integration parameters for **other internal services**:
//
//   - push server (unified exit for mobile push): channel transfer push
//     is sent through it, aligned with how Mosavi-Group-Service calls group transfer push
//
//   - Mosavi-Api-Service internal user profile interface (POST /internal/v1/users/profiles):
//     the username field of grey-text events is resolved by batch-fetching kind:0 metadata.name by pubkey
//
// An empty BaseUrl is treated as the corresponding capability being "not configured": the push transport silently skips, and NameResolver returns
// an empty name, neither blocking business (local dev / test time does not need these downstream services).
type InternalConfig struct {
	// PushServerBaseUrl is the push server base URL (e.g. http://push.example.com:8080).
	PushServerBaseUrl string
	// PushServerPath is the push message endpoint path; copies the group baseline, pointing to the push server
	// pushGroupMessage (routes recipients via extra.pubkey, not relying on chatType
	// determineRecipients). Whether channels should keep reusing this endpoint is not yet confirmed;
	// it can be switched by config without code changes.
	PushServerPath string
	// PushMessagePath is the push server DM endpoint path; the channel card DM push
	// goes through this endpoint (handleDM, chatType=1, recipients routed by chatId),
	// different from PushServerPath (extra.pubkey routing). When empty the default /pushMessage is used.
	PushMessagePath string
	// MossAPIBaseUrl is the Mosavi-Api-Service base URL (e.g. http://api.example.com:8080).
	MossAPIBaseUrl string
	// ProfilesPath is the Mosavi-Api-Service batch query endpoint path; when empty the default
	// /internal/v1/users/profiles is used.
	ProfilesPath string
	// EventDeletionsPath is the Mosavi-Api-Service ban-triggered message cleanup endpoint path; when empty the default
	// /internal/v1/events/deletions is used. Reuses MossAPIBaseUrl as the base URL.
	EventDeletionsPath string
	// I18nBaseUrl is the base URL of the i18n bundle server interface (data source of multilingual text, private network only,
	// no token; the fetch path GET /moss/api/v1/i18n/bundle is assembled internally by go-common).
	// When empty it is treated as "not enabled": no fetching, and the response choke point falls back to the static Msg, consistent with the behavior before integration.
	I18nBaseUrl string
	// I18nRefreshInterval is the snapshot refresh interval, in time.ParseDuration format (e.g. "5m");
	// when empty the go-common default (5m) is used.
	I18nRefreshInterval string
	// I18nCacheFile is the local cache fallback path (relative to the startup directory or absolute; its directory must already exist;
	// a bare file name landing in the startup directory is recommended, to avoid /tmp-like directories being cleaned periodically); every successful refresh
	// is written atomically to disk and preloaded on Start; when the i18n bundle server is unreachable the last usable cache is used. When empty nothing is written to disk.
	I18nCacheFile string
}

// logLevelEnv is the environment variable that overrides Basic.LogLevel; every service of the stack accepts it.
const logLevelEnv = "LOG_LEVEL"

// applyLogLevelEnv sets Basic.LogLevel from LOG_LEVEL when that variable is set and not blank.
func applyLogLevelEnv(b *Basic) {
	if v := strings.TrimSpace(os.Getenv(logLevelEnv)); v != "" {
		b.LogLevel = v
	}
}

func NewEnv() Env {
	if envContents := strings.TrimSpace(os.Getenv("ENV_CONTENTS")); envContents != "" {
		viper.SetConfigType("json")
		if err := viper.ReadConfig(strings.NewReader(envContents)); err != nil {
			log.Errorf("failed to read config from ENV_CONTENTS: %v", err)
			panic(err)
		}
	} else {
		viper.SetConfigName("env")
		viper.SetConfigType("toml")
		viper.AddConfigPath(".")
		if err := viper.ReadInConfig(); err != nil {
			// At test time env.toml is allowed to be missing (when cwd is under test/<API>/ the repo-root env.toml cannot be found),
			// and the DBConfig fields are overridden below by the CHANNEL_TEST_DB_* environment variables.
			if !isTestEnvActive() {
				log.Errorf("env not found: %v", err)
				panic(err)
			}
			log.Infof("env.toml not found, loading from test-time environment variables (CHANNEL_TEST_DB_*)")
		}
	}
	// DB_CONTENTS: shared DB credentials secret (standard database secret format: username/password/host/port),
	// when present it overrides the 4 endpoint + credential fields of dbConfig; Database/Schema/SSLMode/TimeZone
	// are still provided by the service-env secret.
	if dbContents := strings.TrimSpace(os.Getenv("DB_CONTENTS")); dbContents != "" {
		var s struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Host     string `json:"host"`
			Port     int    `json:"port"`
		}
		if err := json.Unmarshal([]byte(dbContents), &s); err != nil {
			log.Errorf("failed to parse DB_CONTENTS: %v", err)
			panic(err)
		}
		viper.Set("dbConfig.Host", s.Host)
		viper.Set("dbConfig.Port", strconv.Itoa(s.Port))
		viper.Set("dbConfig.User", s.Username)
		viper.Set("dbConfig.Password", s.Password)
	}

	if err := viper.Unmarshal(&EnvConfig); err != nil {
		log.Errorf("env config read fail %v", err)
		panic(err)
	}
	applyLogLevelEnv(&EnvConfig.Basic)
	ApplyLinkSecurityEnv(&EnvConfig.LinkSecurity)
	applyTestEnvOverride(&EnvConfig)
	if err := EnvConfig.Basic.ValidateKeys(); err != nil {
		log.Errorf("env config invalid: %v", err)
		panic(err)
	}
	return EnvConfig
}

// envBool overrides *dst with the environment variable name when it exists; startup fails if the value is not a boolean, so that a misspelled switch is not silently ignored.
func envBool(dst *bool, name string) {
	s, ok := os.LookupEnv(name)
	if !ok {
		return
	}
	b, err := strconv.ParseBool(strings.TrimSpace(s))
	if err != nil {
		log.Errorf("invalid %s=%q: %v", name, s, err)
		panic(err)
	}
	*dst = b
}

// applyTestEnvOverride overrides the corresponding DBConfig fields if CHANNEL_TEST_DB_* environment variables exist,
// and fills in reasonable test-time defaults (SSLMode/TimeZone).
// For test-time units: lets go test not depend on the env.toml file, with config supplied by CI/local export.
// This mechanism does not affect production (production uses ENV_CONTENTS) nor local dev (transparent when these variables are not set).
func applyTestEnvOverride(c *Env) {
	if !isTestEnvActive() {
		return
	}
	if v := os.Getenv("CHANNEL_TEST_DB_HOST"); v != "" {
		c.DBConfig.Host = v
	}
	if v := os.Getenv("CHANNEL_TEST_DB_PORT"); v != "" {
		c.DBConfig.Port = v
	}
	if v := os.Getenv("CHANNEL_TEST_DB_USER"); v != "" {
		c.DBConfig.User = v
	}
	if v := os.Getenv("CHANNEL_TEST_DB_PASSWORD"); v != "" {
		c.DBConfig.Password = v
	}
	if v := os.Getenv("CHANNEL_TEST_DB_DATABASE"); v != "" {
		c.DBConfig.Database = v
	}
	if v := os.Getenv("CHANNEL_TEST_DB_SCHEMA"); v != "" {
		c.DBConfig.Schema = v
	}
	// Reasonable test-time defaults (empty when env.toml is missing, giving DSN assembly valid values)
	if c.DBConfig.SSLMode == "" {
		c.DBConfig.SSLMode = "disable"
	}
	if c.DBConfig.TimeZone == "" {
		c.DBConfig.TimeZone = "UTC"
	}
}
