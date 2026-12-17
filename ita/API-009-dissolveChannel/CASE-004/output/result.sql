-- After step1 disband, channels is soft-deleted, step2 non-member join fails the liveness check -> no member row added (still only the 1 owner row)
SELECT 1 AS expect_count
  FROM channel_members
 WHERE channel_id = '${channelId}';
