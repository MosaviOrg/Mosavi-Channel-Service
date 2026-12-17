-- After accept, the channel_members.updated_at of both from (original owner -> member) and to (transferee -> owner)
-- have been bumped (> the seed old value to_timestamp(1700000000.0)),
-- so that the delta sync (API-032 memberList, channel_members.updated_at > since) can see this role change.

-- from (original owner) member row updated_at has been bumped
SELECT 1 AS expect_from_bumped
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51'
   AND updated_at > to_timestamp(1700000000.0);

-- to (transferee) member row updated_at has been bumped
SELECT 1 AS expect_to_bumped
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND updated_at > to_timestamp(1700000000.0);

-- Roles have been swapped (same convention as CASE-101, ensuring the bump is under transfer-succeeded semantics)
SELECT 'owner' AS expect_trait_type, 0 AS expect_trait_level
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND trait_category = 'role';
SELECT 'member' AS expect_trait_type, 2 AS expect_trait_level
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51'
   AND trait_category = 'role';
