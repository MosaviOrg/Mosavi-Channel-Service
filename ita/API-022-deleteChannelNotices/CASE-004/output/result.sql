-- n1 hit by the soft delete: deleted_at is non-NULL and > before the call.
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL
   AND deleted_at > 1747699200000;

-- n_deleted (already soft-deleted) keeps its original deleted_at (the idempotent filter WHERE deleted_at IS NULL does not overwrite it a second time).
SELECT 1747699300000 AS expect_deleted_at
  FROM channel_notifications
 WHERE notice_id = 'n_deleted'
   AND pubkey = '${callerPubkey}';
