-- Query API: writes no tables, seed row fields keep their original values
SELECT '0000000000000000000000000000000000000000000000000000000000000001' AS expect_channel_id,
       'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_pubkey
  FROM channel_blacklist
 WHERE channel_id = '0000000000000000000000000000000000000000000000000000000000000001'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983';

-- b14c…0c5b is still in no business table
SELECT 0 AS expect_count WHERE NOT EXISTS (
  SELECT 1 FROM channel_members
   WHERE pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
);

SELECT 0 AS expect_count WHERE NOT EXISTS (
  SELECT 1 FROM channel_blacklist
   WHERE pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
);

SELECT 0 AS expect_count WHERE NOT EXISTS (
  SELECT 1 FROM mosavi_user.user_preferences
   WHERE pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
);

-- No audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
