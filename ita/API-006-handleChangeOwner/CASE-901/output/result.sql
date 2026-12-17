-- step1 (accept) persistence assertion: channels.owner_pubkey has been changed to RECV
-- The persistence assertion of step2 (API-014 removes the original sender) is queried directly in the test code
SELECT 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';
