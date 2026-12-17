-- channel_transfers (of channel A) is still pending
SELECT 'pending' AS expect_status
  FROM channel_transfers
 WHERE id = 100;

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
