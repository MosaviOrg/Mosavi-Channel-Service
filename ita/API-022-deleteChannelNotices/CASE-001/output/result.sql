-- n1 hit by the soft delete: deleted_at is non-NULL and > before the call (seed created_at 1747699200000).
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL
   AND deleted_at > 1747699200000;

-- audit_log writes 1 global operation (channel_id IS NULL, api_path fully equal).
SELECT '${apiPath}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id IS NULL;
