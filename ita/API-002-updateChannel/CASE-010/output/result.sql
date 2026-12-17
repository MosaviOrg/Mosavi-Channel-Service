-- UPDATE-only flow error: channels row fields keep the seed original values (UPDATE was never reached)
SELECT 'Photography Lovers'                                  AS expect_name,
       'Share photography work and tips'                            AS expect_description,
       'https://cdn.example.com/avatars/ch-1.png'      AS expect_avatar_url,
       ''                                            AS expect_announcement,
       '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';

-- channel_audit_logs: not written (empty after truncate)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
