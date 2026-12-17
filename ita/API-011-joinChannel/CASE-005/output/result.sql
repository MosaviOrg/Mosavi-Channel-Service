-- Error path: business transaction rolled back / not entered, verify none of the three write tables was written.
-- Technique: WHERE NOT EXISTS (SELECT 1 FROM <table>) - table has 0 rows -> WHERE TRUE -> returns 1 row expect_count=0,
-- table has >=1 rows -> WHERE FALSE -> returns 0 rows -> util.AssertResultSQL reports "returned 0 rows" -> assertion fails.
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_members);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits);
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
