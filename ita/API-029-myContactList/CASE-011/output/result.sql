-- Channel disbanded: IsActiveMember returns false because left_at is non-null → 7640, seed row fields keep their original values
SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id
  FROM channels
 WHERE id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND deleted_at IS NOT NULL;

SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe' AS expect_caller_pubkey
  FROM channel_members
 WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND pubkey = 'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe'
   AND left_at IS NOT NULL;

-- No audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
