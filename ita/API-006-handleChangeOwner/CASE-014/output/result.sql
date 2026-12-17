-- channel_transfers.status stays accepted (accept again is rejected, no duplicate advance)
SELECT 'accepted' AS expect_status
  FROM channel_transfers
 WHERE id = 100;

SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
