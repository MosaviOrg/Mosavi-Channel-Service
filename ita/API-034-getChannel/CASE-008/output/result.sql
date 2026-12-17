-- Error path: no table is written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
