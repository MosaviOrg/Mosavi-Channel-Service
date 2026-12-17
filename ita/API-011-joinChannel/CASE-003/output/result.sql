-- Step 1: channel_members caller row (hidden rule: channel default_anonymous=true overrides user isHidden=false -> is_hidden=TRUE)
SELECT '${channelId}'                  AS expect_channel_id,
       '${callerPubkey}'               AS expect_pubkey,
       TRUE                            AS expect_is_hidden,
       ''                              AS expect_alias
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;

-- Step 2: channel_member_traits caller role/member row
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
