-- CASE-009 member count reached the limit: member_limit=5, owner + 4 active members total 5 (active count == limit),
-- after the caller joins (5+1) > 5 triggers 7621 (boundary operator >).
INSERT INTO system_config (id, member_limit, admin_limit) VALUES (1, 5, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit, admin_limit = EXCLUDED.admin_limit;

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable, default_anonymous)
  VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
          'Test Channel - Public', 'Public channel description', '', '',
          'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd',
          false, true, false);

-- 5 active members (owner + 4 dummy members)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 1, false, '');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   '1111111111111111111111111111111111111111111111111111111111111111', 2, false, '');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   '2222222222222222222222222222222222222222222222222222222222222222', 3, false, '');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   '3333333333333333333333333333333333333333333333333333333333333333', 4, false, '');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   '4444444444444444444444444444444444444444444444444444444444444444', 5, false, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'owner', 0,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
