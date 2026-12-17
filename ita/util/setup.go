package util

// setup.go: test startup phase -- automatically provision PG + inject Switchboard test defaults.
//
// Behavior change (compatible with old callers):
//   - when the RequireTestEnv() arguments are empty, **first try to automatically start the shared PG container and set environment variables**,
//     then fall back to the original "exit 1 if env is missing" semantics.
//   - also inject the required Switchboard fields as viper test defaults, preventing fx startup from getting stuck on
//     "switchboard: Config.Category is required".
//
// This function should be called at the start of TestMain, before `fxapp.NewServer`.

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/viper"
)

// DefaultRequiredEnvVars is the list of environment variables required by integration tests.
var DefaultRequiredEnvVars = []string{
	"CHANNEL_TEST_DB_HOST",
	"CHANNEL_TEST_DB_PORT",
	"CHANNEL_TEST_DB_USER",
	"CHANNEL_TEST_DB_PASSWORD",
	"CHANNEL_TEST_DB_DATABASE",
	"CHANNEL_TEST_DB_SCHEMA",
}

// RequireTestEnv prepares the test environment:
//  1. if any of DefaultRequiredEnvVars is missing -> automatically start the shared PG container (testcontainers,
//     `Reuse: true`, reused across processes), and write the CHANNEL_TEST_DB_* env.
//  2. inject Switchboard test defaults (viper.Set), so fx startup does not get stuck on SDK required-field validation.
//  3. hold the PG advisory lock to serialize multi-package parallelism (single schema in the same container, avoiding stepping on each other).
//
// If 1 fails (docker unavailable / startup timeout) -> keep the old semantics: fmt.Fprintf + os.Exit(1).
// The caller is TestMain, which runs earlier than m.Run().
func RequireTestEnv(required ...string) {
	if len(required) == 0 {
		required = DefaultRequiredEnvVars
	}

	if missing := scanMissing(required); len(missing) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if err := StartSharedPostgres(ctx); err != nil {
			fmt.Fprintf(os.Stderr,
				"util.RequireTestEnv: env %v is missing and automatically starting PG failed: %v\n",
				missing, err)
			os.Exit(1)
		}
	}

	// Validate once more after starting the container; in theory StartSharedPostgres has already set all 6 envs.
	if missing := scanMissing(required); len(missing) > 0 {
		fmt.Fprintf(os.Stderr,
			"util.RequireTestEnv: env is still missing after automatically starting the container: %v\n", missing)
		os.Exit(1)
	}

	injectSwitchboardTestDefaults()
	injectServiceNsecTestDefault()
	injectLinkSecurityOffDefaults()
}

// injectLinkSecurityOffDefaults the stop-gap switches are off by default in ita (= the contract before the change),
// so the fixed timestamps / non-member assertions of existing cases remain valid; the behavior when enabled is covered by internal/service/link_guard_test.go
// and internal/repo/invite_link_test.go. Variables explicitly set by the caller are not overridden (the whole group can be turned on to run ita).
func injectLinkSecurityOffDefaults() {
	for k, v := range map[string]string{
		"CHANNEL_LINK_HIDE_CODE_NON_MEMBER": "false",
		"CHANNEL_LINK_MINIMAL_PRIVATE":      "false",
		"CHANNEL_LINK_TTL":                  "0",
		"CHANNEL_LINK_PREVIEW_MISS_LIMIT":   "0",
	} {
		if _, ok := os.LookupEnv(k); !ok {
			_ = os.Setenv(k, v)
		}
	}
}

// injectServiceNsecTestDefault injects the test default of the server private key.
// With the ita test cwd in a subdirectory + testcontainers mode, NewEnv cannot read the env.toml at the repo root,
// basic.MosaviServiceNsec would be empty, causing EncryptMiddleware to decrypt / encrypt with an empty key.
// Here it is injected with TestServerPrivKey, consistent with the test-side key of CallAPIEncrypted.
func injectServiceNsecTestDefault() {
	if viper.GetString("basic.mosaviservicensec") == "" {
		viper.Set("basic.mosaviservicensec", TestServerPrivKey)
	}
}

func scanMissing(required []string) []string {
	missing := make([]string, 0, len(required))
	for _, k := range required {
		if os.Getenv(k) == "" {
			missing = append(missing, k)
		}
	}
	return missing
}

// injectSwitchboardTestDefaults makes sure that when fx assembles NewSwitchboardClient
// required fields such as Config.Category are not empty. The test state never really pushes with the SDK, and the SDK
// connects lazily to an unconfigured Redis endpoint.
//
// viper.Set has higher priority than ReadInConfig; in this repo internal/model/env.go NewEnv
// allows env.toml to be missing during tests (isTestEnvActive is already triggered by CHANNEL_TEST_DB_*),
// and the values injected by this function take effect at viper.Unmarshal.
func injectSwitchboardTestDefaults() {
	if viper.GetString("switchboard.category") == "" {
		viper.Set("switchboard.category", "test")
	}
	if viper.GetString("switchboard.redis.addr") == "" {
		viper.Set("switchboard.redis.addr", "127.0.0.1:6379")
	}
}
