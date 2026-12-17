-- channel_members: the owner caller row was not UPDATEd to detach (left_at is still NULL)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;

-- channel_member_traits: the caller owner role still exists (not DELETEd)
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND trait_category = 'role'
   AND trait_type = 'owner';

-- channel_audit_logs: no audit record written
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_audit_logs
    WHERE operator_pubkey = '${callerPubkey}'
      AND channel_id = '${channelId}'
 );
