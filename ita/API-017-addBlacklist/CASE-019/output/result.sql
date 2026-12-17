-- channel_blacklist: u1 new blacklist row, operator_pubkey=caller(admin a1) (hits 1 row)
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = '02b23f54ae4223f239d4c7e7181f1a8171ca4b5babd2c1afcdcefb6b3aeef081';

-- channel_members: no row created for u1 (preventive blacklisting does not touch channel_members, NOT EXISTS -> 0)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_members
    WHERE channel_id = '${channelId}'
      AND pubkey = '02b23f54ae4223f239d4c7e7181f1a8171ca4b5babd2c1afcdcefb6b3aeef081'
 );

-- channel_audit_logs: one audit record written (operator=caller admin a1)
SELECT '${callerPubkey}'                        AS expect_operator_pubkey,
       '${channelId}'                           AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';
