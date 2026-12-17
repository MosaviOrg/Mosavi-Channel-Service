-- CASE-008 (boundary consistency): since = the millisecond value of some row updatedAt, and that row updated_at contains
-- a sub-millisecond microsecond remainder (.134567). API contract `ChannelMetadata.updatedAt` / `ChannelMember.updatedAt`
-- are both 13-digit millisecond cursors, and the delta must filter by the returned millisecond value > since.
-- Before the fix: the member side compared in microseconds with `updated_at > to_timestamp(since)`, and the remainder made
--   a false hit when since equals the millisecond value of that row -> metadataList empty but memberList non-empty (the two sides disagree on the boundary, and the client takes max(millisecond value) as since,
--   after which that row never converges).
-- After the fix: the member side also truncates to milliseconds and uses strict > since -> same inclusion/exclusion as metadata: metadataList=[], memberList=[].

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('8008800880088008800880088008800880088008800880088008800880088008', 'Boundary Channel', '', '', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, FALSE, TRUE, TRUE, to_timestamp(1700000000.0), to_timestamp(1781860536.134567), NULL);

-- self (owner) member row: updated_at contains the microsecond remainder .134567 (millisecond truncation = ...134, = query since)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('8008800880088008800880088008800880088008800880088008800880088008', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, '', NULL, to_timestamp(1700000000.0), to_timestamp(1781860536.134567), NULL, NULL);

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('8008800880088008800880088008800880088008800880088008800880088008', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1700000000.0));

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES
  ('8008800880088008800880088008800880088008800880088008800880088008', 'ch_case008aaaaa', FALSE, to_timestamp(1700000000.0), to_timestamp(1700000000.0));
