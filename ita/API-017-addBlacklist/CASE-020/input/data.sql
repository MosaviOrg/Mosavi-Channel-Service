-- Initial data: channel exists, owner has joined, caller=admin a1, ax was an admin and has since quit (left_at non-null, role row deleted)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1);
INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 2);
-- ax has quit (former admin): left_at / left_info are a fixed snapshot, updated_at is set to a past time so the bump after blacklisting can be asserted, role row deleted
INSERT INTO channel_members (channel_id, pubkey, channel_seq, updated_at, left_at, left_info)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '03b240b36f7b217bd5d4d271d34432d677964d297341f026d111f569e8e20299', 3, '2020-01-01 00:00:00+00', '2020-01-01 00:00:00+00', '{"snapshot":"left"}');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'role', 'admin', 1, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');
