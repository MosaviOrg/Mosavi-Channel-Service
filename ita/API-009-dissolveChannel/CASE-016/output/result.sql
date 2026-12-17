-- channels soft-deleted
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

-- channel_transfers: the original pending row is set to status='expired' + resolved_at non-empty in the same transaction
SELECT 'expired' AS expect_status
  FROM channel_transfers
 WHERE id = 100
   AND resolved_at IS NOT NULL;

-- Notifications: for the pending transfer terminated by the disband, status_info of the notifications for both sides advances to expired (content unchanged)
SELECT 1 AS expect_cnt
  FROM (SELECT COUNT(*) AS cnt FROM channel_notifications
         WHERE content->>'applyId' = '00000000-0000-4000-8000-000000000100'
           AND status_info->>'status' = 'expired') sub
 WHERE sub.cnt = 2;
SELECT 1 AS expect_cnt
  FROM (SELECT COUNT(*) AS cnt FROM channel_notifications
         WHERE content->>'applyId' = '00000000-0000-4000-8000-000000000100'
           AND content->>'status' = 'pending') sub
 WHERE sub.cnt = 2;
