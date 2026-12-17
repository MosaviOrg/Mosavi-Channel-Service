-- Initial data: channels(deleted_at non-null) / channel_member_traits(caller=owner) / channel_blacklist(b1)
-- Disbanded channel soft-deletes channels (deleted_at non-null) but keeps the owner trait → the locked liveness check (FOR UPDATE + deleted_at IS NULL) intercepts → 7603
INSERT INTO channels (id, owner_pubkey, deleted_at)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', '2222222222222222222222222222222222222222222222222222222222222222', NOW());

-- The role trait of caller=owner is still kept (disbanding does not delete traits)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', '2222222222222222222222222222222222222222222222222222222222222222', 'role', 'owner', 0, '2222222222222222222222222222222222222222222222222222222222222222');

-- channel_blacklist: b1 is in the blacklist (not deleted after the liveness check intercepts)
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', '2222222222222222222222222222222222222222222222222222222222222222');
