-- Initial data: channels + channel_members (caller has quit, left_at non-null) + channel_notifications (under caller, channel_id points to the quit channel)
INSERT INTO channels (id, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- caller was a member but has quit (left_at non-null), non-empty alias is the counter-evidence seed for the left-member semantics
INSERT INTO channel_members (channel_id, pubkey, channel_seq, alias, left_at)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 1, 'Note from before leaving the channel', '2026-05-01T00:00:00Z');

-- Historical notifications under caller (channel_id points to the quit channel)
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at, expired_at)
VALUES ('notice-20260520-001', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-001","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239600000,"expiredAt":1774243200000}', NULL, 1774239600000, 1774243200000);

-- fromName/toName seeds: to a1b2... the left row above gets an alias (see that INSERT),
-- the left alias must be ignored → toName falls back to user_profile.name='Bob Lee',
-- from 30126b... has no member row and no profile → fromName='' (empty string when missing).
INSERT INTO mosavi_user.user_profile (pubkey, name)
VALUES ('a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'Bob Lee');
