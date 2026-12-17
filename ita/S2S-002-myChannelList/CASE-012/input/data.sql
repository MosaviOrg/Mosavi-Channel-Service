-- CASE-012 (metadata departure snapshot of a channel self has left, memberCount always 0): incremental sync (since=1720000000000).
-- self = 30126b...732c is in the left state in 3 channels, covering three branches:
--   A (snapshot): self quit voluntarily, left_info stores the full departure snapshot, after departure the channel owner renamed it (A old name -> A new name),
--              channels.updated_at bumped -> still returns the departure snapshot metadata (A old name / linkCode="" / updatedAt=left_at),
--              rather than the latest of the live row (A new name / active count 1). left_info persists memberCount=3 (real legacy value),
--              the read-side fallback delivers memberCount=0 -- positively verifying that the fallback overrides legacy rows holding the real count.
--   B (disband takes priority): the channel is disbanded after self quit (deleted_at non-null) -> still delivers the latest live-row metadata with disbanded=true,
--                 does not use the snapshot (convention 3).
--   C (legacy fallback): self quit but left_info has only left_reason and no metadata snapshot (channelId missing) ->
--                 fall back to reading the live row (C new name, convention 4). The fallback live row still follows the contract memberCount=0,
--                 linkCode="", channel C deliberately has a valid invite link (ch_ccclive00001),
--                 positively verifying that the fallback branch does not leak the real linkCode / real active member count.
-- In each channel only self is on the self-only path (self has left, the channel is not in the self active set -> others are not scanned, no owner entry is sent).
-- owner = b0b0...b0b0.

-- 3 channels
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  -- A: renamed after departure (A old name -> A new name), not disbanded
  ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'A New Name', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000050.0), NULL),
  -- B: disbanded after departure (deleted_at non-null)
  ('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 'B Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000060.0), to_timestamp(1720000060.0)),
  -- C: renamed after departure (C new name), not disbanded, left_info has no metadata snapshot -> fall back to the live row
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'C New Name', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000070.0), NULL);

-- owner (someone else, active): makes the current active memberCount of every channel 1, the self-only path does not deliver the owner entry
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL);

-- self departure rows:
--   A: left_info stores the full departure snapshot (memberCount=3 legacy real value, the read-side fallback delivers 0, before departure name=A old name, linkCode=ch_..., role/left_reason)
--   B: left_info stores a snapshot (will not be consumed, disband takes priority and the live row is delivered)
--   C: left_info has only left_reason and no metadata snapshot (channelId missing) -> fall back to the live row
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000005.0), to_timestamp(1720000005.0), '{"channelId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"A old name","description":"A old description","avatar":"","announcement":"A old announcement","memberCount":3,"publicSearchEnabled":true,"allMuted":false,"disbanded":false,"createdAt":1718000000000,"updatedAt":1719500000000,"linkCode":"ch_aaaold0000001","left_reason":"left","role":"member"}'),
  ('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000006.0), to_timestamp(1720000006.0), '{"channelId":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","name":"B old name","description":"","avatar":"","announcement":"","memberCount":2,"publicSearchEnabled":true,"allMuted":false,"disbanded":false,"createdAt":1718000000000,"updatedAt":1719500000000,"linkCode":"ch_bbbold0000001","left_reason":"left","role":"member"}'),
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000007.0), to_timestamp(1720000007.0), '{"left_reason":"left"}');

-- Valid invite link of channel C: positively verifies that the fallback live-row branch blanks linkCode for a self that has left,
-- rather than it being empty by coincidence because there is no link data.
INSERT INTO channel_invite_links (channel_id, link_code, is_revoked)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'ch_ccclive00001', FALSE);
