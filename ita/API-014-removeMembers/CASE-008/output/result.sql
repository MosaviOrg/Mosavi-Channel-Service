-- Nothing written to any table (controller layer parameter validation failed)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
