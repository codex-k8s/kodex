-- name: access__resolve_runs :many
SELECT run.ref, run.id::text, COALESCE(p.id::text, ''), COALESCE(p.ref, ''), owner_subject.ref,
         jsonb_strip_nulls(jsonb_build_object(
           'PROJECT', p.ref,
           'AGENT', CASE WHEN run.target_type = 'AGENT' THEN run.target_ref END,
           'WORKFLOW', CASE WHEN run.target_type = 'WORKFLOW' THEN run.target_ref END
         ))
  FROM control_plane.runs run
  LEFT JOIN control_plane.projects p ON p.id = run.project_id
  JOIN control_plane.subjects owner_subject ON owner_subject.id = run.initiated_by
  WHERE run.organization_id = @organization_id::uuid
    AND run.ref = ANY(@resource_refs::text[])
    AND ((run.project_id IS NULL AND run.target_type = 'SYSTEM_ASSISTANT') OR p.lifecycle NOT IN ('TRASHED', 'PURGE_PENDING'))
