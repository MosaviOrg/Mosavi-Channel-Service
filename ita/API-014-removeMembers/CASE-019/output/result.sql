-- channel_members: a1 detached - left_at set + left_info non-empty JSONB (after the WHERE restriction it must hit exactly 1 row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND left_at IS NOT NULL
   AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed';

-- channel_member_traits: a1 role row deleted (NOT EXISTS -> 0)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
      AND trait_category = 'role'
 );

-- channel_member_traits: a2 admin role row retained (members other than the removed one are unaffected)
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2'
   AND trait_category = 'role'
   AND trait_type = 'admin';

-- channel_audit_logs: one audit record written (api_path template literal, {channelId} not replaced)
SELECT '${callerPubkey}'                                          AS expect_operator_pubkey,
       '${channelId}'                                             AS expect_channel_id,
       'POST /v1/channels/{channelId}/members/remove'             AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
