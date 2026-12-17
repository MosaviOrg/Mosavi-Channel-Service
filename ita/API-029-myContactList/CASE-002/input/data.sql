-- Initial data: a channel already exists, the caller is a member of the channel, X and Y are neither blacklisted nor members, and have no join permission preference set (default off)

-- Channel
INSERT INTO channels (id, owner_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

-- caller: active member of the channel
INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        1);

-- X and Y have no mosavi_user.user_preferences row / are not in channel_members / are not in channel_blacklist (all default state)
