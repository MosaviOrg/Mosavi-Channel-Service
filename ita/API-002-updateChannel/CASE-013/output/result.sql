-- channels: both name and announcement updated (WHERE carries value matching -> the row existing proves both columns were written correctly, the former mutual exclusion is abolished, both in the same request body are valid)
SELECT 'New name'     AS expect_name,
       'Announcement content' AS expect_announcement
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL
   AND name = 'New name'
   AND announcement = 'Announcement content';

-- channel_audit_logs: one audit row written inside the business transaction
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}'
   AND api_path = '${apiPath}';
