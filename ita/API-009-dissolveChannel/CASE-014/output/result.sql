-- channels soft-deleted
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

-- The owner / admin / member rows whose left_at was originally NULL are still NULL (3 rows in total)
SELECT 3 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND left_at IS NULL;

-- The left_at timestamp of the originally detached member is not overwritten (stays 2024-01-01)
SELECT '2024-01-01 00:00:00+00' AS expect_left_at
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'c41bd4dafd587f4b88ebd19c7819fd7cdd6f4724e71674301e21e624bbdd91dd';
