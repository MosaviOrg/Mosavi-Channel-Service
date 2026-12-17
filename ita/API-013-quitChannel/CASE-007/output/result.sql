-- channel_members: the caller row is unchanged (still left_at NOT NULL)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL;

-- channel_member_traits: the caller has no role row (consistent with the seed, not modified by any write path)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = '${callerPubkey}'
 );

-- channel_audit_logs: the caller has no audit record (the idempotent path writes no audit)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_audit_logs
    WHERE operator_pubkey = '${callerPubkey}'
      AND channel_id = '${channelId}'
 );
