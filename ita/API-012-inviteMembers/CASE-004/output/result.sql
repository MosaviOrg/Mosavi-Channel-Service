-- Step 1: channel_members p1 written, pb not written
SELECT '${channelId}'                  AS expect_channel_id,
       'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_pubkey,
       FALSE                           AS expect_is_hidden,
       ''                              AS expect_alias
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND left_at IS NULL;

-- Verify pb was not written as a member
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_members
    WHERE channel_id = '${channelId}'
      AND pubkey = 'efa3a5c3547bfa4d292857ba816b1bab30ad472952e44a30d4575a111ce9c932'
 );

-- Step 2: channel_member_traits p1 role/member
SELECT '${channelId}'                  AS expect_channel_id,
       'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_pubkey,
       'role'                          AS expect_trait_category,
       'member'                        AS expect_trait_type,
       2                               AS expect_trait_level,
       '${callerPubkey}'               AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND trait_category = 'role'
   AND trait_type = 'member';

-- Step 3: channel_audit_logs audit
SELECT '${callerPubkey}'               AS expect_operator_pubkey,
       '${channelId}'                  AS expect_channel_id,
       '${apiPath}'                    AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND operator_pubkey = '${callerPubkey}';
