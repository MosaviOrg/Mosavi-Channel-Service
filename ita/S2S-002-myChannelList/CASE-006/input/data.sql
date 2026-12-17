-- CASE-006 (MQ-3/MQ-4): the channel is disbanded (channels.deleted_at non-null) but self has not left the channel
-- (channel_members.left_at IS NULL, disbanding does not touch member rows). A full sync should:
--   metadataList contains this channel with disbanded=true, memberList contains only self (state=joined, MQ-4),
--   **does not send other people (owner) entries** (MQ-3: disbanded sends only self).

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('6006600660066006600660066006600660066006600660066006600660066006', 'Disbanded Channel X', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1719000000.0), to_timestamp(1719000000.0));

-- self + owner are both still enrolled (left_at NULL): disbanding does not detach members
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('6006600660066006600660066006600660066006600660066006600660066006', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('6006600660066006600660066006600660066006600660066006600660066006', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718500000.0), NULL, NULL);

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('6006600660066006600660066006600660066006600660066006600660066006', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 'role', 'owner', 0, NULL, 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1718000000.0));
