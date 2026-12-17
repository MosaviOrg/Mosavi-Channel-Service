-- Query API: writes no tables
-- Verify the seed channel / member / blacklist / preference rows were not modified by this call (check caller is still active, A is still in the blacklist, C still has join permission enabled)
SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7' AS expect_caller_pubkey
  FROM channel_members
 WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND pubkey = '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7'
   AND left_at IS NULL;

SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_blacklisted_pubkey
  FROM channel_blacklist
 WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983';

SELECT 'c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5' AS expect_pubkey,
       FALSE AS expect_require_approval
  FROM mosavi_user.user_preferences
 WHERE pubkey = 'c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5';

-- No audit written (query API)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
