-- channelId does not exist: channel_members has 0 rows → IsActiveMember returns false → 7640, this API is a query, no table writes
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
