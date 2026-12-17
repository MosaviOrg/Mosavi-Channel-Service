-- TODO_FIXTURE: with an empty applyId string path, gin may actually respond 404 instead of 7400, to be confirmed by an actual run
SELECT 0 AS expect_count WHERE NOT EXISTS (SELECT 1 FROM channel_audit_logs);
