-- Query API: writes no tables
SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_pubkey
  FROM channel_blacklist
 WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983';

SELECT 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_pubkey,
       FALSE AS expect_require_approval
  FROM mosavi_user.user_preferences
 WHERE pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983';

-- No audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
