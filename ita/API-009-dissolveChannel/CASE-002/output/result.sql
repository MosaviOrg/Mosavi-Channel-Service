-- channels: soft delete + updated_at refreshed
SELECT '${channelId}' AS expect_id
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NOT NULL
   AND updated_at IS NOT NULL;

-- channel_invite_links: all active rows become is_revoked=true (assert no residual false rows)
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_invite_links
     WHERE channel_id = '${channelId}' AND is_revoked = FALSE
  );

-- channel_members.left_at is not rewritten (stays NULL) - all 4 rows are still NULL
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_members
     WHERE channel_id = '${channelId}' AND left_at IS NOT NULL
  );

-- channel_member_traits role / permission_deny rows are retained (disband does not clear traits) - 6 rows in total
SELECT 6 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}';

-- channel_audit_logs: 1 row written
SELECT '${callerPubkey}' AS expect_operator_pubkey,
       '${channelId}'    AS expect_channel_id,
       'DELETE /v1/channels/{channelId}' AS expect_api_path,
       '{}'              AS expect_payload
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
