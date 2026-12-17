-- After two DELETEs, channels is still soft-deleted (step2 idempotent, no rewrite)
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

-- channel_audit_logs: still 1 row in total (step2 idempotent, no further append)
SELECT 1 AS expect_count
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}';
