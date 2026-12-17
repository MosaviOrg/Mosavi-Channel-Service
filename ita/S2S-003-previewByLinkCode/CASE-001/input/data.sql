-- Initial data (as in CASE-001): a channel exists, a channel_invite_links row
-- link_code='ch_abc12345xyz' is_revoked=false, the caller is not a member of the channel.
--
-- The channel owner is testOwnerPubkey, there is also 1 admin (testAdminPubkey).
-- caller (testCallerPubkey) is not in channel_members -> memberCount=2.

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', FALSE, FALSE, TRUE, TRUE, to_timestamp(1714046400.0), to_timestamp(1715200000.0), NULL);

-- Channel members: owner + admin (caller is not among them)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 1, FALSE, 'Channel Owner', NULL, to_timestamp(1714046400.0), to_timestamp(1714046400.0), NULL, NULL),
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'b64fb364887658f3a2e599ccea76aafb6dbc6290736459cddbf45e43260fda84', 2, FALSE, 'Administrator', NULL, to_timestamp(1714046500.0), to_timestamp(1714900000.0), NULL, NULL);

-- Invite link (with ch_ prefix, length >=10)
INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'ch_abc12345xyz', FALSE, to_timestamp(1714046400.0), to_timestamp(1714046400.0));
