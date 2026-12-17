-- name: task_message_legacy :one
-- Создаём обычного сотрудника старой версии, не меняя ни одну опубликованную инструкцию.
WITH unprivileged AS (
    INSERT INTO control_plane.subjects(organization_id,ref,issuer,external_subject_digest,display_name)
    SELECT organization_id, 'usr_task_message_author', 'fixture', repeat('b', 64), 'Former editor'
    FROM control_plane.agents WHERE ref = $1 AND $3::boolean
    RETURNING id
)
INSERT INTO control_plane.agents(ref, organization_id, project_id, role_definition_id, name,
                                purpose, role_description, runtime_key, state, enabled, created_by)
SELECT $2, organization_id, project_id, role_definition_id, $2, purpose, role_description,
       runtime_key, 'READY', true, COALESCE((SELECT id FROM unprivileged),created_by)
FROM control_plane.agents WHERE ref = $1 AND system_key IS NULL
RETURNING id::text, organization_id::text, project_id::text, runtime_key, created_by::text;
