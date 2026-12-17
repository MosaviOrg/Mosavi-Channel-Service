-- Empty array short-circuit: DB not queried (but the caller permission SELECT is still executed), this API writes no tables
SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe' AS expect_caller_pubkey
  FROM channel_members
 WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND pubkey = 'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe'
   AND left_at IS NULL;

-- No audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
