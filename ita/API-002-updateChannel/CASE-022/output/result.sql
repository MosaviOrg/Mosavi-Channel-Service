-- channels: only is_muted changed (true -> false), other columns keep the seed original values
SELECT 'Photography Lovers'                                  AS expect_name,
       'Share photography work and tips'                            AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png'      AS expect_avatar_url,
       FALSE                                         AS expect_is_muted
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- channel_audit_logs: one audit row written for the admin caller
SELECT '${callerPubkey}'                  AS expect_operator_pubkey,
       '${channelId}'                     AS expect_channel_id,
       'PUT /v1/channels/{channelId}'     AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}'
   AND api_path = '${apiPath}';
