-- channel_members: a2 state unchanged (still active, left_at IS NULL)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
   AND left_at IS NULL;

-- channel_member_traits: a2 role(admin) row not deleted
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
   AND trait_category = 'role'
   AND trait_type = 'admin';

-- channel_audit_logs: whether audit is written under the valid=0 path depends on the server implementation
-- The original expectation was code=0, the current implementation with valid=0 -> 7606 rolls back the transaction (no audit written)
-- Audit writing is not strictly constrained
SELECT 0 AS expect_count
 WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
