-- Step 1: channel_members pr reactivation (same-row UPSERT, left_at=NULL)
SELECT '${channelId}'                  AS expect_channel_id,
       'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe' AS expect_pubkey,
       FALSE                           AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe'
   AND left_at IS NULL;

-- Step 2: channel_member_traits pr role/member (written at the same time as reactivation / idempotent UPSERT)
SELECT '${channelId}'                  AS expect_channel_id,
       'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe' AS expect_pubkey,
       'role'                          AS expect_trait_category,
       'member'                        AS expect_trait_type,
       2                               AS expect_trait_level,
       '${callerPubkey}'               AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe'
   AND trait_category = 'role'
   AND trait_type = 'member';

-- Step 3: channel_audit_logs audit
SELECT '${callerPubkey}'               AS expect_operator_pubkey,
       '${channelId}'                  AS expect_channel_id,
       '${apiPath}'                    AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND operator_pubkey = '${callerPubkey}';
