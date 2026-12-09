-- name: work_message_session_target :one
SELECT session.id::text, run.target_type, run.target_ref, run.state
FROM control_plane.runs run
JOIN control_plane.sessions session ON session.id = run.session_id AND session.organization_id = run.organization_id
   AND session.project_id IS NOT DISTINCT FROM run.project_id
WHERE run.organization_id = @organization_id::uuid AND run.ref = @run_ref
  AND session.ref = @session_ref
