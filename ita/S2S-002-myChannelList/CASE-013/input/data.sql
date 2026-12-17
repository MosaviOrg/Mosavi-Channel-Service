-- CASE-013 (since=0 passed explicitly is equivalent to not passing it): fixture and expectation reuse CASE-001, only the query explicitly passes since=0.
-- Initial data (as in CASE-001): 2 valid channels exist, the caller has joined both,
-- every channel has a channel owner and an admin, the invite link of each channel has been generated.
-- The caller is the owner of both channels, and each channel has 1 more admin.

-- Channel A: 6699dcbe... (active)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, FALSE, TRUE, TRUE, to_timestamp(1714046400.0), to_timestamp(1715200000.0), NULL);

-- Channel B: ac3ad00f15... (active)
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('ac3ad00f1525d7a4993cc147f9e1fc7d662308f8ce751d5ab57097e022434d55', 'Food Exploration', 'Record the Sunday food exploration every week', 'https://cdn.example.com/avatars/ch-2.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, FALSE, TRUE, TRUE, to_timestamp(1714200000.0), to_timestamp(1715250000.0), NULL);

-- Channel members: A.caller(owner), A.admin, B.caller(owner), B.admin
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, 'Channel Owner', NULL, to_timestamp(1714046400.0), to_timestamp(1714046400.0), NULL, NULL),
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 2, FALSE, 'Administrator', NULL, to_timestamp(1714046500.0), to_timestamp(1714900000.0), NULL, NULL),
  ('ac3ad00f1525d7a4993cc147f9e1fc7d662308f8ce751d5ab57097e022434d55', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, 'Boss', NULL, to_timestamp(1714200000.0), to_timestamp(1714200000.0), NULL, NULL),
  ('ac3ad00f1525d7a4993cc147f9e1fc7d662308f8ce751d5ab57097e022434d55', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 2, FALSE, 'Deputy Manager', NULL, to_timestamp(1714200100.0), to_timestamp(1715100000.0), NULL, NULL);

-- Channel role traits (owner / admin): role type only
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1714046400.0)),
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'role', 'admin', 1, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1714046500.0)),
  ('ac3ad00f1525d7a4993cc147f9e1fc7d662308f8ce751d5ab57097e022434d55', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1714200000.0)),
  ('ac3ad00f1525d7a4993cc147f9e1fc7d662308f8ce751d5ab57097e022434d55', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'role', 'admin', 1, NULL, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', to_timestamp(1714200100.0));

-- Invite links (one per channel): link_code has the form "ch_" + 12 characters [0-9a-zA-Z], total length 15
INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'ch_test001Aaaaa', FALSE, to_timestamp(1714046400.0), to_timestamp(1714046400.0)),
  ('ac3ad00f1525d7a4993cc147f9e1fc7d662308f8ce751d5ab57097e022434d55', 'ch_test001Bbbbb', FALSE, to_timestamp(1714200000.0), to_timestamp(1714200000.0));
