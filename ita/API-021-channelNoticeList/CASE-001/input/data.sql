-- Initial data: channels / channel_transfers / channel_notifications (3 owner_transfer rows under caller, pubkey=caller), channel_notification_read_status has no row for this pubkey
-- Channel A (FK referenced by channel_notifications.channel_id)
INSERT INTO channels (id, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- 3 owner_transfer notifications under caller (created_at descending: notice-001 is the newest)
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at, expired_at)
VALUES
  ('notice-20260520-001', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-001","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239600000,"expiredAt":1774243200000}', NULL, 1774239600000, 1774243200000),
  ('notice-20260520-002', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-002","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239500000,"expiredAt":1774243100000}', NULL, 1774239500000, 1774243100000),
  ('notice-20260520-003', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-003","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239400000,"expiredAt":1774243000000}', NULL, 1774239400000, 1774243000000);

-- fromName/toName seeds (alias first + real name fallback, both branches):
--   from 30126b... (present and has an alias set, and user_profile also has a name) → fromName='Owner Zhang San' - pins that alias takes precedence over the real name
--   to a1b2... (no channel_members row, only user_profile) → toName='Alice Chen' - real name fallback
INSERT INTO channel_members (channel_id, pubkey, channel_seq, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, 'Owner Zhang San');
INSERT INTO mosavi_user.user_profile (pubkey, name) VALUES
  ('2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'Zhang San'),
  ('a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'Alice Chen');
