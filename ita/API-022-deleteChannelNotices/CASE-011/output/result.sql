-- Parameter validation failed (element exceeds 64 characters): transaction not entered, no writes.
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_notifications WHERE deleted_at IS NOT NULL);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
