-- Channel does not exist 7603: intercepted by the locked liveness check, channel_blacklist / channel_audit_logs both not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_blacklist);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
