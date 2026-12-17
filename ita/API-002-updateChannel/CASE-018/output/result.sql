-- Error path: JSON parsing failure short-circuits before the DB, neither channels nor channel_audit_logs was written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
