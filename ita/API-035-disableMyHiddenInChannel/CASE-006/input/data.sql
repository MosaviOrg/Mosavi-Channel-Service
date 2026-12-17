-- Initial data: a channel exists, the caller joined before but has left (left_at non-null: quit / removed / blacklisted)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983');

-- channel_members: the caller has left (left_at non-null), not an active member -> 7640
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, left_at)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, TRUE, NOW());
