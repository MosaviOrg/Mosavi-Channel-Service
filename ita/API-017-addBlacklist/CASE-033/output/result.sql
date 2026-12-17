-- After blacklisting already-left transferee B -> the stale dirty pending transfer is expired as well (bump only, no detach)

-- channel_blacklist: B is in the blacklist
SELECT 1 AS expect_count
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = '${receiverB}';

-- channel_members: B still keeps the original leave snapshot (left_reason is still 'left', not rewritten to 'blocked',
-- an already-left target only bumps updated_at, left_at/left_info are not rewritten)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${receiverB}'
   AND left_at IS NOT NULL
   AND left_info ->> 'left_reason' = 'left';

-- channel_transfers: stale dirty pending transfer set to expired + resolved_at non-null
SELECT 'expired' AS expect_status
  FROM channel_transfers
 WHERE id = 401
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
