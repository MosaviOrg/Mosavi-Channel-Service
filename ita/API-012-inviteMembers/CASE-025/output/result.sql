-- Error path: rolled back or no transaction, the invitee is not written and there is no audit row
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_members
    WHERE channel_id = '${channelId}'
      AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
 );

SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
 );

SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
