-- Initial data: a channel already exists, the caller is a member of the channel, A has been blacklisted by the channel, B is already a member of the channel, C has enabled join permission, D is all default state

-- Channel: owner=caller(e1b2…), channelId=0000…0001
INSERT INTO channels (id, owner_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

-- caller: active member of the channel (left_at IS NULL)
INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        1);

-- B: already an active member of the channel (left_at IS NULL)
INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b',
        2);

-- A: blacklisted by the channel (channel_blacklist hit + channel_members.left_at non-null, same-transaction semantics)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, left_at)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        3,
        NOW());

INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

-- C: has enabled join permission (mosavi_user.user_preferences.require_approval=true)
INSERT INTO mosavi_user.user_preferences (pubkey, require_approval)
VALUES ('c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5', TRUE);

-- D: all default (no mosavi_user.user_preferences row / not in channel_members / not in channel_blacklist)
