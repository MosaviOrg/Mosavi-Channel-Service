-- CASE-007 (core): delta sync (since), the channel has no attribute change and the self row is unchanged, only because of
-- a regular member joining does memberCount change. The write side already bumps channels.updated_at on that join
-- (seeded here as > since, representing the state after the join) -> metadataList still delivers this channel to refresh memberCount,
-- the newly joined regular member without alias does not enter memberList, self/owner unchanged -> memberList is empty.
-- It forms a contrast pair with CASE-005 (non-count change, channels unchanged -> metadataList empty).

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', 'Member Count Only Changed Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1714000000.0), to_timestamp(1721000000.0), NULL);

-- Members: owner (unchanged, updated_at<=since) + self (regular member, unchanged, updated_at<=since)
--       + newly joined regular member N (joined_at/updated_at>since, no alias, no role)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1714000000.0), to_timestamp(1714000000.0), NULL, NULL),
  ('7007700770077007700770077007700770077007700770077007700770077007', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1715000000.0), to_timestamp(1715000000.0), NULL, NULL),
  ('7007700770077007700770077007700770077007700770077007700770077007', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', 3, FALSE, '', NULL, to_timestamp(1721000000.0), to_timestamp(1721000000.0), NULL, NULL);

-- Role traits: owner only (self / N have no role)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 'role', 'owner', 0, NULL, 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1714000000.0));

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', 'ch_case007aaaaa', FALSE, to_timestamp(1714000000.0), to_timestamp(1714000000.0));
