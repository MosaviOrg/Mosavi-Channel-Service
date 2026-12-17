-- Step 2: channels main table hit check
SELECT 'Photography Lovers'                              AS expect_name,
       'Share photography work and tips'                      AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png' AS expect_avatar_url,
       ''                                       AS expect_announcement,
       '${callerPubkey}'                        AS expect_owner_pubkey,
       TRUE                                     AS expect_is_searchable,
       FALSE                                    AS expect_is_muted
  FROM channels
 WHERE id = '${channelId}';

-- Step 3: channel_members owner member row
SELECT '${channelId}'                           AS expect_channel_id,
       '${callerPubkey}'                        AS expect_pubkey,
       1                                        AS expect_channel_seq,
       FALSE                                    AS expect_is_hidden,
       ''                                       AS expect_alias
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}';

-- Step 4: channel_member_traits owner role row
SELECT '${channelId}'                           AS expect_channel_id,
       '${callerPubkey}'                        AS expect_pubkey,
       'role'                                   AS expect_trait_category,
       'owner'                                  AS expect_trait_type,
       0                                        AS expect_trait_level,
       '${callerPubkey}'                        AS expect_operator_pubkey
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}';

-- Step 5: channel_invite_links invite code (link_code constraint: prefix ch_ + total length 15)
SELECT '${channelId}'                           AS expect_channel_id,
       FALSE                                    AS expect_is_revoked
  FROM channel_invite_links
 WHERE channel_id = '${channelId}'
   AND length(link_code) = 15
   AND link_code LIKE 'ch\_%' ESCAPE '\';

-- Step 6: channel_audit_logs audit record
SELECT '${callerPubkey}'                        AS expect_operator_pubkey,
       '${channelId}'                           AS expect_channel_id,
       'POST /v1/channels'                      AS expect_api_path
  FROM channel_audit_logs
 WHERE channel_id = '${channelId}'
   AND operator_pubkey = '${callerPubkey}';
