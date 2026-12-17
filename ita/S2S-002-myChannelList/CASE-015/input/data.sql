-- CASE-015 (merge-sort pagination split, pagination example): incremental sync (since=1720000000000), the merged result set has 6 entries in total,
-- ordered by updatedAt ascending as [meta(P1,+10s), meta(P2,+20s), mem(X,+30s), mem(W,+40s), meta(P3,+50s), mem(Y,+60s)].
-- pageSize=5, page=1 -> the current page is exactly [meta,meta,mem,mem,meta], split into 3 in metadataList + 2 in memberList,
-- hasMore=true (total 6 > 1*5). CASE-016 (multi-page turning) reuses this fixture.
-- self is a regular member without alias in the three channels and its own row is unchanged (<=since), the unchanged owner is not delivered.

INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, default_anonymous, is_searchable, is_joinable, created_at, updated_at, deleted_at) VALUES
  ('f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1', 'Paged Channel P1', '', '', '', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000010.0), NULL),
  ('f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2', 'Paged Channel P2', '', '', '', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000020.0), NULL),
  ('f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3', 'Paged Channel P3', '', '', '', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', FALSE, FALSE, TRUE, TRUE, to_timestamp(1718000000.0), to_timestamp(1720000050.0), NULL);

-- Members: owner (unchanged) + self (unchanged) of each channel, changed members: P1 admin X(+30s) / P2 W with alias(+40s) / P3 admin Y(+60s)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias, extensions, joined_at, updated_at, left_at, left_info) VALUES
  ('f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1', '1111111111111111111111111111111111111111111111111111111111111111', 3, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1720000030.0), NULL, NULL),
  ('f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2', '2222222222222222222222222222222222222222222222222222222222222222', 3, FALSE, 'Enthusiastic W', NULL, to_timestamp(1718000000.0), to_timestamp(1720000040.0), NULL, NULL),
  ('f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', 1, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 2, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1718000000.0), NULL, NULL),
  ('f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3', '3333333333333333333333333333333333333333333333333333333333333333', 3, FALSE, '', NULL, to_timestamp(1718000000.0), to_timestamp(1720000060.0), NULL, NULL);

-- Role traits: owner of each channel + P1 admin X + P3 admin Y (W is a regular member with alias, no trait)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, expires_at, operator_pubkey, created_at) VALUES
  ('f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', 'role', 'owner', 0, NULL, 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', to_timestamp(1718000000.0)),
  ('f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1', '1111111111111111111111111111111111111111111111111111111111111111', 'role', 'admin', 1, NULL, 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', to_timestamp(1720000030.0)),
  ('f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', 'role', 'owner', 0, NULL, 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', to_timestamp(1718000000.0)),
  ('f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3', 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', 'role', 'owner', 0, NULL, 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', to_timestamp(1718000000.0)),
  ('f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3', '3333333333333333333333333333333333333333333333333333333333333333', 'role', 'admin', 1, NULL, 'a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0', to_timestamp(1720000060.0));
