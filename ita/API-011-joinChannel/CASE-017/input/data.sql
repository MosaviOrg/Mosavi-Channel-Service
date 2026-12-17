-- CASE-017 re-join with a different stealth state on multiple devices:
-- caller (aaaa...) has already joined actively as public (is_hidden=false) (left_at IS NULL),
-- this time re-joining with isHidden=true -> hits 0c AlreadyJoined(7625) rejection, the existing is_hidden stays false.
INSERT INTO system_config (id, member_limit, admin_limit) VALUES (1, 100, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit, admin_limit = EXCLUDED.admin_limit;

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable, default_anonymous)
  VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
          'Test Channel - Public', 'Public channel description', '', '',
          'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd',
          false, true, false);

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 1, false, '');
-- caller is already active and joined publicly (is_hidden=false)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 2, false, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'owner', 0,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'role', 'member', 2,
   'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'ch_testlinkc017', false);
