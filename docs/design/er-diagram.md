# ER diagram

## Change impact

This document is the **downstream implementation** of the API definition. The API contract determines the resource model and field semantics; the ER diagram maps the contract onto the relational model.

**Information flow:** `business flows → API contract → ER diagram / table definitions → Go code`

---

## Overall ER diagram

```mermaid
erDiagram
    channels ||--o{ channel_members : "has members"
    channels ||--o{ channel_blacklist : "blacklist"
    channels ||--o{ channel_transfers : "transfer records"
    channels ||--o{ channel_notifications : "notifications"
    channels ||--o{ channel_invite_links : "invite links"
    channels ||--o{ channel_reports : "reports"
    channels ||--o{ channel_audit_logs : "audit logs"
    channel_members ||--o{ channel_member_traits : "has roles and traits"
    channel_notifications }o--|| channel_notification_read_status : "read watermark"

    %% external: mosavi_user.user_preferences is owned by Mosavi-Api-Service; this service only reads it
    user_preferences {
        string pubkey PK "User public key (primary key; user level, no channel dimension)"
        boolean require_approval "My approval is required before I am pulled into a channel (default false, the channel privacy setting)"
        timestamp created_at "Creation time"
        timestamp updated_at "Update time"
    }

    channels {
        char64 id PK "Channel ID (64-character HEX, derived from a seed generated inside the server; modelled on the group groupId)"
        string name "Channel name (maximum length configurable; NOT NULL DEFAULT '')"
        string description "Channel description (<=120 characters, configurable; NOT NULL DEFAULT '')"
        string avatar_url "Avatar URL (NOT NULL DEFAULT '')"
        string announcement "Channel announcement (merged into the channels table as a column; NOT NULL DEFAULT empty string; empty string = no announcement, the edit API [API-002] passes an empty string to delete it)"
        string owner_pubkey "Channel owner pubkey (denormalized cache, the authoritative source is the traits table)"
        boolean is_muted "Mute all members"
        boolean default_anonymous "Hidden by default when joining (the column name keeps the term anonymous)"
        boolean is_searchable "Can be found by search (default true)"
        boolean is_joinable "Free joining allowed (default true)"
        timestamp created_at "Creation time"
        timestamp updated_at "Update time"
        timestamp deleted_at "Disband time (soft delete)"
    }

    system_config {
        smallint id PK "Global singleton primary key (CHECK id=1 guarantees a single row)"
        int member_limit "Channel member limit (system-level default 19999; changing it affects all channels)"
        int admin_limit "Admin limit (system-level default 10)"
        timestamp updated_at "Last update time"
    }

    channel_members {
        bigint id PK "Primary key (global auto-increment)"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string pubkey "User public key"
        int channel_seq "Join-order sequence number within the channel (monotonically increasing from 1, independent per channel; used as the stable sort key for cursor pagination of the member list and for identifying early members in the future)"
        boolean is_hidden "Whether hidden (a display mask, not a permission trait; the column name keeps the term anonymous)"
        string alias "Alias of the member within the channel (uniformly named alias, matches ChannelMember.alias of the API definition)"
        jsonb extensions "Set of user-private preferences (JSONB; contains keys such as notification_muted / pinned / in_contacts, new preferences need no ALTER TABLE)"
        timestamp joined_at "Join time (UPDATEd to the latest when joining again)"
        timestamp updated_at "Update time; bumped by any event that changes 'my view of this channel' (also the baseline of the API-032 since delta)"
        timestamp left_at "Leave time (NULL = currently active member; non-NULL = detached: one of quit / removed / banned / disbanded)"
        jsonb left_info "Complete ChannelMetadata snapshot at the moment of leaving (channelId/name/description/avatar/announcement/memberCount/createdAt/updatedAt/linkCode etc.)"
    }

    channel_member_traits {
        bigint id PK "Primary key"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string pubkey "User public key"
        string trait_category "Trait category: role/permission_deny"
        string trait_type "Trait type: owner/admin/elite/member/muted/..."
        int trait_level "Level value (used for permission comparison of role traits): owner:0 / admin:1 / member:2, smaller value = higher permission; others have no level (elite to be decided later)"
        timestamp expires_at "Expiry time (optional)"
        string operator_pubkey "Operator pubkey"
        timestamp created_at "Grant time"
    }

    channel_blacklist {
        bigint id PK "Primary key"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string pubkey "Public key of the banned user"
        string operator_pubkey "Operator pubkey"
        timestamp created_at "Ban time"
    }

    channel_transfers {
        bigint id PK "Primary key"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string from_pubkey "Original channel owner pubkey"
        string to_pubkey "Transferee pubkey"
        string status "Status: pending/accepted/rejected/revoked/expired"
        timestamp expires_at "Expiry time (default 72h, configurable)"
        timestamp resolved_at "Resolution time"
        timestamp created_at "Creation time"
    }

    channel_notifications {
        bigint id PK "Primary key"
        string notice_id UK "Business notification ID"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string pubkey "Recipient pubkey"
        string notice_type "Notification type: owner_transfer/announcement/ban/..."
        jsonb content "Notification content snapshot"
        jsonb status_info "Notification status information"
        bigint created_at "Creation timestamp"
        bigint deleted_at "Soft-delete timestamp"
        bigint expired_at "Expiry timestamp"
    }

    channel_notification_read_status {
        bigint id PK "Primary key"
        string pubkey UK "User public key (unique per user)"
        string last_read_notice_id "ID of the last business notification read"
        bigint last_read_at "Timestamp of the last visit to the notification page"
    }

    channel_invite_links {
        bigint id PK "Primary key"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string link_code UK "Link identifier (form: ch_ + 12 random characters [0-9a-zA-Z], total length 15; constrained to >=10 characters; <10 characters reserved for the system; the ch_ prefix is used for gateway routing)"
        boolean is_revoked "Whether revoked"
        timestamp last_reset_at "Time of the most recent reset (only once within 24h)"
        timestamp created_at "Creation time"
    }

    %% planned: channel_reports is not implemented (no GORM model, not created at startup)
    channel_reports {
        bigint id PK "Primary key"
        char64 channel_id FK "Channel ID (64-character HEX)"
        string reporter_pubkey "Reporter pubkey"
        string target_pubkey "Pubkey of the reported user (optional)"
        bigint target_message_id "ID of the reported message (optional)"
        string reason "Report reason"
        string status "Status: pending/handled/dismissed"
        timestamp created_at "Report time"
    }

    channel_audit_logs {
        bigint id PK "Primary key"
        string operator_pubkey "Pubkey of the operation initiator (same naming as channel_blacklist / channel_member_traits)"
        char64 channel_id FK "ID of the channel involved (NULL means a global operation)"
        string api_path "HTTP method + path template, e.g. 'POST /v1/channels/{channelId}/members/invite'; matches the route template"
        jsonb payload "Complete request body (batch targets / parameters are all here; target_pubkey is not stored separately)"
        timestamp created_at "Operation time"
    }
```

> **⚠️ About the `channel_id` type:** `char64` in the diagram above stands for what is actually `CHAR(64)` / `VARCHAR(64)` in PostgreSQL (ASCII, 64-character HEX string). `channels.id` does not use an auto-increment `bigint` / snowflake ID; it is derived from a **`seed` generated inside the server** (consistent with the `groupId` of the Mosavi group service; on collision the server retries internally, invisible to clients), see the API definition (`operationId: createChannel`). The `channel_id` foreign keys of all child tables are `CHAR(64)` as well.

## Table relationships

### Core relationships

```mermaid
graph LR
    A[channels] -->|1:N| B[channel_members]
    B -->|1:N| BT[channel_member_traits]
    A -->|1:N| C[channel_blacklist]
    A -->|1:N| D[channel_transfers]
    A -->|1:N| E[channel_notifications]
    A -->|1:N| H[channel_invite_links]
    A -->|1:N| I["channel_reports (planned)"]
    A -->|1:N| AL[channel_audit_logs]

    B -.->|current vs blacklist| C
    Note["channel_members serves as both the 'channel-side member' and the 'user-side trace':<br>active member = left_at IS NULL<br>detached = left_at IS NOT NULL (4 sub-cases):<br>&nbsp;&nbsp;quit / removed: only left_at + left_info (additional condition: NOT EXISTS blacklist + channels.deleted_at IS NULL)<br>&nbsp;&nbsp;banned: left_at + left_info + EXISTS blacklist row<br>&nbsp;&nbsp;disbanded: left_at + left_info + channels.deleted_at IS NOT NULL<br>joining again: UPDATE the same row left_at=NULL / left_info=NULL / joined_at=NOW() (reactivation)<br>unban: DELETE the channel_members row + DELETE the blacklist row"]
```

> The state machines, design notes, cross-table transaction rules and the index list are kept in [table-definitions.md](table-definitions.md). This document only keeps the ER diagram and the table relationships.
