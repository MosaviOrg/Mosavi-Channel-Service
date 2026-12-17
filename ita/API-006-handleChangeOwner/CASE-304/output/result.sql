-- Status stays accepted (cancel again is rejected by the status check, step 1 is not entered)
SELECT 'accepted' AS expect_status
  FROM channel_transfers
 WHERE id = 100;

-- channels.owner_pubkey stays RECV (cancel does not touch the owner)
SELECT 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';

SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
