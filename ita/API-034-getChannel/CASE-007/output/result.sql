-- channels row is unchanged (deleted_at keeps the seed literal, the endpoint did not restore / did not delete)
SELECT FALSE AS expect_deleted_at_is_null
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

-- channel_audit_logs: the error path writes no audit
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
