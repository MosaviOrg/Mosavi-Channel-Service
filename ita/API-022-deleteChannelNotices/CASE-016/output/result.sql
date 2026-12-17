-- The IN clause naturally dedupes: n1 is soft-deleted only once (rowsAffected=1).
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL;
