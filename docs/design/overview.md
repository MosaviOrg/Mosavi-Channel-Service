# Channel feature - requirements overview

A summary of the channel feature requirements.

> **Note**: the request / response contracts and error codes are defined by the code (`internal/controller`, `internal/model/req`, `internal/model/res`, `internal/model/xerror/error.go`) and exercised by the API tests in `ita/`. This directory keeps the design documents of the server-side implementation, such as the ER diagram and the table definitions.

---

## Global design principles

### User identifier

This project uses the **pubkey** (user public key, string type) as the unique user identifier and does not use user_id. All user-related fields in table designs and API endpoints use pubkey.

### Resource identifier

The **`channelId`** of this project has the same form as the `groupId` of the Mosavi group service: a **64-character HEX string** (ASCII 0-9a-f), derived from a `seed` **generated inside the server** (on collision the server retries internally; the client does not send it, it is not echoed back and the client is unaware of it). No auto-increment `bigint` / snowflake ID is used. In the database it is stored as `CHAR(64)`; see [er-diagram.md](er-diagram.md) and the API definition (`operationId: createChannel`).

### Extensibility first

The design does not distinguish phase 1 / phase 2: every known feature (including long-term plans) must have room for extension reserved in the data model and the interface design. Features that are not implemented now need no code, but the data structures and the permission model must be able to support future extension and avoid breaking changes.

### Configurable items

The following values are marked "configurable" in the business requirements; the design must make them configurable instead of hard-coding them:

| Item | Default | Description |
| ------ | ------ | ---- |
| Member limit | 19,999 | Maximum number of members per channel |
| Admin limit | 10 | Maximum number of admins per channel |
| Channel name length | same as groups | Length limit of the channel name |
| Channel description length | 120 characters | Length limit of the description |
| Ban message deletion window | 24 hours | When banning, the messages of that user from the last N hours are deleted |
| Notification limit | 100 | Maximum number of notifications stored per user |
| Transfer expiry | 72 hours | Validity period of a channel transfer invitation |
| Minimum members for search | 100 | Channels below this number do not appear in search results |
| Minimum age for search | 30 days | Channels that have not existed long enough do not appear in search results |
| Invite link reset window | 24 hours | A public invite link may be reset only once within this window |
| Hidden identity rotation period | 24 hours | The hidden nickname / avatar is rotated once a day |

---

## 1. Product positioning

A channel is a public-square style social space: it supports a large number of members, people come and go rather freely, and privacy is weak.

| Dimension | Group chat | Channel |
| ---- | ---- | ---- |
| Scale | Smaller | Large (limit tentatively 19,999) |
| Privacy | Strong (review required) | Weak (join by link / QR code / being pulled in) |
| How to join | Approval required | Free joining (optionally hidden) |
| Specific features | - | Hidden mechanism, ban, mute all |

---

## 2. Permission model

A **unified traits** model is used: roles and permission-restriction traits are stored together in `channel_member_traits` and distinguished by `trait_category`.

### State (mutually exclusive)

A user can be in only one state in a channel: non-member / member / blacklisted.

### Roles (`trait_category='role'`, mutually exclusive for the same member in the same channel)

| Role | trait_level | Constraint | Permissions |
| ---- | ----------- | ---- | ---- |
| Channel owner (owner) | 0 | One per channel | All permissions: add / remove admins, transfer, disband, ban, mute, edit information, publish announcements |
| Admin (admin) | 1 | admin_limit configurable (default 10) | Ban regular members, mute, edit information, publish announcements. Cannot: transfer / disband / add or remove admins / operate on users of the same or a higher level |
| Guest (elite, reserved) | To be decided later (no value assigned in this phase) | No UI in phase 1 | Can still speak while all members are muted |
| Regular member (member) | 2 | - | Send messages, add people, view information. Cannot: @everyone |

Permission hierarchy: owner > admin > elite > member; a higher level automatically includes all permissions of the lower levels. **trait_level scale: `owner:0 / admin:1 / member:2`, smaller value = higher permission; apart from these three there are no levels, elite is to be decided later (no value assigned in this phase).**

### Permission-restriction traits (`trait_category='permission_deny'`, can be combined)

Restrictions applied to a member, independent of the role; Deny takes precedence.

| Trait | Description |
| ---- | ---- |
| Mute (muted) | Individual mute, the permission to speak is revoked (muting all members is controlled by the channel attribute is_muted) |
| Slow mode (slow_mode, reserved) | Limits how often a member can speak |
| Read only (read_only, reserved) | Cannot send any content |

### Hidden (member attribute, not a trait)

Hidden is a **display mask** and not part of the permission model. It is stored in the `channel_members.is_hidden` column (the column naming keeps the term anonymous), see [er-diagram.md](er-diagram.md).

### Core rules

- **Role hierarchy protection**: management operations can only be performed on members whose `trait_level` value is strictly greater than one's own (smaller value = higher permission, i.e. only members with strictly lower permission can be operated on)
- **Deny first**: permission-restriction traits take precedence over role grants
- **Role uniqueness**: the same member can have only one `role` trait in the same channel, guaranteed by a unique constraint

---

## 3. Core feature modules

### 3.1 Channel creation

- Entry: the + button at the top right of the chat tab → create channel
- The first creation shows a guide page (title: "Channels - more connections, less noise")
- Fields: avatar (optional), name (required), description (optional, <=120 characters, configurable)
- A channel can be created with only the channel owner (no need to select members first)
- After successful creation the member selection page opens (selection can be skipped)

**Gray-text notices after successful creation (up to three parts combined):**

1. `%s created the channel "%s"` - always shown
2. `%s joined the channel` / `%s and %s others joined the channel` - shown if someone joined immediately
3. `The other invitees require approval before being pulled into a channel and will join after they agree` - **visible only to the inviter**, shown when at least one invitee has approval enabled

### 3.2 Joining a channel

**Active ways to join:**

- Share link (base URL + channel identifier + user identifier + share-channel identifier, carried by `channel_invite_links`)
- Scanning the channel QR code
- Search (chat tab / contacts tab)
- Tapping a channel card

**Share-channel identifier enumeration (configurable):**

copy / twitter / facebook / instagram / tiktok / snapchat / reddit / linkedin / whatsapp / telegram / signal / messenger / line / discord / slack / wechat / qq / others / unknown

**Passive joining:**
- Pulled in by someone
  - Approval not enabled → joins directly
  - Approval enabled → receives a channel card in a private chat → the user decides

**Hidden decision when joining:**

| Channel default hidden | User chooses hidden | Result |
| ------------ | ------------ | ---- |
| On | On | Hidden |
| On | Off | Hidden |
| Off | On | Hidden |
| Off | Off | Not hidden |

Rule: channel default hidden OR user chooses hidden → joins hidden.

**Share link landing page handling:**

| Client state | Behaviour |
| ---------- | ---- |
| App installed + logged in + not banned | Opens the channel join page |
| App installed + logged in + banned | Shows "Unable to join this channel" |
| App installed + not logged in | Opens login / registration |
| Not installed | Popup asking to install |
| Shared to WeChat | Opens the "Please open in a browser" page |

### 3.3 Hidden mechanism

The most distinctive design of channels, controlled in two dimensions:
- **User side**: choose hidden when joining
- **Channel side**: admins can enable "hidden by default when joining"

**Visibility of hidden users:**
- Regular members: cannot see hidden users (not shown in the member list or the @ list)
  - The only exception: when pulling friends into the channel, hidden members appear in the list but are grayed out
- Channel owner / admins: can see the real avatar and nickname of hidden users

**Conditions that cancel the hidden state (irreversible):**
- Sending a message → popup → hidden is cancelled automatically after confirmation
- Becoming an admin or the channel owner → hidden is cancelled automatically
- Quitting the channel → the hidden state is cleared and can be chosen again when rejoining

### 3.4 Ban

One operation does three things (must be guaranteed by a transaction):
1. Delete the messages of that user from the last 24 hours (server + all clients, tentatively 24h, configurable)
2. Remove from the channel (member state → blacklisted state)
3. Add to the channel blacklist

**Permissions:**
- Channel owner → can ban anyone (including admins)
- Admin → can only ban regular members (cannot ban the channel owner or other admins)

**Entry points:**
- Channel management → channel blacklist → add (batch possible)
- Long-press a message in the chat screen → floating menu → ban (single user)

**After being banned:**
- The client closes the channel automatically / removes it from the chat list (no notification)
- The channel message history can no longer be viewed
- After removal from the blacklist the user can join again, but deleted messages are not restored

**Ban operation records:** every ban / removal from the blacklist records the operator and the time

### 3.5 Mute all

- A switch that both the channel owner and admins can operate
- When on: the channel owner / admins speak normally; for regular members the input box is hidden and "All members are muted" is shown
- Does not affect gray-text notices
- Mutually exclusive with slow mode: turning one on turns the other off automatically (slow mode is reserved and not implemented; the mutual exclusion will be implemented together with slow mode)
- **Setting entry**: through the `allMuted` field of API-002 (writes `channels.is_muted`; the originally reserved API-020 is deprecated); the server does not block messages, the constraint is enforced by the client according to `metadata.allMuted`

### 3.6 Channel transfer

Basically the same as a group transfer, with an added confirmation mechanism.

**State machine (5 states):**
- Pending → accepted by the transferee → transfer succeeded
- Pending → rejected by the transferee → can be initiated again
- Pending → revoked by the original channel owner → can be initiated again
- Pending → timeout (72h, configurable) → expires automatically

**After a successful transfer:**

- The transferee becomes the new channel owner
- The original channel owner is demoted to a regular member
- If the transferee is an admin, the admin role is lost automatically
- A hidden transferee is automatically un-hidden

**Edge cases:**

- While the invitation is pending, the transferee is banned / quits the channel → treated as the transferee not being in the channel; the invitation is not handled automatically and waits for expiry or revocation by the original channel owner
- While the invitation is pending, the channel is disbanded → any operation by the original channel owner / transferee after the disband has no effect

**Channel notification system:**

- Stored on the server, limit 100 (configurable); beyond the limit the oldest are deleted automatically
- Sorted by time, descending
- Can be deleted by swiping left or cleared entirely (second confirmation required)
- Red dot rule: once any client opens the notification list, all are marked as read
- After the app is reinstalled, the notifications that were not deleted are loaded again
- `notice_type` enumeration: `owner_transfer` / `announcement` / `ban` / `report` / ...

### 3.7 Channel search

- A global search switch controlled by the channel owner / admins; searchable by default

**Matching rules (priority):**
1. Exact match
2. Exact match of the tokens, in the same order

**Ordering within the same priority:** more members > created earlier

**Conditions under which a channel does not appear in search results:**
- Channels already joined
- Members < 100 (configurable)
- Age < 30 days (configurable)

**Search result categories:** joined channels / channels not joined

### 3.8 Channel messages

Channel messages are stored in the database independently through API endpoints and do not reuse the group chat message channel.

**Message lifecycle:**

- Send: the client writes to the DB through the API → real-time WebSocket push + offline Push notification
- Pull: the client pulls the message history page by page; the identity of hidden users is shown differently depending on the viewer's role
- Delete: soft delete (is_deleted flag); senders can delete their own messages and admins can delete messages of others
- Deletion on ban: when banning, the messages of that user from the last 24h are soft-deleted in batch

**Unsupported message types:** voice / video calls, channel red packets, channel transfers of money

**Special rules:**

- The @ action opens the member list; there is no filtering in the input box
- Regular members have no @everyone permission
- Hidden members do not appear in the @ selection list
- While all members are muted, regular members cannot type in the input box
- Order of the speaking permission checks: muted trait → mute all → role decision

### 3.9 Channel information page

Differences between the channel owner / admin view and the regular member view:

| Feature | Channel owner | Admin | Regular member |
| ---- | ------ | ------ | -------- |
| Edit channel information | ✅ | ✅ | ❌ |
| Add / remove channel members | Add + remove | Add + remove | Add only |
| Appoint / dismiss admins | ✅ | ❌ | ❌ |
| Channel management entry | ✅ | ✅ | ❌ |
| Channel transfer | ✅ | ❌ | ❌ |
| Disband channel | ✅ | ❌ | ❌ |
| Quit channel | ❌ | ✅ | ✅ |

**Nickname display priority:** the remark I set for the other user > the other user's channel nickname > the other user's real nickname

### 3.10 Channel privacy settings (global)

- Entry: Me tab → Preferences → Privacy → Channel privacy settings
- Currently only one item: "My approval is required before I am pulled into a channel" (**on by default**, to reduce disturbance)
- When on: others cannot pull you into a channel directly; they can only send a channel card in a private chat and you decide whether to join

### 3.11 Channel announcements

- The channel owner / admins can publish and delete announcements (controlled by the permission matrix)
- A channel can have multiple announcements; soft delete keeps the history
- Publishing an announcement triggers `channel_notifications` (`notice_type='announcement'`), visible to all members
- Data model: the `channel_announcements` table (see [er-diagram.md](er-diagram.md))

### 3.12 Reports (planned, not implemented)

- Any channel member can file a report
- The report target is one of: a user / a message
- Prompt text: "Mosavi will notify the channel owner or admins that someone in the channel may have sent spam. Mosavi cannot see any chat content"
- The server only triggers the notification from metadata and **does not decrypt chat content**
- A report triggers `channel_notifications` (`notice_type='report'`) for the channel owner / admins
- Data model: the planned `channel_reports` table (see [er-diagram.md](er-diagram.md)); it is not created yet

---

## 4. System integration

### Upstream and downstream

| Direction | Service | Purpose |
| ---- | ---- | ---- |
| Dependency | Mosavi-Go-Common | Common capabilities such as encryption / decryption and response wrapping |
| Downstream (optional) | Push server (not published; see `env.toml.example`) | Mobile push notifications (events such as transfer / channel card) |
| Downstream | Mosavi-Switchboard-Service / Mosavi-WsGateway-Service | Real-time message push, member state changes |
| Downstream | Nostr relay (Mosavi-Relay-Service) | Gray-text notices and announcement events |

### Push notification scenarios

| Event | Recipient | Content |
| ---- | ------ | ---- |
| Transfer invitation received | Transferee | An invitation to take over the ownership has been received and is pending |
| Transfer accepted | Original channel owner | The transfer succeeded |
| Transfer rejected | Original channel owner | The other party rejected the transfer invitation |
| Transfer expired | Original channel owner | The transfer invitation you sent has expired |
| Channel message | Members | Depends on the do-not-disturb setting |

### WebSocket notification scenarios

- Member joins / quits → gray-text notice
- Member banned → message deletion notice + member list refresh
- Mute all turned on / off → input box state change
- Transfer succeeded → gray-text notice
- Transfer banner resend on connect → when the WS comes online, the unhandled `transferOwner` is resent (EVENT-001)
- Channel message → real-time push

---

## 5. Backend focus points

1. **Hidden state management** - the hidden state is maintained at the database level + a snapshot table of hidden identities (rotated daily); the change logic is complex (cancelled automatically on speaking / promotion, irreversible)
2. **Side effects of a ban** - message deletion + member removal + traits cleanup + hidden identity cleanup + blacklist insertion; consistency must be guaranteed by a transaction
3. **Channel transfer state machine** - 5 states + a 72h expiry timer; the active scan for the 72h timeout is implemented by the background task TASK-001 sweepTransferExpiry (triggered periodically by an external scheduler, for example a one-off container task), plus lazy expiry and edge cases (transferee quits, channel disbanded); the banner data is carried only by the one-shot `transferOwner` WS message, and the resend on WS connect / reconnect is implemented by the inbound event unit EVENT-001 presenceResendTransfer (triggered by Switchboard presence)
4. **Channel notification system** - stored on the server, limit 100, synchronized across devices, red dot read state; carries several `notice_type` values for transfer / announcement / ban / report
5. **Share links** - the `channel_invite_links` table carries the link + the external user identifier + the share-channel identifier; includes the 24h reset window control
6. **Large-scale member management** - limit of 19,999 members; pagination, search performance, filtering logic for hidden members (partitioned by the `is_hidden` column)
7. **Unified traits model** - role traits are mutually exclusive (unique constraint); permission checks look at Deny first, then at the role level
8. **Downstream interaction** - trigger timing and data format of Push and WebSocket
9. **Management of configurable items** - configurable values are mentioned in many places (member limit, admin limit, description length, ban message window, search conditions, ...)

---

## 6. Extension plan

| Feature | Description | Impact on the backend |
| ---- | ---- | ------------ |
| Elite (guest) role officially enabled | Can still speak while muted | trait_type is reserved; the trait_level scale is to be decided later (no value assigned in this phase) |
| Inserting new roles | Inserted between the existing roles | The trait_level scale will be re-arranged at that time (currently only owner:0/admin:1/member:2) |
| Individual mute | Speaking restriction for a single user | Already supported by channel_member_traits |
| Slow mode | Limits how often members can speak | Rate-limit middleware + slow_mode trait |
| Paid subscription | Yearly / monthly pass, removed automatically on expiry | Payment integration, scheduled jobs, new channel_subscriptions |
| Financial features | Red packets, tipping | Wallet service integration |
| Auto-delete | Messages deleted automatically on a timer | channels.auto_delete_interval |
| Channel search ranking | Complex ordering, bid advertising | Search engine, ranking algorithm |
| Multiple invite links | Each link records invitation / retention data | channel_invite_links already exists; only the "one link per channel" constraint needs to be lifted |
| Public / private channels | Private channels do not appear in global search | In phase 1 expressed by the combination of channels.is_searchable + is_joinable; a separate visibility column is added only if needed |
