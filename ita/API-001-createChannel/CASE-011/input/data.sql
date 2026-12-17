-- Initial data (same as CASE-001): system config exists
-- system_config(id=1) is guaranteed by the schema migration seed, this CASE does not seed it again
-- mosavi_user.user_profile profile projection (caller = owner has a profile -> memberList[0] name/avatar backfilled with real values)
INSERT INTO mosavi_user.user_profile (pubkey, name, avatar) VALUES ('2f3758f2ab393e8b53f6d60f0eebdaea1943d3145f6abf7bf397bf54b234fd51', 'Tomoko Sato', 'https://cdn.example.com/avatar/tomoko.png');
