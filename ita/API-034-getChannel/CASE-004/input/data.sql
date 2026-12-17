-- Initial data: a channel exists, preset known active member count 3 (owner + admin + member)
-- DDL column order: channels / channel_members / channel_member_traits / channel_invite_links
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, TRUE);

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, 'Channel Owner');

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 2, FALSE, 'Administrator');

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '19850f6f9f97cba327ed83738e2896eae82842a6f971d35d22e6b1fdbfbc5f6d', 3, FALSE, '');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'a1c92ccfc6a049ef670fa170daba3c5b82b5c019a26c2d1cce6940eb198b7983', 'role', 'admin', 1, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '19850f6f9f97cba327ed83738e2896eae82842a6f971d35d22e6b1fdbfbc5f6d', 'role', 'member', 2, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'ac3ad00ff0', FALSE);
