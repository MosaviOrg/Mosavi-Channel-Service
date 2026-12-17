-- Step 4 watermark upsert (second read): last_read_notice_id unchanged (no new notifications), last_read_at refreshed to the second NOW_MS (> the first 1774239000000)
SELECT 'notice-20260520-001' AS expect_last_read_notice_id
  FROM channel_notification_read_status
 WHERE pubkey = '${callerPubkey}'
   AND last_read_at > 1774239000000;
