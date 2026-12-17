-- CASE-029 (no valid target does not trigger kind5): channel exists, caller=owner,
-- m1 is already in channel_blacklist (already_blocked) -> no valid target after filtering -> blacklisted is empty.
-- Verify no kind5 query/dispatch is triggered and blacklisting succeeds idempotently (code=0).
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

INSERT INTO channel_members (channel_id, pubkey, channel_seq)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1);

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

-- m1 is already blacklisted (only the blacklist row remains after detach) -> blacklisting again is judged already_blocked.
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');
