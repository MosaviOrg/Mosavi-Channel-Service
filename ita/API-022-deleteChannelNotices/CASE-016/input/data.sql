-- Initial data: n1 belongs to caller and is not deleted
INSERT INTO channels (id, owner_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, created_at, deleted_at)
VALUES ('n1',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200000, NULL);
