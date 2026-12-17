-- Parameter validation failed 7400: short-circuit before DB, channel_blacklist / channel_audit_logs both not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_blacklist);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
