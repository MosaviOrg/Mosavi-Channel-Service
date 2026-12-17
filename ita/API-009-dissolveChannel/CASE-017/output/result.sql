-- channels soft-deleted
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

-- Historical accepted transfer not rewritten (status is still accepted, resolved_at unchanged)
SELECT 'accepted' AS expect_status,
       '2024-01-01 00:00:00+00' AS expect_resolved_at
  FROM channel_transfers
 WHERE id = 100;

-- Notifications corresponding to the historical accepted transfer are not rewritten (step 4 WHERE status='pending' does not match)
SELECT 1 AS expect_cnt
  FROM (SELECT COUNT(*) AS cnt FROM channel_notifications
         WHERE content->>'applyId' = '00000000-0000-4000-8000-000000000100'
           AND status_info->>'status' = 'accepted') sub
 WHERE sub.cnt = 2;
