-- More than one version of an API. Whoever has access to one has it to the
-- others that the same permission opens (pkg/apiaccess, Version), so
-- developer_grant says nothing of versions. What an app asks for is counted
-- for each: that is how to tell who is still on one that ends.
--
-- developer_usage.version: the number in the API's paths, 1 for /v1.
--
-- developer_webhook.version: the version of the event feed whose format it
-- gets, and with which it ends.

CREATE TABLE developer_usage_by_version (
    client_id TEXT NOT NULL REFERENCES developer_client(client_id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    day TEXT NOT NULL,
    requests INTEGER NOT NULL,
    refused INTEGER NOT NULL,
    PRIMARY KEY (client_id, permission, version, day)
);
INSERT INTO developer_usage_by_version (client_id, permission, version, day, requests, refused)
    SELECT client_id, permission, 1, day, requests, refused FROM developer_usage;
DROP TABLE developer_usage;
ALTER TABLE developer_usage_by_version RENAME TO developer_usage;
CREATE INDEX idx_developer_usage_day ON developer_usage (day);

ALTER TABLE developer_webhook ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
