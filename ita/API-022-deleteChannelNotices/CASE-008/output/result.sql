-- audit_log writes channel_id=NULL, api_path fully equal, payload.noticeIds consistent with the request.
SELECT '${apiPath}'    AS expect_api_path,
       '["n1"]'        AS expect_payload_notice_ids,
       TRUE            AS expect_channel_id_is_null
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id IS NULL
   AND payload->>'noticeIds' = '["n1"]';
