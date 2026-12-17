-- Error path: channel_transfers not written (empty after truncate)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_transfers);

-- Error path: channel_audit_logs not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
