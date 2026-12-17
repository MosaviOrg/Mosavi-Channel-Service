-- CASE-011 (delivery of others leaving the channel): delta sync (since=1720000000000), self (caller) = owner, unchanged.
-- Others who left the channel (left_at non-null, updated_at>since) are filtered by having once been a deliverable object, and state is distinguished by
-- left_reason (same convention as self):
--   B was admin, removed   -> deliver role=admin, state=removed
--   C had alias, quit voluntarily -> deliver role=member, state=left (alias retained)
--   K was admin, blacklisted   -> deliver role=admin, state=blocked
--   D was a regular member without alias    -> **not delivered** (the client has no separate cache)
-- channels.updated_at<=since -> metadataList is empty.

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', 'Left-and-Dispatched Channel', '', '', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL);

-- Members: caller(owner, enrolled, unchanged) / B(ex-admin removed) / C(ex-with-alias quit voluntarily) / D(ex-without-alias regular) / K(ex-admin blacklisted)
-- Departed members have left_at non-null, updated_at>since, role trait deleted (deleted at detachment), the original role / reason are retained in left_info.
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL, NULL),
  ('7007700770077007700770077007700770077007700770077007700770077007', 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1721000000.0), to_timestamp(1721000000.0), '{"left_reason": "removed", "role": "admin"}'),
  ('7007700770077007700770077007700770077007700770077007700770077007', '2222222222222222222222222222222222222222222222222222222222222222', 3, FALSE, 'Enthusiastic Member', NULL, to_timestamp(1718000000.0), to_timestamp(1722000000.0), to_timestamp(1722000000.0), '{"left_reason": "left", "role": "member"}'),
  ('7007700770077007700770077007700770077007700770077007700770077007', 'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 4, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1723000000.0), to_timestamp(1723000000.0), '{"left_reason": "left", "role": "member"}'),
  ('7007700770077007700770077007700770077007700770077007700770077007', '9999999999999999999999999999999999999999999999999999999999999999', 5, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1724000000.0), to_timestamp(1724000000.0), '{"left_reason": "blocked", "role": "admin"}');

-- Role traits: only caller(owner) is enrolled (the role rows of B/C/D were deleted when they left)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('7007700770077007700770077007700770077007700770077007700770077007', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1718000000.0));
