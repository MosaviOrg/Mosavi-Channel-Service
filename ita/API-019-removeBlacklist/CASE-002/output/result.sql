-- After removal the b1 blacklist row is deleted (reverse hit check: the b1 row should not exist)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_blacklist
    WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
      AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
 );

-- 1 audit_log row written (operator_pubkey=admin caller, channel_id, api_path template)
SELECT '3333333333333333333333333333333333333333333333333333333333333333' AS expect_operator_pubkey,
       '1111111111111111111111111111111111111111111111111111111111111111' AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
   AND operator_pubkey = '3333333333333333333333333333333333333333333333333333333333333333';
