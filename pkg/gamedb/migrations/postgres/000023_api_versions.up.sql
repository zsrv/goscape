-- More than one version of an API. Whoever has access to one has it to the
-- others that the same permission opens (pkg/apiaccess, Version), so
-- developer_grant says nothing of versions. What an app asks for is counted
-- for each: that is how to tell who is still on one that ends.
--
-- developer_usage.version: the number in the API's paths, 1 for /v1.
--
-- developer_webhook.version: the version of the event feed whose format it
-- gets, and with which it ends.

ALTER TABLE developer_usage ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE developer_usage DROP CONSTRAINT developer_usage_pkey;
ALTER TABLE developer_usage ADD PRIMARY KEY (client_id, permission, version, day);

ALTER TABLE developer_webhook ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
