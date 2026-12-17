-- TODO_FIXTURE: cross-API two-phase closed loop step2 (API-011 join rejected 7620) needs cross-API orchestration, not carried here.
-- step1 (API-017 blacklists m1) persisted-state assertions: m1 blacklist row exists, operator_pubkey=caller
SELECT '${callerPubkey}' AS expect_operator_pubkey
  FROM channel_blacklist
 WHERE channel_id = '${channelId}'
   AND pubkey = 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc';
