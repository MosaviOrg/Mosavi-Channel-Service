-- After step1 disband, channels is soft-deleted, invite_links invalidated (the read side linkCode degrading to an empty string is asserted by step2)
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

-- All invite links invalidated (no residual is_revoked=false rows)
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_invite_links
     WHERE channel_id = '${channelId}' AND is_revoked = FALSE
  );
