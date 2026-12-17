-- channels: announcement with the same value still runs UPDATE as usual - announcement stays the same value, other columns keep the seed original values,
-- updated_at refreshed (explicit in the expected response): after UPDATE, updated_at > created_at (the two are equal at seed time)
SELECT 'Photography Lovers'                                  AS expect_name,
       'Share photography work and tips'                            AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png'      AS expect_avatar_url,
       'Weekly Sunday work review'                                AS expect_announcement
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL
   AND updated_at > created_at;

-- channel_audit_logs: UPDATE runs as usual -> one audit row is still written inside the business transaction
SELECT '${callerPubkey}'                  AS expect_operator_pubkey,
       '${channelId}'                     AS expect_channel_id,
       'PUT /v1/channels/{channelId}'     AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}'
   AND api_path = '${apiPath}';
