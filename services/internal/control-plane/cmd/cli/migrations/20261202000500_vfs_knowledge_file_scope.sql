-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

CREATE TABLE control_plane.vfs_knowledge_files (
    artifact_id uuid PRIMARY KEY REFERENCES control_plane.artifact_heads(id) ON DELETE CASCADE,
    folder_path text NOT NULL CHECK (folder_path ~ '^/projects/[A-Za-z0-9_-]+/(agents|environments)/[A-Za-z0-9_-]+/workspace/inputs$')
);
GRANT SELECT, INSERT ON control_plane.vfs_knowledge_files TO control_plane_runtime;

-- +goose StatementBegin
CREATE FUNCTION control_plane.runtime_vfs_file_visible(p_agent uuid,p_artifact uuid,p_revision uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER SET search_path=pg_catalog AS $$
  SELECT NOT EXISTS (SELECT 1 FROM control_plane.vfs_knowledge_files scope WHERE scope.artifact_id=p_artifact) OR EXISTS (
    SELECT 1 FROM control_plane.agent_knowledge_bindings binding
    JOIN control_plane.agents agent ON agent.id=p_agent AND agent.ref=binding.agent_ref
    JOIN control_plane.artifact_heads artifact ON artifact.id=binding.artifact_id
      AND artifact.organization_id=agent.organization_id AND artifact.project_id=agent.project_id
    WHERE binding.artifact_id=p_artifact AND binding.revision_id=p_revision
      AND agent.enabled AND agent.state<>'ARCHIVED' AND 'platform.artifact.manage'=ANY(agent.capabilities)
      AND artifact.lifecycle_state='ACTIVE'
  );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.runtime_vfs_file_visible(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.runtime_vfs_file_visible(uuid,uuid,uuid) TO control_plane_runtime;

-- Preserve the existing source policy and add the current mount predicate to
-- every catalog purpose, including broad PROJECT search and reopened reads.
-- +goose StatementBegin
DO $$
DECLARE
    definition text;
    anchor constant text := 'AND CASE p_purpose';
BEGIN
    SELECT pg_get_functiondef('control_plane.runtime_file_source_visible_revision(uuid,uuid,uuid,uuid,uuid,text,text,uuid,uuid)'::regprocedure) INTO definition;
    IF (length(definition)-length(replace(definition,anchor,'')))/length(anchor) <> 1 THEN
        RAISE EXCEPTION 'runtime file source policy changed';
    END IF;
    EXECUTE replace(definition,anchor,'AND control_plane.runtime_vfs_file_visible(p_agent,file.id,file.revision_id) '||anchor);
END $$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'scoped VFS files require a forward-only migration';
END $$;
-- +goose StatementEnd
