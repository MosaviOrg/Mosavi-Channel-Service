-- channel_blacklist: m1 new blacklist row, operator_pubkey=caller (hits 1 row)
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc';

-- channel_members: m1 detached - left_at set + left_info non-empty JSONB (after the WHERE restriction it must hit exactly 1 row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND left_at IS NOT NULL
   AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'blocked'
   AND left_info ->> 'role' = 'member';  -- detach snapshot retains the original role (d1b2 was a member)

-- channel_member_traits: m1 role row deleted (NOT EXISTS -> 0)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
      AND trait_category = 'role'
 );

-- channel_audit_logs: one audit record written (api_path template literal, {channelId} not replaced)
SELECT '${callerPubkey}'                        AS expect_operator_pubkey,
       '${channelId}'                           AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';

-- blacklisting an active member makes memberCount-1 -> channels.updated_at is bumped (> created_at,
-- both are NOW() at seed time), so that the myChannelList(S2S-002) delta converges memberCount.
SELECT 1 AS expect_count
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL
   AND updated_at > created_at;
