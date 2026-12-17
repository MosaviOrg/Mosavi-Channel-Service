-- channel_members: the alias of the seed row keeps its original value '' (transaction precondition IsActiveMember=false -> 7640, UPDATE is not reached)
SELECT '' AS expect_alias
  FROM channel_members
 WHERE channel_id = '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL;

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
