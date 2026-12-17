-- Insufficient permission: channels not soft-deleted (deleted_at stays NULL)
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- No audit persisted
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
