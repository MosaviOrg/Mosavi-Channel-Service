-- Initial data: channels / channel_member_traits(caller=admin) / channel_blacklist(b1)
-- channels: active channel, owner_pubkey takes owner, caller is admin
INSERT INTO channels (id, owner_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', '2222222222222222222222222222222222222222222222222222222222222222');

-- channel_member_traits: caller=admin (trait_type='admin', trait_level=1, ≤ adminTraitLevel=1)
INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', '3333333333333333333333333333333333333333333333333333333333333333', 'role', 'admin', 1, '2222222222222222222222222222222222222222222222222222222222222222');

-- channel_blacklist: b1 is in the blacklist
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', '2222222222222222222222222222222222222222222222222222222222222222');
