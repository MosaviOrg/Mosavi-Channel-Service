-- Error path: the channel is not open for joining -> business transaction rolled back (no writes).
-- The preset rows contain the owner only, so assert that nothing was written for the caller and no audit row exists.
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_members
     WHERE channel_id = '${channelId}' AND pubkey = '${callerPubkey}'
  );

SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_member_traits
     WHERE channel_id = '${channelId}' AND pubkey = '${callerPubkey}'
  );

SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_audit_logs
     WHERE channel_id = '${channelId}' AND operator_pubkey = '${callerPubkey}'
  );
