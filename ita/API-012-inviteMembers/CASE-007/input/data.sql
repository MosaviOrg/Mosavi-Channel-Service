-- Initial data: member limit=10, one channel already exists (9 active members,
-- 1 slot remaining), the caller is a member of this channel, p1/p2/p3 are all permission-free, not members and not blacklisted.
-- Expected valid=3 but remaining=1 -> 7622 (insufficient number of people that can be added).

INSERT INTO system_config (id, member_limit) VALUES (1, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit;

INSERT INTO channels (id, name, owner_pubkey, default_anonymous)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'Photography Lovers',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        FALSE);

-- 9 active members: caller (owner) + 8 filler members (derived fixture pubkeys, channel_seq increasing)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 1, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0202020202020202020202020202020202020202020202020202020202020202', 2, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0303030303030303030303030303030303030303030303030303030303030303', 3, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0404040404040404040404040404040404040404040404040404040404040404', 4, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0505050505050505050505050505050505050505050505050505050505050505', 5, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0606060606060606060606060606060606060606060606060606060606060606', 6, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0707070707070707070707070707070707070707070707070707070707070707', 7, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0808080808080808080808080808080808080808080808080808080808080808', 8, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0909090909090909090909090909090909090909090909090909090909090909', 9, FALSE, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'role', 'owner', 0,
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
