-- Step 4 watermark upsert (encrypted channel is transparent to the business): latest notification notice-001, last_read_at advances to NOW_MS (>0)
SELECT 'notice-20260520-001' AS expect_last_read_notice_id
  FROM channel_notification_read_status
 WHERE pubkey = '${callerPubkey}'
   AND last_read_at > 0;
