-- Error path: no audit written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);

-- 1111.. not appointed as admin
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND trait_category='role' AND trait_type='admin');

-- 1111.. still a member (not upgraded)
SELECT 'member' AS expect_trait_type FROM channel_member_traits
 WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND trait_category='role' AND trait_type='member';
