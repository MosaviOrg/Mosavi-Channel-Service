-- Parameter validation failure: never entered the service, no writes at all
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
