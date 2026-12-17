-- Initial data: only a single system_config row (dependency of the createChannel defensive validation, same convention as API-015)
-- E2E flow, 5 steps (called inline in the test function):
--   step1: POST /v1/channels    create body=metadata{name,description,avatar}
--   step2: PUT  /v1/channels/{id} body={name:"New name"}
--   step3: PUT  /v1/channels/{id} body={description:"New description"}
--   step4: PUT  /v1/channels/{id} body={avatar:"...new.png"}
--   step5: PUT  /v1/channels/{id} body={announcement:"Announcement content"}
-- request/response.json are not provided (inline in the test function, util.LoadRequest/LoadResponse are not called).
INSERT INTO system_config (id, member_limit, admin_limit)
VALUES (1, 1000, 10)
ON CONFLICT (id) DO UPDATE SET member_limit = EXCLUDED.member_limit, admin_limit = EXCLUDED.admin_limit;
