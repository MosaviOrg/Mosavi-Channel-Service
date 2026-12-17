-- CASE-003 all require permission: p2 writes no member / trait, only 1 audit row written, succeeded=[].

-- Step 3: channel_audit_logs one audit record (the invite request always writes an audit, regardless of whether a member is written)
SELECT '${callerPubkey}'               AS expect_operator_pubkey,
       '${channelId}'                  AS expect_channel_id,
       '${apiPath}'                    AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND operator_pubkey = '${callerPubkey}';
