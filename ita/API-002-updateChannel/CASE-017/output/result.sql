-- channels: is_searchable set to FALSE (WHERE carries value matching -> the row existing proves false was written)
SELECT FALSE AS expect_is_searchable
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL
   AND is_searchable = FALSE;

-- channel_audit_logs: one audit row written inside the business transaction
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}'
   AND api_path = '${apiPath}';
