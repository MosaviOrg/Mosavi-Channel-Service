-- channel_members: caller(owner) own state unchanged
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;

-- channel_member_traits: owner role row not deleted
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND trait_category = 'role'
   AND trait_type = 'owner';

-- channel_audit_logs: expected code=0, implementation valid=0 -> 7606 writes no audit
SELECT 0 AS expect_count
 WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
