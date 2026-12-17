-- channel_members: m1 detached
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND left_at IS NOT NULL;

-- channel_member_traits: m1 role row deleted
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
      AND trait_category = 'role'
 );

-- channel_member_traits: m1 permission_deny(muted) still exists (defensive protection)
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND trait_category = 'permission_deny'
   AND trait_type = 'muted';

-- channel_audit_logs: one audit record written
SELECT '${callerPubkey}'                                AS expect_operator_pubkey,
       '${channelId}'                                   AS expect_channel_id,
       'POST /v1/channels/{channelId}/members/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
