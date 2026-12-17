-- Step 1: channel_members reactivation (UPDATE the same row: left_at=NULL, is_hidden=recomputed per the hidden rule and overrides the original TRUE -> FALSE, alias retained 'Former alias')
SELECT '${channelId}'                  AS expect_channel_id,
       '${callerPubkey}'               AS expect_pubkey,
       FALSE                           AS expect_is_hidden,
       'Former alias'                      AS expect_alias
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;

-- Step 2: channel_member_traits caller role/member row (reactivation idempotent UPSERT)
SELECT '${channelId}'                  AS expect_channel_id,
       '${callerPubkey}'               AS expect_pubkey,
       'role'                          AS expect_trait_category,
       'member'                        AS expect_trait_type,
       2                               AS expect_trait_level,
       '${callerPubkey}'               AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND trait_category = 'role'
   AND trait_type = 'member';

-- Step 3: channel_audit_logs audit record
SELECT '${callerPubkey}'               AS expect_operator_pubkey,
       '${channelId}'                  AS expect_channel_id,
       '${apiPath}'                    AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND operator_pubkey = '${callerPubkey}';
