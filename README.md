# Mosavi-Channel-Service

Backend of the **channel service** in the Mosavi ecosystem: broadcast / community chat channels with channel creation, membership, admins, blacklist, notices, owner transfer and search. The architecture contract is in [`ARCHITECTURE.md`](./ARCHITECTURE.md).

Stack: Gin + GORM + PostgreSQL + Redis. Channel events are published to a Nostr relay, push messages go through the Switchboard channel, and a separate cron mode runs one-off jobs.

## Quick start

### Requirements

- Go 1.26.0+
- PostgreSQL 14+
- Redis (the DB that Switchboard and ws-gateway use for the service stream, push streams and gateway registry)

### Local configuration

```bash
cp env.toml.example env.toml
# Adjust env.toml as needed (secret fields are not committed; env.toml is gitignored)
```

### Run

The service has two process modes, selected by the `--mode` flag:

```bash
# server mode (default): long-running HTTP service, listens on [basic] HttpAddress of env.toml
go run .                                # same as --mode=server
go run . --mode=server

# cron mode: run a one-off job and exit
go run . --mode=cron --job=heartbeat    # liveness probe of the pipeline
```

Job name constants live in [`internal/constants/cron_constants.go`](./internal/constants/cron_constants.go); see the comments in that file for how to add a job.

> Non-release environments provide Swagger UI: `http://<HttpAddress>/swagger/index.html`

### Common commands

```bash
go build ./...         # build
make test              # unit tests (go test ./internal/...; go test ./... would also run ita/, which needs Docker)
go vet ./...           # vet
gofmt -s -w .          # format
golangci-lint run      # lint (install golangci-lint first)
```

## Configuration

Configuration is read from `env.toml` or, with higher priority, from the JSON in the `ENV_CONTENTS` environment variable. Every section and field is documented in [`env.toml.example`](./env.toml.example) and maps to the `Env` struct in `internal/model/env.go`:

| Section | Purpose |
| --- | --- |
| `[basic]` | Environment, HTTP address, log level, service / event signing keys |
| `[dbConfig]` | PostgreSQL connection and schema |
| `[switchboard]`, `[switchboard.redis]` | Switchboard channel (Redis streams: upstream service stream, downstream push streams) |
| `[subscription]` | Capacity of the channel subscription stream |
| `[relay]` | Nostr relay URLs |
| `[internalConfig]` | Optional outbound calls: push server, Mosavi-Api-Service (user profiles, message clean-up on blacklisting), i18n bundle server; each part is off when its base URL is empty |

Environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `ENV_CONTENTS` | unset | The whole configuration as JSON; when set, `env.toml` is not read |
| `DB_CONTENTS` | unset | JSON `{"username","password","host","port"}`; overrides `dbConfig` Host / Port / User / Password |
| `LOG_LEVEL` | unset | Overrides `basic.LogLevel` (`debug`, `info`, `warn`, `error`) |
| `CHANNEL_LINK_HIDE_CODE_NON_MEMBER` | `true` | `GET /v1/channels/{id}` does not return the invite link code to non-members |
| `CHANNEL_LINK_MINIMAL_PRIVATE` | `true` | Non-members get only channelId / name / avatar / memberCount of a non-searchable channel (also in link preview) |
| `CHANNEL_LINK_TTL` | `168h` | Validity of an invite link code (Go duration; `0` = never expires) |
| `CHANNEL_LINK_REFRESH_BEFORE` | `72h` | A new code is issued when a member fetches the channel and less than this is left |
| `CHANNEL_LINK_TTL_LEGACY_FLOOR` | unset | RFC 3339 time; codes issued earlier are timed from it |
| `CHANNEL_LINK_PREVIEW_MISS_LIMIT` | `30` | Unknown link codes allowed per source and window in `/internal/v1/links/preview` (`0` = no limit) |
| `CHANNEL_LINK_PREVIEW_MISS_WINDOW` | `1m` | Window of that limit |
| `CHANNEL_LINK_PREVIEW_MISS_DELAY` | `500ms` | Delay per miss above the limit |
| `CHANNEL_LINK_PREVIEW_MAX_DELAYED` | `64` | Most requests delayed at the same time |
| `CHANNEL_LINK_PREVIEW_SOURCE_HEADER` | empty | Trusted request header that carries the client source (set by the caller); empty = no header is trusted and every caller is an unknown source |
| `CHANNEL_TEST_DB_HOST`, `_PORT`, `_USER`, `_PASSWORD`, `_DATABASE`, `_SCHEMA` | unset | Tests only: override `dbConfig`; when any is set, a missing `env.toml` is allowed |

## API overview

HTTP routes are registered under `internal/server/http/router`, and the path constants are in `internal/constants/*_routes.go`. The groups are channel management, members (join, leave, admins, blacklist, owner transfer), member queries, invite links, notifications, preferences, search and internal service endpoints. The generated Swagger in `docs/` covers only the channel subscription stream API (`POST /internal/v1/channel-subscriptions/watch`; `make docs-watch` regenerates it). The other routes are described by the comments in `internal/controller` and exercised by the tests in `ita/`.

## Joining a channel

- `POST /v1/channels/{channelId}/join` needs only the channel ID. This matches the Mosavi apps: channel QR codes and
  channel cards carry only the ID, and a share link is resolved to the ID with the link preview before the join. It
  applies to public and private (not searchable) channels alike.
- A channel with `channels.is_joinable = false` cannot be joined by oneself: the join returns **7626**
  (`Channel is not open for joining`, shown as "Unable to join this channel"). Members can still add people with
  `members/invite`; invitees who require approval receive a channel card, but accepting it is a join and is refused as
  well. No API sets the column (default `true`); set it in the database to close a channel.
- The blacklist also stops joining (7620).
- Known limitation: an invite link that has expired or was revoked no longer resolves, but whoever already knows the
  channel ID (from an earlier preview, a QR code, a card or an event) can still join a joinable channel, also a
  private one. Binding the join of a private channel to a valid invite code needs the apps to send that code with the
  join, and QR codes / cards to carry it; the current apps do neither.

## Testing

```bash
make test        # unit tests (go test ./internal/...)
make test-ita    # API integration tests (needs Docker; uses testcontainers)
make check       # format check, vet, lint and unit tests
```

The integration tests under `ita/` start a PostgreSQL container and run packages serially (`-p 1`).

## Use with the Mosavi backend

- Create the PostgreSQL schema named in `dbConfig.Schema` (`mosavi_channel`) before the first start; the tables
  are created at startup. The service also reads the profile tables in `dbConfig.UserSchema` (`mosavi_user`),
  which Mosavi-Api-Service creates when it starts.
- `[switchboard] Category` and `[switchboard.redis] Addr` are required. Upstream messages and pushes both go through
  Redis streams; Switchboard and Mosavi-WsGateway-Service (`GW_PUSH_REDIS_URL`) must use the same Redis database.
- `[relay] URLs` and `basic.MosaviEventNsec`: channel announcements are published to the relay as part of the
  request. With an empty list nothing is published; with a relay that cannot be reached the request fails.
- `basic.MosaviServiceNsec`: requests that carry `x-content-ek` are decrypted and answered encrypted, and
  `channel-chat` pushes are encrypted, with this key; every client is treated the same, whatever version it reports.
  A response or push that cannot be encrypted is never sent in plaintext (the request gets an error instead). A configured
  `MosaviServiceNsec` or `MosaviEventNsec` that is not a valid secp256k1 private key (64 hex) stops start-up.
- The service does not verify signatures and `/internal/v1/*` has no authentication; run it behind Mosavi-Gateway-Service
  and keep its port on a private network.
- Listening address: `env.toml.example` listens on `127.0.0.1:8200`, reachable only from the same host. Whoever reaches
  the port can act as any user on `/v1` (the `Pubkey` header is trusted) and call `/internal/v1/*` (for example
  `PUT /internal/v1/system-config`, which changes the member and admin limits). Bind another address (a private
  interface, or `0.0.0.0` inside a container) only on purpose, when the gateway or the internal callers run on another
  host or container, and make sure only they can reach the port (firewall, security group, container network).

A complete walk-through for all services is in [Running the Mosavi backend yourself](https://github.com/MosaviOrg/Mosavi-Gateway-Service/blob/main/docs/SELF_HOSTING.md).

## Trademarks

"Mosavi" and the Mosavi logo are trademarks and are not licensed under the AGPL. If you distribute a
modified version or run it as a public service, use your own name and logo so that it cannot be confused with the
official Mosavi service.

## License

Copyright (C) 2026 Mosavi

Mosavi-Channel-Service is licensed under the [GNU Affero General Public License v3.0](LICENSE).
