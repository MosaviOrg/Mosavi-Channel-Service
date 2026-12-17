-- channel_members: caller detached + left_info contains the complete ChannelMetadata keys (detach approach)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL
   AND left_info IS NOT NULL
   AND left_info ? 'channelId'
   AND left_info ? 'name'
   AND left_info ? 'description'
   AND left_info ? 'avatar'
   AND left_info ? 'announcement'
   AND left_info ? 'memberCount'
   AND left_info ? 'publicSearchEnabled'
   AND left_info ? 'allMuted'
   AND left_info ? 'disbanded'
   AND left_info ? 'createdAt'
   AND left_info ? 'updatedAt'
   AND left_info ? 'linkCode'
   AND left_info ? 'left_reason'
   AND left_info ->> 'left_reason' = 'left';

-- channel_member_traits: the caller role row has been deleted
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = '${callerPubkey}'
      AND trait_category = 'role'
 );

-- channel_audit_logs: one audit record written
SELECT '${callerPubkey}'                                          AS expect_operator_pubkey,
       '${channelId}'                                             AS expect_channel_id,
       'DELETE /v1/channels/{channelId}/member/quit'              AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
