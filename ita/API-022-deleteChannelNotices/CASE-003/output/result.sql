-- n1 (belongs to caller) hit by the soft delete: deleted_at is non-NULL.
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL;

-- n2 (belongs to someone else) untouched: deleted_at stays NULL (ownership filter).
SELECT TRUE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n2'
   AND deleted_at IS NULL;
