-- name: run_file_read_preview_event :one
SELECT event.tool_call, COALESCE(event.node_ref, '')
FROM control_plane.run_events AS event
JOIN control_plane.runs AS root ON root.id = event.root_run_id
 AND root.organization_id = event.organization_id
 AND root.project_id IS NOT DISTINCT FROM event.project_id
WHERE event.organization_id = @organization_id::uuid
 AND root.ref = @root_run_ref
 AND event.ref = @event_ref
 AND event.type = 'TOOL_CALL_RECORDED';
