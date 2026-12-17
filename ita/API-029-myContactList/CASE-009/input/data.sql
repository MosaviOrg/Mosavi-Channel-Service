-- Initial data: a channel already exists, the channel owner has joined, the caller is not a member of the channel

-- Channel: owner is not caller (caller=e1b2…, owner=b1b2…)
INSERT INTO channels (id, owner_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b');

-- Channel owner: active member
INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b',
        1);

-- caller (e1b2…): no channel_members row (not a member)
