-- Initial data: n1 belongs to caller, n2 belongs to another pubkey
INSERT INTO channels (id, owner_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, created_at, deleted_at)
VALUES ('n1',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200000, NULL),
       ('n2',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
        'owner_transfer', '{}', 1747699200001, NULL);
