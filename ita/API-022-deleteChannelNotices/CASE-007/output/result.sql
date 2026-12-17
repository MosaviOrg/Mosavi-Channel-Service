-- Clear mode is idempotent: deletedCount=0 also counts as success, audit_log still writes 1 global operation.
SELECT '${apiPath}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id IS NULL;
