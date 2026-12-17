-- After the second call n1 is still soft-deleted (idempotent filter WHERE deleted_at IS NULL, step2 hits 0 rows and does not overwrite again).
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL;
