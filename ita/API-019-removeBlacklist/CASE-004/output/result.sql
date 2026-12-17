-- channel_blacklist unchanged (this CASE seeds no blacklist rows, the whole table is empty)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_blacklist);

-- 1 audit_log row written (an idempotent success also records one operation log)
SELECT '2222222222222222222222222222222222222222222222222222222222222222' AS expect_operator_pubkey,
       '1111111111111111111111111111111111111111111111111111111111111111' AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
   AND operator_pubkey = '2222222222222222222222222222222222222222222222222222222222222222';
