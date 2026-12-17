-- channel_members: a1 detached
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND left_at IS NOT NULL
   AND left_info IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed'
   AND left_info ->> 'role' = 'admin';  -- detach snapshot retains the original role (a1 was an admin)

-- channel_member_traits: a1 role(admin) row deleted
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
      AND trait_category = 'role'
 );

-- channel_audit_logs: one audit record written
SELECT '${callerPubkey}'                                AS expect_operator_pubkey,
       '${channelId}'                                   AS expect_channel_id,
       'POST /v1/channels/{channelId}/members/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
