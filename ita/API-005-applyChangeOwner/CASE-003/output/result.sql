-- channel_transfers gains one pending row (from=caller / to=target / status=pending / resolved_at NULL)
SELECT '${channelId}'  AS expect_channel_id,
       '${callerPubkey}' AS expect_from_pubkey,
       'c2222222222222222222222222222222222222222222222222222222222222c2' AS expect_to_pubkey,
       'pending' AS expect_status,
       NULL AS expect_resolved_at
  FROM channel_transfers
 WHERE channel_id = '${channelId}'
   AND to_pubkey  = 'c2222222222222222222222222222222222222222222222222222222222222c2'
   AND status     = 'pending';

-- channel_audit_logs gains one row (operator=caller / api_path template / payload contains targetPubkey)
SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}'  AS expect_channel_id,
       '${apiPath}' AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND api_path   = '${apiPath}'
   AND payload->>'targetPubkey' = 'c2222222222222222222222222222222222222222222222222222222222222c2';

-- Owner-transfer notification: exactly two pending notification rows for both sides (transferee + original owner, same content.applyId)
SELECT 1 AS expect_cnt
  FROM (SELECT COUNT(*) AS cnt FROM channel_notifications
         WHERE channel_id = '${channelId}'
           AND notice_type = 'owner_transfer'
           AND deleted_at IS NULL) sub
 WHERE sub.cnt = 2;

-- Transferee row: status_info.status=pending, content snapshot echo + applyId matches the transfer record transfer_id
SELECT 'owner_transfer' AS expect_notice_type,
       'pending'        AS expect_si_status,
       'pending'        AS expect_content_status
  FROM channel_notifications n
 WHERE n.channel_id = '${channelId}'
   AND n.pubkey = 'c2222222222222222222222222222222222222222222222222222222222222c2'
   AND n.notice_type = 'owner_transfer'
   AND n.deleted_at IS NULL
   AND n.status_info->>'status' = 'pending'
   AND n.content->>'channelId' = '${channelId}'
   AND n.content->>'fromOwnerPubkey' = '${callerPubkey}'
   AND n.content->>'toOwnerPubkey' = 'c2222222222222222222222222222222222222222222222222222222222222c2'
   AND n.content->>'status' = 'pending'
   AND n.content->>'applyId' = (SELECT transfer_id FROM channel_transfers
                                 WHERE channel_id = '${channelId}' AND status = 'pending');

-- Original owner row: same applyId, status_info.status=pending
SELECT 'pending' AS expect_si_status
  FROM channel_notifications n
 WHERE n.channel_id = '${channelId}'
   AND n.pubkey = '${callerPubkey}'
   AND n.notice_type = 'owner_transfer'
   AND n.deleted_at IS NULL
   AND n.status_info->>'status' = 'pending'
   AND n.content->>'applyId' = (SELECT transfer_id FROM channel_transfers
                                 WHERE channel_id = '${channelId}' AND status = 'pending');
