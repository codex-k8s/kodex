-- name: repository_bootstrap_project_image_bindings :many
-- Переносится та же группа с точной прежней версии. Контрольная сумма
-- соответствует обычной команде привязки и включает новое поколение.
WITH changed AS (
    UPDATE control_plane.agent_runtime_environment_bindings binding
    SET environment_version_id=destination.id, version=binding.version+1,
        updated_by=@actor_id::uuid, updated_at=clock_timestamp(),
        digest=encode(digest(convert_to(agent.ref,'UTF8') || decode('00','hex') ||
            convert_to(environment.ref,'UTF8') || decode('00','hex') ||
            convert_to((binding.version+1)::text,'UTF8') || decode('00','hex'),'sha256'),'hex')
    FROM control_plane.agents agent, control_plane.runtime_environment_sets environment,
         control_plane.runtime_environment_versions destination
    WHERE binding.organization_id=@organization_id::uuid AND binding.environment_version_id=@source_id::uuid
      AND environment.id=@environment_id::uuid AND environment.organization_id=binding.organization_id
      AND binding.environment_set_id=environment.id AND destination.id=@next_id::uuid
      AND destination.environment_set_id=environment.id AND destination.organization_id=environment.organization_id
      AND agent.id=binding.agent_id AND agent.organization_id=binding.organization_id
      AND agent.project_id=environment.project_id
    RETURNING binding.agent_id
)
UPDATE control_plane.agents agent SET version=agent.version+1,updated_at=clock_timestamp()
FROM changed WHERE agent.id=changed.agent_id RETURNING agent.ref,agent.version;
