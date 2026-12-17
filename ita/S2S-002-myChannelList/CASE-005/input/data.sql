-- CASE-005 (L2 core): delta sync (since=1720000000000), self is a regular member
-- of an active channel and its own row is unchanged (updated_at <= since). Others in the channel changed:
--   admin Y role changed (updated_at>since) / member W with alias changed (>since) -> delivered,
--   unchanged owner Z / unchanged self -> not delivered.
--   member V without alias (existing member joined_at<=since, updated_at>since) -> **delivered with role=member**:
--     an existing member that dropped out / changed this time must have the changed row delivered for the client to upsert and correct (the original assertion that a member without alias is not delivered has been corrected).
-- channels.updated_at <= since -> metadataList is empty (member delta only).
-- Verifies: even when the self row is unchanged, changes to owner/admin/members with alias in the channel are discovered (fix of the self-row-driven blind spot) + delivery of changes to existing members without alias.

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'L2 Channel', '', '', '', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL);

-- Members: owner Z (unchanged) / self (unchanged, regular member) / admin Y (changed) / W with alias (changed) / V without alias (changed)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL, NULL),
  ('5005500550055005500550055005500550055005500550055005500550055005', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL, NULL),
  ('5005500550055005500550055005500550055005500550055005500550055005', '1111111111111111111111111111111111111111111111111111111111111111', 3, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1721000000.0), NULL, NULL),
  ('5005500550055005500550055005500550055005500550055005500550055005', '2222222222222222222222222222222222222222222222222222222222222222', 4, FALSE, 'Enthusiastic Member', NULL, to_timestamp(1718000000.0), to_timestamp(1722000000.0), NULL, NULL),
  ('5005500550055005500550055005500550055005500550055005500550055005', '3333333333333333333333333333333333333333333333333333333333333333', 5, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1723000000.0), NULL, NULL);

-- Role traits: owner Z / admin Y (W and V are regular members with no role)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'role', 'owner', 0, NULL, 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', to_timestamp(1718000000.0)),
  ('5005500550055005500550055005500550055005500550055005500550055005', '1111111111111111111111111111111111111111111111111111111111111111', 'role', 'admin', 1, NULL, 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', to_timestamp(1721000000.0));
