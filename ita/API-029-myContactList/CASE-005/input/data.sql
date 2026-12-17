-- Initial data: a channel already exists, the caller is a member of the channel, A is both blacklisted by the channel and has join permission enabled

INSERT INTO channels (id, owner_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        1);

-- A: blacklisted (channel_blacklist hit + channel_members.left_at non-null)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, left_at)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        2,
        NOW());

INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

-- A: has enabled join permission
INSERT INTO mosavi_user.user_preferences (pubkey, require_approval)
VALUES ('a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', TRUE);
