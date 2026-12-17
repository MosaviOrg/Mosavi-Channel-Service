-- b1 row deleted (reverse hit check: the b1 row should not exist)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_blacklist
    WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
      AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
 );

-- bx never had a row and produces no new row (reverse hit check: the bx row should not exist)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_blacklist
    WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
      AND pubkey = 'a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1'
 );

-- 1 audit_log row written (one row per call of the batch)
SELECT '2222222222222222222222222222222222222222222222222222222222222222' AS expect_operator_pubkey,
       '1111111111111111111111111111111111111111111111111111111111111111' AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
   AND operator_pubkey = '2222222222222222222222222222222222222222222222222222222222222222';
