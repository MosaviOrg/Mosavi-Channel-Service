-- after blacklisting active transferee B, detach + its pending transfer set to expired

-- channel_blacklist: B is in the blacklist
SELECT 1 AS expect_count
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = '${receiverB}';

-- channel_members: B actively detached (left_reason=blocked)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${receiverB}'
   AND left_at IS NOT NULL
   AND left_info ->> 'left_reason' = 'blocked';

-- channel_transfers: the pending transfer of transferee B is set to expired + resolved_at non-null
SELECT 'expired' AS expect_status
  FROM channel_transfers
 WHERE id = 400
   AND status = 'expired'
   AND resolved_at IS NOT NULL;

-- channel_notifications (transferee B side): advance to expired
SELECT 1 AS expect_count
  FROM channel_notifications
 WHERE channel_id = '${channelId}'
   AND pubkey = '${receiverB}'
   AND notice_type = 'owner_transfer'
   AND status_info ->> 'status' = 'expired'
   AND deleted_at IS NULL;

-- channel_notifications (original owner side): both sides advance to expired
SELECT 1 AS expect_count
  FROM channel_notifications
 WHERE channel_id = '${channelId}'
   AND pubkey = '${ownerPubkey}'
   AND notice_type = 'owner_transfer'
   AND status_info ->> 'status' = 'expired'
   AND deleted_at IS NULL;
