-- Concurrent rejection: channel_transfers row count unchanged (only the 1 seeded row, no newly inserted to=m1 row)
SELECT 1 AS expect_count
  FROM (SELECT COUNT(*) AS c FROM channel_transfers WHERE channel_id = '${channelId}') t
 WHERE t.c = 1;

-- Concurrent rejection: no new row with to_pubkey=m1
SELECT 0 AS expect_count
  WHERE NOT EXISTS (SELECT 1 FROM channel_transfers WHERE channel_id = '${channelId}' AND to_pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983');

-- Transaction rollback: no new channel_audit_logs rows
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
