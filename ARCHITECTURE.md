# Architecture

> Architecture contract of the Mosavi channel service. This file only describes **layer responsibilities / dependency direction / business domains / key decisions**; it does not copy the business, API or error-code contracts.

## 1. System overview

Backend of the **channel service** in the Mosavi ecosystem: the HTTP service is the main process, and the cron task variant runs as a one-shot process started by an external scheduler; data is persisted in PostgreSQL (dedicated schema); cross-cutting capabilities such as context / authentication / encryption / the Switchboard client are reused through the shared library `Mosavi-Go-Common`. The engineering baseline follows `Mosavi-Group-Service`.

- Entry point: `main.go` dispatches to `cmd/server` or `cmd/cron` according to the `--mode` flag; both assemble the Modules of each layer through `internal/app.NewServer` / `NewCron` ([uber-go/fx](https://github.com/uber-go/fx))
- Startup order: read `env` (`ENV_CONTENTS` first, otherwise `env.toml`) → rebuild the logger with the configured level → `fx.New`
- Inter-service communication: through the bidirectional channel of `Mosavi-Switchboard-Service` and Mosavi-WsGateway-Service (Redis streams: service stream inbound, sharded push streams outbound); WebSocket pushes to clients and cross-service interactions all go through it (see sections 5 Key decisions and 6 External dependencies)

## 2. Layer responsibilities

| Layer | Package | Responsibility | Does not do |
| --- | --- | --- | --- |
| Access | `internal/controller` | Binds routes, parses / validates requests, calls the service, unified responses | Business rules, direct DB access |
| Task entry | `cmd/cron` | Process entry of the task variant (`--mode=cron --job=<name>`): started by the external scheduler's command, dispatches to the service by job name and then exits | HTTP, built-in scheduling |
| Business | `internal/service` | Orchestrates business use cases; cross-table writes are chained in a transaction; `SwitchboardHandler` is a bidirectional facade covering both inbound callbacks (OnPresence etc.) and outbound pushes (Push / PushToOne / PushPersonalized) | HTTP details, SQL details |
| Data | `internal/repo` | Data access for a single aggregate (CRUD / queries) | Business orchestration, cross-aggregate transaction boundaries |
| Infrastructure | `internal/infra` | DB connection pool, `DoTx` transaction wrapper, raw SQL outlet | Business semantics |
| Server | `internal/server/http` | gin engine, middlewares, named route groups, Swagger (non-release) | Business handlers |
| Model | `internal/model` | `req`/`res`/`gorm`/`dto`/`xerror`/`env` data contracts | Behaviour logic |
| Shared packages | `internal/pkg` | `apicontext` (go-common adapter layer), `log` | Business dependencies |
| Utilities | `internal/util` | `request` (binding + validation), `response` (unified envelope) | State, business dependencies |

Convention: each layer provides an `fx.Module` in `0module.go`; multiple files are split by business-domain prefix (see the comment in `controller/0module.go`).

## 3. Dependency direction

```text
[server process]
  controller → service → repo → infra → (gorm / PostgreSQL)
       │         │        │       │
       │         │        │       └──→ switchboard.Client → Redis streams (service stream + push streams)
       │         │        │             ↑ Direction A inbound ← the infra Run loop calls back the switchboard.Handler provided by service.NewSwitchboardHandler
       │         │        │             ↓ Direction B outbound ← business code calls pkg/switchboard.Pusher (provided by infra)
       │         │        │
       └─────────┴────────┴──→ model (req/res/gorm/xerror/dto)   referenced by every layer, no reverse dependency
  server/http ──provides──→ *gin.Engine, named RouterGroups (api-v1 / internal-api-v1) ──→ controller

[cron task variant process]
  cmd/cron  ──→ service → repo → infra → (same DB path as above)
                          └──→ *pkg/switchboard.Pusher (outbound transport facade; the Run receive loop is not started)
  (started by the external scheduler's command with --mode=cron --job=<name>, exits when done;
    server/controller and infra.SwitchboardRuntimeModule are not assembled)

pkg (apicontext/log/switchboard), util (request/response): cross-cutting, may be referenced by every layer
```

- Reverse dependencies are strictly forbidden (for example repo calling service).
- Cross-table writes (member join / quit / ban / disband / transfer, ...) are chained in a transaction by the **service layer** through `infra.ChannelClient.DoTx`; repo does not open transaction boundaries.
- Route groups are injected by fx name (`api-v1` = `/v1`, `internal-api-v1` = `/internal/v1`).

## 4. Business domains

Channel features are organized by domain prefix (files are split by this prefix):

| Prefix | Domain |
| --- | --- |
| M | Member management |
| P | Permission control (mute / hidden identity) |
| C | Channel lifecycle (creation / invite links / transfer / settings) |
| N | Notifications / reports |
| F | User features (search / member list / contacts / alias) |
| B | Basics (my channels / preferences) |

The aggregate root of the data model is `channels`, with child tables for members / blacklist / transfers / notifications / invite links and so on (ER diagram: [`docs/design/er-diagram.md`](./docs/design/er-diagram.md); column definitions: [`docs/design/table-definitions.md`](./docs/design/table-definitions.md)).

**Current implementation status**: the routes in `internal/constants/*_routes.go` are implemented; the API integration tests under `ita/` cover them.

## 5. Key decisions

| Decision | Content | Basis |
| --- | --- | --- |
| User identifier | `pubkey` (public key string) is used throughout, not user_id | [`docs/design/overview.md`](./docs/design/overview.md) |
| Resource identifier | `channelId` = 64-character HEX, derived from a server-side seed, collisions retried internally, invisible to clients; stored as `CHAR(64)` in the DB | same as above |
| Extensibility first | The data model / permission model reserve room for long-term features, without distinguishing phases, to avoid breaking changes | same as above |
| Configurable items | Member limit, admin limit, the various time limits etc. are not hard-coded | configuration table in `docs/design/overview.md` |
| Dependency injection | uber-go/fx, assembled per layer Module, easy to replace in tests | current code |
| Inter-service communication | Bidirectional channel through the go-common `switchboard` SDK: **Direction A inbound** - the SDK Run loop consumes the service stream `gwsvc:stream:{Category}` (consumer group shared by all instances), and callbacks are carried by the `switchboard.Handler` value returned by `service.NewSwitchboardHandler` (the internal callbacks hang on the package-private `switchboardCallbacks` and may depend on repo); **Direction B outbound** - the business layer calls `pkg/switchboard.Pusher.Push / PushToOne / PushPersonalized` (transport facade, a pure SDK wrapper without business dependencies); the SDK writes to the ws-gateway sharded streams (same Redis DB), skipping users that are not online. The Run loop is only assembled in server mode (`infra.SwitchboardRuntimeModule`); cron mode does not assemble it but `*pkgsw.Pusher` is still available | go-common SDK |
| No built-in scheduler | Scheduled jobs do not run inside the process (no robfig/cron or time.Ticker); an external scheduler starts the task variant as a one-shot process (`<binary> --mode=cron --job=<name>`) that exits when done. `cmd/cron` and `cmd/server` share the same binary, but `app.NewCron` does not assemble HTTP or the Switchboard receive loop | current code |
| Context | `internal/pkg/apicontext` is a thin wrapper around go-common and carries TraceId / RootTraceId / identity | current code |
| Error codes | Segmented into VE/SE/BE; only the codes actually referenced are defined | `internal/model/xerror/error.go` |
| Security | Swagger is not exposed in release mode; encrypted transport uses the NIP-44 header (`x-content-ek`) | current code |
| Configuration injection | The `ENV_CONTENTS` environment variable (JSON) first, falling back to `env.toml`; sensitive fields are not committed | current code |

## 6. External dependencies

- **PostgreSQL 14+** (GORM + pgx; connection pool MaxOpen=100 / MaxIdle=50)
- **Redis (Switchboard / ws-gateway streams)**: the DB shared with `Mosavi-Switchboard-Service` and Mosavi-WsGateway-Service, configured by `[Switchboard.Redis]` in env.toml; holds the service stream `gwsvc:stream:{category}` with its registration `gwsvc:routes` / `gwsvc:alive:{category}` (written by the SDK Run in server mode), and the sharded push streams `gwpush:shard:*` with the gateway registry `gwpush:route:{pubkey}`. For the category see `env.toml.example`
- `Mosavi-Go-Common` shared library (`github.com/MosaviOrg/Mosavi-Go-Common`): contains the `switchboard` SDK, `commonlog`, `apicontext`, etc.
- gin ecosystem: cors / gzip / requestid / validator / swag
