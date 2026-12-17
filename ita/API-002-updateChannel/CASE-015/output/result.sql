-- channels: UPDATE hit check (new name / new description / new avatar / announcement kept as empty string)
SELECT 'Photography Lovers (Relaunch)' AS expect_name,
       'Record life with a camera'      AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png' AS expect_avatar_url,
       ''                  AS expect_announcement,
       '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- channel_audit_logs: one audit row written inside the business transaction
SELECT '${callerPubkey}'                  AS expect_operator_pubkey,
       '${channelId}'                     AS expect_channel_id,
       'PUT /v1/channels/{channelId}'     AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}'
   AND api_path = '${apiPath}';
