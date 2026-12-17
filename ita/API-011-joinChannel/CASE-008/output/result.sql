-- Error path: blacklist hit -> business transaction rolled back (no writes).
-- channel_blacklist contains a preset blacklist row, so a whole-table 0-row assertion is not possible, only assert "New member not written" + no new audit.
-- The preset channel_members contains the owner and channel_member_traits contains the owner role row, so a whole-table 0-row assertion is not possible either,
-- use a non-existence assertion constrained by caller_pubkey instead (the caller should not be written).
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_members
     WHERE channel_id = '${channelId}' AND pubkey = '${callerPubkey}'
  );

SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_member_traits
     WHERE channel_id = '${channelId}' AND pubkey = '${callerPubkey}'
       AND trait_category = 'role' AND trait_type = 'member'
  );

SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_audit_logs
     WHERE channel_id = '${channelId}' AND operator_pubkey = '${callerPubkey}'
  );
