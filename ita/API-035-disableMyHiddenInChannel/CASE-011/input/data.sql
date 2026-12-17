-- Initial data: channel disbanded (channels.deleted_at non-null), the caller is still an active member (left_at=NULL, disbanding does not touch member rows)
-- Disbanding only sets channels.deleted_at, channel_members.left_at is untouched, so the caller passes the member liveness check (step 1) and hits the channel liveness check 7603 (step 2)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, deleted_at)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', NOW());

-- channel_members: the caller is still an active member (left_at=NULL), initial is_hidden=TRUE
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, TRUE);

-- channel_member_traits: the caller has member role (trait_level=2)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'member', 2, 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983');
