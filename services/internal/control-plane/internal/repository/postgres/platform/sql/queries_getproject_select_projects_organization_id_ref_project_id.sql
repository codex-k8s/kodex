-- name: queries_getproject_select_projects_organization_id_ref_project_id :one
SELECT p.id::text,p.ref,p.name,p.purpose,p.language,p.lifecycle,p.version,p.created_at,p.updated_at,
       (SELECT count(*)::integer FROM control_plane.agents agent WHERE agent.project_id=p.id AND agent.state<>'ARCHIVED'),
       (SELECT count(*)::integer FROM control_plane.workflows workflow WHERE workflow.project_id=p.id AND workflow.state<>'ARCHIVED'),
       (SELECT count(*)::integer FROM control_plane.runs execution WHERE execution.project_id=p.id AND execution.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING')),
       (SELECT count(*)::integer FROM control_plane.owner_gates gate WHERE gate.project_id=p.id AND gate.state='OPEN')
FROM control_plane.projects p WHERE p.organization_id=$1::uuid AND p.ref=$2
  AND p.lifecycle='ACTIVE'
  AND ($4='' OR p.id=NULLIF($4,'')::uuid)
  AND EXISTS (
      SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=p.organization_id AND target.kind='PROJECT' AND target.id=p.id
        AND control_plane.catalog_resource_visible(p.organization_id,$3::uuid,'project.view',target.kind,
            target.id,target.project_id,target.owner_id,target.related_ids,clock_timestamp())
  )
