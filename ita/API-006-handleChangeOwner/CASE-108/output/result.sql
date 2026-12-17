-- channels.owner_pubkey = to_pubkey and after the updated_at bump > created_at
SELECT 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_owner_pubkey,
       FALSE    AS expect_updated_at_le_created_at
  FROM channels
 WHERE id = '${channelId}'
   AND updated_at > created_at;

-- Transfer advance + audit
SELECT 'accepted' AS expect_status
  FROM channel_transfers
 WHERE id = 100
   AND resolved_at IS NOT NULL;

SELECT '${callerPubkey}' AS expect_operator_pubkey,
       'POST /v1/channels/{channelId}/owner/change/{applyId}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}';
