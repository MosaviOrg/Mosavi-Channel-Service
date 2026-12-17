-- Initial data: channels / channel_members (caller, is_hidden=true) / channel_notifications (under caller)
INSERT INTO channels (id, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- caller is a stealth member (is_hidden=true)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 1, TRUE);

-- Notifications under caller
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at, expired_at)
VALUES ('notice-20260520-001', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-001","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239600000,"expiredAt":1774243200000}', NULL, 1774239600000, 1774243200000);
