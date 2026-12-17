-- Missing pubkey header 7404: header validation comes first, channel_blacklist / channel_audit_logs both not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_blacklist);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
