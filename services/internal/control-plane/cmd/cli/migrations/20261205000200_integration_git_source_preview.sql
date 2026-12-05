-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE control_plane.managed_configuration_git_sources
    DROP CONSTRAINT managed_configuration_git_sources_state_check,
    ADD CONSTRAINT managed_configuration_git_sources_state_check
        CHECK (state IN ('QUEUED','CLAIMED','READY','SYNC_BLOCKED','DETACHED','PREVIEW_READY')),
    ADD COLUMN preview_configuration_version bigint,
    ADD CONSTRAINT managed_configuration_git_sources_preview_mode CHECK (
        (preview_configuration_version IS NULL AND state<>'PREVIEW_READY') OR
        (preview_configuration_version IS NOT NULL AND preview_configuration_version>0 AND state IN ('QUEUED','CLAIMED','SYNC_BLOCKED','PREVIEW_READY')
            AND ref_name ~ '^[0-9a-f]{40}$' AND accepted_revision_id IS NULL));

ALTER TABLE control_plane.managed_configuration_source_work
    ADD CONSTRAINT managed_configuration_source_work_preview_identity UNIQUE(ref,source_id,organization_id,source_generation);

CREATE TABLE control_plane.integration_git_source_previews (
    work_ref text PRIMARY KEY,
    source_id uuid NOT NULL,
    organization_id uuid NOT NULL,
    source_generation bigint NOT NULL CHECK (source_generation>0),
    commit_sha text NOT NULL CHECK (commit_sha ~ '^[0-9a-f]{40}$'),
    raw_content text NOT NULL CHECK (octet_length(raw_content) BETWEEN 1 AND 262144),
    raw_content_sha256 text NOT NULL CHECK (raw_content_sha256 ~ '^[0-9a-f]{64}$'),
    canonical_content_sha256 text NOT NULL CHECK (canonical_content_sha256 ~ '^[0-9a-f]{64}$'),
    projection jsonb NOT NULL CHECK (jsonb_typeof(projection)='object' AND octet_length(projection::text)<=262144),
    FOREIGN KEY(work_ref,source_id,organization_id,source_generation)
        REFERENCES control_plane.managed_configuration_source_work(ref,source_id,organization_id,source_generation),
    UNIQUE(source_id,source_generation)
);

-- У runtime по умолчанию есть UPDATE на новые таблицы владельца.
-- Кандидат можно создать один раз и удалить, его байты нельзя изменить.
REVOKE UPDATE ON control_plane.integration_git_source_previews FROM control_plane_runtime;
GRANT SELECT,INSERT,DELETE ON control_plane.integration_git_source_previews TO control_plane_runtime;
RESET ROLE;

-- +goose Down
SET ROLE control_plane_owner;
DROP TABLE control_plane.integration_git_source_previews;
ALTER TABLE control_plane.managed_configuration_source_work DROP CONSTRAINT managed_configuration_source_work_preview_identity;
UPDATE control_plane.managed_configuration_source_work work
SET state='CANCELLED',claimant='',fence='',lease_expires_at=NULL,updated_at=clock_timestamp()
FROM control_plane.managed_configuration_git_sources source
WHERE work.source_id=source.id AND source.preview_configuration_version IS NOT NULL AND work.state IN ('QUEUED','CLAIMED');
UPDATE control_plane.managed_configuration_git_sources
SET state='DETACHED',version=version+1,generation=generation+1,failure_code='',preview_configuration_version=NULL
WHERE preview_configuration_version IS NOT NULL;
ALTER TABLE control_plane.managed_configuration_git_sources
    DROP CONSTRAINT managed_configuration_git_sources_preview_mode,
    DROP COLUMN preview_configuration_version,
    DROP CONSTRAINT managed_configuration_git_sources_state_check,
    ADD CONSTRAINT managed_configuration_git_sources_state_check CHECK (state IN ('QUEUED','CLAIMED','READY','SYNC_BLOCKED','DETACHED'));
RESET ROLE;
