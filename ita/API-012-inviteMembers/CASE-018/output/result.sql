-- Step 1: channel_members p1 row (first INSERT, is_hidden=FALSE channel default)
SELECT '${channelId}'                  AS expect_channel_id,
       'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_pubkey,
       FALSE                           AS expect_is_hidden,
       ''                              AS expect_alias
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983'
   AND left_at IS NULL;

-- Step 1: channel_members p2 row
SELECT '${channelId}'                  AS expect_channel_id,
       'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b' AS expect_pubkey,
       FALSE                           AS expect_is_hidden,
       ''                              AS expect_alias
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
   AND left_at IS NULL;

-- Step 2: channel_member_traits p1 role/member row (operator = inviter caller)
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

-- Step 2: channel_member_traits p2 role/member row
SELECT '${channelId}'                  AS expect_channel_id,
       'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b' AS expect_pubkey,
       'role'                          AS expect_trait_category,
       'member'                        AS expect_trait_type,
       2                               AS expect_trait_level,
       '${callerPubkey}'               AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'b14c039e4f29f13117b3578a758266f6c699d1f759c0cb37f2bc9a69151a0c5b'
   AND trait_category = 'role'
   AND trait_type = 'member';

-- Step 3: channel_audit_logs one audit record (payload contains pubkeys + eventList, api_path original template)
SELECT '${callerPubkey}'               AS expect_operator_pubkey,
       '${channelId}'                  AS expect_channel_id,
       '${apiPath}'                    AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND operator_pubkey = '${callerPubkey}';

-- Step 4 consistency read assertion: after UPSERT completes, active count = 3 before + len(succeeded) 2 = 5 (metadata.memberCount post-operation convention)
-- Constrained with a WHERE clause: returns 1 row only when the channel_members active count = 5, otherwise 0 rows -> runner "returned 0 rows" fail
SELECT 5 AS expect_active_count
 WHERE (SELECT COUNT(*) FROM channel_members
         WHERE channel_id = '${channelId}'
           AND left_at IS NULL) = 5;
