-- channel_members: not written (the alias rule rejects control characters C0 -> 7400 returned by service-layer precondition)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
