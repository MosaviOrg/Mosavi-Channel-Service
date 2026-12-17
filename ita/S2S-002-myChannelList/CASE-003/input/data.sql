-- CASE-003 (core): self is a regular member (no alias) of an active channel.
-- Under the old logic a regular member needed alias<>'' to be included in memberList, which would miss the current user, under the new logic self is always included, state=joined.
-- The channel owner is someone else, self is a regular member with no alias.

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('aa76c0d4dbec0d94f350c9d736e9e9106e7403d19e83c70c14b58792f23b46ee', 'Regular Member Channel', '', '', '', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1714000000.0), to_timestamp(1715000000.0), NULL);

-- Members: owner (someone else) + self (regular member, no alias)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('aa76c0d4dbec0d94f350c9d736e9e9106e7403d19e83c70c14b58792f23b46ee', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 1, FALSE, '', NULL, to_timestamp(1714000000.0), to_timestamp(1714000000.0), NULL, NULL),
  ('aa76c0d4dbec0d94f350c9d736e9e9106e7403d19e83c70c14b58792f23b46ee', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1714500000.0), to_timestamp(1714500000.0), NULL, NULL);

-- Role traits: owner only (self has no role)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('aa76c0d4dbec0d94f350c9d736e9e9106e7403d19e83c70c14b58792f23b46ee', 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', 'role', 'owner', 0, NULL, 'b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0', to_timestamp(1714000000.0));

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked, last_reset_at, created_at) VALUES
  ('aa76c0d4dbec0d94f350c9d736e9e9106e7403d19e83c70c14b58792f23b46ee', 'ch_case003aaaaa', FALSE, to_timestamp(1714000000.0), to_timestamp(1714000000.0));
