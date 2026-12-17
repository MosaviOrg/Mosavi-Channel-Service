-- Initial data: valid channel (the invalid channelId in the path is unrelated to the seeded channel, 7400 is intercepted by binding, the DB is not involved)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');
