-- Error path: transaction rollback, verify no new rows in the three tables (invitees p1/p2/p3 not written)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_members
    WHERE channel_id = '${channelId}'
      AND pubkey IN (
        'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983',
        'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b',
        'c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5'
      )
 );

SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND trait_type = 'member'
 );

SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
