-- Initial data: a channel already exists, the caller is a member of the channel, Z is not blacklisted, not a member, and has no join permission preference set

INSERT INTO channels (id, owner_pubkey)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe');

INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('0000000000000000000000000000000000000000000000000000000000000001',
        'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe',
        1);

-- Z (a1b2…): no mosavi_user.user_preferences row (a missing row follows NOT NULL DEFAULT FALSE → requireApproval=false)
-- Not in channel_members / not in channel_blacklist
