-- Error path (BodyParse parsing failure, short-circuits before the DB): not-written assertion (empty after truncate)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
