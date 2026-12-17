-- After clearing the user has no non-deleted notifications (cross-channel full clear).
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_notifications
    WHERE pubkey = '${callerPubkey}'
      AND deleted_at IS NULL);

-- audit_log writes 1 global operation.
SELECT '${apiPath}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id IS NULL;
