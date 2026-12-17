-- CASE-016 in-segment AlphabeticIndex sorting: preset public channel + owner + 2 admins (alias_romaji
-- deliberately opposite to the pubkey dictionary order) + invite link, caller (testCallerPubkey=aaaa...) is not a member and not blacklisted.
-- Purpose: the assembleChannel subset sorting must keep the role segment order owner->admin->member, and within the admin segment sort by alias_romaji (A-Z)
-- rather than pubkey/seq - admin2 (ffff, alias_romaji='ann') should be sorted before admin1 (eeee, alias_romaji='zoe'),
-- opposite to ascending pubkey (eeee<ffff), proving that the precomputed romaji column is read and not a pubkey fallback.
INSERT INTO system_config (id, member_limit, admin_limit) VALUES (1, 100, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit, admin_limit = EXCLUDED.admin_limit;

-- Channel: cccc... (testChannelID), owner=dddd..., public (is_searchable=true), non-anonymous
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable, default_anonymous)
  VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
          'Test Channel - Public', 'Public channel description', '', '',
          'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd',
          false, true, false);

-- owner row (dddd..., no alias)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, alias_romaji, alias_group) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 1, false, '', '', '');
-- admin1 row (eeee..., alias 'Zoe' -> alias_romaji 'zoe')
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, alias_romaji, alias_group) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 2, false, 'Zoe', 'zoe', 'en');
-- admin2 row (ffff..., alias 'Ann' -> alias_romaji 'ann', pubkey is larger than eeee but romaji comes earlier)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, alias_romaji, alias_group) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff', 3, false, 'Ann', 'ann', 'en');

-- owner role trait
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd', 'role', 'owner', 0,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
-- admin1 role trait(eeee...)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 'role', 'admin', 1,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');
-- admin2 role trait(ffff...)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
   'ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff', 'role', 'admin', 1,
   'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd');

-- Channel invite link (link_code satisfies `^ch_[0-9a-zA-Z]{12}$`)
INSERT INTO channel_invite_links (channel_id, link_code, is_revoked) VALUES
  ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'ch_testlinkc016', false);
