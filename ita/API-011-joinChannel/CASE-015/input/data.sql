-- CASE-015 name/avatar backfilled with real values via mosavi_user.user_profile: member data same as CASE-014 (stealth join),
-- append mosavi_user.user_profile profile rows (owner / caller themself have profiles, admin has no row -> name/avatar degrade to empty string).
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

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'owner', 0,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 'role', 'admin', 1,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'ch_jointest0015', false);

-- mosavi_user.user_profile profile projection (owner / caller have profiles, admin has no row -> name/avatar degrade to empty string)
INSERT INTO mosavi_user.user_profile (pubkey, name, avatar) VALUES ('dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'Tomoko Sato', 'https://cdn.example.com/avatar/tomoko.png');
INSERT INTO mosavi_user.user_profile (pubkey, name, avatar) VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'Mei Lin', 'https://cdn.example.com/avatar/mei.png');
