-- After step1 disband, channels is soft-deleted, step2 PUT edit does not rewrite name because the liveness check fails (stays the seed original value)
SELECT 'Photography Lovers' AS expect_name
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;
