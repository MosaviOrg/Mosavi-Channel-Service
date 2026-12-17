-- Initial data: same as CASE-001 (stealth regular member), but the caller is the encrypted channel client pubkey (util.TestClientPubkey)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983');

-- channel_members: the caller (encrypted client pubkey) is a stealth (is_hidden=true) active regular member
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7', 1, TRUE);

-- channel_member_traits: the caller has member role (trait_level=2)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7', 'role', 'member', 2, 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983');
