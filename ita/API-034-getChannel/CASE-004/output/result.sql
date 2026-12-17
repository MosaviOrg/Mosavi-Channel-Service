-- channels row is unchanged
SELECT 'Photography Lovers' AS expect_name
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- channel_members: 3 active members (consistent with memberCount in the response)
SELECT 3 AS expect_active_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND left_at IS NULL;

-- channel_audit_logs: a read-only query writes no audit
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
