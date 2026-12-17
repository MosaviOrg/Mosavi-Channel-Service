-- Initial data: caller has quit the channel but retains a transfer notification n1 of that channel
-- This API does not read / validate channel roles (no channel dimension), so seeding only the notification row is enough,
-- caller left_at non-null in the channel has no effect on deletion (channel_members is outside the operation scope of this API).
INSERT INTO channels (id, owner_pubkey)
VALUES ('cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');

INSERT INTO channel_notifications (notice_id, channel_id, pubkey, notice_type, content, created_at, deleted_at)
VALUES ('n1',
        'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',
        'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
        'owner_transfer', '{}', 1747699200000, NULL);
