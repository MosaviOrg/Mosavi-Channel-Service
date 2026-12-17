-- CASE-012 a member who already joined is rejected when joining again: caller (aaaa...) is already an active member
-- (left_at IS NULL, is_hidden=false), this re-join hits 0c alreadyActive -> returns
-- AlreadyJoined(7625) rejection, transaction rollback, is_hidden stays false (no longer goes through idempotent overwrite).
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
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 2, false, 'Admin E');
-- caller is already active (left_at IS NULL)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 3, false, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'owner', 0,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 'role', 'admin', 1,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'role', 'member', 2,
   'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'ch_testlinkc012', false);
