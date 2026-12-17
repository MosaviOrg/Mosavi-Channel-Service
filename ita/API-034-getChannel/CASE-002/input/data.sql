-- Initial data: a channel exists, the caller is not a member of the channel
-- DDL column order: channels / channel_members / channel_member_traits / channel_invite_links
-- caller (testCallerPubkey=owner) is in channel_members, the requester uses testOutsiderPubkey, deliberately not in the table
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_muted, is_searchable)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'Photography Lovers', 'Share photography work and tips', 'https://cdn.example.com/avatars/ch-1.png', '', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', FALSE, TRUE);

INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 1, FALSE, 'Channel Owner');

INSERT INTO channel_member_traits (channel_id, pubkey, trait_category, trait_type, trait_level, operator_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'role', 'owner', 0, '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');

INSERT INTO channel_invite_links (channel_id, link_code, is_revoked)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', 'ac3ad00ff0', FALSE);
