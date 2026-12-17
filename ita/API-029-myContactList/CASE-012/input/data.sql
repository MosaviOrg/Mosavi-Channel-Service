-- Initial data: a channel already exists, the caller is a member of the channel, pubkey=a1c9…7983 has been blacklisted by the channel, pubkey=b14c…0c5b is all default state

INSERT INTO channels (id, owner_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

-- caller: active member of the channel
INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        1);

-- a1c9…7983: blacklisted by the channel (DB row literal stored as lowercase HEX, the server normalizes before lookup)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, left_at)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        2,
        NOW());

INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

-- b14c…0c5b: all default (no mosavi_user.user_preferences / not in channel_members / not in channel_blacklist)
