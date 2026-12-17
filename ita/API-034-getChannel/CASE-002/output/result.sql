-- Read-only query, no writes, the channels row is unchanged
SELECT 'Photography Lovers' AS expect_name,
       '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- The caller (non-member) is not in channel_members
SELECT 0 AS expect_count WHERE NOT EXISTS (
  SELECT 1 FROM channel_members
   WHERE channel_id = '${channelId}'
     AND pubkey = '${callerPubkey}'
);

-- channel_audit_logs: a read-only query writes no audit
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
