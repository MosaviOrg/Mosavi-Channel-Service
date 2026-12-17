-- CASE-018 channel not open for joining: is_joinable = false, the caller (aaaa...) is neither a member nor blacklisted;
-- 0d rejects with 7626 before the capacity check.
INSERT INTO system_config (id, member_limit, admin_limit) VALUES (1, 100, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit, admin_limit = EXCLUDED.admin_limit;

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable, is_joinable, default_anonymous)
  VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
          'Test Channel - Closed', 'Closed channel description', '', '',
          'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd',
          false, false, false, false);

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 1, false, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'owner', 0,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
