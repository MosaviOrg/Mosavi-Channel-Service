-- channel_transfers unchanged (this CASE did not seed a transfer row)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_transfers);

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
