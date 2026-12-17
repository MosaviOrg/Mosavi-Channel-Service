-- channel_members: m1 + m2 both detached (left_at non-null + left_info non-empty ChannelMetadata snapshot)
SELECT 2 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey IN ('cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc','d20ffceb003782b7102ce40e20e24906b80672d9ebab81d5c257934de66a6d0b')
   AND left_at IS NOT NULL
   AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed';

-- left_info.memberCount is always 0 (the leave snapshot no longer persists the real member count, buildLeftInfo is closed to zero)
-- Deliberately different from the response metadata.memberCount (after operation = 2): the snapshot is always 0, metadata is the real active count after the operation
SELECT 0 AS expect_left_info_member_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND (left_info->>'memberCount')::int = 0;

SELECT 0 AS expect_left_info_member_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'd20ffceb003782b7102ce40e20e24906b80672d9ebab81d5c257934de66a6d0b'
   AND (left_info->>'memberCount')::int = 0;

-- Active count after the operation = 2 (owner + m3), equal to the literal response metadata.memberCount
SELECT 2 AS expect_active_after
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND left_at IS NULL;

-- channel_member_traits: role rows of m1 / m2 deleted (m3 / owner still in)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey IN ('cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc','d20ffceb003782b7102ce40e20e24906b80672d9ebab81d5c257934de66a6d0b')
      AND trait_category = 'role'
 );

-- channel_audit_logs: one audit record written
SELECT '${callerPubkey}'                                AS expect_operator_pubkey,
       '${channelId}'                                   AS expect_channel_id,
       'POST /v1/channels/{channelId}/members/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
