
# Table definitions

## Change impact

This document is the **downstream implementation** of the API definition. The API contract determines field semantics and validation rules; the table definitions map the fields to concrete column definitions (type, constraints, default values, indexes).

**Information flow:** `business flows → API contract → ER diagram / table definitions → Go code`

**Naming style difference:** this document uses `snake_case` (data-layer convention) while the API layer uses `camelCase`; the two are mapped by DTOs in the code, following the field naming convention of the API definition.

## Summary

PostgreSQL DDL derived from [er-diagram.md](er-diagram.md). Conventions:

- Naming: `snake_case`; bool columns use the `is_*` / `*_enabled` prefix; timestamps use the `_at` suffix
- HEX columns (`pubkey` / `channel_id` etc.) use fixed-length `CHAR(64)`
- Timestamps: business times in tables use `TIMESTAMPTZ`; timestamp columns explicitly declared as `bigint` (notification system) use `BIGINT` storing 13-digit milliseconds
- **Cross-table transactions are guaranteed by the application-layer repositories**; `ON DELETE CASCADE` is not used; FK constraints only provide referential integrity
- Maximum column lengths follow the schema constraints of the API definition (for example `name` <= 50, `description` <= 120, `alias` <= 50)

## DDL

```sql
-- =============================================================================
-- system_config - global singleton configuration
-- =============================================================================
CREATE TABLE system_config (
    id                       SMALLINT     PRIMARY KEY CHECK (id = 1),
    member_limit             INTEGER      NOT NULL DEFAULT 19999,
    admin_limit              INTEGER      NOT NULL DEFAULT 10,
    search_member_threshold  INTEGER      NOT NULL DEFAULT 100,  -- API-025/038 aggregate search: minimum number of active members of a matched channel
    search_created_days      INTEGER      NOT NULL DEFAULT 7,    -- API-025/038 aggregate search: the channel must have existed for this many days
    transfer_expire_minutes  INTEGER      NOT NULL DEFAULT 4320, -- validity period of a channel transfer request (minutes; 4320 = 72h)
    updated_at               TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE  system_config IS 'System-level operational thresholds (a single row in the table, id=1)';
COMMENT ON COLUMN system_config.member_limit            IS 'Channel member limit';
COMMENT ON COLUMN system_config.admin_limit             IS 'Admin limit';
COMMENT ON COLUMN system_config.search_member_threshold IS 'Minimum number of active members for a channel to be matched by aggregate search (configurable)';
COMMENT ON COLUMN system_config.search_created_days     IS 'Number of days a channel must have existed to be matched by aggregate search (configurable)';
COMMENT ON COLUMN system_config.transfer_expire_minutes IS 'Validity period of a channel transfer request (minutes; default 72h = 4320 min, configurable)';

-- migration seed
INSERT INTO system_config (id) VALUES (1);

-- =============================================================================
-- user_preferences - user-level preferences
-- External: this table is in schema mosavi_user and owned by Mosavi-Api-Service (see the end of this file);
-- it is shown for reference only. This service reads it and does not create it.
-- =============================================================================
CREATE TABLE user_preferences (
    pubkey            CHAR(64)     PRIMARY KEY,
    require_approval  BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE  user_preferences   IS 'User-level preferences (only require_approval in phase 1)';
COMMENT ON COLUMN user_preferences.require_approval IS 'My approval is required before I am pulled into a channel (default false)';

-- =============================================================================
-- channels - basic channel information
-- =============================================================================
CREATE TABLE channels (
    id                 CHAR(64)     PRIMARY KEY,
    name               VARCHAR(50)  NOT NULL DEFAULT '',
    description        VARCHAR(120) NOT NULL DEFAULT '',
    avatar_url         TEXT         NOT NULL DEFAULT '',
    announcement       TEXT         NOT NULL DEFAULT '',
    owner_pubkey       CHAR(64)     NOT NULL,
    is_muted           BOOLEAN      NOT NULL DEFAULT FALSE,
    default_anonymous  BOOLEAN      NOT NULL DEFAULT FALSE,
    is_searchable      BOOLEAN      NOT NULL DEFAULT TRUE,
    is_joinable        BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ
);
COMMENT ON TABLE  channels IS 'Basic channel information';
COMMENT ON COLUMN channels.id           IS 'Channel ID (64-character HEX, derived from a server-side seed)';
COMMENT ON COLUMN channels.owner_pubkey IS 'Denormalized cache; the authoritative source is channel_member_traits';
COMMENT ON COLUMN channels.deleted_at   IS 'Soft-delete time; NULL = active';

-- Note: memberCount is no longer denormalized into this table; the service layer derives it with COUNT for every response:
--   SELECT COUNT(*) FROM channel_members WHERE channel_id=? AND left_at IS NULL;
-- Together with idx_channel_members_active_hidden (partial WHERE left_at IS NULL) the performance is acceptable.

CREATE INDEX idx_channels_search      ON channels (deleted_at, is_searchable, created_at DESC);
CREATE INDEX idx_channels_name        ON channels (deleted_at, name);

-- =============================================================================
-- channel_members - channel-side members + user-side trace (two in one)
-- =============================================================================
CREATE TABLE channel_members (
    id                  BIGSERIAL    PRIMARY KEY,
    channel_id          CHAR(64)     NOT NULL REFERENCES channels(id),
    pubkey              CHAR(64)     NOT NULL,
    channel_seq         INTEGER      NOT NULL,
    is_hidden           BOOLEAN      NOT NULL DEFAULT FALSE,
    alias               VARCHAR(50)  NOT NULL DEFAULT '',
    extensions          JSONB,
    joined_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    left_at             TIMESTAMPTZ,
    left_info           JSONB
);
COMMENT ON TABLE  channel_members IS 'Channel members + user-side trace; left_at IS NULL means a currently active member';
COMMENT ON COLUMN channel_members.channel_seq        IS 'Monotonically increasing, independent per channel; stable sort key of the member list cursor';
COMMENT ON COLUMN channel_members.is_hidden          IS 'Hidden (a display mask, not a permission trait)';
COMMENT ON COLUMN channel_members.extensions         IS 'Set of user-private preferences (notification_muted / pinned / in_contacts etc. stored as JSONB keys; new preferences need no ALTER TABLE)';
COMMENT ON COLUMN channel_members.joined_at          IS 'Join time; UPDATEd to the latest when joining again (reactivation)';
COMMENT ON COLUMN channel_members.updated_at         IS 'Bumped by any event that changes "my view of this channel"; also the baseline of the API-032 since delta';
COMMENT ON COLUMN channel_members.left_at            IS 'NULL = current member; non-NULL = detached (quit / removed / banned / disbanded)';
COMMENT ON COLUMN channel_members.left_info          IS 'Complete ChannelMetadata snapshot at the moment of leaving (JSONB)';

-- Unique constraint: (channel_id, pubkey) is unique; joining again reactivates the row with UPDATE instead of INSERT
CREATE UNIQUE INDEX uk_channel_members_channel_pubkey ON channel_members (channel_id, pubkey);
CREATE UNIQUE INDEX uk_channel_members_channel_seq    ON channel_members (channel_id, channel_seq);

-- Active member list: index only the currently active members (partial WHERE left_at IS NULL)
CREATE INDEX idx_channel_members_active_hidden ON channel_members (channel_id, is_hidden) WHERE left_at IS NULL;

-- API-032 myChannelList since delta sync: reverse lookup by pubkey of all channels "related to me" (including the ones left)
CREATE INDEX idx_channel_members_pubkey_updated ON channel_members (pubkey, updated_at DESC);

-- =============================================================================
-- channel_member_traits - roles + permission restrictions (unified traits)
-- =============================================================================
CREATE TABLE channel_member_traits (
    id               BIGSERIAL    PRIMARY KEY,
    channel_id       CHAR(64)     NOT NULL REFERENCES channels(id),
    pubkey           CHAR(64)     NOT NULL,
    trait_category   VARCHAR(32)  NOT NULL
                                  CHECK (trait_category IN ('role','permission_deny')),
    trait_type       VARCHAR(32)  NOT NULL,
    trait_level      INTEGER,
    expires_at       TIMESTAMPTZ,
    operator_pubkey  CHAR(64)     NOT NULL,
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE  channel_member_traits IS 'Unified storage of roles + permission-restriction traits';
COMMENT ON COLUMN channel_member_traits.trait_category IS 'role / permission_deny';
COMMENT ON COLUMN channel_member_traits.trait_type     IS 'owner/admin/elite/member / muted/slow_mode/read_only';
COMMENT ON COLUMN channel_member_traits.trait_level    IS 'Role permission comparison; owner:0 / admin:1 / member:2, smaller value = higher permission; others have no level (elite to be decided later)';

CREATE UNIQUE INDEX uk_traits_channel_pubkey_cat_type ON channel_member_traits (channel_id, pubkey, trait_category, trait_type);
CREATE INDEX        idx_traits_expires                 ON channel_member_traits (expires_at) WHERE expires_at IS NOT NULL;

-- =============================================================================
-- channel_blacklist - blacklist (authoritative source)
-- =============================================================================
CREATE TABLE channel_blacklist (
    id               BIGSERIAL    PRIMARY KEY,
    channel_id       CHAR(64)     NOT NULL REFERENCES channels(id),
    pubkey           CHAR(64)     NOT NULL,
    operator_pubkey  CHAR(64)     NOT NULL,
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE channel_blacklist IS 'Authoritative source of the blacklist; set in the same transaction as channel_members.left_at (ban: set left_at + insert here; unban: delete here, the detached channel_members row is kept and the unbanned user has to join again)';

CREATE UNIQUE INDEX uk_blacklist_channel_pubkey ON channel_blacklist (channel_id, pubkey);

-- =============================================================================
-- channel_transfers - channel transfer records
-- =============================================================================
CREATE TABLE channel_transfers (
    id           BIGSERIAL    PRIMARY KEY,                  -- internal primary key / FK / row lock; not exposed externally
    transfer_id  VARCHAR(64)  NOT NULL,                     -- external applyId: a UUID generated when API-005 initiates the transfer (same as group_owner_transfers.transfer_id of the group service)
    channel_id   CHAR(64)     NOT NULL REFERENCES channels(id),
    from_pubkey  CHAR(64)     NOT NULL,
    to_pubkey    CHAR(64)     NOT NULL,
    status       VARCHAR(16)  NOT NULL DEFAULT 'pending'
                              CHECK (status IN ('pending','accepted','rejected','revoked','expired')),
    expires_at   TIMESTAMPTZ  NOT NULL,
    resolved_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE channel_transfers IS 'Channel transfer records; all history is kept';

CREATE UNIQUE INDEX idx_transfers_transfer_id   ON channel_transfers (transfer_id);
CREATE INDEX        idx_transfers_channel_status ON channel_transfers (channel_id, status);
CREATE INDEX        idx_transfers_expires_pending ON channel_transfers (expires_at) WHERE status = 'pending';
-- EVENT-001 resend on presence online looks up active pending rows by pubkey; (from_pubkey OR to_pubkey) each use one partial index
CREATE INDEX        idx_transfers_pending_to_pubkey   ON channel_transfers (to_pubkey)   WHERE status = 'pending';
CREATE INDEX        idx_transfers_pending_from_pubkey ON channel_transfers (from_pubkey) WHERE status = 'pending';

-- =============================================================================
-- channel_invite_links - invite links (reset history)
-- =============================================================================
CREATE TABLE channel_invite_links (
    id              BIGSERIAL    PRIMARY KEY,
    channel_id      CHAR(64)     NOT NULL REFERENCES channels(id),
    link_code       VARCHAR(64)  NOT NULL CHECK (length(link_code) >= 10),
    is_revoked      BOOLEAN      NOT NULL DEFAULT FALSE,
    last_reset_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE  channel_invite_links     IS 'Invite link reset history';
COMMENT ON COLUMN channel_invite_links.link_code IS 'Form: ch_ + 12 random characters [0-9a-zA-Z] (total length 15); length >= 10 (<10 reserved for the system, assigned from the back office); the ch_ prefix lets the gateway route to channel-service by prefix';

CREATE UNIQUE INDEX uk_invite_link_code     ON channel_invite_links (link_code);
CREATE INDEX        idx_invite_links_active ON channel_invite_links (channel_id, is_revoked, last_reset_at DESC);

-- =============================================================================
-- channel_notifications - channel notifications (limit of 100 per pubkey)
-- =============================================================================
CREATE TABLE channel_notifications (
    id           BIGSERIAL    PRIMARY KEY,
    notice_id    VARCHAR(64)  NOT NULL,
    channel_id   CHAR(64)     NOT NULL REFERENCES channels(id),
    pubkey       CHAR(64)     NOT NULL,
    notice_type  VARCHAR(32)  NOT NULL,
    content      JSONB        NOT NULL,
    status_info  JSONB,
    created_at   BIGINT       NOT NULL,
    deleted_at   BIGINT,
    expired_at   BIGINT
);
COMMENT ON TABLE  channel_notifications IS 'Channel notifications (limit of 100 per pubkey, the oldest are physically deleted beyond the limit)';
COMMENT ON COLUMN channel_notifications.created_at IS '13-digit millisecond Unix timestamp';

CREATE UNIQUE INDEX uk_notifications_notice_id   ON channel_notifications (notice_id);
CREATE INDEX        idx_notifications_user_list  ON channel_notifications (pubkey, created_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX        idx_notifications_expired    ON channel_notifications (expired_at) WHERE expired_at IS NOT NULL;

-- =============================================================================
-- channel_notification_read_status - notification read watermark
-- =============================================================================
CREATE TABLE channel_notification_read_status (
    id                   BIGSERIAL    PRIMARY KEY,
    pubkey               CHAR(64)     NOT NULL,
    last_read_notice_id  VARCHAR(64),
    last_read_at         BIGINT       NOT NULL DEFAULT 0
);
COMMENT ON TABLE channel_notification_read_status IS 'One read-watermark row per user';

CREATE UNIQUE INDEX uk_notification_read_pubkey ON channel_notification_read_status (pubkey);

-- =============================================================================
-- channel_reports - report records (planned: not implemented; no GORM model, not created at startup)
-- =============================================================================
CREATE TABLE channel_reports (
    id                  BIGSERIAL    PRIMARY KEY,
    channel_id          CHAR(64)     NOT NULL REFERENCES channels(id),
    reporter_pubkey     CHAR(64)     NOT NULL,
    target_pubkey       CHAR(64),
    target_message_id   BIGINT,
    reason              TEXT         NOT NULL DEFAULT '',
    status              VARCHAR(16)  NOT NULL DEFAULT 'pending'
                                     CHECK (status IN ('pending','handled','dismissed')),
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CHECK (target_pubkey IS NOT NULL OR target_message_id IS NOT NULL)
);
COMMENT ON TABLE channel_reports IS 'Report records (report target: a user or a message, one of the two)';

CREATE INDEX idx_reports_channel_status ON channel_reports (channel_id, status, created_at DESC);

-- =============================================================================
-- channel_audit_logs - operation audit log (written in the same transaction as the business change; one API call is the granularity)
-- =============================================================================
CREATE TABLE channel_audit_logs (
    id            BIGSERIAL    PRIMARY KEY,
    operator_pubkey  CHAR(64)     NOT NULL,
    channel_id    CHAR(64)     REFERENCES channels(id),
    api_path      VARCHAR(128) NOT NULL,
    payload       JSONB,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE  channel_audit_logs IS 'Audit log of write operations; succeeds or fails together with the business transaction; one API call = one record (including batch calls)';
COMMENT ON COLUMN channel_audit_logs.operator_pubkey IS 'Pubkey of the operation initiator (from the request header pubkey)';
COMMENT ON COLUMN channel_audit_logs.channel_id   IS 'Channel involved (NULL = global operation, e.g. PUT /v1/me/preferences)';
COMMENT ON COLUMN channel_audit_logs.api_path     IS 'HTTP method + path template, same as the route template, e.g. "POST /v1/channels/{channelId}/members/invite"';
COMMENT ON COLUMN channel_audit_logs.payload      IS 'Complete request body (batch targets, parameters etc. are all here; target_pubkey is not stored separately)';

-- Timeline per channel (operations looking up "all operations of this channel")
CREATE INDEX idx_audit_channel_time ON channel_audit_logs (channel_id, created_at DESC);
-- Per operator ("which operations has a user performed in the system")
CREATE INDEX idx_audit_operator_time ON channel_audit_logs (operator_pubkey, created_at DESC);
-- Per endpoint (targeted investigation such as "all disband calls")
CREATE INDEX idx_audit_path_time    ON channel_audit_logs (api_path, created_at DESC);
```

## Direct cross-schema reads: mosavi_user.user_profile / user_preferences (user profile / preferences)

> **Nature**: the user profile fields `name` / `avatar` / `name_romaji` / `name_group` belong to `mosavi_user.user_profile` of Mosavi-Api-Service, and the join-approval preference `require_approval` belongs to `mosavi_user.user_preferences` (both **owned by Mosavi-Api-Service**, in the same physical database as `mosavi_channel` but in a different schema). The channel service **reads these two source tables directly across schemas at query time** and keeps no local copy - the former `mv_user_profile` materialized view was removed (a materialized view is a snapshot refreshed by cron with a delay, so user name updates were not timely) and reads were switched to direct reads to eliminate the delay. The source of truth belongs to Mosavi-Api-Service.
>
> **Usage and read points** (all in `internal/repo`):
> - **name/avatar backfill**: `GetUserProfilesByPubkeys` → service `fillMemberProfiles` (member lists, `res.ChannelMember` in quit-type pushes).
> - **name search**: API-036 searchChannelMembers / API-037 searchChannelBlacklist (`channel_members` / `channel_blacklist` LEFT JOIN `mosavi_user.user_profile`, `name ILIKE`; search within a channel, driven by narrowing on `channel_id`).
> - **AlphabeticIndex sort keys** `name_romaji` / `name_group`: API-018 / API-024 (`GetUserNameSortKeysByPubkeys` and the JOINs of `ListActiveMembersWithRole` / `ListBlacklist`).
> - **require_approval**: API-012 invitation branching / API-029 contacts (`GetRequireApprovals` reads `mosavi_user.user_preferences` directly, a missing row falls back to `false`).
>
> **Difference from the existing name resolution mechanisms**: `pkg/profile.ResolveNames` (Mosavi-Api-Service HTTP, pubkey→name) / the relay `ProfileFetcher` (kind:0) serve the username in gray-text notices; direct reads of the source tables serve "search by name + backfill for lists / sorting".

**Prerequisites / constraints** (must be satisfied by the deployment):

- **Same physical database**: the cross-schema `FROM mosavi_user.user_profile` / `user_preferences` only works when Mosavi-Api-Service and the channel service are on the same physical PostgreSQL instance. If they use separate instances, a cross-database `FROM` is not possible and FDW/dblink or fetching through an upstream API is needed instead (the related endpoints would then be unavailable without reporting an error).
- The database account of the channel service is granted `USAGE ON SCHEMA mosavi_user` + `SELECT ON mosavi_user.user_profile` + `SELECT ON mosavi_user.user_preferences`.
- `user_profile` contains the columns `name` / `avatar` / `name_romaji` / `name_group` (`avatar` was renamed from the NIP-01 `picture` during migration; `name_romaji` / `name_group` are maintained on the Mosavi-Api-Service side); `user_preferences` contains the column `require_approval` (moved in).
- **Remaining coupling**: direct reads are bound to the column names of the source tables; renaming or dropping a column in Mosavi-Api-Service makes the queries fail - the table structure must be kept stable by agreement with Mosavi-Api-Service.
- The name substring search is a **JOIN within the channel** (narrow on `channel_id` first, then filter with `name ILIKE`) and does not depend on a trgm index on `user_profile`.

> Related: removal of `mv_user_profile` (read the source tables directly), the original search projection, the move of `require_approval` into mosavi_user, the `name_romaji` / `name_group` sort keys.
