-- channels: announcement changes from empty string to the new value, other columns keep the seed original values
SELECT 'Photography Lovers'                                  AS expect_name,
       'Share photography work and tips'                            AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png'      AS expect_avatar_url,
       'Weekly Sunday work review'                                AS expect_announcement,
       '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51' AS expect_owner_pubkey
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
