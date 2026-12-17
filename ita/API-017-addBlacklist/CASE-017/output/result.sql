-- channel_blacklist: m1 new blacklist row, operator_pubkey=caller (hits 1 row)
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc';

-- channel_members: m1 detached (active count after blacklisting = 3 before the transaction - 1 = 2, carried by the updateMetadata push, not in the HTTP response)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND left_at IS NOT NULL;

-- Active member count after blacklisting = 2 (owner + m2): use hit checks (active members only, the existence of the 2 hit rows asserted one by one)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL;
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'c0d0aaa31c39cb17cd32658bdbd2f7d681385c325c8ca4a0b1645006cee478e5'
   AND left_at IS NULL;
