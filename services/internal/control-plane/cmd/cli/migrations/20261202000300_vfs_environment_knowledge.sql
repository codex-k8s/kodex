-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

ALTER TABLE control_plane.artifact_bindings
    DROP CONSTRAINT artifact_bindings_target_kind_check,
    ADD COLUMN environment_version_id uuid REFERENCES control_plane.runtime_environment_versions(id),
    ADD CONSTRAINT artifact_bindings_target_kind_check CHECK
        (target_kind IN ('AGENT','WORKFLOW','RUN_RESULT','RUN_INPUT','KNOWLEDGE','ENVIRONMENT_KNOWLEDGE')),
    ADD CONSTRAINT artifact_bindings_environment_pin_check CHECK
        ((target_kind = 'ENVIRONMENT_KNOWLEDGE') = (environment_version_id IS NOT NULL));

CREATE INDEX artifact_bindings_environment_target ON control_plane.artifact_bindings(target_ref,environment_version_id)
    WHERE target_kind='ENVIRONMENT_KNOWLEDGE';

CREATE VIEW control_plane.agent_knowledge_bindings WITH (security_invoker=true) AS
SELECT artifact_id, revision_id, target_ref AS agent_ref, created_at
FROM control_plane.artifact_bindings
WHERE target_kind='KNOWLEDGE'
UNION ALL
SELECT file.artifact_id, file.revision_id, agent.ref, file.created_at
FROM control_plane.artifact_bindings AS file
JOIN control_plane.runtime_environment_versions AS revision ON revision.id=file.environment_version_id
JOIN control_plane.runtime_environment_sets AS environment ON environment.id=revision.environment_set_id
  AND environment.organization_id=revision.organization_id AND environment.ref=file.target_ref
  AND environment.project_id IS NOT NULL AND environment.state='ACTIVE'
JOIN control_plane.agent_runtime_environment_bindings AS binding ON binding.environment_set_id=environment.id
  AND binding.environment_version_id=revision.id AND binding.organization_id=environment.organization_id
JOIN control_plane.agents AS agent ON agent.id=binding.agent_id AND agent.organization_id=environment.organization_id
  AND agent.project_id=environment.project_id AND agent.system_key IS NULL AND agent.state<>'ARCHIVED' AND agent.enabled
WHERE file.target_kind='ENVIRONMENT_KNOWLEDGE'
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.artifact_bindings AS direct
    WHERE direct.artifact_id=file.artifact_id AND direct.target_kind='KNOWLEDGE' AND direct.target_ref=agent.ref
  );

GRANT SELECT ON control_plane.agent_knowledge_bindings TO control_plane_runtime;
RESET ROLE;

-- +goose Down
SET ROLE control_plane_owner;
DROP VIEW control_plane.agent_knowledge_bindings;
DELETE FROM control_plane.artifact_bindings WHERE target_kind='ENVIRONMENT_KNOWLEDGE';
DROP INDEX control_plane.artifact_bindings_environment_target;
ALTER TABLE control_plane.artifact_bindings
    DROP CONSTRAINT artifact_bindings_environment_pin_check,
    DROP CONSTRAINT artifact_bindings_target_kind_check,
    DROP COLUMN environment_version_id,
    ADD CONSTRAINT artifact_bindings_target_kind_check CHECK
        (target_kind IN ('AGENT','WORKFLOW','RUN_RESULT','RUN_INPUT','KNOWLEDGE'));
RESET ROLE;
