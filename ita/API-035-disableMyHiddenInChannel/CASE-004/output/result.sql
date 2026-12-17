-- channel_members: not written (params.IsHidden==true -> 7400 returned by service-layer precondition, no transaction)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
