-- channel_blacklist: mx new blacklist row, operator_pubkey=caller (hits 1 row)
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc';

-- channel_members: already-left target - updated_at is bumped (> old seed value),
-- left_at / left_info keep the snapshot from the leaving time unchanged (after the WHERE restriction it must hit exactly 1 row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc'
   AND left_at = '2020-01-01 00:00:00+00'
   AND left_info = '{"snapshot":"left"}'
   AND updated_at > '2020-01-01 00:00:00+00';

-- channel_audit_logs: one audit record written
SELECT '${callerPubkey}'                        AS expect_operator_pubkey,
       '${channelId}'                           AS expect_channel_id,
       'POST /v1/channels/{channelId}/blacklist' AS expect_api_path
  FROM channel_audit_logs
 WHERE operator_pubkey = '${callerPubkey}'
   AND channel_id = '${channelId}';

-- blacklisting an already-left target leaves memberCount unchanged (active count not reduced) -> channels.updated_at
-- is not bumped (still = created_at). Guards that the BumpMemberUpdatedAtTx path does not wrongly raise the channel metadata version number
-- (only bumps updated_at of that member row, see the already-left target assertion above).
SELECT 1 AS expect_count
  FROM channels
 WHERE id = '${channelId}'
   AND updated_at = created_at;
