-- Initial data: member limit=10, the channel is full (10 active members, 0 remaining),
-- the caller is a member of this channel, pb1/pb2/pb3 are all already blacklisted (derived fixture: f2b2 / f3b2 / f4b2).
-- Expected to report valid=0 first -> 7623 (not 7622).

INSERT INTO system_config (id, member_limit) VALUES (1, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit;

INSERT INTO channels (id, name, owner_pubkey, default_anonymous)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'Photography Lovers',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        FALSE);

-- 10 active members (full): caller (owner) + 9 fillers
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
        '0909090909090909090909090909090909090909090909090909090909090909', 9, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '1010101010101010101010101010101010101010101010101010101010101010', 10, FALSE, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'role', 'owner', 0,
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

-- pb1/pb2/pb3 are all blacklisted
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'f22d37052e1f2c99f8df24ec3d36206894e23f86a72658065b420dcc4253afba',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'f2fdc4184cc9d1b5ea38e7687278afc4cd38351e7100450ff2c140cac3829d18',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'f433c53fda0e2e9adea17e808ac6f086164b38c1f2e5e8d0802a58a8deb1132b',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
