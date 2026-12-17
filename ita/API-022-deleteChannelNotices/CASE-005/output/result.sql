-- n1 hit by the soft delete (having quit the channel does not affect the delete right): deleted_at is non-NULL.
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL;
