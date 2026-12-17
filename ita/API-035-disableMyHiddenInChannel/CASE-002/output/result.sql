-- channel_members: is_hidden is still false (idempotent, UPDATE is still executed, updated_at is refreshed)
SELECT FALSE AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;

-- channel_audit_logs: one audit record is written (audit is written even when idempotent)
SELECT '${callerPubkey}'                                                   AS expect_operator_pubkey,
       '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2' AS expect_channel_id,
       'PUT /v1/channels/{channelId}/member/hidden'                        AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2';
