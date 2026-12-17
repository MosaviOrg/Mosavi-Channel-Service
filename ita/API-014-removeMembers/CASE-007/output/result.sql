-- channel_members: m1 state unchanged (transaction rolled back)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND left_at IS NULL;

-- channel_member_traits: m1 role row not deleted
SELECT 1 AS expect_count
  FROM channel_member_traits
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND trait_category = 'role';

-- channel_audit_logs: not written (7604 precondition failure rolled back)
SELECT 0 AS expect_count
 WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
