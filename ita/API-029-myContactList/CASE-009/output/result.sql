-- Not a channel member: business rejection, seed rows not modified by this call
SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b' AS expect_owner_pubkey
  FROM channels
 WHERE id = '0000000000000000000000000000000000000000000000000000000000000001';

-- caller is still not a member of the channel
SELECT 0 AS expect_count WHERE NOT EXISTS (
  SELECT 1 FROM channel_members
   WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
     AND pubkey = 'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe'
);

-- No audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
