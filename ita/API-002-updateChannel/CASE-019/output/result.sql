-- Error path: announcement non-empty and eventList missing, the conditional-required validation short-circuits before DoTx, neither channels nor channel_audit_logs was written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
