-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

CREATE TABLE control_plane.integration_github_service_discovery (
    test_id uuid PRIMARY KEY REFERENCES control_plane.integration_connection_tests(id) ON DELETE CASCADE,
    requested_page integer NOT NULL CHECK (requested_page BETWEEN 1 AND 10000),
    observation jsonb CHECK (observation IS NULL OR (
        jsonb_typeof(observation)='object' AND observation->'page'=to_jsonb(requested_page)))
);
GRANT SELECT, INSERT ON control_plane.integration_github_service_discovery TO control_plane_runtime;
GRANT UPDATE (observation) ON control_plane.integration_github_service_discovery TO control_plane_runtime;
RESET ROLE;

-- +goose Down
SET ROLE control_plane_owner;
DROP TABLE control_plane.integration_github_service_discovery;
RESET ROLE;
