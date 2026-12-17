-- Initial data: one channel already exists, the caller is the channel owner, mx joined this channel and then left
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', '', '', '', 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 1, FALSE);
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 'role', 'owner', 0, 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, left_at)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'd3333333333333333333333333333333333333333333333333333333333333d3', 2, FALSE, NOW());
