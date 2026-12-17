-- CASE-004 (first-sync filter): since=0 (first sync) returns only channels where self state=joined and
-- disbanded=false. self is in several channels:
--   ch5 currently validly joined (joined, left_at NULL, not blacklisted, not disbanded) -> **returned**,
--   ch1 quit voluntarily (left) / ch2 removed (removed) / ch3 blacklisted (blocked) (self is already detached) -> not returned,
--   ch6 disbanded but self not detached (left_at NULL, MQ-4 boundary, disbanded=false takes priority) -> not returned.
-- The states of leaving the channel / disbanding are covered in the incremental (since>0) case CASE-009. self = 30126b...732c, owner = b0b0....

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'Valid Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1719000000.0), NULL),
  ('1111111111111111111111111111111111111111111111111111111111111111', 'Left Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000010.0), NULL),
  ('2222222222222222222222222222222222222222222222222222222222222222', 'Removed Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000020.0), NULL),
  ('3333333333333333333333333333333333333333333333333333333333333333', 'Blacklisted Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000030.0), NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'Disbanded Channel MQ4', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1719000000.0), to_timestamp(1719000000.0));

-- owner b0b0 is active in every channel (ch5 provides the owner entry + memberCount=2)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('1111111111111111111111111111111111111111111111111111111111111111', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('2222222222222222222222222222222222222222222222222222222222222222', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('3333333333333333333333333333333333333333333333333333333333333333', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL);

-- self: ch5 actively joined (joined), ch1 left / ch2 removed / ch3 blocked (detached), ch6 active (MQ-4)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718500000.0), NULL, NULL),
  ('1111111111111111111111111111111111111111111111111111111111111111', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000001.0), to_timestamp(1720000001.0), '{"left_reason":"left"}'),
  ('2222222222222222222222222222222222222222222222222222222222222222', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000002.0), to_timestamp(1720000002.0), '{"left_reason":"removed"}'),
  ('3333333333333333333333333333333333333333333333333333333333333333', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1719000000.0), to_timestamp(1720000003.0), to_timestamp(1720000003.0), '{"left_reason":"blocked"}'),
  ('6006600660066006600660066006600660066006600660066006600660066006', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718500000.0), NULL, NULL);

-- role traits: owner b0b0 of ch5 / ch6
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 'role', 'owner', 0, NULL, 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1718000000.0)),
  ('6006600660066006600660066006600660066006600660066006600660066006', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 'role', 'owner', 0, NULL, 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1718000000.0));

-- Blacklist: self is blacklisted in ch3 (authoritative source)
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey, created_at) VALUES
  ('3333333333333333333333333333333333333333333333333333333333333333', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1720000003.0));

-- ch5 invite link (linkCode)
INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES
  ('5005500550055005500550055005500550055005500550055005500550055005', 'ch_case004aaaaa', FALSE, to_timestamp(1718000000.0), to_timestamp(1718000000.0));
