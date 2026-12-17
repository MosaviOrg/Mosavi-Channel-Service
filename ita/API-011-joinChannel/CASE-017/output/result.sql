-- After device A joins publicly and actively, device B re-joins as stealth -> 7625 rejection, transaction rollback.
-- Key: the existing is_hidden stays false (not overwritten by this isHidden=true) - put is_hidden=FALSE into WHERE,
-- if overwritten to true this condition filters to 0 rows -> assertion fails.

-- The existing member row is still there and is_hidden stays false, channel_seq=2 retained.
SELECT '${channelId}'                  AS expect_channel_id,
       '${callerPubkey}'               AS expect_pubkey,
       FALSE                           AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL
   AND is_hidden = FALSE
   AND channel_seq = 2;

-- This rejection writes no audit: the caller has no audit record.
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_audit_logs
     WHERE channel_id = '${channelId}' AND operator_pubkey = '${callerPubkey}'
  );

-- Transaction rollback does not touch channels: updated_at is still = created_at.
SELECT 1 AS expect_count
  FROM channels
 WHERE id = '${channelId}'
   AND updated_at = created_at;
