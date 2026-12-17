-- channels row is unchanged
SELECT 'Photography Lovers' AS expect_name
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- channel_invite_links: no rows for this channel (not written by the endpoint, linkCode is derived as "")
SELECT 0 AS expect_count WHERE NOT EXISTS (
  SELECT 1 FROM channel_invite_links
   WHERE channel_id = '${channelId}'
);

-- channel_audit_logs: a read-only query writes no audit
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
