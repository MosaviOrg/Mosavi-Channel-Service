-- after batch removing transferee B + non-transferee C, only B pending transfer expires

-- channel_members: B detached (left_reason=removed)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${receiverB}'
   AND left_at IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed';

-- channel_members: C detached (left_reason=removed)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${nonReceiverC}'
   AND left_at IS NOT NULL
   AND left_info ->> 'left_reason' = 'removed';

-- channel_transfers: the pending transfer of transferee B is set to expired + resolved_at non-null
SELECT 'expired' AS expect_status
  FROM channel_transfers
 WHERE id = 300
   AND status = 'expired'
   AND resolved_at IS NOT NULL;

-- channel_notifications (transferee B side): owner_transfer advances to expired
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
