-- Initial data: channels (any, unrelated to caller), caller has no channel_notifications rows
-- Only one unrelated channel (placeholder to satisfy FK integrity, caller has no notifications at all)
INSERT INTO channels (id, owner_pubkey)
VALUES ('6699dcbecb22cfacf488e948c9139c971ccf7a6e496dbd3588ae22f09a9216e2', '2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51');
