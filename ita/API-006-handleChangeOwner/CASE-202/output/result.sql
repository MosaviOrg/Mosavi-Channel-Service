-- channel_transfers.status rejected + resolved_at non-empty
SELECT 'rejected' AS expect_status
  FROM channel_transfers
 WHERE id = 100
   AND resolved_at IS NOT NULL;

-- channels.owner_pubkey unchanged
SELECT '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';

-- The original owner is still the owner role
SELECT 'owner' AS expect_trait_type,
       0 AS expect_trait_level
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51'
   AND trait_category = 'role';

-- receiver is still the member role
SELECT 'member' AS expect_trait_type,
       2 AS expect_trait_level
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND trait_category = 'role';

-- 1 audit row
SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}' AS expect_channel_id,
       'POST /v1/channels/{channelId}/owner/change/{applyId}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}';

-- receiver is_hidden stays TRUE (reject does not touch stealth mode)
SELECT TRUE AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983';
