-- Rejected at the parameter layer (7404): does not enter the DB, no writes to the watermark table
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_notification_read_status);
