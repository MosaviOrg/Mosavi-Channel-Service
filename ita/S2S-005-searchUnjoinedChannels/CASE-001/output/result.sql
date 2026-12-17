-- Read-only query (GET /v1/search/channels): this endpoint writes no table, so there are no DB write assertions.
-- Assertions on hits / pagination / ordering / filtering are all in response.json (util.AssertResponseBody), only a placeholder here.
SELECT 1 AS expect_noop;
