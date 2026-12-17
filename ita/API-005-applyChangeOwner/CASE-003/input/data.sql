-- Initial data: one channel already exists, the caller is the channel owner, h1 is a stealth member of this channel (is_hidden=true)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', '', '', '', 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 1, FALSE);
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 'role', 'owner', 0, 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'c2222222222222222222222222222222222222222222222222222222222222c2', 2, TRUE);
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'c2222222222222222222222222222222222222222222222222222222222222c2', 'role', 'member', 2, 'a0000000000000000000000000000000000000000000000000000000000000ff');
