-- channel_members: mx / my stay with left_at non-null (not written again)
SELECT 2 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey IN ('dfd2df0ca24ed3a37e32ea985da00bf8c9d0c6da60bef3263969e070bad823fe','efa3a5c3547bfa4d292857ba816b1bab30ad472952e44a30d4575a111ce9c932')
   AND left_at IS NOT NULL;

-- channel_audit_logs: 7606 transaction rollback -> not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
