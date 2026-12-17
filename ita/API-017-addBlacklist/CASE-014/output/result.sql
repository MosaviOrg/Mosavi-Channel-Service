-- All failed (already_blocked): bx is still in the blacklist (seed row retained, hits 1 row)
SELECT 1 AS expect_count
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = 'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe';

-- by is still in the blacklist (seed row retained, hits 1 row)
SELECT 1 AS expect_count
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = 'efa3a5c3547bfa4d292857ba816b1bab30ad472952e44a30d4575a111ce9c932';
