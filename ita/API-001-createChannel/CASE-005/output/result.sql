-- Error path: description too long 121 -> 7400, none of the 5 write tables were written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channels);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_invite_links);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
