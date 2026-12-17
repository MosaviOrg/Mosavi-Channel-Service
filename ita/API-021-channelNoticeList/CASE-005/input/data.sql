-- Initial data: 2 channels + 2 owner_transfer notifications under caller with different channel_id
INSERT INTO channels (id, owner_pubkey)
VALUES
  ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51'),
  ('7a510f96d5e537add7f438eb0870910b779da399adf217a77615316ed39951dc', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- 2 notifications under caller, belonging to channels A / B
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at, expired_at)
VALUES
  ('notice-20260520-001', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"c-apply-20260520-001","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239600000,"expiredAt":1774243200000}', NULL, 1774239600000, 1774243200000),
  ('notice-20260520-002', '7a510f96d5e537add7f438eb0870910b779da399adf217a77615316ed39951dc', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'owner_transfer', '{"channelId":"7a510f96d5e537add7f438eb0870910b779da399adf217a77615316ed39951dc","applyId":"c-apply-20260520-002","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983","status":"pending","createdAt":1774239500000,"expiredAt":1774243100000}', NULL, 1774239500000, 1774243100000);

-- fromName/toName seeds (alias channel isolation): from 30126b... exists only in channel A with
-- alias='A Owner', channel B has no member row → A notification fromName='A Owner', B notification falls back to the real name
-- 'Zhang San' - pins that alias is taken per channel. to a1b2... is not seeded → toName=''.
INSERT INTO channel_members (channel_id, pubkey, channel_seq, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, 'A Owner');
INSERT INTO mosavi_user.user_profile (pubkey, name)
VALUES ('2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'Zhang San');
