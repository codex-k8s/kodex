-- name: session_continuation__locked_state :one
SELECT control_plane.session_workspace_snapshot_failed(session.organization_id, session.project_id, session.id),
       EXISTS (
           SELECT 1 FROM control_plane.session_turns turn
           WHERE turn.organization_id=session.organization_id AND turn.session_id=session.id
             AND turn.state IN ('QUEUED', 'RUNNING')
       )
FROM control_plane.sessions session
WHERE session.organization_id=@organization_id::uuid AND session.id=@session_id::uuid;
