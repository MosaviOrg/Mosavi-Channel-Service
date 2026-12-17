-- assertions of the linked expiry after the transferee (caller) quits the channel

-- channel_members: caller detached (left_at set + left_reason=left)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NOT NULL
   AND left_info ->> 'left_reason' = 'left';

-- channel_transfers: the transferee left, this pending transfer is set to expired + resolved_at non-empty
SELECT 'expired' AS expect_status
  FROM channel_transfers
 WHERE id = 200
   AND status = 'expired'
   AND resolved_at IS NOT NULL;

-- channel_notifications (transferee side): the owner_transfer notification status_info advances to expired
SELECT 1 AS expect_count
  FROM channel_notifications
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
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
