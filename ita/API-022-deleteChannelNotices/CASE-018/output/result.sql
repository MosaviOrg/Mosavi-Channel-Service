-- This API does not advance the watermark: read_status.last_read_at keeps the seed value T0=1747699100000.
SELECT 1747699100000 AS expect_last_read_at
  FROM channel_notification_read_status
 WHERE pubkey = '${callerPubkey}';

-- n1 is still soft-deleted by this API (verifies that deletion takes effect without touching the watermark).
SELECT FALSE AS expect_deleted_is_null
  FROM channel_notifications
 WHERE notice_id = 'n1'
   AND pubkey = '${callerPubkey}'
   AND deleted_at IS NOT NULL;
