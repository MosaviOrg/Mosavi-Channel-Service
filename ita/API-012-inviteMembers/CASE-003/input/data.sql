-- Initial data: one channel already exists, the caller is a member of this channel,
-- p2 (b1b2...) requires permission (requireApproval=true), p2 is not a member and not blacklisted.
--
-- p2 requires permission -> the invite writes no member and does not enter succeeded (the DM is passed through via eventList, waiting for them to go through API-011),
-- no channelInviteesJoined gray text sent (no immediate join), the whole is still SUCCESS.

INSERT INTO system_config (id, member_limit) VALUES (1, 10)
  ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit;

INSERT INTO channels (id, name, owner_pubkey, default_anonymous)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'Photography Lovers',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        FALSE);

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        1, FALSE, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'role', 'owner', 0,
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

-- p2 (b1b2...) requires permission: require_approval=true -> the invite writes no member.
INSERT INTO mosavi_user.user_preferences (pubkey, require_approval)
VALUES ('b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b', TRUE);
