-- name: artifacts_uploadartifact_select_runs_organization_id_project_id_ref :one
SELECT r.id::text,r.root_run_id::text,r.ref,s.ref
FROM control_plane.runs r
JOIN control_plane.sessions s ON s.id=r.session_id
WHERE r.organization_id=$1::uuid AND r.project_id=$2::uuid AND r.ref=$3
  AND EXISTS (
    SELECT FROM control_plane.catalog_access_targets target
    WHERE target.organization_id=r.organization_id AND target.kind='RUN' AND target.id=r.id
      AND control_plane.catalog_resource_visible(r.organization_id,$4::uuid,'run.view','RUN',
          target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
  )
