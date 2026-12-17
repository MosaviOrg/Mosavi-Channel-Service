-- channel_members: is_hidden of the seed row keeps its original value TRUE (member liveness check fails with 7640, UPDATE is not reached)
SELECT TRUE AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL;

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
