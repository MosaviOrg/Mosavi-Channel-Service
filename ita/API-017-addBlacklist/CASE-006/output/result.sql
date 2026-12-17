-- All failed (insufficient_permission): a2 not written to the blacklist (NOT EXISTS -> 0)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_blacklist
    WHERE channel_id = '${channelId}'
      AND pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
 );

-- a2 is still an active member (not detached): left_at is still NULL (hits 1 row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
   AND left_at IS NULL;
