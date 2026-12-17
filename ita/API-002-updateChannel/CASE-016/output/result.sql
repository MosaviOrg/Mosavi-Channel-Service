-- channels: name updated to xxx, description / avatar_url set to empty string (write whenever a value is passed, "" writes an empty string)
-- WHERE carries value matching -> the row existing proves the three columns were written correctly (announcement not passed, keeps the seed value)
SELECT 'xxx' AS expect_name,
       ''    AS expect_description,
       ''    AS expect_avatar_url
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL
   AND name = 'xxx'
   AND description = ''
   AND avatar_url = ''
   AND announcement = 'Everyone is welcome to share their work';

-- channel_audit_logs: one audit row written inside the business transaction
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}'
   AND api_path = '${apiPath}';
