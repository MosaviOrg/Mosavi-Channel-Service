-- channels.owner_pubkey has been denormalized to receiver
SELECT 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';

-- channel_transfers.status accepted + resolved_at non-empty
SELECT 'accepted' AS expect_status
  FROM channel_transfers
 WHERE id = 100
   AND resolved_at IS NOT NULL;

-- Original owner role trait demoted to (member, level=2)
SELECT 'member' AS expect_trait_type,
       2 AS expect_trait_level
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51'
   AND trait_category = 'role';

-- Transferee role trait promoted to (owner, level=0)
SELECT 'owner' AS expect_trait_type,
       0 AS expect_trait_level
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND trait_category = 'role';

-- channel_audit_logs: one audit row written (api_path template literal)
SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}'    AS expect_channel_id,
       'POST /v1/channels/{channelId}/owner/change/{applyId}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';

-- Transferee channel_members.is_hidden is automatically set from true to false
SELECT FALSE AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983';

-- Original owner is_hidden stays FALSE (other members untouched)
SELECT FALSE AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51';
