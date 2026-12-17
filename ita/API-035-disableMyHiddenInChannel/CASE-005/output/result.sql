-- channel_members: not written (missing Pubkey header -> 7404 returned by controller-layer precondition)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
