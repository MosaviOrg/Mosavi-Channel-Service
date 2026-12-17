-- channels: soft delete (deleted_at non-empty) + updated_at refreshed (non-empty constrained with WHERE)
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL
   AND updated_at IS NOT NULL;

-- channel_audit_logs: 1 row written (api_path template literal + payload={})
SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}'    AS expect_channel_id,
       'DELETE /v1/channels/{channelId}' AS expect_api_path,
       '{}'              AS expect_payload
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
