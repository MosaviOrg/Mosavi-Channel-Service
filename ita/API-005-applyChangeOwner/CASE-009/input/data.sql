-- Initial data: one channel already exists, the caller is the channel owner, this channel already has a transfer row with status='pending' (to_pubkey=mx≠m1, expires_at=now+1h)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', '', '', '', 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 1, FALSE);
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 'role', 'owner', 0, 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 2, FALSE);
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'role', 'member', 2, 'a0000000000000000000000000000000000000000000000000000000000000ff');
INSERT INTO channel_transfers (transfer_id, channel_id, from_pubkey, to_pubkey, status, expires_at)
VALUES ('11111111-1111-1111-1111-111111111111', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a0000000000000000000000000000000000000000000000000000000000000ff', 'd3333333333333333333333333333333333333333333333333333333333333d3', 'pending', NOW() + INTERVAL '1 hour');
