-- 1111.. demoted to member (trait_level=2, operator=caller)
SELECT 'member' AS expect_trait_type, 2 AS expect_trait_level, '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND trait_category='role' AND trait_type='member';

-- 1111.. old admin role row deleted
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND trait_category='role' AND trait_type='admin');

-- 2222.. demoted to member (trait_level=2, operator=caller)
SELECT 'member' AS expect_trait_type, 2 AS expect_trait_level, '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='2222222222222222222222222222222222222222222222222222222222222222' AND trait_category='role' AND trait_type='member';

-- 2222.. old admin role row deleted
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='2222222222222222222222222222222222222222222222222222222222222222' AND trait_category='role' AND trait_type='admin');

-- L3: the dismissed member channel_members.updated_at is bumped (> joined_at, both are NOW() at seed time), so that API-032 delta sync perceives the role change
SELECT 1 AS expect_count FROM channel_members
 WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND updated_at > joined_at;
SELECT 1 AS expect_count FROM channel_members
 WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='2222222222222222222222222222222222222222222222222222222222222222' AND updated_at > joined_at;

-- channel_audit_logs records the audit of this call (operator=caller, api_path template verbatim)
SELECT '${callerPubkey}' AS expect_operator_pubkey, 'POST /v1/channels/{channelId}/admins/remove' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey='${callerPubkey}' AND api_path='${apiPath}';
