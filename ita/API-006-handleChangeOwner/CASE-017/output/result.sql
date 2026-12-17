-- channel_transfers.status is lazily UPDATEd to expired by this API + resolved_at non-empty
SELECT 'expired' AS expect_status,
       FALSE AS expect_resolved_at_null
  FROM channel_transfers
 WHERE id = 100
   AND resolved_at IS NOT NULL;

-- channel_audit_logs: the lazy expiry path still writes one audit row (payload={action})
SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}'    AS expect_channel_id,
       'POST /v1/channels/{channelId}/owner/change/{applyId}' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';

-- Notifications: status_info of the notifications for both sides of this applyId advances to expired (both rows in sync, content unchanged)
SELECT 1 AS expect_cnt
  FROM (SELECT COUNT(*) AS cnt FROM channel_notifications
         WHERE notice_type = 'owner_transfer'
           AND content->>'applyId' = '00000000-0000-4000-8000-000000000100'
           AND status_info->>'status' = 'expired') sub
 WHERE sub.cnt = 2;
-- content snapshot is immutable: still pending (advancing only changes status_info)
SELECT 1 AS expect_cnt
  FROM (SELECT COUNT(*) AS cnt FROM channel_notifications
         WHERE content->>'applyId' = '00000000-0000-4000-8000-000000000100'
           AND content->>'status' = 'pending') sub
 WHERE sub.cnt = 2;
