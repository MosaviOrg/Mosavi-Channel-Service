-- Initial data: one channel already exists, the caller is a member of this channel,
-- p1 and p2 are permission-free (requireApproval=false, this period the server does not parse eventList, routing is based on "whether in eventList"),
-- p1 and p2 are not members and not blacklisted.

-- system_config (the migration seed already contains id=1, this CASE explicitly UPSERTs a limit of 10 to ease testing)
INSERT INTO system_config (id, member_limit) VALUES (1, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit;

-- channels: channel exists, default_anonymous=FALSE (the invitee is_hidden takes this value)
INSERT INTO channels (id, name, owner_pubkey, default_anonymous)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'Photography Lovers',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        FALSE);

-- channel_members: the caller is already a member of this channel (owner / channel_seq=1)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        1, FALSE, '');

-- channel_member_traits: caller owner role
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'role', 'owner', 0,
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
