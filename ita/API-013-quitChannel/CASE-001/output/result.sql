-- channel_members: caller (m1) detached - left_at set + left_info non-empty JSONB
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL
   AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'left'
   AND left_info ->> 'role' = 'member';  -- the detach snapshot retains the original role (caller was a member)

-- channel_member_traits: the caller role row has been deleted
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = '${callerPubkey}'
      AND trait_category = 'role'
 );

-- channel_audit_logs: one audit record written (api_path template literal, {channelId} not replaced)
SELECT '${callerPubkey}'                                          AS expect_operator_pubkey,
       '${channelId}'                                             AS expect_channel_id,
       'DELETE /v1/channels/{channelId}/member/quit'              AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';

-- quitting makes memberCount−1 -> channels.updated_at is bumped (> created_at,
-- both are NOW() at seed time), so that the myChannelList(S2S-002) delta converges memberCount.
SELECT 1 AS expect_count
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL
   AND updated_at > created_at;
