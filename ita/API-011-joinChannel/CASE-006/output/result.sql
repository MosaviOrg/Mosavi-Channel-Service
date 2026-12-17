-- Error path: the channelId pattern validation precondition failed, the business transaction was not entered (same technique as CASE-005).
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
