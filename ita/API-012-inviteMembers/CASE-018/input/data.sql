-- Initial data: one channel already exists, preset known active member count N=3 (caller owner + 2 regular members),
-- the caller is a member of this channel, p1 and p2 are permission-free (requireApproval=false), not members and not blacklisted,
-- the invite link has been generated (channel_invite_links has one is_revoked=false row, used for the metadata.linkCode value).
-- Expected: after inviting p1/p2, metadata.memberCount = 3 + 2 = 5, metadata.linkCode non-empty.

-- system_config (the migration seed already contains id=1, this CASE explicitly UPSERTs a limit of 10 to ease testing)
INSERT INTO system_config (id, member_limit) VALUES (1, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit;

-- channels: channel exists, default_anonymous=FALSE
INSERT INTO channels (id, name, owner_pubkey, default_anonymous)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'Photography Lovers',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        FALSE);

-- channel_members: 3 active members (caller owner + 2 known members, channel_seq increasing)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 1, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0202020202020202020202020202020202020202020202020202020202020202', 2, FALSE, ''),
       ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        '0303030303030303030303030303030303030303030303030303030303030303', 3, FALSE, '');

-- channel_member_traits: caller owner role
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'role', 'owner', 0,
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

-- channel_invite_links: the current active invite link (length>=10, is_revoked=FALSE), metadata.linkCode takes this value
INSERT INTO channel_invite_links (channel_id, link_code, is_revoked)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'testlinkcode-c018',
        FALSE);
