-- Missing pubkey (7404): header validation comes first, the business transaction was not entered, neither blacklist nor audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_blacklist);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
