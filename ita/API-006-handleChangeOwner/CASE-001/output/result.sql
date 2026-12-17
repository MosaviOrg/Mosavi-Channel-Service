-- channels.owner_pubkey stays as seeded (intercepted at the controller binding stage, the service was not entered)
SELECT '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';

-- channel_transfers.status stays pending (the business transaction did not start)
SELECT 'pending' AS expect_status
  FROM channel_transfers
 WHERE id = 100;

-- channel_audit_logs: not written
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
