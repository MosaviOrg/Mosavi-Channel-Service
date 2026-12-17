-- Step 4 still upserts in the empty-notification scenario: caller row added, last_read_notice_id=NULL, last_read_at=NOW_MS (>0)
SELECT TRUE AS expect_read_status_row
  FROM channel_notification_read_status
 WHERE pubkey = '${callerPubkey}'
   AND last_read_notice_id IS NULL
   AND last_read_at > 0;
