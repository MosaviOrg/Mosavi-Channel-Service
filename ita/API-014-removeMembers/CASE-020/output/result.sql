-- m1/m2 detached + role trait deleted + audit + channels bump (verifies the removal took effect).
SELECT 1 AS expect_count FROM channel_members
 WHERE channel_id = '${channelId}' AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND left_at IS NOT NULL AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed';

SELECT 1 AS expect_count FROM channel_members
 WHERE channel_id = '${channelId}' AND pubkey = 'e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2'
   AND left_at IS NOT NULL AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed';

SELECT 0 AS expect_count WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}' AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc' AND trait_category = 'role');

SELECT 0 AS expect_count WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}' AND pubkey = 'e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2' AND trait_category = 'role');

SELECT '${callerPubkey}'                                AS expect_operator_pubkey,
       '${channelId}'                                   AS expect_channel_id,
       'POST /v1/channels/{channelId}/members/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}' AND channel_id = '${channelId}';

SELECT 1 AS expect_count FROM channels
 WHERE id = '${channelId}' AND deleted_at IS NULL AND updated_at > created_at;
