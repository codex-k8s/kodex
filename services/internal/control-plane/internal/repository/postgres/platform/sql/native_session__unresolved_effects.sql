-- name: native_session__unresolved_effects :one
-- Native history is never evidence that an accepted external effect completed.
-- SERVER_DAG_V1 owns effects per physical run. Other profiles retain the
-- full root graph, including delegated runs from the restored session's roots.
WITH graph AS (
 SELECT DISTINCT effect_run.id
 FROM control_plane.sessions session
 JOIN control_plane.runs session_run ON session_run.session_id=session.id AND session_run.organization_id=session.organization_id
 JOIN control_plane.runs root ON root.id=session_run.root_run_id AND root.organization_id=session.organization_id
 LEFT JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id AND version.organization_id=root.organization_id
 LEFT JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id AND workflow.organization_id=root.organization_id
   AND workflow.project_id=root.project_id AND root.target_type='WORKFLOW'
 JOIN control_plane.runs effect_run ON effect_run.root_run_id=root.id AND effect_run.organization_id=root.organization_id
   AND (effect_run.id=session_run.id OR workflow.id IS NULL
       OR version.spec->>'ExecutionMode' IS DISTINCT FROM 'SERVER_DAG_V1'
       OR session_run.workflow_version_id IS DISTINCT FROM version.id OR session_run.project_id IS DISTINCT FROM root.project_id
       OR effect_run.workflow_version_id IS DISTINCT FROM version.id OR effect_run.project_id IS DISTINCT FROM root.project_id)
 WHERE session.organization_id=@organization_id::uuid AND session.ref=@session_ref
)
SELECT EXISTS (
 SELECT 1 FROM control_plane.integration_invocations invocation
 JOIN graph ON graph.id=invocation.run_id
 WHERE invocation.organization_id=@organization_id::uuid AND invocation.risk<>'READ'
   AND invocation.state IN('WAITING_APPROVAL','READY','RUNNING','UNKNOWN_OUTCOME')
) OR EXISTS (
 SELECT 1 FROM control_plane.repository_bundle_publications publication
 JOIN graph ON graph.id=publication.origin_run_id
 WHERE publication.organization_id=@organization_id::uuid
   AND publication.state IN('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME')
);
