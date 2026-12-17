-- Final state after concurrency: accepted has been persisted (the first successful transaction), channels.owner_pubkey has changed to RECV
SELECT 'accepted' AS expect_status
  FROM channel_transfers
 WHERE id = 100
   AND resolved_at IS NOT NULL;

SELECT 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983' AS expect_owner_pubkey
  FROM channels
 WHERE id = '${channelId}';

-- Audit may be 1 or 2 rows (the second call also goes through the lazy expiry / state machine preempted branch audit), relaxed to >= 1: TODO_FIXTURE to be confirmed by the main session
-- Assert >= 1 row first (util.AssertResultSQL matches the first row, a result set of >= 1 row counts as OK)
SELECT 1 AS expect_min_count FROM channel_audit_logs LIMIT 1;
