-- name: automation_existing_event :one
SELECT e.ref,e.event_digest FROM control_plane.automation_events e
JOIN control_plane.automation_rules r ON r.id=e.rule_id
WHERE e.organization_id=$1::uuid AND e.project_id=$2::uuid AND r.ref=$3 AND e.event_key=$4
