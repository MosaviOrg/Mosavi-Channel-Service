-- Step 4 watermark upsert: the latest non-deleted notification is notice-001 (soft-deleted notice-002 does not participate), last_read_at advances to NOW_MS (>0)
SELECT 'notice-20260520-001' AS expect_last_read_notice_id
  FROM channel_notification_read_status
 WHERE pubkey = '${callerPubkey}'
   AND last_read_at > 0;
