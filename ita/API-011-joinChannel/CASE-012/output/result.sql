-- an already active member joining again -> 7625 AlreadyJoined rejection, transaction rollback, no writes at all.
-- The assertion puts the key conditions into WHERE (0 rows means failure): the existing member row is_hidden stays the original false and was not overwritten this time.

-- The existing member row is still there and is_hidden stays false (if overwritten to true this condition filters to 0 rows -> failure),
-- joined_at / channel_seq are also retained (channel_seq=3, see data.sql).
SELECT '${channelId}'                  AS expect_channel_id,
       '${callerPubkey}'               AS expect_pubkey,
       FALSE                           AS expect_is_hidden
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = '${callerPubkey}'
   AND left_at IS NULL
   AND is_hidden = FALSE
   AND channel_seq = 3;

-- This rejection writes no audit: the caller has no audit record.
SELECT 0 AS expect_count
  WHERE NOT EXISTS (
    SELECT 1 FROM channel_audit_logs
     WHERE channel_id = '${channelId}' AND operator_pubkey = '${callerPubkey}'
  );

-- Transaction rollback does not touch channels: updated_at is still = created_at (the version number is not raised by mistake).
SELECT 1 AS expect_count
  FROM channels
 WHERE id = '${channelId}'
   AND updated_at = created_at;
