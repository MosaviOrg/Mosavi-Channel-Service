-- channels soft-deleted + 1 audit row written (same final state as CASE-001)
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL;

SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}'    AS expect_channel_id,
       'DELETE /v1/channels/{channelId}' AS expect_api_path,
       '{}'              AS expect_payload
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
