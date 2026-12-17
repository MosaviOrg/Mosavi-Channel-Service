-- Initial data: same as CASE-001, but caller=owner uses a valid secp256k1 curve point (util.TestClientPubkey)
-- The encrypted caller must be a valid curve point (NIP-44 ECDH), so owner_pubkey + the owner trait both use the TestClientPubkey literal value
INSERT INTO channels (id, owner_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7', 'role', 'owner', 0, '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7');

-- channel_blacklist: b1 still uses the same literal HEX as CASE-001
INSERT INTO channel_blacklist (channel_id, pubkey, operator_pubkey)
VALUES ('1111111111111111111111111111111111111111111111111111111111111111', 'cde17ba2b55662d12e5725e6c3843f2358918727c06d2bf8d9100e5a6b5f8ddc', '2e4da7da7773c99ddd7b55530c2b633fabb1d4c8358cf91f567df00a4fc992d7');
