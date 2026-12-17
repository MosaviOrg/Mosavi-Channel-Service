-- CASE-009 (incremental states): incremental sync (since>0), self is in 4 alive channels as
-- quit voluntarily (left) / removed (removed) / blacklisted (blocked) / old detachment without left_reason (default left).
-- The history of each left-channel state is delivered only when since>0 (inherits the state computation coverage of the old CASE-004, the first sync
-- since=0 no longer returns these left channels, see CASE-004). In each channel only self is on the self-only path (others are not sent).
-- self = 30126b...732c, owner = b0b0...b0b0.

-- 4 alive channels (deleted_at NULL)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('1111111111111111111111111111111111111111111111111111111111111111', 'Left Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000010.0), NULL),
  ('2222222222222222222222222222222222222222222222222222222222222222', 'Removed Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000020.0), NULL),
  ('3333333333333333333333333333333333333333333333333333333333333333', 'Blacklisted Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000030.0), NULL),
  ('4444444444444444444444444444444444444444444444444444444444444444', 'Old Detached Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000040.0), NULL);

-- owner (someone else, active): active memberCount=1, but when self has left (not disbanded) the fallback to the live row always delivers 0 per the contract
-- The self-only path does not deliver the owner entry
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('1111111111111111111111111111111111111111111111111111111111111111', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('2222222222222222222222222222222222222222222222222222222222222222', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('3333333333333333333333333333333333333333333333333333333333333333', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('4444444444444444444444444444444444444444444444444444444444444444', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL);

-- self detached rows: left / removed / blocked / old data without left_reason
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('1111111111111111111111111111111111111111111111111111111111111111', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000001.0), to_timestamp(1720000001.0), '{"left_reason":"left"}'),
  ('2222222222222222222222222222222222222222222222222222222222222222', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000002.0), to_timestamp(1720000002.0), '{"left_reason":"removed"}'),
  ('3333333333333333333333333333333333333333333333333333333333333333', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000003.0), to_timestamp(1720000003.0), '{"left_reason":"blocked"}'),
  -- left_info has no channelId (only incomplete fields, no left_reason) -> no valid metadata snapshot ->
  -- metadata falls back to the live row, selfMemberState defaults to left when there is no left_reason (keeps the old CASE-004 coverage unchanged).
  ('4444444444444444444444444444444444444444444444444444444444444444', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000004.0), to_timestamp(1720000004.0), '{"memberCount":3}');

-- Blacklist: self is blacklisted in channel 3 (authoritative source, state=blocked takes priority over left_reason)
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey, created_at) VALUES
  ('3333333333333333333333333333333333333333333333333333333333333333', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1720000003.0));
