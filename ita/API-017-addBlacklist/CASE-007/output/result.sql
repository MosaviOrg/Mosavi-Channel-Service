-- All failed (self): caller(owner) not written to the blacklist (NOT EXISTS -> 0)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_blacklist
    WHERE channel_id = '${channelId}'
      AND pubkey = '${callerPubkey}'
 );

-- caller(owner) is still an active member (not detached): left_at is still NULL (hits 1 row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;
