-- channel_blacklist: ax new blacklist row, operator_pubkey=caller(admin a1) (hits 1 row)
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = '03b240b36f7b217bd5d4d271d34432d677964d297341f026d111f569e8e20299';

-- channel_members: already-left target - updated_at is bumped (> old seed value),
-- left_at / left_info keep the snapshot from the leaving time unchanged (after the WHERE restriction it must hit exactly 1 row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '03b240b36f7b217bd5d4d271d34432d677964d297341f026d111f569e8e20299'
   AND left_at = '2020-01-01 00:00:00+00'
   AND left_info = '{"snapshot":"left"}'
   AND updated_at > '2020-01-01 00:00:00+00';

-- channel_audit_logs: one audit record written (operator=caller admin a1)
SELECT '${callerPubkey}'                        AS expect_operator_pubkey,
       '${channelId}'                           AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
