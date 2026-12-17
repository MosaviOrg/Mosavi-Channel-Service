-- Initial data: channel_notifications (3 rows, 1 with deleted_at non-null)
INSERT INTO channels (id, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- 3 notifications, notice-002 is soft-deleted (deleted_at non-null) and should not be returned
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at, deleted_at, expired_at)
VALUES
  ('notice-20260520-001', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-001","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239600000,"expiredAt":1774243200000}', NULL, 1774239600000, NULL, 1774243200000),
  ('notice-20260520-002', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-002","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239500000,"expiredAt":1774243100000}', NULL, 1774239500000, 1774239550000, 1774243100000),
  ('notice-20260520-003', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-003","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239400000,"expiredAt":1774243000000}', NULL, 1774239400000, NULL, 1774243000000);

-- fromName/toName seeds (left member semantics): from 30126b... has left (left_at non-null)
-- and the left row has a non-empty alias - a left member has no in-channel nickname, alias must be ignored, falling back to user_profile.name
-- → fromName='Zhang San'. to a1b2... has no member row and no profile → toName='' (empty string when missing).
INSERT INTO channel_members (channel_id, pubkey, channel_seq, alias, left_at)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, 'Old owner note', '2026-05-01T00:00:00Z');
INSERT INTO mosavi_user.user_profile (pubkey, name)
VALUES ('2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'Zhang San');
