-- CASE-010 (core): delta sync (since=1720000000000), self (caller) = owner, own row unchanged.
-- Existing members in the channel (joined_at<=since) that dropped out of the deliverable set this time -> deliver the changed row with role=member:
--   B admin revoked (admin->member, >since) / F alias cleared (member, >since) / G transfer demotion (former owner->member, >since).
-- Contrast (not delivered):
--   C newly joined member without alias (joined_at>since) -> excluded by the criterion, covered only by memberCount,
--   D steady-state admin (updated_at<=since, unchanged) -> the delta cannot catch it.
-- channels.updated_at<=since -> metadataList is empty (member delta only).
-- The current row states of the three (member without alias, joined<=since, updated_at>since) are equivalent, verifying that the transition is delivered uniformly.

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('6006600660066006600660066006600660066006600660066006600660066006', 'Channel', '', '', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL);

-- Members: caller(owner, unchanged) / B(admin revoked, >since) / F(alias cleared, >since) / G(former owner demoted, >since) / C(newly joined, joined>since) / D(admin, unchanged)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('6006600660066006600660066006600660066006600660066006600660066006', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1721000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff', 3, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1722000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', '9999999999999999999999999999999999999999999999999999999999999999', 4, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1723000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 5, FALSE, '', NULL, to_timestamp(1724000000.0), to_timestamp(1724000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 6, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL, NULL);

-- Role traits: caller=owner / D=admin (B/F/G/C are all currently member, with no owner/admin trait)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('6006600660066006600660066006600660066006600660066006600660066006', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1718000000.0)),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'admin', 1, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1718000000.0));
