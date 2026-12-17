-- Error path: transaction rollback, verify no new rows in the three tables (only seed rows, channel_members only has the caller)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_members
    WHERE channel_id = '${channelId}'
      AND pubkey IN (
        'f22d37052e1f2c99f8df24ec3d36206894e23f86a72658065b420dcc4253afba',
        'f2fdc4184cc9d1b5ea38e7687278afc4cd38351e7100450ff2c140cac3829d18'
      )
 );

SELECT 0 AS expect_count
 WHERE NOT EXISTS (
   SELECT 1 FROM channel_member_traits
    WHERE channel_id = '${channelId}'
      AND trait_type = 'member'
 );

-- Business validation failure rollback -> audit not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
