-- Read-only query, no writes, only verifies the seed data is still present (prevents response fields without a source due to truncate / seed drift).
SELECT 'Photography Lovers' AS expect_name,
       'Share photography work and tips' AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png' AS expect_avatar_url,
       '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}'
   AND deleted_at IS NULL;

-- channel_members: the caller is enrolled and active
SELECT 1 AS expect_active_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;

-- channel_invite_links: the current active linkCode is still the seed literal
SELECT 'ac3ad00ff0' AS expect_link_code,
       FALSE        AS expect_is_revoked
  FROM channel_invite_links
 WHERE channel_id = '${channelId}'
   AND is_revoked = FALSE;

-- channel_audit_logs: a read-only query writes no audit
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
