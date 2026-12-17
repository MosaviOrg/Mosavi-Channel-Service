-- channel_members: not written (service-layer alias over-length validation returns 7400 in the precondition phase)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
