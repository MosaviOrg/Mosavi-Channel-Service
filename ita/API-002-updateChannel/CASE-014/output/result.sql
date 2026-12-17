-- Final DB state of the E2E flow:
--   channels: 4 business fields = accumulation of each step input (name/description/avatar/announcement)
--   channel_audit_logs: 5 rows (create 1 + update 4)
-- channelId is derived by the createChannel server, result.sql uses the ${channelId} placeholder (injected via test function vars)

-- channels: verify the final values of the 4 business fields
SELECT 'New name'                                        AS expect_name,
       'New description'                                      AS expect_description,
       'https://cdn.example.com/avatars/new.png'      AS expect_avatar_url,
       'Announcement content'                                    AS expect_announcement
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- channel_audit_logs: verify the caller wrote 5 audit rows (create 1 + update 4)
SELECT 5 AS expect_count
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}';
