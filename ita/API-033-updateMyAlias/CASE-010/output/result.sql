-- channel_members: not written (the alias rule rejects DEL -> 7400)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
