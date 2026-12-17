-- channel_members: caller detached
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL;

-- channel_member_traits: the caller role row has been deleted
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = '${callerPubkey}'
      AND trait_category = 'role'
 );

-- channel_member_traits: the caller permission_deny(muted) is still retained (defensive protection against bypassing mute)
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND trait_category = 'permission_deny'
   AND trait_type = 'muted';

-- channel_audit_logs: one audit record written
SELECT '${callerPubkey}'                                          AS expect_operator_pubkey,
       '${channelId}'                                             AS expect_channel_id,
       'DELETE /v1/channels/{channelId}/member/quit'              AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
