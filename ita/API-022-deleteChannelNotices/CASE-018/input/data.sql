-- Initial data: caller has n1, there is a read_status row recording last_read_at=T0
INSERT INTO channels (id, owner_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, created_at, deleted_at)
VALUES ('n1',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200000, NULL);

INSERT INTO channel_notification_read_status (pubkey, last_read_at)
VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        1747699100000);
