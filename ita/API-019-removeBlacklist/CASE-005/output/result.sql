-- Insufficient permission 7604: transaction rolled back, b1 blacklist row not deleted (still exists)
SELECT 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc' AS expect_pubkey
  FROM channel_blacklist
 WHERE channel_id = '1111111111111111111111111111111111111111111111111111111111111111'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc';

-- audit_log not written (empty after truncate)
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
