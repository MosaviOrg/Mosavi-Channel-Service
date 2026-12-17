-- Initial data: a channel exists, the caller is a member of the channel, and the current alias is empty
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7');

INSERT INTO channel_members (channel_id, pubkey, channel_seq, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7', 1, '');
