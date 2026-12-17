-- 1111.. promoted to admin (trait_level=1, operator=caller)
SELECT 'admin' AS expect_trait_type, 1 AS expect_trait_level, '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND trait_category='role' AND trait_type='admin';

-- 1111.. old member role row deleted
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='1111111111111111111111111111111111111111111111111111111111111111' AND trait_category='role' AND trait_type='member');

-- 3333.. not appointed as admin
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_member_traits WHERE channel_id='cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' AND pubkey='3333333333333333333333333333333333333333333333333333333333333333' AND trait_category='role' AND trait_type='admin');

-- channel_audit_logs records the audit of this call (operator=caller, api_path template verbatim)
SELECT '${callerPubkey}' AS expect_operator_pubkey, 'POST /v1/channels/{channelId}/admins' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey='${callerPubkey}' AND api_path='${apiPath}';
