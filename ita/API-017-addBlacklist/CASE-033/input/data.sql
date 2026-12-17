-- Blacklist the already-left transferee B -> clean up stale dirty pending transfer (bump only, no detach)
-- caller=owner(...732c), B(...d1b2) has left (left_at non-null), but is still the transferee of a pending
-- transfer left unexpired because of this bug. Blacklisting should also set that stale dirty pending transfer to expired.
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable, is_joinable, default_anonymous)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, TRUE, TRUE, FALSE);

INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1);
-- B has left: left_at non-null + left_info (left_reason=left, role row deleted, no channel_member_traits)
INSERT INTO channel_members (channel_id, pubkey, channel_seq, left_at, left_info)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', 2, NOW() - INTERVAL '1 day', '{"left_reason":"left","role":"member"}'::jsonb);

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- Stale dirty pending transfer: from=owner(...732c) -> to=B(...d1b2) (B has left but this pending is not expired)
INSERT INTO channel_transfers (id, transfer_id, channel_id, from_pubkey, to_pubkey, status, expires_at, resolved_at)
VALUES (401, '00000000-0000-4000-8000-000000000401', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', 'pending', NOW() + INTERVAL '7 days', NULL);

-- Pending owner_transfer notifications for both sides (applyId = transfer_id of the pending transfer above)
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at)
VALUES ('aaaaaaaa-0000-4000-8000-000000000401', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"00000000-0000-4000-8000-000000000401","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc","status":"pending","createdAt":1700000000000,"expiredAt":1700604800000}'::jsonb, '{"status":"pending","resolvedAt":0}'::jsonb, 1700000000000);
INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, status_info, created_at)
VALUES ('bbbbbbbb-0000-4000-8000-000000000401', '6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'owner_transfer', '{"channelId":"6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2","applyId":"00000000-0000-4000-8000-000000000401","fromOwnerPubkey":"2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51","toOwnerPubkey":"cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc","status":"pending","createdAt":1700000000000,"expiredAt":1700604800000}'::jsonb, '{"status":"pending","resolvedAt":0}'::jsonb, 1700000000000);
