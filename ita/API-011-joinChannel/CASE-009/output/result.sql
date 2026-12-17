-- Error path: (active + 1) > member_limit -> 7621, business transaction rolled back (no writes).
-- Preset owner + 4 members (limit reached), channel_members / channel_member_traits are non-empty,
-- use a non-existence assertion constrained by caller_pubkey instead (the caller should not be written), same pattern as CASE-008.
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
