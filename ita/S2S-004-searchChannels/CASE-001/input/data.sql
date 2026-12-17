-- Initial data: multiple public channels (is_searchable=true, members>=100, created>=7 days ago) with names containing mos, caller has not joined
-- The threshold is configurable: search_member_threshold is lowered to 2, covering the boundary of >= threshold with a few member rows
UPDATE system_config SET search_member_threshold = 2, search_created_days = 7 WHERE id = 1;

-- Hit channel: name contains mos, is_searchable=true, created_at at least 7 days ago, 2 active members (>= threshold), caller(f..) has not joined
INSERT INTO channels (id, name, description, avatar_url, announcement, owner_pubkey, is_searchable, created_at) VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'Mosavi Product', '', 'https://cdn.example.com/channel/mosavi-product.png', '', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', true, NOW() - interval '8 days');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 1, false, '');
INSERT INTO channel_members (channel_id, pubkey, channel_seq, is_hidden, alias) VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc', '1111111111111111111111111111111111111111111111111111111111111111', 2, false, '');
