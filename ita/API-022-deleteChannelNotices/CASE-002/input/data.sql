-- Initial data: caller has 3 non-deleted notifications, spread across 2 channels
INSERT INTO channels (id, owner_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'),
       ('dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, created_at, deleted_at)
VALUES ('n1',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200000, NULL),
       ('n2',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200001, NULL),
       ('n3',
        'dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200002, NULL);
