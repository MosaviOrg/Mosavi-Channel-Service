-- Initial data: a channel exists but channels.deleted_at is non-null, the caller was a member of the channel (channel_members.left_at is also non-null, matching the disband sync semantics)

-- Channel: disbanded (deleted_at non-null)
INSERT INTO channels (id, owner_pubkey, deleted_at)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        NOW());

-- Caller: was a member of the channel, the disband sync sets left_at to non-null
INSERT INTO channel_members (channel_id, pubkey, channel_seq, left_at)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        1,
        NOW());
